package writerd

import (
	"log/slog"
	"unicode/utf8"
)

// maxSenders bounds the sender names that a process remembers. Past it no further sender is logged.
const maxSenders = 1000

// maxSenderName is the longest sender name that is logged and remembered (the emitter's bound of a sender name).
const maxSenderName = 255

// noteSender says once for each sender and process that the writer accepts its records, so that an installer sees who is let in.
// The line holds the sender's name, the project and the scope, and nothing of a record. Only the consuming goroutine uses it.
func (s *Server) noteSender(sender string) {
	if len(sender) > maxSenderName || !utf8.ValidString(sender) {
		return
	}
	if _, known := s.senders[sender]; known || len(s.senders) >= maxSenders {
		return
	}
	s.senders[sender] = struct{}{}
	slog.Info("the writer accepted the first record of a sender", "emitter", sender, "project", s.project, "scope", s.cfg.Scope)
}
