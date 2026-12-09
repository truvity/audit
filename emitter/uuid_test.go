package emitter

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/truvity/atoom/common/refusal"
)

// verifies: REQ-AUDIT-051
func TestUUIDv7VersionVariantAndTime(t *testing.T) {
	// Far ahead of the other tests: the generator never goes back, and they share its state.
	now := time.UnixMilli(time.Now().UnixMilli() + 1e12)
	u := NewUUIDv7(now)
	if len(u) != 36 || u[8] != '-' || u[13] != '-' || u[18] != '-' || u[23] != '-' {
		t.Fatalf("shape: %s", u)
	}
	if u[14] != '7' {
		t.Errorf("version nibble = %c, want 7 (RFC 9562 section 5.7)", u[14])
	}
	if !strings.ContainsRune("89ab", rune(u[19])) {
		t.Errorf("variant nibble = %c, want one of 89ab (RFC 9562 section 4.1)", u[19])
	}
	// The first 48 bits are the Unix time in milliseconds.
	ms, err := strconv.ParseUint(strings.ReplaceAll(u[:13], "-", ""), 16, 64)
	if err != nil {
		t.Fatal(err)
	}
	if ms != uint64(now.UnixMilli()) {
		t.Errorf("time prefix = %d, want the clock", ms)
	}
}

func TestUUIDv7IncreasesWithinOneMillisecond(t *testing.T) {
	now := time.UnixMilli(1793750500000)
	prev := ""
	// More than the 4,096 values of the counter: the timestamp has to move on instead of the value repeating.
	for i := range 6000 {
		u := NewUUIDv7(now)
		if u <= prev {
			t.Fatalf("value %d (%s) does not follow %s", i, u, prev)
		}
		prev = u
	}
}

func TestUUIDv7NeverStepsBackWithTheClock(t *testing.T) {
	a := NewUUIDv7(time.UnixMilli(1793750600000))
	b := NewUUIDv7(time.UnixMilli(1793750599000))
	if b <= a {
		t.Fatalf("%s does not follow %s", b, a)
	}
}

func TestUUIDv7FollowsTheClockAgainAfterASpike(t *testing.T) {
	base := time.UnixMilli(1793750500000)
	NewUUIDv7(base.Add(20 * 24 * time.Hour)) // a clock that spiked ahead
	back := NewUUIDv7(base)
	ms, err := strconv.ParseUint(strings.ReplaceAll(back[:13], "-", ""), 16, 64)
	if err != nil {
		t.Fatal(err)
	}
	if ms != uint64(base.UnixMilli()) {
		t.Fatalf("after the clock was put right the id carries %d, want %d: it kept the spike", ms, base.UnixMilli())
	}
	// Within the minute the values still follow each other, whatever the clock does.
	again := NewUUIDv7(base.Add(-30 * time.Second))
	if again <= back {
		t.Fatalf("%s does not follow %s", again, back)
	}
}

// verifies: REQ-AUDIT-272
func TestMessageIDVectors(t *testing.T) {
	var f struct {
		SkewMS int64 `json:"skew_ms"`
		Cases  []struct {
			Name   string `json:"name"`
			ID     string `json:"id"`
			TimeMS int64  `json:"time_ms"`
			OK     bool   `json:"ok"`
			Reason string `json:"reason"`
			Path   string `json:"path"`
		} `json:"cases"`
	}
	readVectors(t, "message-id-vectors.json", &f)
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	if f.SkewMS != MessageIDSkew.Milliseconds() {
		t.Fatalf("the vectors say a skew of %d ms, the package %d ms", f.SkewMS, MessageIDSkew.Milliseconds())
	}
	for _, c := range f.Cases {
		err := CheckMessageID(c.ID, time.UnixMilli(c.TimeMS))
		if c.OK {
			if err != nil {
				t.Errorf("%s: refused: %v", c.Name, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: accepted", c.Name)
			continue
		}
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("%s: code %v, want failed_precondition", c.Name, connect.CodeOf(err))
		}
		r, _ := refusal.Reason(err)
		p, _ := refusal.FieldPath(err)
		if r != c.Reason || p != c.Path {
			t.Errorf("%s: refused with %s at %s, want %s at %s", c.Name, r, p, c.Reason, c.Path)
		}
		if strings.Contains(err.Error(), c.ID) {
			t.Errorf("%s: the error shows the id", c.Name)
		}
	}
}

func TestParseUUIDv7ReadsWhatNewUUIDv7Makes(t *testing.T) {
	now := time.UnixMilli(1793750500000)
	id := NewUUIDv7(now)
	ms, ok := ParseUUIDv7(id)
	if !ok || ms < now.UnixMilli() {
		t.Fatalf("ParseUUIDv7(%q) = %d, %v", id, ms, ok)
	}
}
