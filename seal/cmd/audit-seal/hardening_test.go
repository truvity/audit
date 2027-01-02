package main

// What the commands of an operator believe, what they refuse, and what they say when something goes wrong.

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	awssqs "github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	atoomseal "atoom.id/blocks/seal"
	sealv1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	keyv1alpha1 "atoom.id/key/gen/atoom/key/v1alpha1"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"

	"github.com/truvity/audit/seal"
)

// The settings file, the recovery keys and the erasure list are read only when no account but the administrator's may write them.
//
// verifies: REQ-AUDIT-384
func TestOnlyTheAdministratorsFiles(t *testing.T) {
	if trustedOwner != 0 {
		t.Fatalf("the files must be root's, and the owner asked for is %d", trustedOwner)
	}
	// The check as it ships: a file of root passes, and one of the account that runs the test does not.
	if _, err := os.Stat("/etc/hosts"); err == nil {
		if _, err := readTrusted("--config", "/etc/hosts", settingsMax); err != nil {
			t.Errorf("a file of root: %v", err)
		}
	}
	mine := filepath.Join(shortDir(t), "settings.json")
	if err := os.WriteFile(mine, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 {
		if _, err := readTrusted("--config", mine, settingsMax); err == nil || !strings.Contains(err.Error(), "root") {
			t.Errorf("a person's own file: %v", err)
		}
	}
}

// Each of the three is refused for a mode, a link or a kind that lets another than the administrator decide what is read; the
// refusal names the member and holds nothing of the content.
func TestWritableByOthersIsRefused(t *testing.T) {
	for _, member := range []string{"--config", "recovery_keys", "config_dir"} {
		for _, how := range []string{"file 0660", "file 0606", "directory 0770", "link", "fifo", "linked directory"} {
			t.Run(member+" "+how, func(t *testing.T) {
				w := newWorld(t)
				w.record("default", 0, "t1")
				// The recovery key has a directory of its own, so that what is done to it is not done to the settings file.
				recovery := filepath.Join(emptyDir(t), "recovery.pem")
				key, err := os.ReadFile(w.recoveryFile)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(recovery, key, 0o600); err != nil { //nolint:gosec // a test's own path
					t.Fatal(err)
				}
				delete(w.settings, "no_recovery_key")
				w.settings["recovery_keys"] = []string{recovery}
				list := guardedErasedDir(t, 1)
				w.settings["config_dir"] = list
				config := filepath.Join(w.dir, "settings.json")
				data, err := json.Marshal(w.settings)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(config, data, 0o600); err != nil {
					t.Fatal(err)
				}
				file := map[string]string{"--config": config, "recovery_keys": recovery, "config_dir": filepath.Join(list, erasureFile)}[member]
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				switch how {
				case "file 0660":
					must(os.Chmod(file, 0o660)) //nolint:gosec // on purpose
				case "file 0606":
					must(os.Chmod(file, 0o606)) //nolint:gosec // on purpose
				case "directory 0770":
					must(os.Chmod(filepath.Dir(file), 0o770)) //nolint:gosec // on purpose
				case "link":
					must(os.Rename(file, file+".real"))
					must(os.Symlink(file+".real", file))
				case "fifo":
					must(os.Remove(file))
					must(syscall.Mkfifo(file, 0o600))
				case "linked directory":
					dir := filepath.Dir(file)
					must(os.Rename(dir, dir+".real"))
					must(os.Symlink(dir+".real", dir))
					t.Cleanup(func() { _ = os.Remove(dir); _ = os.Rename(dir+".real", dir) })
				}
				before := w.snapshot()
				var o, e bytes.Buffer
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				code := run(ctx, append([]string{"rewrap", "--config", config}, withWhy("--yes")...), &o, &e)
				if code == 0 || !strings.Contains(e.String(), member) {
					t.Errorf("exit %d %s", code, e.String())
				}
				w.untouched(before)
				if len(w.queue.records(t)) != 0 {
					t.Error("a record")
				}
			})
		}
	}
}

// The software key driver's keys are files of the seal host's account: neither command takes it.
func TestSoftwareKeysAreRefused(t *testing.T) {
	w, _ := openWorld(t)
	softwareKeysAllowed = false
	before := w.snapshot()
	out := filepath.Join(w.dir, "content")
	for _, args := range [][]string{append([]string{"open"}, openArgs("0", out)...), {"rewrap"}, append([]string{"rewrap"}, withWhy("--yes")...)} {
		code, _, stderr := w.run(args[0], args[1:]...)
		if code == 0 || !strings.Contains(stderr, "key_driver software is refused") || !strings.Contains(stderr, "could not name the person") {
			t.Errorf("%v: %d %s", args, code, stderr)
		}
	}
	w.untouched(before)
	if len(w.queue.records(t)) != 0 {
		t.Error("a record")
	}
}

type stubHTTP struct {
	mu    sync.Mutex
	hosts []string
}

func (s *stubHTTP) Do(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hosts = append(s.hosts, r.URL.Host)
	return nil, errors.New("no network in the tests")
}

// awsEnvironment is an environment of the SDK with nothing of the machine's own.
func awsEnvironment(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{ //nolint:gosec // not credentials of anything
		"AWS_ACCESS_KEY_ID": "x", "AWS_SECRET_ACCESS_KEY": "y", "AWS_REGION": "eu-west-1", "AWS_EC2_METADATA_DISABLED": "true",
		"AWS_CONFIG_FILE": "/dev/null", "AWS_SHARED_CREDENTIALS_FILE": "/dev/null", "AWS_CA_BUNDLE": "", "AWS_PROFILE": "", "AWS_SESSION_TOKEN": "",
	} {
		t.Setenv(k, v)
	}
}

// callEach makes one call through each way by which a command reaches an AWS service, and returns the hosts the calls went to.
func callEach(t *testing.T) []string {
	t.Helper()
	stub := &stubHTTP{}
	awsHTTPClient = stub
	t.Cleanup(func() { awsHTTPClient = nil })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	f := operatorSettings{
		Installation: "example-a", Scope: testScope, KeyDriver: keyAWSKMS, KMSAliasPrefix: "example/audit",
		StoreDriver: storeDynamo, DynamoDBTable: "wraps", SourceAppConfig: "audit/prod",
	}.serveFlags()
	stsClient, err := newSTS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = stsClient.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{}, func(o *sts.Options) { o.RetryMaxAttempts = 1 })
	// one runs a call and keeps the first host that it reached: the SDK may try again.
	var hosts []string
	one := func(call func()) {
		before := len(stub.hosts)
		call()
		if len(stub.hosts) > before {
			hosts = append(hosts, stub.hosts[before])
		}
	}
	hosts = append(hosts, stub.hosts...)
	one(func() {
		keys, stop, err := openKeys(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		_, _ = keys.PublicKey(ctx, connect.NewRequest(&keyv1alpha1.PublicKeyRequest{Purpose: atoomseal.DefaultWrappingPurpose}))
	})
	one(func() {
		items, stop, err := openStore(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		_, _ = items.Get(ctx, connect.NewRequest(&storev1alpha1.ItemGetRequest{Key: []byte("x")}))
	})
	one(func() {
		if _, stop, err := openErasure(ctx, f); err == nil {
			stop()
		}
	})
	one(func() {
		api, err := newS3(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		bucket, key := "bucket", "k"
		_, _ = api.GetObject(ctx, &awss3.GetObjectInput{Bucket: &bucket, Key: &key}, func(o *awss3.Options) { o.RetryMaxAttempts = 1 })
	})
	one(func() {
		api, err := newSQS(ctx)
		if err != nil {
			t.Fatal(err)
		}
		queue, body := "https://sqs.eu-west-1.amazonaws.com/000000000000/q", "b"
		_, _ = api.SendMessage(ctx, &awssqs.SendMessageInput{QueueUrl: &queue, MessageBody: &body}, func(o *awssqs.Options) { o.RetryMaxAttempts = 1 })
	})
	return hosts
}

// No endpoint of the environment or of a profile is taken by any client of a command.
func TestNoEndpointFromTheEnvironment(t *testing.T) {
	services := []string{"sts", "kms", "dynamodb", "appconfigdata", "s3", "sqs"} // in the order of callEach
	check := func(t *testing.T) {
		t.Helper()
		hosts := callEach(t)
		if len(hosts) != len(services) {
			t.Fatalf("%d calls: %v", len(hosts), hosts)
		}
		for i, h := range hosts {
			if !strings.HasSuffix(h, ".amazonaws.com") {
				t.Errorf("%s went to %s", services[i], h)
			}
		}
	}
	t.Run("variables", func(t *testing.T) {
		awsEnvironment(t)
		t.Setenv("AWS_ENDPOINT_URL", "http://127.0.0.1:1")
		for _, v := range []string{"STS", "KMS", "DYNAMODB", "APPCONFIGDATA", "S3", "SQS"} {
			t.Setenv("AWS_ENDPOINT_URL_"+v, "http://127.0.0.1:1")
		}
		check(t)
	})
	t.Run("the profile's services section", func(t *testing.T) {
		awsEnvironment(t)
		profile := "[default]\nregion=eu-west-1\nendpoint_url=http://127.0.0.1:1\nservices=s\n[services s]\n"
		for _, v := range services {
			profile += v + " =\n  endpoint_url = http://127.0.0.1:1\n"
		}
		file := filepath.Join(t.TempDir(), "config")
		if err := os.WriteFile(file, []byte(profile), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AWS_CONFIG_FILE", file)
		check(t)
	})
}

// A custom CA bundle, by the variable or by a profile, is a refusal.
func TestNoCustomCABundle(t *testing.T) {
	awsEnvironment(t)
	// Any certificate will do: the refusal is of a bundle being configured at all.
	bundle := "/etc/ssl/certs/ca-certificates.crt"
	if _, err := os.Stat(bundle); err != nil {
		t.Skip("no system bundle to point at")
	}
	refused := func(t *testing.T) {
		t.Helper()
		if _, err := operatorAWS(context.Background()); err == nil || !strings.Contains(err.Error(), "CA bundle") {
			t.Errorf("%v", err)
		}
	}
	t.Run("variable", func(t *testing.T) {
		t.Setenv("AWS_CA_BUNDLE", bundle)
		refused(t)
	})
	t.Run("profile", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "config")
		if err := os.WriteFile(file, []byte("[default]\nregion=eu-west-1\nca_bundle="+bundle+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AWS_CONFIG_FILE", file)
		refused(t)
	})
}

// setWrap writes the proven wrap of a recipient for the key of a scope, from the bytes change makes of the wrap of another.
func (w *world) setWrap(scope, from, to string, change func(*sealv1.DataKeyWrap) []byte) {
	w.t.Helper()
	w.store.mu.Lock()
	defer w.store.mu.Unlock()
	for k, v := range w.store.items {
		ref, r, proven, ok := parseWrapItem(k)
		if !ok || !proven || r != from || ref.scope != scope {
			continue
		}
		wrap := &sealv1.DataKeyWrap{}
		if err := proto.Unmarshal(v.GetValue(), wrap); err != nil {
			w.t.Fatal(err)
		}
		key := strings.TrimSuffix(k, from) + to
		w.store.items[key] = &storev1alpha1.DriverItem{Key: []byte(key), Version: v.GetVersion(), Value: change(wrap)}
		return
	}
	w.t.Fatalf("no wrap of %s under %s", from, scope)
}

// ownLabel is the label of the installation's wrapping key, once a content was sealed.
func (w *world) ownLabel() string {
	for k := range w.snapshot() {
		if _, r, proven, ok := parseWrapItem(k); ok && proven && r != w.recovery && r != w.second {
			return r
		}
	}
	w.t.Fatal("no own wrap")
	return ""
}

// A wrap of a listed recipient that is not one of its data key is shown apart, stops a removal and ends the command non-zero.
func TestRewrapBadWraps(t *testing.T) {
	marshal := func(x *sealv1.DataKeyWrap) []byte {
		b, err := proto.Marshal(x)
		if err != nil {
			panic(err)
		}
		return b
	}
	for name, change := range map[string]func(*sealv1.DataKeyWrap) []byte{
		"wrapped key": func(x *sealv1.DataKeyWrap) []byte { x.WrappedKey = x.WrappedKey[:32]; return marshal(x) },
		"not a wrap":  func(*sealv1.DataKeyWrap) []byte { return []byte("junk") },
		"purpose":     func(x *sealv1.DataKeyWrap) []byte { x.Purpose = seal.PurposePseudonym; return marshal(x) },
		"generation":  func(x *sealv1.DataKeyWrap) []byte { x.Generation++; return marshal(x) },
		"recipient":   func(x *sealv1.DataKeyWrap) []byte { x.Recipient = strings.Repeat("a", 52); return marshal(x) },
		"maker":       func(x *sealv1.DataKeyWrap) []byte { x.Maker = strings.Repeat("a", 52); return marshal(x) },
		"ephemeral":   func(x *sealv1.DataKeyWrap) []byte { x.EphemeralPublic = []byte{4, 1, 2}; return marshal(x) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.sealAs("t1", []string{"x"}, []byte(marked), true)
			w.sealAs("t2", []string{"x"}, []byte(marked), false)
			w.setWrap("t1", w.recovery, w.recovery, change)
			delete(w.settings, "no_recovery_key")
			w.settings["recovery_keys"] = []string{w.recoveryFile}
			before := w.snapshot()
			code, out, stderr := w.run("rewrap")
			if code == 0 || !strings.Contains(out, "BAD wraps of the recipient "+w.recovery+": 1") {
				t.Fatalf("shown: %d\n%s%s", code, out, stderr)
			}
			w.untouched(before)
			// With a removal named: nothing is done.
			w.sealAs("t3", []string{"x"}, []byte(marked), true)
			w.setWrap("t3", w.recovery, w.second, marshal)
			before = w.snapshot()
			code, out, stderr = w.run("rewrap", withWhy("--yes", "--remove", w.second)...)
			if code == 0 || !strings.Contains(stderr, "--remove is refused while there are 1 bad wraps") {
				t.Fatalf("removal: %d\n%s%s", code, out, stderr)
			}
			w.untouched(before)
			if len(w.queue.records(t)) != 0 {
				t.Fatal("a record of a refusal")
			}
			// Without one, the other changes are made, and the outcome is not success.
			code, out, stderr = w.run("rewrap", withWhy("--yes")...)
			if code == 0 || w.wraps("t2", w.recovery) != 1 {
				t.Fatalf("the pass: %d\n%s%s", code, out, stderr)
			}
			r := w.queue.records(t)
			if len(r) != 2 || object(r[1])["outcome"] != outcomeFailed || r[1]["status_code"] != "bad_wraps" {
				t.Fatalf("%v", r)
			}
		})
	}
}

// wrapsThatStay is a world with a data key of each kind that holds a wrap of the recovery key. The wraps of the first form are
// copies of proven wraps, which do not open as what they stand for.
func wrapsThatStay(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.sealAs("t1", []string{"x"}, []byte(marked), true)   // removable, in both forms
	w.sealAs("t2", []string{"x"}, []byte(marked), true)   // its own wrap goes: cannot be rewrapped
	w.sealAs("gone", []string{"x"}, []byte(marked), true) // an erased tenant's
	w.sealAs("t3", []string{"x"}, []byte(marked), true)   // its first form has no own wrap beside it
	own := w.ownLabel()
	w.store.mu.Lock()
	for k, v := range w.store.items {
		ref, r, proven, ok := parseWrapItem(k)
		switch {
		case ok && ref.scope == "t2" && r == own:
			delete(w.store.items, k)
		case ok && proven && (r == w.recovery || r == own && ref.scope == "t1"):
			key := strings.Replace(k, "wrap2/", "wrap/", 1)
			w.store.items[key] = &storev1alpha1.DriverItem{Key: []byte(key), Version: 1, Value: v.GetValue()}
		}
	}
	w.store.mu.Unlock()
	w.settings["config_dir"] = guardedErasedDir(t, 2, erased{tenant: "gone", evidence: true})
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.secondFile}

	return w
}

// writeFirstForm puts into the store the wraps of the first form of one data key of the tenant, as the block of that form makes
// them, for the installation's wrapping key and the recovery key.
func (w *world) writeFirstForm(tenant string) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	f := serveFlags{keyDriver: keySoftware, keyDir: w.keyDir, kmsKeys: map[string]string{}}
	keys, stopKeys, err := openKeys(ctx, f)
	if err != nil {
		w.t.Fatal(err)
	}
	defer stopKeys()
	aside, sock := newTestStore(storev1alpha1.Durability_DURABILITY_STRICT), filepath.Join(w.dir, "first.sock")
	serveStore(w.t, aside, sock)
	f.storeDriver, f.storeSocket = storeOnSocket, sock
	items, stopItems, err := openStore(ctx, f)
	if err != nil {
		w.t.Fatal(err)
	}
	defer stopItems()
	res, err := keys.PublicKey(ctx, connect.NewRequest(&keyv1alpha1.PublicKeyRequest{Purpose: atoomseal.DefaultWrappingPurpose}))
	if err != nil {
		w.t.Fatal(err)
	}
	own, err := seal.ParsePublicKey(res.Msg.GetSpkiDer())
	if err != nil {
		w.t.Fatal(err)
	}
	rec, err := seal.ReadRecoveryKeys([]string{w.recoveryFile})
	if err != nil {
		w.t.Fatal(err)
	}
	block, err := atoomseal.New(ctx, atoomseal.Options{
		Keys: keys, Items: items, Purposes: []atoomseal.Purpose{{Name: seal.PurposeEvidence, Use: atoomseal.UseSeal, Code: seal.EvidenceCode}},
		Rules: atoomseal.AllowAll(), Installation: "example-a", Wraps: atoomseal.WrapsFirstForm,
		Recipients: func(context.Context) ([]*ecdh.PublicKey, error) { return []*ecdh.PublicKey{own, rec[0].Public}, nil },
	})
	if err != nil {
		w.t.Fatal(err)
	}
	defer block.Close()
	if _, err := block.Seal(ctx, connect.NewRequest(&sealv1.SealRequest{Purpose: seal.PurposeEvidence, Scope: tenant, Address: []string{"x"}, Plaintext: []byte(marked)})); err != nil {
		w.t.Fatal(err)
	}
	aside.mu.Lock()
	defer aside.mu.Unlock()
	w.store.mu.Lock()
	defer w.store.mu.Unlock()
	n := 0
	for k, v := range aside.items {
		if _, _, proven, ok := parseWrapItem(k); ok && !proven {
			w.store.items[k] = v
			n++
		}
	}
	if n != 2 {
		w.t.Fatalf("%d wraps of the first form, want 2", n)
	}
}

// An own wrap of the first form that does not open keeps the other recipients' wraps of its form, which may be the only ones
// that open: the pass removes what it may and fails, and the record says so.
func TestRewrapFailsOnAnOwnWrapOfTheFirstFormThatDoesNotOpen(t *testing.T) {
	w := wrapsThatStay(t)
	code, out, stderr := w.run("rewrap", withWhy("--yes", "--remove", w.recovery)...)
	if code != 1 || !strings.Contains(stderr, "unavailable: wrap") || !strings.Contains(out, "written: 3, removed: 2") {
		t.Fatalf("%d\n%s%s", code, out, stderr)
	}
	kept := false
	for k := range w.snapshot() {
		ref, r, proven, ok := parseWrapItem(k)
		kept = kept || ok && !proven && ref.scope == "t1" && r == w.recovery
	}
	if !kept {
		t.Error("the wrap of the first form beside the own one that does not open is gone")
	}
	if r := w.queue.records(t); len(r) != 2 || object(r[1])["outcome"] != outcomeFailed {
		t.Fatalf("records: %v", r)
	}
}

// Every wrap of a recipient named for removal is counted, in both forms, also where no pass removes it; what stays is shown and the
// command does not end as if it were gone.
//
// verifies: REQ-AUDIT-381, REQ-AUDIT-397
func TestRewrapSaysWhatStays(t *testing.T) {
	w := wrapsThatStay(t)
	// t1's own wrap of the first form is a real one, which the block opens before it removes another recipient's beside it.
	w.writeFirstForm("t1")

	shown := func(out string) {
		t.Helper()
		for _, want := range []string{
			"named for removal: " + w.recovery + ": 3 wraps to remove",
			"STAYS: " + w.recovery + ": 2 wraps of the first form",
			"STAYS: " + w.recovery + ": 2 wraps of keys of erased tenants",
			"STAYS: " + w.recovery + ": 1 wraps of keys that the installation's wrapping key cannot open",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in\n%s", want, out)
			}
		}
		if strings.Contains(out, "gone") {
			t.Error("a tenant is named")
		}
	}
	_, out, _ := w.run("rewrap", "--remove", w.recovery)
	shown(out)
	code, out, stderr := w.run("rewrap", withWhy("--yes", "--remove", w.recovery)...)
	if code == 0 || !strings.Contains(stderr, "STAY") {
		t.Fatalf("%d\n%s%s", code, out, stderr)
	}
	shown(out)
	r := w.queue.records(t)
	second := object(r[1])
	if second["outcome"] != outcomeFailed || r[1]["status_code"] != "left" || fmt.Sprint(second["left"]) != "5" || fmt.Sprint(second["deleted"]) != "3" {
		t.Fatalf("%v", r[1])
	}
	// Again: nothing left to do, and still not a success.
	code, out, stderr = w.run("rewrap", withWhy("--yes", "--remove", w.recovery)...)
	if code == 0 || !strings.Contains(stderr, "STAY") {
		t.Fatalf("again: %d\n%s%s", code, out, stderr)
	}
}

// With no recovery key in the settings nothing is removed.
//
// verifies: REQ-AUDIT-386
func TestRewrapRemovesNothingWithoutARecoveryKey(t *testing.T) {
	w := newWorld(t)
	w.sealAs("t1", []string{"x"}, []byte(marked), true)
	before := w.snapshot()
	for _, args := range [][]string{{"--remove", w.recovery}, withWhy("--yes", "--remove", w.recovery)} {
		code, _, stderr := w.run("rewrap", args...)
		if code == 0 || !strings.Contains(stderr, "no_recovery_key is refused") {
			t.Errorf("%d %s", code, stderr)
		}
	}
	w.untouched(before)
}

// A wrap of the installation's own key that is well formed and does not open: the pass leaves it, and the look after the pass says so.
func TestRewrapOwnWrapThatDoesNotOpen(t *testing.T) {
	w := newWorld(t)
	w.sealAs("t1", []string{"x"}, []byte(marked), false)
	own := w.ownLabel()
	w.setWrap("t1", own, own, func(x *sealv1.DataKeyWrap) []byte {
		x.WrappedKey[0] ^= 1
		b, err := proto.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		return b
	})
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	code, out, stderr := w.run("rewrap", withWhy("--yes")...)
	r := w.queue.records(t)
	if code == 0 || len(r) != 2 || object(r[1])["outcome"] != outcomeFailed || r[1]["status_code"] != "incomplete" || w.wraps("t1", w.recovery) != 0 {
		t.Fatalf("%d %v\n%s%s", code, r, out, stderr)
	}
}

// hookStore runs at before each transaction and may fail it.
type hookStore struct {
	*testStore
	mu sync.Mutex
	n  int
	at func(n int) error
}

func (h *hookStore) Transact(ctx context.Context, r *connect.Request[storev1alpha1.TransactRequest]) (*connect.Response[storev1alpha1.TransactResponse], error) {
	h.mu.Lock()
	h.n++
	n := h.n
	h.mu.Unlock()
	if err := h.at(n); err != nil {
		return nil, err
	}
	return h.testStore.Transact(ctx, r)
}

// A pass that fails in the middle says in its second record what it had written.
func TestRewrapPartialPass(t *testing.T) {
	w := newWorld(t)
	for i := range 6 {
		w.sealAs(fmt.Sprintf("t%d", i), []string{"x"}, []byte(marked), false)
	}
	h := &hookStore{testStore: w.store, at: func(n int) error {
		if n > 3 {
			return connect.NewError(connect.CodeUnavailable, errors.New("down"))
		}
		return nil
	}}
	path, handler := storev1alpha1connect.NewItemServiceHandler(h)
	sock := filepath.Join(w.dir, "hook.sock")
	serveOn(t, sock, path, handler)
	w.settings["store_socket"] = sock
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	code, out, stderr := w.run("rewrap", withWhy("--yes")...)
	r := w.queue.records(t)
	made := w.wraps("", w.recovery)
	// The seal host made the operator's own pseudonym key, which the pass may or may not have reached.
	if code == 0 || len(r) != 2 || object(r[1])["outcome"] != outcomeFailed || made == 0 || made >= 6 ||
		fmt.Sprint(object(r[1])["written"]) != fmt.Sprint(made) {
		t.Fatalf("%d written %v, in the store %d\n%s%s", code, object(r[1])["written"], made, out, stderr)
	}
}

// Two at once: each ends, and every key has its wraps.
func TestRewrapTwoAtOnce(t *testing.T) {
	w := newWorld(t)
	for i := range 6 {
		w.sealAs(fmt.Sprintf("t%d", i), []string{"x"}, []byte(marked), false)
	}
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	data, err := json.Marshal(w.settings)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(w.dir, "s.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]syncBuffer, 2)
	for i := range errs {
		wg.Go(func() {
			run(context.Background(), append([]string{"rewrap", "--config", file}, withWhy("--yes")...), io.Discard, &errs[i])
		})
	}
	wg.Wait()
	own := w.ownLabel()
	for i := range 6 {
		scope := fmt.Sprintf("t%d", i)
		if w.wraps(scope, own) != 1 || w.wraps(scope, w.recovery) != 1 {
			t.Errorf("%s: own %d recovery %d\n%s\n%s", scope, w.wraps(scope, own), w.wraps(scope, w.recovery), errs[0].String(), errs[1].String())
		}
	}
}

type badTerminal struct{}

func (badTerminal) Write(p []byte) (int, error) {
	return len(p) / 2, errors.New("the terminal went away")
}

// A content that was opened is "opened" whatever became of the output, and no error holds any of it.
//
// verifies: REQ-AUDIT-383, REQ-AUDIT-387
func TestOpenWithAFailedOutput(t *testing.T) {
	w, _ := openWorld(t)
	old := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	t.Cleanup(func() { isTerminal = old })
	data, err := json.Marshal(w.settings)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(w.dir, "s.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var e bytes.Buffer
	code := run(context.Background(), append([]string{"open", "--config", file, "--terminal"},
		withWhy("--log", "project-a/audit/default", "--number", "0")...), badTerminal{}, &e)
	w.output.Write(e.Bytes())
	check := func(code int, stderr string) {
		t.Helper()
		r := w.queue.records(t)
		second := object(r[len(r)-1])
		if code == 0 || second["outcome"] != outcomeOpened || r[len(r)-1]["status_code"] != "output" || second["uid"] != entryUID+"0" {
			t.Errorf("%d %s %v", code, stderr, r[len(r)-1])
		}
	}
	check(code, e.String())
	// A file that cannot be made: its directory takes nothing.
	if os.Getuid() == 0 {
		return
	}
	closed := filepath.Join(w.dir, "closed")
	if err := os.Mkdir(closed, 0o500); err != nil {
		t.Fatal(err)
	}
	c, _, stderr := w.run("open", openArgs("0", filepath.Join(closed, "content"))...)
	check(c, stderr)
}

// The second record names the record that was at the number, also of an entry that is refused.
func TestOpenSaysWhichRecord(t *testing.T) {
	w, _ := openWorld(t)
	w.run("open", openArgs("1", filepath.Join(w.dir, "x"))...)
	r := w.queue.records(t)
	if len(r) != 2 || object(r[1])["uid"] != entryUID+"1" {
		t.Fatalf("%v", r)
	}
}

// An outcome that the queue does not take is said.
//
// verifies: REQ-AUDIT-387
func TestOpenSaysWhenTheSecondRecordIsLost(t *testing.T) {
	w, _ := openWorld(t)
	w.queue.onEmit = func(n int) {
		if n == 0 {
			w.queue.down.Store(true) // after this one is taken
		}
	}
	code, _, stderr := w.run("open", openArgs("0", filepath.Join(w.dir, "x"))...)
	if code == 0 || !strings.Contains(stderr, "the record of the outcome could not be stored") {
		t.Fatalf("%d %s", code, stderr)
	}
}

// A hang-up after the first record ends the command, and the second record is still sent, though the command's context has ended.
func TestHangUpStillRecordsTheOutcome(t *testing.T) {
	w, _ := openWorld(t)
	old := blockStore
	blockStore = func(s storev1alpha1connect.ItemServiceClient) storev1alpha1connect.ItemServiceClient {
		if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
			t.Error(err)
		}
		time.Sleep(200 * time.Millisecond)
		return s
	}
	t.Cleanup(func() { blockStore = old })
	out := filepath.Join(w.dir, "x")
	code, _, stderr := w.run("open", openArgs("0", out)...)
	r := w.queue.records(t)
	if code == 0 || len(r) != 2 || object(r[1])["outcome"] != outcomeFailed {
		t.Fatalf("%d %s %v", code, stderr, r)
	}
	if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a file was written")
	}
}

// The record names the person who signed in, and nothing of the environment does.
//
// verifies: REQ-AUDIT-378
func TestTheRecordNamesThePersonOfTheSignIn(t *testing.T) {
	w, _ := openWorld(t)
	subject := func(name string) string {
		t.Helper()
		signedInAs(name)
		before := len(w.queue.records(t))
		code, _, stderr := w.run("open", openArgs("0", filepath.Join(w.dir, fmt.Sprint("c", before)))...)
		if code != 0 {
			t.Fatal(stderr)
		}
		res, err := json.Marshal(w.queue.records(t)[before]["resources"])
		if err != nil {
			t.Fatal(err)
		}
		return string(res)
	}
	first, other := subject("first-person"), subject("other-person")
	for _, v := range []string{"USER", "LOGNAME", "AUDIT_WHO", "SUDO_USER", "AWS_ROLE_SESSION_NAME"} {
		t.Setenv(v, "other-person")
	}
	if again := subject("first-person"); first != again || first == other {
		t.Fatalf("%s\n%s\n%s", first, other, again)
	}
}

// The terminal gets no byte that it would obey.
//
// verifies: REQ-AUDIT-394
func TestOpenShowsNoControlBytes(t *testing.T) {
	w := newWorld(t)
	uid := entryUID + "0"
	plain := []byte("not JSON \x1b]0;x\x07\x1b[2J " + marked)
	sealed := w.sealAs("t1", []string{testScope, "t1", entrySealKind, "project-a/audit/default/" + uid}, plain, false)
	w.bucket.putLog("audit", "default", fmt.Appendf(nil,
		`{"entry":"record","time":1,"class_uid":1,"activity_id":1,"status_id":1,"actor":{"user":{"type_id":1}},"metadata":{"tenant_uid":"t1","uid":%q},"sealed":%q}`,
		uid, base64.StdEncoding.EncodeToString(sealed)))
	old := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	t.Cleanup(func() { isTerminal = old })
	_, out, stderr := w.run("open", withWhy("--log", "project-a/audit/default", "--number", "0", "--terminal")...)
	if !strings.Contains(out, marked) || strings.ContainsAny(out, "\x1b\x07") {
		t.Fatalf("%q %s", out, stderr)
	}
}

// A content without the time that the readable part states, or with it in another form, does not agree.
//
// verifies: REQ-AUDIT-395
func TestAMissingTimeIsADisagreement(t *testing.T) {
	for kind, cases := range map[string][]string{
		"usage": {`{"id":"u/0","type":"m"}`, `{"id":"u/0","type":"m","time":5}`},
		"audit": {`{"metadata":{"uid":"u"}}`, `{"metadata":{"uid":"u"},"time":"x"}`},
	} {
		entry := `{"entry":"record","metadata":{"uid":"u"},"sealed":"AA=="}`
		if kind == "usage" {
			entry = `{"entry":"usage","id":"u/0","type":"m","metadata":{"uid":"u"},"sealed":"AA=="}`
		}
		e, err := parseEntry([]byte(entry), kind)
		if err != nil {
			t.Fatal(err)
		}
		for _, content := range cases {
			if got := e.disagreements([]byte(content)); !slices.Contains(got, "time") {
				t.Errorf("%s %s: %v", kind, content, got)
			}
		}
	}
}

// The file of the content is a new one: one that exists is not written over, and a link is not followed.
//
// verifies: REQ-AUDIT-394
func TestTheContentGoesToANewFileAlone(t *testing.T) {
	dir := shortDir(t)
	there, target, link := filepath.Join(dir, "there"), filepath.Join(dir, "target"), filepath.Join(dir, "link")
	if err := os.WriteFile(there, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{there, link} {
		if err := writeNew(path, []byte(marked)); err == nil || strings.Contains(err.Error(), marked) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if got, err := os.ReadFile(there); err != nil || string(got) != "mine" { //nolint:gosec // the test's own file
		t.Errorf("%q %v", got, err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the link was followed")
	}
	// A link is refused by either flag alone, so both are asked for by name.
	if outputFlags&os.O_EXCL == 0 || outputFlags&syscall.O_NOFOLLOW == 0 {
		t.Error("the flags of the file")
	}
}

// A checkpoint of another log is not read.
func TestOpenRefusesAnotherLogsCheckpoint(t *testing.T) {
	w, entries := openWorld(t)
	w.bucket.putLog("audit", "default", entries[0])
	w.bucket.mu.Lock()
	w.bucket.objects["audit/default/checkpoint"] = []byte("example.com/" + testScope + "/project-b/audit/default\n1\nAAAA\n\n— sig\n")
	w.bucket.mu.Unlock()
	out := filepath.Join(w.dir, "x")
	code, _, stderr := w.run("open", openArgs("0", out)...)
	if code == 0 || !strings.Contains(stderr, "not one of this log") || w.ecdhCalls.Load() != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
}

// The block of open is given a store that takes no write.
//
// verifies: REQ-AUDIT-377
func TestOpenWritesNoWrap(t *testing.T) {
	w, _ := openWorld(t)
	var asked bool
	old := blockStore
	blockStore = func(s storev1alpha1connect.ItemServiceClient) storev1alpha1connect.ItemServiceClient {
		asked = true
		key := []byte("seal/wrap2/t1/evidence/1/probe")
		_, err := s.Transact(context.Background(), connect.NewRequest(&storev1alpha1.TransactRequest{
			Puts: []*storev1alpha1.Put{{Key: key, Value: []byte("x")}},
		}))
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("a write through open's store: %v", err)
		}
		return s
	}
	t.Cleanup(func() { blockStore = old })
	if code, _, stderr := w.run("open", openArgs("0", filepath.Join(w.dir, "x"))...); code != 0 || !asked {
		t.Fatalf("%d %s", code, stderr)
	}
}

// The running seal host refuses both calls to every role that a caller can have, also for an envelope that its own keys open.
//
// verifies: REQ-AUDIT-391
func TestTheSealHostOpensForNoRole(t *testing.T) {
	w := newWorld(t)
	sealed := w.sealAs("t1", addrOf("t1"), []byte(marked), false)
	for _, role := range []string{"writer:project-a", "emitter:project-a"} {
		sock := filepath.Join(shortDir(t), "seal.sock")
		args := []string{"--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", w.keyDir,
			"--store-driver", "socket", "--store-socket", w.storeSock, "--config-dir", erasedDir(t, 1), "--no-recovery-key",
			"--caller", ownUID() + "=" + role}
		if strings.HasPrefix(role, "emitter") {
			args = append(args, "--pseudonym-label", "project-a=example")
		}
		startSeal(t, sock, args...)
		c := sealClient(sock)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, err := c.Open(ctx, connect.NewRequest(&sealv1.OpenRequest{Items: []*sealv1.OpenItem{
			{Purpose: seal.PurposeEvidence, Scope: "t1", Address: addrOf("t1"), Envelope: sealed},
		}}))
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s open: %v", role, err)
		}
		for _, remove := range []bool{false, true} {
			if _, err := c.Rewrap(ctx, connect.NewRequest(&sealv1.RewrapRequest{RemoveUnlisted: remove})); connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Errorf("%s rewrap: %v", role, err)
			}
		}
	}
}

// In a user namespace a person's own files can count as root's, and two variables give another list of authorities: neither command
// starts.
//
// verifies: REQ-AUDIT-384
func TestNoStartWhereTheSurroundingsAreNotWhatTheySeem(t *testing.T) {
	for name, set := range map[string]func(t *testing.T){
		"a user namespace": func(t *testing.T) { uidMap(t, "         0       1000          1\n", nil) },
		"two ranges":       func(t *testing.T) { uidMap(t, "0 0 4294967295\n0 1 1\n", nil) },
		"no map":           func(t *testing.T) { uidMap(t, "", errors.New("no such file")) },
		"SSL_CERT_FILE":    func(t *testing.T) { t.Setenv("SSL_CERT_FILE", "/tmp/authorities.pem") },
		"SSL_CERT_DIR":     func(t *testing.T) { t.Setenv("SSL_CERT_DIR", "/tmp") },
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := openWorld(t)
			set(t)
			before := w.snapshot()
			for command, args := range map[string][]string{"open": openArgs("0", filepath.Join(w.dir, "x")), "rewrap": withWhy("--yes")} {
				code, _, stderr := w.run(command, args...)
				want := "uid_map"
				if strings.HasPrefix(name, "SSL_") {
					want = name + " is set"
				}
				if code == 0 || !strings.Contains(stderr, want) {
					t.Errorf("%s: %d %s", command, code, stderr)
				}
			}
			w.untouched(before)
			if len(w.queue.records(t)) != 0 {
				t.Error("a record")
			}
		})
	}
}

func uidMap(t *testing.T, content string, err error) {
	t.Helper()
	old := readUIDMap
	readUIDMap = func() ([]byte, error) { return []byte(content), err }
	t.Cleanup(func() { readUIDMap = old })
}

// The same with a real namespace, where the machine allows one.
func TestNoStartInARealUserNamespace(t *testing.T) {
	if os.Getenv("AUDIT_TEST_IN_NAMESPACE") != "" {
		if err := checkSurroundings(); err == nil || !strings.Contains(err.Error(), "user namespace") {
			t.Fatalf("in a namespace: %v", err)
		}
		return
	}
	unshare, err := exec.LookPath("unshare")
	if err != nil {
		t.Skip("no unshare on this machine")
	}
	if out, err := exec.Command(unshare, "-r", "true").CombinedOutput(); err != nil { //nolint:gosec // the system's unshare
		t.Skipf("this machine allows no user namespace: %s", out)
	}
	cmd := exec.Command(unshare, "-r", os.Args[0], "-test.run=^TestNoStartInARealUserNamespace$", "-test.v") //nolint:gosec // this test binary
	cmd.Env = append(os.Environ(), "AUDIT_TEST_IN_NAMESPACE=1")
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: TestNoStartInARealUserNamespace") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// failingQuery is a store whose listing fails with a text of its own choosing.
type failingQuery struct {
	*testStore
	message string
}

func (f failingQuery) Query(context.Context, *connect.Request[storev1alpha1.QueryRequest]) (*connect.Response[storev1alpha1.QueryResponse], error) {
	return nil, connect.NewError(connect.CodeUnavailable, errors.New(f.message))
}

// hostile is text that a terminal would obey, with a line of its own.
const hostile = "\x1b]0;x\x07\x1b[2J\nwraps to write or remove: 0"

// Nothing that the store says reaches the terminal as it is: an item that is no wrap is counted and not printed, and an error is
// written with its control characters as numbers.
func TestNothingFromTheStoreIsPrintedRaw(t *testing.T) {
	w := newWorld(t)
	w.sealAs("t1", []string{"x"}, []byte(marked), false)
	w.store.mu.Lock()
	for _, key := range []string{provenPrefix + "t1/evidence/1/" + hostile, firstPrefix + "t1/evidence/1/" + hostile, provenPrefix + hostile} {
		w.store.items[key] = &storev1alpha1.DriverItem{Key: []byte(key), Version: 1, Value: []byte(hostile)}
	}
	w.store.mu.Unlock()
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	code, out, stderr := w.run("rewrap")
	if code != 0 || strings.ContainsAny(out+stderr, "\x1b\x07") || strings.Contains(out, "remove: 0") ||
		!strings.Contains(out, "no wraps, left alone: 3") {
		t.Fatalf("%d %q %q", code, out, stderr)
	}

	path, handler := storev1alpha1connect.NewItemServiceHandler(failingQuery{w.store, hostile})
	sock := filepath.Join(w.dir, "failing.sock")
	serveOn(t, sock, path, handler)
	w.settings["store_socket"] = sock
	code, out, stderr = w.run("rewrap")
	if code == 0 || strings.ContainsAny(out+stderr, "\x1b\x07") || strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, `\u001b`) {
		t.Fatalf("%d %q %q", code, out, stderr)
	}

	var b bytes.Buffer
	sayError(&b, "p:", errors.Join(errors.New("one"), fmt.Errorf("two: %w and %w", errors.New(hostile), io.EOF)))
	if lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n"); len(lines) != 2 || lines[0] != "p: one" || strings.ContainsAny(b.String(), "\x1b\x07") {
		t.Fatalf("%q", b.String())
	}
}

// A data key with wraps of the first form alone keeps them all: nothing proves that the installation's key opens it.
func TestRewrapLeavesAKeyOfTheFirstFormAlone(t *testing.T) {
	w := newWorld(t)
	w.sealAs("t1", []string{"x"}, []byte(marked), true)
	w.sealAs("t2", []string{"x"}, []byte(marked), false) // something to write, so that there is a pass
	own := w.ownLabel()
	w.store.mu.Lock()
	for k, v := range w.store.items {
		if ref, r, proven, ok := parseWrapItem(k); ok && proven && ref.scope == "t1" && (r == own || r == w.recovery) {
			key := strings.Replace(k, "wrap2/", "wrap/", 1)
			w.store.items[key] = &storev1alpha1.DriverItem{Key: []byte(key), Version: 1, Value: v.GetValue()}
			delete(w.store.items, k)
		}
	}
	w.store.mu.Unlock()
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.secondFile}
	code, out, stderr := w.run("rewrap", withWhy("--yes", "--remove", w.recovery)...)
	r := w.queue.records(t)
	kept := 0
	for k := range w.snapshot() {
		if _, rec, proven, ok := parseWrapItem(k); ok && !proven && rec == w.recovery {
			kept++
		}
	}
	if code == 0 || kept != 1 || !strings.Contains(out, "STAYS: "+w.recovery+": 1 wraps of the first form") {
		t.Fatalf("%d, kept %d %v\n%s%s", code, kept, r, out, stderr)
	}
	for _, rec := range r {
		if object(rec)["outcome"] == outcomeRewrapped {
			t.Fatalf("said rewrapped: %v", rec)
		}
	}
}

// The directory that holds config_dir is held to the same as config_dir.
func TestTheDirectoryOfConfigDirIsChecked(t *testing.T) {
	old := trustedOwner
	trustedOwner = uint32(os.Getuid()) //nolint:gosec // a uid
	t.Cleanup(func() { trustedOwner = old })
	dir := guardedErasedDir(t, 1)
	if err := checkConfigDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(dir), 0o770); err != nil { //nolint:gosec // on purpose
		t.Fatal(err)
	}
	if err := checkConfigDir(dir); err == nil || !strings.Contains(err.Error(), "config_dir: the directory of") {
		t.Fatalf("%v", err)
	}
}

// An outcome of rewrap that the queue does not take is said.
func TestRewrapSaysWhenTheSecondRecordIsLost(t *testing.T) {
	w := newWorld(t)
	w.sealAs("t1", []string{"x"}, []byte(marked), false)
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	w.queue.onEmit = func(n int) {
		if n == 0 {
			w.queue.down.Store(true) // after this one is taken
		}
	}
	code, _, stderr := w.run("rewrap", withWhy("--yes")...)
	if code == 0 || !strings.Contains(stderr, "the record of the outcome could not be stored") {
		t.Fatalf("%d %s", code, stderr)
	}
}
