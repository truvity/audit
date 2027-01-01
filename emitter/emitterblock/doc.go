// Package emitterblock is the emitter as a block (record 0040, docs/reference/emitter-block.md): the Connect service
// audit.emitter.v1alpha1.EmitterService served over the Go emitter (package emitter), so that the emitter is a contract with a kit
// (package conformance) and not only a library. A process that is not in Go reaches the emitter through a Go process that serves the
// contract on a UNIX socket.
//
// The package is a thin mapping. The emitter's checks, its action table, its counting of lost facts and its transport stay in package
// emitter: this package turns a request message into the Go value of the same name, asks the host's rules first, calls the emitter's
// method of the same name, and turns the answer or the error back into a message or a Connect error. It decides nothing, and it holds
// no record, no key and no queue. The one thing it refuses itself before the rules is a request that holds a field it does not know
// (reason unknown_field), in the binary form and in JSON.
//
// The host builds the emitter (emitter.New, with its product, release, scope, component, action table and transport) and passes it in.
// A host that is not in Go loads its action table from a file (LoadTable). The host mounts Handler on a socket behind atoom's socket
// guard, or calls InProcess for the generated client over an in-memory transport:
//
//	table, err := emitterblock.LoadTable("/etc/audit/table.json")
//	e, err := emitter.New(emitter.Config{Product: "example", Release: "1.4.0", Scope: "prod", Component: "billing", Table: table, Transport: tr})
//	b, err := emitterblock.New(emitterblock.Options{Emitter: e, Rules: emitterblock.AllowAll()})
//	path, h := b.Handler()
//
// A host that serves many callers gives Options.EmitterFor instead of Emitter, and Options.RequireMessageID where a use must
// carry the caller's message id (record 0052).
//
// The caller's identity is the socket guard's: the request carries none. A host that serves several callers with one emitter tells them
// apart in its rules, which see the context of the call (socket.PeerFromContext).
package emitterblock
