// Package receiverd is the inside of audit-receiver, the service that every product reports to (record 0052). It is a start: it holds
// the settings, the list of callers, the reading of the action table and every refusal at a start. Nothing listens and nothing is sent
// yet, and there is no program: Run is what the program's main will call.
package receiverd
