package emitter

import (
	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// A RefusalKind is what a product with stored rows does after an error of a call (record 0052). The list, reason by reason, is
// vectors/refusal-kind-vectors.json.
type RefusalKind string

// The kinds.
const (
	KindRowWrong    RefusalKind = "row_wrong"     // mark the row as refused, raise an alert, go on with the others
	KindRowWaits    RefusalKind = "row_waits"     // keep the row unsent, raise an alert, go on, try this one again later
	KindAllRowsWait RefusalKind = "all_rows_wait" // stop sending, raise an alert, try one row again later
	KindNoAnswer    RefusalKind = "no_answer"     // it is not known what happened: the same row again, soon
)

// RefusalKindOf is the kind of err, the error of a call of the emitter or of a service that serves it, wrapped or not; "" for
// nil. A reason that it does not know means that the row waits: waiting loses nothing. Without a reason, unavailable,
// deadline_exceeded, unknown and canceled are no answer (connect-go gives canceled for a connection that was reset), and any
// other code makes all rows wait. unknown may also be a wrong address, so a row that goes on being unanswered raises an alert. A
// client reads its token again and repeats once after unauthenticated before it acts on the kind.
func RefusalKindOf(err error) RefusalKind {
	if err == nil {
		return ""
	}
	code := connect.CodeOf(err)
	reason, _ := refusal.Reason(err)
	path, _ := refusal.FieldPath(err)
	switch reason {
	case "":
		switch code {
		case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeUnknown, connect.CodeCanceled, connect.CodeInternal:
			return KindNoAnswer
		}
		return KindAllRowsWait
	case "bound", "envelope", "message_id", "too_old", "original_id", "erased":
		return KindRowWrong
	case "schema":
		switch {
		case code == connect.CodeInternal:
			return KindNoAnswer
		case path == "action" || path == "release":
			return KindRowWaits
		}
		return KindRowWrong
	case "occurred_at":
		if path == "occurred_at.past" {
			return KindRowWrong
		}
		return KindRowWaits
	case "keys":
		if code == connect.CodeUnavailable {
			return KindAllRowsWait
		}
		return KindRowWaits
	case "token", "caller", "importing":
		// importing: the seal host of the pseudonym key has an unfinished import, so no row can be sent until it ends.
		return KindAllRowsWait
	case "upstream", "deadline", "canceled", "internal":
		return KindNoAnswer
	}
	// unknown_field, meter, call, rule and every reason of a newer version.
	return KindRowWaits
}
