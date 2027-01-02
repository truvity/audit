// Package receiverd is the inside of audit-receiver, the service that every product reports to (record 0052). It is a start: it holds
// the settings, the list of callers, the reading of the action table and every refusal at a start. It listens on nothing and sends
// nothing, and there is no program yet: Run is what the program's main will call. The connection to the queue, the call of the seal
// host, the check of the table against the catalogue and the health port are packages beside this one that Run does not use yet.
package receiverd
