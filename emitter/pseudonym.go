package emitter

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// A pseudonym is `p1.<YYYYMM>.<22 characters>` (record 0011, "Pseudonyms"). The emitter makes one from a subject's
// identifier with the Mac, or takes a ready one that the caller made itself (Subject.Pseudonym, record 0054).

const (
	// pseudonymBytes is how much of the MAC a pseudonym keeps: the first 128 bits (record 0011, "Pseudonyms").
	pseudonymBytes = 16
	// pseudonymPrefix, pseudonymEpochLen and pseudonymValueLen are the parts of the form: 16 bytes in base64url without
	// padding are 22 characters.
	pseudonymPrefix   = "p1."
	pseudonymEpochLen = 6
	pseudonymValueLen = 22
	// pseudonymEdge is the tolerance of the month of a ready pseudonym at the edge of a month, on both sides (record 0054).
	pseudonymEdge = 2 * time.Minute
)

// PseudonymInput is the input of the keyed hash of a pseudonym (record 0011, "Pseudonyms"): the scope, the tenant, the
// kind of identity and its identifier, each with its length in bytes as a 4-byte big-endian integer in front, so that the
// parts are unambiguous: ("ab","c") and ("a","bc") differ. The label is not in it: the host of the key binds it in
// (MacRequest.Label), so a product that hashes with a key of its own binds what its Mac bound. FormatPseudonym turns the
// hash into the pseudonym. The emitter makes its pseudonyms with these two functions.
func PseudonymInput(scope, tenant, kind, identifier string) []byte {
	var b []byte
	for _, part := range []string{scope, tenant, kind, identifier} {
		b = binary.BigEndian.AppendUint32(b, uint32(len(part))) //nolint:gosec // an identifier is far below 4 GiB
		b = append(b, part...)
	}
	return b
}

// FormatPseudonym is the pseudonym of a keyed hash in the month epoch, as YYYYMM in UTC: p1.<epoch>.<the first 128 bits of
// mac, base64url without padding>. The mac is the whole output of the keyed hash, HMAC-SHA384 in record 0011, or at least
// its first 16 bytes. An epoch that is not a month is refused (invalid_argument, reason `schema`, path
// `subject.pseudonym`), and a shorter mac is a fault of its host (internal, reason `schema`, path `subject`). The error
// holds no value.
func FormatPseudonym(epoch string, mac []byte) (string, error) {
	if !validEpoch(epoch) {
		return "", refusePseudonym()
	}
	if len(mac) < pseudonymBytes {
		return "", refusal.New(connect.CodeInternal, "schema", "subject")
	}
	return pseudonymPrefix + epoch + "." + base64.RawURLEncoding.EncodeToString(mac[:pseudonymBytes]), nil
}

// epochOf is the month of a time in Unix milliseconds, in UTC, as YYYYMM.
func epochOf(ms int64) string { return time.UnixMilli(ms).UTC().Format("200601") }

// validEpoch says whether s is YYYYMM with a month from 01 to 12.
func validEpoch(s string) bool {
	if len(s) != pseudonymEpochLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	month := s[4:]
	return month >= "01" && month <= "12"
}

// validPseudonym says whether s is exactly of the form of FormatPseudonym. The last of the 22 characters holds two bits of
// the 16 bytes and four zero bits, so it is one of A, Q, g and w.
func validPseudonym(s string) bool {
	const value = len(pseudonymPrefix) + pseudonymEpochLen + 1
	if len(s) != value+pseudonymValueLen || !strings.HasPrefix(s, pseudonymPrefix) || s[value-1] != '.' ||
		!validEpoch(s[len(pseudonymPrefix):value-1]) {
		return false
	}
	for i := value; i < len(s); i++ {
		c := s[i]
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return strings.IndexByte("AQgw", s[len(s)-1]) >= 0
}

// checkPseudonymMonth holds the month of a ready pseudonym, whose form is checked already, to the time of the record
// (record 0054): the month of timeMS, or of a time at most two minutes from it across the edge of a month. With originalID,
// a canonical UUIDv7, the month of the old id's time is taken too, in the same way. Anything else is refused.
func checkPseudonymMonth(pseudonym string, timeMS int64, originalID string) error {
	month := pseudonym[len(pseudonymPrefix) : len(pseudonymPrefix)+pseudonymEpochLen]
	times := []int64{timeMS}
	if originalID != "" {
		if ms, ok := ParseUUIDv7(originalID); ok {
			times = append(times, ms)
		}
	}
	edge := pseudonymEdge.Milliseconds()
	for _, ms := range times {
		// The tolerance is far shorter than a month, so the two ends and the time itself name every month in reach.
		for _, at := range []int64{ms - edge, ms, ms + edge} {
			if epochOf(at) == month {
				return nil
			}
		}
	}
	return refusePseudonym()
}

// refusePseudonym is the refusal of a ready pseudonym of the wrong form or month: a fault of the row that holds it.
func refusePseudonym() error {
	return refusal.New(connect.CodeInvalidArgument, "schema", "subject.pseudonym")
}
