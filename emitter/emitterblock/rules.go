package emitterblock

import (
	"context"
	"errors"
)

// Op is what a call asks of the block, as the rules see it.
type Op string

// The operations: one for each RPC of the contract.
const (
	OpEmit                   Op = "emit"
	OpEmitRequired           Op = "emit_required"
	OpEmitBlocking           Op = "emit_blocking"
	OpEmitBlockingBestEffort Op = "emit_blocking_best_effort"
	OpBuildMessage           Op = "build_message"
	OpSendMessage            Op = "send_message"
)

// Request is what the rules decide on: one call, as the caller sent it. The block has checked nothing of the event: the emitter's checks
// follow the rules, so that a caller that may not ask learns nothing of the action table.
type Request struct {
	Op Op
	// Action is the name of the event's action (metadata.event_code); empty for OpSendMessage, whose payload the block does not read.
	Action string
	// Tenant is the event's tenant; empty for OpSendMessage.
	Tenant string
}

// Rules is the host's rules hook (atoom's record 0008: the host supplies the rules). It is asked before every call. A nil return allows
// the call. An error refuses it: a *connect.Error is returned to the caller as it is, and any other error is permission_denied with the
// reason rule. The caller's identity is the host's to find in ctx (a peer from the socket, or what the host's interceptor put there):
// the block knows none, and the request carries none.
type Rules interface {
	Decide(ctx context.Context, r Request) error
}

// RulesFunc is a function as Rules.
type RulesFunc func(ctx context.Context, r Request) error

// Decide calls f.
func (f RulesFunc) Decide(ctx context.Context, r Request) error { return f(ctx, r) }

// errDenied is the refusal of DenyAll.
var errDenied = errors.New("emitterblock: denied")

// DenyAll refuses every call. It is the rules of a host that has not decided who may call, and it is what a test uses to see a block
// refuse; the block has no default, and New refuses Options without Rules.
func DenyAll() Rules {
	return RulesFunc(func(context.Context, Request) error { return errDenied })
}

// AllowAll allows every call. It is for tests, and for a host that has decided who may call at the socket: the guard admits the
// peers, and the one process behind it holds one emitter for all of them.
func AllowAll() Rules {
	return RulesFunc(func(context.Context, Request) error { return nil })
}
