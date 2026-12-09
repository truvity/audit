package emitter

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"sync"
	"time"

	"connectrpc.com/connect"

	"github.com/truvity/atoom/common/refusal"
)

// UUIDv7 follows RFC 9562 section 5.7, with the fixed-length dedicated counter of section 6.2 (method 1) so that
// values made in one millisecond increase: 48 bits of Unix milliseconds, the version, a 12-bit counter in rand_a,
// the variant and 62 random bits.
var uuidState struct {
	mu      sync.Mutex
	lastMS  uint64
	counter uint16
}

// counterSeedMask keeps the starting counter below 2048, so at least 2048 values fit in one millisecond before
// the timestamp has to move on (section 6.2: when the counter would overflow, increase the timestamp).
const counterSeedMask = 0x7ff

// aheadMax is how far the time of the last value may be ahead of the clock for the next value to follow it. Values
// made by one process increase while the clock steps back by less than this; past it the clock is taken as right
// again, so a clock that spiked ahead and was put right does not leave this process stamping the future for as long
// as it runs (the writer quarantines an id more than an hour ahead of its clock).
const aheadMax = 60_000

// NewUUIDv7 returns a UUIDv7 (RFC 9562) for now, as 36 characters in the canonical text form. Values made by one
// process increase, also within one millisecond and also if the clock steps back by less than a minute: the larger
// of the clock and the last value's time is used. The random bits come from the operating system (crypto/rand).
func NewUUIDv7(now time.Time) string {
	ms := uint64(max(now.UnixMilli(), 0))
	var seed [10]byte
	if _, err := rand.Read(seed[:]); err != nil {
		// crypto/rand.Read does not return an error on a supported platform; it crashes the program instead.
		panic("audit: the operating system's random generator failed: " + err.Error())
	}
	uuidState.mu.Lock()
	defer uuidState.mu.Unlock()
	if ms > uuidState.lastMS || uuidState.lastMS-ms > aheadMax {
		uuidState.lastMS = ms
		uuidState.counter = binary.BigEndian.Uint16(seed[8:]) & counterSeedMask
	} else {
		ms = uuidState.lastMS
		uuidState.counter++
		if uuidState.counter > 0xfff {
			ms++
			uuidState.lastMS = ms
			uuidState.counter = binary.BigEndian.Uint16(seed[8:]) & counterSeedMask
		}
	}
	var randB [8]byte
	copy(randB[:], seed[:8])
	return uuidV7(ms, uuidState.counter, randB)
}

// uuidV7 lays out the 128 bits: 48 bits ms, 0111, 12 bits counter, 10, 62 bits randB.
func uuidV7(ms uint64, counter uint16, randB [8]byte) string {
	var u [16]byte
	var t [8]byte
	binary.BigEndian.PutUint64(t[:], ms)
	copy(u[:6], t[2:]) // the low 48 bits
	binary.BigEndian.PutUint16(u[6:8], counter&0x0fff)
	u[6] |= 0x70
	copy(u[8:], randB[:])
	u[8] = 0x80 | u[8]&0x3f
	var out [36]byte
	hex.Encode(out[0:8], u[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], u[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], u[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], u[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], u[10:16])
	return string(out[:])
}

// MessageIDSkew is how far the time of a message id may be from the time of its record. The writer quarantines a message
// whose id and record are further apart (the reason `schema`, path `metadata.uid`), so an emitter that was given an id
// refuses one that is, and the caller learns of it at once and not from a quarantine report that no product reads.
const MessageIDSkew = 2 * time.Minute

// ParseUUIDv7 reads a UUIDv7 in the canonical lower-case text form of RFC 9562, 36 characters, and returns its time in
// Unix milliseconds. It is the form the writer takes as a message id: any other spelling of the same 128 bits is not one.
func ParseUUIDv7(id string) (int64, bool) {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return 0, false
	}
	var raw [16]byte
	n := 0
	for i := 0; i < len(id); i++ {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		v, ok := hexValue(id[i])
		if !ok {
			return 0, false
		}
		if n%2 == 0 {
			raw[n/2] = v << 4
		} else {
			raw[n/2] |= v
		}
		n++
	}
	if raw[6]>>4 != 7 || raw[8]>>6 != 2 {
		return 0, false
	}
	var ms uint64
	for _, c := range raw[:6] {
		ms = ms<<8 | uint64(c)
	}
	return int64(ms), true
}

func hexValue(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	}
	return 0, false
}

// CheckMessageID says whether id may be the message id of a record made at the time `at`: a UUIDv7 in the canonical form
// (failed_precondition, reason `message_id`, path `message_id`), whose time is within MessageIDSkew of `at`
// (failed_precondition, reason `message_id`, path `message_id.time`). The error never holds the id.
func CheckMessageID(id string, at time.Time) error {
	ms, ok := ParseUUIDv7(id)
	if !ok {
		return refusal.New(connect.CodeFailedPrecondition, "message_id", "message_id")
	}
	if d := ms - at.UnixMilli(); d > MessageIDSkew.Milliseconds() || -d > MessageIDSkew.Milliseconds() {
		return refusal.New(connect.CodeFailedPrecondition, "message_id", "message_id.time")
	}
	return nil
}
