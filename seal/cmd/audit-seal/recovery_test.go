package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	atoomseal "atoom.id/blocks/seal"
	sealv1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"atoom.id/common/call"
	"atoom.id/common/harden"
	keyv1alpha1 "atoom.id/key/gen/atoom/key/v1alpha1"
	"atoom.id/key/gen/atoom/key/v1alpha1/keyv1alpha1connect"
	"atoom.id/key/purpose"
	"atoom.id/key/software"
	atoomsocket "atoom.id/socket"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"

	"github.com/truvity/audit/seal"
)

// Every key here is a software key that the test makes and drops.

// softwareKey is a key directory of the software driver with its wrapping key made, and that key's public half: a recovery key, or a
// host's wrapping key made before the host starts.
func softwareKey(t *testing.T) (string, *ecdh.PublicKey) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "keys")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ks, err := software.New(software.Options{StateDir: dir, Purposes: seal.KeyPurposes()})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ks.Ensure(context.Background(), connect.NewRequest(&keyv1alpha1.EnsureRequest{Purpose: atoomseal.DefaultWrappingPurpose, Algorithm: purpose.ECDHP384}))
	if err != nil {
		t.Fatal(err)
	}
	pub, err := seal.ParsePublicKey(res.Msg.GetSpkiDer())
	if err != nil {
		t.Fatal(err)
	}
	return dir, pub
}

// writeFile writes content to a new file of the test.
func writeFile(t *testing.T, content []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// publicPEM is the SPKI PEM of a public key.
func publicPEM(t *testing.T, pub crypto.PublicKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

// wrappingKeyOf runs audit-seal wrapping-key over a software key directory and returns the PEM of stdout and the label of stderr.
func wrappingKeyOf(t *testing.T, keyDir string) ([]byte, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"wrapping-key", "--key-driver", "software", "--key-dir", keyDir}, &out, &errOut); code != 0 {
		t.Fatalf("wrapping-key: exit %d: %s", code, errOut.String())
	}
	_, label, ok := strings.Cut(strings.TrimSpace(errOut.String()), "recipient: ")
	if !ok {
		t.Fatalf("no recipient label on stderr: %q", errOut.String())
	}
	return out.Bytes(), label
}

// restore is a second seal block that holds the private half of one recovery key and no other key of the first host, over a copy of the
// store. Its rules open and hash and make no key. makers are the wrapping public keys whose wraps it trusts.
func restore(t *testing.T, recoveryDir, storeSock string, makers ...*ecdh.PublicKey) (*atoomseal.Block, sealv1alpha1connect.SealServiceClient) {
	t.Helper()
	ks, err := software.New(software.Options{StateDir: recoveryDir, Purposes: seal.KeyPurposes()})
	if err != nil {
		t.Fatal(err)
	}
	khc, kstop := atoomsocket.InProcess(ks.Handler())
	t.Cleanup(kstop)
	b, err := atoomseal.New(context.Background(), atoomseal.Options{
		Keys:     keyv1alpha1connect.NewKeyStoreServiceClient(khc, "http://key", call.ClientOptions()...),
		Items:    storev1alpha1connect.NewItemServiceClient(atoomsocket.Client(storeSock), "http://store", call.ClientOptions()...),
		Purposes: seal.Purposes(), Installation: "example-a", Wraps: atoomseal.WrapsProven, FormerMakers: makers,
		Rules: atoomseal.RulesFunc(func(context.Context, atoomseal.Request) (atoomseal.Decision, error) { return atoomseal.Decision{}, nil }),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	hc, stop := atoomsocket.InProcess(b.Handler())
	t.Cleanup(stop)
	return b, sealv1alpha1connect.NewSealServiceClient(hc, "http://seal", call.ClientOptions()...)
}

func openOne(c sealv1alpha1connect.SealServiceClient, tenant string, envelope []byte) (string, error) {
	res, err := c.Open(context.Background(), connect.NewRequest(&sealv1.OpenRequest{Items: []*sealv1.OpenItem{
		{Purpose: seal.PurposeEvidence, Scope: tenant, Address: addrOf(tenant), Envelope: envelope}}}))
	if err != nil {
		return "", err
	}
	return string(res.Msg.GetPlaintexts()[0]), nil
}

func pseudonym(c sealv1alpha1connect.SealServiceClient, tenant string) ([]byte, error) {
	res, err := c.Mac(context.Background(), connect.NewRequest(&sealv1.MacRequest{
		Purpose: seal.PurposePseudonym, Scope: tenant, Label: "example-pseudonym-v1", Input: []byte("subject"), Generation: 202611}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetMac(), nil
}

// TestARecoveryKeyAloneOpensWhatWasSealedSinceItWasGiven (record 0045): a data key made while recovery keys are given opens with the
// private half of any one of them and the host's wrapping public key, without the wrapping key, and hashes to the same pseudonym. A data
// key made before stays without them, also when the host seals under it again; and without the setting nothing opens.
func TestARecoveryKeyAloneOpensWhatWasSealedSinceItWasGiven(t *testing.T) {
	skipForbiddenUID(t)
	dir := shortDir(t)
	hostDir := filepath.Join(dir, "keys")
	if err := os.Mkdir(hostDir, 0o700); err != nil {
		t.Fatal(err)
	}
	firstDir, first := softwareKey(t)
	secondDir, second := softwareKey(t)
	store := newTestStore(storev1alpha1.Durability_DURABILITY_STRICT)
	storeSock := filepath.Join(dir, "store.sock")
	serveStore(t, store, storeSock)
	sock := filepath.Join(dir, "seal.sock")
	base := []string{"--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", hostDir,
		"--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1)}
	c := sealClient(sock)
	sealed, macs := map[string][]byte{}, map[string][]byte{}
	// write seals a record under name as the writer, and hashes as the emitter, each in a start of the host with the extra flags.
	write := func(name, tenant string, extra ...string) {
		t.Helper()
		args := append(append([]string{}, base...), extra...)
		w := startSeal(t, sock, append(args, "--caller", ownUID()+"=writer:project-a")...)
		res, err := c.Seal(context.Background(), connect.NewRequest(&sealv1.SealRequest{
			Purpose: seal.PurposeEvidence, Scope: tenant, Address: addrOf(tenant), Plaintext: []byte(name)}))
		if err != nil {
			t.Fatalf("seal %s: %v", name, err)
		}
		sealed[name] = res.Msg.GetEnvelope()
		w.stop()
		e := startSeal(t, sock, append(args, "--caller", ownUID()+"=emitter:project-a", "--pseudonym-label", "project-a=example-pseudonym-v1")...)
		if macs[name], err = pseudonym(c, tenant); err != nil {
			t.Fatalf("pseudonym %s: %v", name, err)
		}
		e.stop()
	}
	wraps := func(tenant, purpose string) int {
		generation := "1"
		if purpose == seal.PurposePseudonym {
			generation = "202611"
		}
		return store.count(atoomseal.DefaultKeyPrefix + "wrap2/" + tenant + "/" + purpose + "/" + generation + "/")
	}
	with := []string{"--recovery-key", writeFile(t, publicPEM(t, first)), "--recovery-key", writeFile(t, publicPEM(t, second))}

	write("before", "example-old", "--no-recovery-key")
	write("again", "example-old", with...)
	write("after", "example-new", with...)
	for _, p := range []string{seal.PurposeEvidence, seal.PurposePseudonym} {
		if o, n := wraps("example-old", p), wraps("example-new", p); o != 1 || n != 3 {
			t.Fatalf("%s: %d wraps of the key made before and %d of the key made after, want 1 and 3", p, o, n)
		}
	}

	// A copy of the store, as a backup gives it, and the host's public key as audit-seal prints it.
	copied := newTestStore(storev1alpha1.Durability_DURABILITY_STRICT)
	store.mu.Lock()
	for k, v := range store.items {
		copied.items[k] = v
	}
	store.mu.Unlock()
	copySock := filepath.Join(dir, "copy.sock")
	serveStore(t, copied, copySock)
	hostPEM, hostLabel := wrappingKeyOf(t, hostDir)
	block, _ := pem.Decode(hostPEM)
	if block == nil {
		t.Fatalf("wrapping-key printed no PEM: %q", hostPEM)
	}
	host, err := seal.ParsePublicKey(block.Bytes)
	if err != nil || seal.Fingerprint(host) != hostLabel {
		t.Fatalf("the printed key and its label do not agree: %v", err)
	}
	items := copied.count("")

	for name, key := range map[string]struct {
		dir string
		pub *ecdh.PublicKey
	}{"the first": {firstDir, first}, "the second": {secondDir, second}} {
		b, r := restore(t, key.dir, copySock, host)
		if b.Recipient() != seal.Fingerprint(key.pub) {
			t.Fatalf("%s: the block names the key %s, audit-seal %s", name, b.Recipient(), seal.Fingerprint(key.pub))
		}
		if got, err := openOne(r, "example-new", sealed["after"]); err != nil || got != "after" {
			t.Fatalf("%s recovery key does not open what was sealed after it was given: %q, %v", name, got, err)
		}
		if got, err := pseudonym(r, "example-new"); err != nil || !bytes.Equal(got, macs["after"]) {
			t.Fatalf("%s recovery key gives another pseudonym: %v", name, err)
		}
		for _, old := range []string{"before", "again"} {
			if got, err := openOne(r, "example-old", sealed[old]); err == nil {
				t.Fatalf("%s recovery key opens %q, sealed under a data key made before it was given: %q", name, old, got)
			}
		}
		if got, err := pseudonym(r, "example-old"); err == nil {
			t.Fatalf("%s recovery key hashes under a data key made before it was given: %x", name, got)
		}
	}
	// The backup is useless without the host's public key.
	_, r := restore(t, firstDir, copySock)
	if got, err := openOne(r, "example-new", sealed["after"]); err == nil {
		t.Fatalf("the recovery key opens without the host's public key: %q", got)
	}
	if n := copied.count(""); n != items {
		t.Fatalf("the restore changed the copy of the store: %d items, %d before", n, items)
	}
}

// logLines captures the process's log until the test ends. It replaces the default logger, so its test does not run in parallel.
func logLines(t *testing.T) func() []map[string]any {
	t.Helper()
	old := slog.Default()
	buf := &syncBuffer{}
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return func() []map[string]any {
		var out []map[string]any
		for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			m := map[string]any{}
			if err := json.Unmarshal([]byte(l), &m); err == nil && strings.Contains(l, "recovery key") {
				out = append(out, m)
			}
		}
		return out
	}
}

// TestTheStartSaysWhetherThereIsARecoveryKey: a host started with --no-recovery-key says so once, as a warning in fixed words; a host
// with recovery keys names each by its fingerprint and warns of nothing.
func TestTheStartSaysWhetherThereIsARecoveryKey(t *testing.T) {
	skipForbiddenUID(t)
	dir := shortDir(t)
	keyDir := filepath.Join(dir, "keys")
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	storeSock := filepath.Join(dir, "store.sock")
	serveStore(t, newTestStore(storev1alpha1.Durability_DURABILITY_STRICT), storeSock)
	sock := filepath.Join(dir, "seal.sock")
	base := []string{"--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", keyDir,
		"--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1), "--caller", ownUID() + "=writer:project-a"}

	lines := logLines(t)
	startSeal(t, sock, append(base, "--no-recovery-key")...).stop()
	got := lines()
	if len(got) != 1 || got[0]["level"] != "WARN" ||
		got[0]["msg"] != "audit-seal has no recovery key: if the wrapping key is lost, no record can be opened" {
		t.Fatalf("without a recovery key: %v", got)
	}

	_, first := softwareKey(t)
	_, second := softwareKey(t)
	lines = logLines(t)
	startSeal(t, sock, append(base, "--recovery-key", writeFile(t, publicPEM(t, first)),
		"--recovery-key", writeFile(t, publicPEM(t, second)))...).stop()
	got = lines()
	if len(got) != 2 {
		t.Fatalf("with two recovery keys: %v", got)
	}
	for i, pub := range []*ecdh.PublicKey{first, second} {
		if got[i]["level"] != "INFO" || got[i]["recipient"] != seal.Fingerprint(pub) ||
			got[i]["msg"] != "a recovery key is given: new data keys are wrapped for it; data keys made before do not get it" {
			t.Errorf("the line of recovery key %d: %v", i, got[i])
		}
	}
}

// TestRecoveryKeysRefusedAtTheStart: every file that is not one P-384 public key, the same key twice and the host's own key stop the
// start, with a message that holds no key material; a refused file stops it before the host makes a key.
func TestRecoveryKeysRefusedAtTheStart(t *testing.T) {
	skipForbiddenUID(t)
	dir := shortDir(t)
	hostDir, host := softwareKey(t)
	_, other := softwareKey(t)
	storeSock := filepath.Join(dir, "store.sock")
	store := newTestStore(storev1alpha1.Durability_DURABILITY_STRICT)
	serveStore(t, store, storeSock)
	args := func(keyDir string, extra ...string) []string {
		return append([]string{"serve", "--socket", filepath.Join(dir, "seal.sock"), "--installation", "example-a", "--scope", testScope,
			"--caller", ownUID() + "=writer:project-a", "--key-driver", "software", "--key-dir", keyDir,
			"--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1)}, extra...)
	}

	priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	sec1, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	scalar, err := priv.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	edPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block := func(typ string, der []byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}) }
	good := publicPEM(t, other)
	goodFile, goodCopy := writeFile(t, good), writeFile(t, good)
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	private := "holds a PRIVATE key: give the public half alone"
	notPEM := "is not one public key as SPKI PEM"

	for name, tc := range map[string]struct {
		files []string
		want  string
	}{
		"no file":                  {[]string{filepath.Join(dir, "absent.pem")}, "cannot be read: no such file or directory"},
		"a directory":              {[]string{dir}, "cannot be read"},
		"a private key, PKCS 8":    {[]string{writeFile(t, block("PRIVATE KEY", pkcs8))}, private},
		"a private key, SEC 1":     {[]string{writeFile(t, block("EC PRIVATE KEY", sec1))}, private},
		"a private key in DER":     {[]string{writeFile(t, pkcs8)}, private},
		"a SEC 1 key in DER":       {[]string{writeFile(t, sec1)}, private},
		"a public and a private":   {[]string{writeFile(t, join(good, block("PRIVATE KEY", pkcs8)))}, private},
		"a P-256 key":              {[]string{writeFile(t, publicPEM(t, &p256.PublicKey))}, "on the curve P-256: a recovery key is on P-384"},
		"an RSA key":               {[]string{writeFile(t, publicPEM(t, &rsaKey.PublicKey))}, "holds an RSA key"},
		"an Ed25519 key":           {[]string{writeFile(t, publicPEM(t, edPub))}, "holds an Ed25519 key"},
		"an X25519 key":            {[]string{writeFile(t, publicPEM(t, x.PublicKey()))}, "holds an X25519 key"},
		"two public keys":          {[]string{writeFile(t, join(good, publicPEM(t, host)))}, notPEM},
		"text before the block":    {[]string{writeFile(t, join([]byte("a key\n"), good))}, notPEM},
		"another type of block":    {[]string{writeFile(t, block("CERTIFICATE", []byte("x")))}, notPEM},
		"no PEM":                   {[]string{writeFile(t, []byte("ssh-ed25519 AAAA"))}, notPEM},
		"an empty file":            {[]string{writeFile(t, nil)}, notPEM},
		"a broken key":             {[]string{writeFile(t, block("PUBLIC KEY", []byte("x")))}, "does not hold a public key that parses"},
		"a very long file":         {[]string{writeFile(t, bytes.Repeat([]byte("x"), 1<<20))}, "it is not one public key"},
		"one file twice":           {[]string{goodFile, goodFile}, "give each key once"},
		"one key in two files":     {[]string{goodFile, goodCopy}, "the same key as --recovery-key " + goodFile + " (fingerprint " + seal.Fingerprint(other) + ")"},
		"the host's wrapping key":  {[]string{writeFile(t, publicPEM(t, host))}, "the seal host's own wrapping key (fingerprint " + seal.Fingerprint(host) + ")"},
		"a good one, then another": {[]string{goodFile, writeFile(t, []byte("no"))}, notPEM},
	} {
		t.Run(name, func(t *testing.T) {
			// A host that has no key yet, but for the case that needs it to have one.
			keyDir := hostDir
			if name != "the host's wrapping key" {
				keyDir = filepath.Join(t.TempDir(), "keys")
				if err := os.Mkdir(keyDir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			var extra []string
			for _, f := range tc.files {
				extra = append(extra, "--recovery-key", f)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var stderr bytes.Buffer
			code := run(ctx, args(keyDir, extra...), io.Discard, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), tc.want) || !strings.Contains(stderr.String(), "--recovery-key "+tc.files[len(tc.files)-1]) {
				t.Fatalf("exit %d, %q; want 1 and %q", code, stderr.String(), tc.want)
			}
			for _, secret := range [][]byte{pkcs8, sec1} {
				if s := base64.StdEncoding.EncodeToString(secret); strings.Contains(stderr.String(), s[len(s)/2:len(s)/2+16]) ||
					strings.Contains(stderr.String(), hex.EncodeToString(scalar)) {
					t.Fatal("the message holds key material")
				}
			}
			if name != "the host's wrapping key" {
				if made, err := os.ReadDir(keyDir); err != nil || len(made) != 0 {
					t.Fatalf("a key was made before the refusal: %v, %v", made, err)
				}
			}
		})
	}
	if n := store.count(""); n != 0 {
		t.Fatalf("%d items written by a refused host", n)
	}

	// The refusals of the flags themselves.
	many := make([]string, 0, 2*(seal.MaxRecoveryKeys+1))
	for range seal.MaxRecoveryKeys + 1 {
		many = append(many, "--recovery-key", goodFile)
	}
	for name, tc := range map[string]struct {
		extra []string
		want  string
	}{
		"too many":            {many, "--recovery-key is given 9 times: at most 8"},
		"no name of a file":   {[]string{"--recovery-key", ""}, "the name of a file"},
		"neither":             {nil, "one of --recovery-key and --no-recovery-key is required: --recovery-key FILE names"},
		"none, not meant":     {[]string{"--no-recovery-key=false"}, "one of --recovery-key and --no-recovery-key is required"},
		"both":                {[]string{"--recovery-key", goodFile, "--no-recovery-key"}, "--recovery-key and --no-recovery-key are exclusive: --recovery-key FILE names"},
		"both, the record":    {[]string{"--recovery-key", goodFile, "--no-recovery-key"}, "(record 0045)"},
		"neither, the record": {nil, "records may be thrown away (record 0045)"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel() // a host that is not refused would serve until then
			var stderr bytes.Buffer
			if code := run(ctx, args(hostDir, tc.extra...), io.Discard, &stderr); code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, %q; want 2 and %q", code, stderr.String(), tc.want)
			}
		})
	}
}

// TestTheMostRecoveryKeys: with MaxRecoveryKeys a data key is made, with a wrap for each and the host's own.
func TestTheMostRecoveryKeys(t *testing.T) {
	skipForbiddenUID(t)
	dir := shortDir(t)
	keyDir := filepath.Join(dir, "keys")
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := newTestStore(storev1alpha1.Durability_DURABILITY_STRICT)
	storeSock := filepath.Join(dir, "store.sock")
	serveStore(t, store, storeSock)
	sock := filepath.Join(dir, "seal.sock")
	args := []string{"--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", keyDir,
		"--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1), "--caller", ownUID() + "=writer:project-a"}
	for range seal.MaxRecoveryKeys {
		k, err := ecdh.P384().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		args = append(args, "--recovery-key", writeFile(t, publicPEM(t, k.PublicKey())))
	}
	startSeal(t, sock, args...)
	if _, err := sealClient(sock).Seal(context.Background(), connect.NewRequest(&sealv1.SealRequest{
		Purpose: seal.PurposeEvidence, Scope: "example-a", Address: addrOf("example-a"), Plaintext: []byte("r")})); err != nil {
		t.Fatal(err)
	}
	if n := store.count(atoomseal.DefaultKeyPrefix + "wrap2/"); n != seal.MaxRecoveryKeys+1 {
		t.Fatalf("%d wraps, want %s", n, strconv.Itoa(seal.MaxRecoveryKeys+1))
	}
}

// TestAnUntrustedWrapIsRefused: a wrap for this host whose maker it does not trust is refused, and the store stays as it is. The wrap is
// made by another seal host that was given this host's public wrapping key as its recovery key.
func TestAnUntrustedWrapIsRefused(t *testing.T) {
	skipForbiddenUID(t)
	dir := shortDir(t)
	hostDir, host := softwareKey(t)
	otherDir, _ := softwareKey(t)
	_, recovery := softwareKey(t)
	store := newTestStore(storev1alpha1.Durability_DURABILITY_STRICT)
	storeSock := filepath.Join(dir, "store.sock")
	serveStore(t, store, storeSock)
	sock := filepath.Join(dir, "seal.sock")
	start := func(keyDir string, recoveryKey *ecdh.PublicKey) *server {
		return startSeal(t, sock, "--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", keyDir,
			"--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1),
			"--caller", ownUID()+"=emitter:project-a", "--pseudonym-label", "project-a=example-pseudonym-v1",
			"--recovery-key", writeFile(t, publicPEM(t, recoveryKey)))
	}
	snapshot := func() map[string]string {
		store.mu.Lock()
		defer store.mu.Unlock()
		out := map[string]string{}
		for k, v := range store.items {
			out[k] = fmt.Sprintf("%d %x", v.GetVersion(), v.GetValue())
		}
		return out
	}
	c := sealClient(sock)

	other := start(otherDir, host)
	if _, err := pseudonym(c, "example-a"); err != nil {
		t.Fatal(err)
	}
	other.stop()
	before := snapshot()
	mine := atoomseal.DefaultKeyPrefix + "wrap2/example-a/" + seal.PurposePseudonym + "/202611/" + seal.Fingerprint(host)
	if _, ok := before[mine]; !ok {
		t.Fatalf("no wrap for the host in the store: %s", mine)
	}

	start(hostDir, recovery)
	got, err := pseudonym(c, "example-a")
	if r := refusedFor(err); r != "unavailable/wrap" {
		t.Fatalf("a pseudonym over an untrusted wrap: %s (%x), want unavailable/wrap", r, got)
	}
	if after := snapshot(); !maps.Equal(before, after) {
		t.Fatalf("the refused call changed the store: %d items, %d before", len(after), len(before))
	}
	// The host does serve: the refusal is of that wrap.
	if _, err := pseudonym(c, "example-b"); err != nil {
		t.Fatalf("a pseudonym under a key of the host's own: %v", err)
	}
}

// TestWrappingKey: the command makes no key, prints the key the host wraps with and its label, protects the memory before it opens the
// key, and refuses wrong flags. It replaces a hook of the package, so it does not run in parallel.
func TestWrappingKey(t *testing.T) {
	keyDir := filepath.Join(t.TempDir(), "keys")
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"wrapping-key", "--key-driver", "software", "--key-dir", keyDir}, &out, &errOut); code != 1 ||
		out.Len() != 0 || !strings.Contains(errOut.String(), "the key driver gives no wrapping key") {
		t.Fatalf("with no key: exit %d, %q, %q", code, out.String(), errOut.String())
	}
	if made, err := os.ReadDir(keyDir); err != nil || len(made) != 0 {
		t.Fatalf("wrapping-key made a key: %v, %v", made, err)
	}

	keyDir, pub := softwareKey(t)
	got, label := wrappingKeyOf(t, keyDir)
	if !bytes.Equal(got, publicPEM(t, pub)) || label != seal.Fingerprint(pub) {
		t.Fatalf("another key or label: %q %q", got, label)
	}

	old := hardenProcess
	defer func() { hardenProcess = old }()
	hardenProcess = func() (harden.Report, error) {
		return harden.Report{}, &harden.StepError{Step: harden.StepMemoryLock, Err: io.ErrClosedPipe}
	}
	out.Reset()
	errOut.Reset()
	if code := run(context.Background(), []string{"wrapping-key", "--key-driver", "software", "--key-dir", keyDir}, &out, &errOut); code != 1 ||
		out.Len() != 0 || !strings.Contains(errOut.String(), harden.StepMemoryLock) {
		t.Fatalf("on a host that cannot be protected: exit %d, %q", code, errOut.String())
	}
	hardenProcess = old

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no driver":      {nil, "--key-driver is required"},
		"no directory":   {[]string{"--key-driver", "software"}, "--key-dir is required"},
		"an argument":    {[]string{"--key-driver", "software", "--key-dir", keyDir, "x"}, "no arguments"},
		"a serving flag": {[]string{"--socket", "x"}, "flag provided but not defined"},
	} {
		errOut.Reset()
		if code := run(context.Background(), append([]string{"wrapping-key"}, tc.args...), io.Discard, &errOut); code != 2 ||
			!strings.Contains(errOut.String(), tc.want) {
			t.Errorf("%s: exit %d, %q; want 2 and %q", name, code, errOut.String(), tc.want)
		}
	}
}
