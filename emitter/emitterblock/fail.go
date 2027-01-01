package emitterblock

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// The reasons of the block's own refusals, beside the reasons of the emitter, which pass through as they are (proto header, "How a call
// refuses"): a closed list.
const (
	ReasonRule     = "rule"     // the host's rules refused the call, or what it carries is not the caller's own
	ReasonCaller   = "caller"   // Options.EmitterFor has no emitter for the caller
	ReasonUpstream = "upstream" // what the emitter calls (the transport, the pseudonym key host) failed with a Connect error that gave no reason
	ReasonCanceled = "canceled" // the caller went away
	ReasonDeadline = "deadline" // the caller's deadline passed
	ReasonInternal = "internal" // a fault of the emitter's host that is not a Connect error

	ReasonUnknownField = "unknown_field" // the request holds a field that this version of the contract does not declare
)

// fail turns the error of an emitter call into the error of the contract. The emitter's own refusals are Connect errors with the Refusal
// detail already, and go out unchanged. A Connect error from what the emitter calls keeps its code, and keeps its detail when it has one;
// without one it becomes the code with the reason upstream, so that the text of a dial error (a path) never reaches the caller. A
// cancelled or expired context is the caller's. Anything else is internal, and the message holds nothing else.
func fail(err error) error {
	var cerr *connect.Error
	switch {
	case errors.As(err, &cerr):
		if _, ok := refusal.Reason(cerr); ok {
			return cerr
		}
		return refusal.New(cerr.Code(), ReasonUpstream, "")
	case errors.Is(err, context.Canceled):
		return refusal.New(connect.CodeCanceled, ReasonCanceled, "")
	case errors.Is(err, context.DeadlineExceeded):
		return refusal.New(connect.CodeDeadlineExceeded, ReasonDeadline, "")
	}
	return refusal.New(connect.CodeInternal, ReasonInternal, "")
}
