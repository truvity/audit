package receiverd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/truvity/audit/emitter"
	"github.com/truvity/audit/emitter/emitterblock"
)

// tableReadMax bounds the read of the table file, one byte above what emitterblock.ParseTable takes, so that ParseTable says why a
// larger file is refused.
const tableReadMax = 8<<20 + 1

// actionTable is the action table as it was read, once: what the receiver shows and later compares with the catalogue.
type actionTable struct {
	table *emitter.Table
	// data is the file's bytes, which hold the schema texts that the table does not show, and digest is their SHA-256 in hex.
	data    []byte
	digest  string
	actions []string
}

// readTable reads the file once and parses those bytes, so that the digest, the schemas and the table are of one content.
func readTable(path string) (actionTable, error) {
	f, err := os.Open(path) //nolint:gosec // the path is the operator's own setting
	if err != nil {
		return actionTable{}, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, tableReadMax))
	if err != nil {
		return actionTable{}, err
	}
	t, err := emitterblock.ParseTable(bytes.NewReader(data))
	if err != nil {
		return actionTable{}, err
	}
	sum := sha256.Sum256(data)
	return actionTable{table: t, data: data, digest: hex.EncodeToString(sum[:]), actions: t.Names()}, nil
}

// components returns the components that the rows of the table name, sorted, each once.
func (t actionTable) components() []string {
	seen := map[string]bool{}
	for _, name := range t.actions {
		if row, ok := t.table.Row(name); ok {
			seen[row.Component] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// match holds the list of callers to the table: a caller's component that no row names is refused, each one said. The components of the
// table that no caller has are returned, which is allowed.
func (t actionTable) match(callers Callers) (uncalled []string, err error) {
	rows, listed := t.components(), callers.Components()
	var p problems
	for _, c := range listed {
		if !slices.Contains(rows, c) {
			p.add("--caller: no row of the table names the component %q", c)
		}
	}
	for _, c := range rows {
		if !slices.Contains(listed, c) {
			uncalled = append(uncalled, c)
		}
	}
	if len(p) > 0 {
		return uncalled, errors.New(strings.Join(p, "; "))
	}
	return uncalled, nil
}
