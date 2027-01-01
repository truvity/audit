package receiverd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
)

// Run is audit-receiver: it reads the flags and the table, checks them, and returns the exit status: 2 for a setting that is refused, 1
// for a table that does not load or does not fit the list of callers. The service is not built yet, so a start with good settings says
// so and returns 1: nothing listens and nothing is accepted.
func Run(_ context.Context, args []string, _, stderr io.Writer) int {
	say := func(a ...any) { _, _ = fmt.Fprintln(stderr, append([]any{"audit-receiver:"}, a...)...) }
	f, err := parseFlags(args, stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			say(err)
		}
		return 2
	}
	table, err := readTable(f.table)
	if err != nil {
		say("--table:", err)
		return 1
	}
	uncalled, err := table.match(f.callers)
	if err != nil {
		say(err)
		return 1
	}
	if len(uncalled) > 0 {
		slog.New(slog.NewJSONHandler(stderr, nil)).Warn("the table names a component that no caller has", "component", uncalled)
	}
	say(fmt.Sprintf("the settings are good (%d actions, %d callers, table sha256 %s), but the service is not built yet: "+
		"nothing listens and nothing is accepted", len(table.actions), f.callers.Len(), table.digest))
	return 1
}
