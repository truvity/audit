package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The entries that the writer is held to (writer/internal/writerd/testdata) are read by open's reader: the same address comes out
// of the entry and the log it is asked from, and a seal entry is refused.
func TestOpenReadsTheWritersEntries(t *testing.T) {
	data, err := os.ReadFile("../../../writer/internal/writerd/testdata/entry-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Vectors []struct {
			Name, Entry string
			Address     []string
		}
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, v := range file.Vectors {
		// A usage entry, and the seal entry of a usage log, which alone voids events.
		kind := "audit"
		if strings.HasPrefix(v.Entry, `{"entry":"usage"`) || strings.Contains(v.Entry, `"void":`) {
			kind = "usage"
		}
		e, err := parseEntry([]byte(v.Entry), kind)
		seen[e.kind]++
		if len(v.Address) == 0 {
			if err == nil {
				t.Errorf("%s: a seal entry was taken", v.Name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", v.Name, err)
			continue
		}
		if got := e.address("dev", entryName{project: "example-a", kind: kind, log: "main"}); !slices.Equal(got, v.Address) {
			t.Errorf("%s: %q, want %q", v.Name, got, v.Address)
		}
	}
	if seen["record"] == 0 || seen["usage"] == 0 || seen["seal"] == 0 {
		t.Errorf("kinds read: %v", seen)
	}
}

func TestOpenAUsageEntry(t *testing.T) {
	w := newWorld(t)
	uid := entryUID + "0"
	id := uid + "/0"
	when := time.UnixMilli(entryMS).UTC().Format("2006-01-02T15:04:05.000Z")
	plain := fmt.Appendf(nil, `{"data":{"note":%q},"id":%q,"time":%q,"type":"example.requests"}`, marked, id, when)
	sealed := w.sealAs("t1", []string{testScope, "t1", entrySealKind, "project-a/usage/main/" + id}, plain, false)
	entry := fmt.Appendf(nil, `{"entry":"usage","id":%q,"metadata":{"tenant_uid":"t1","uid":%q},"sealed":%q,"time":%d,"type":"example.requests"}`,
		id, uid, base64.StdEncoding.EncodeToString(sealed), entryMS)
	w.bucket.putLog("usage", "main", entry)
	out := filepath.Join(w.dir, "event")
	code, _, stderr := w.run("open", withWhy("--log", "project-a/usage/main", "--number", "0", "--out", out)...)
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	r := w.queue.records(t)
	if object(r[1])["outcome"] != outcomeOpened || object(r[1])["agrees"] != true || object(r[0])["kind"] != "usage" {
		t.Fatalf("%v", r)
	}
}
