package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/truvity/atoom/policy"

	"github.com/truvity/audit/config"
	configv1alpha1 "github.com/truvity/audit/config/gen/audit/config/v1alpha1"
	"github.com/truvity/audit/writer/internal/writerd"
)

// The writer's documents come from audit's configuration loader (github.com/truvity/audit/config, record 0023): it reads AuditLog and
// AuditCatalogue through the source of the flags, verifies each as signed configuration against the publisher pins, refuses an
// AuditLog of another project or scope, and checks the catalogue as a start of the writer does. No writer starts without that set.

// pinsFile is the file of --publisher-pins: the installation's publisher keys, pinned by the host and never by a document.
//
//	{"publishers": [{"kid": "publisher-1", "spki": "<base64 of the DER SubjectPublicKeyInfo of a P-384 key>", "co_signs": ["AuditCatalogue"]}]}
//
// co_signs names the kinds whose documents need this key's signature as well; it is empty for a publisher.
type pinsFile struct {
	Publishers []struct {
		KID     string   `json:"kid"`
		SPKI    string   `json:"spki"`
		CoSigns []string `json:"co_signs"`
	} `json:"publishers"`
}

// readPins reads the publisher pins.
func readPins(path string) ([]policy.Publisher, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the path is the operator's flag
	if err != nil {
		return nil, err
	}
	var f pinsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, errors.New("not a file of publisher pins")
	}
	if len(f.Publishers) == 0 {
		return nil, errors.New("no publisher is pinned")
	}
	out := make([]policy.Publisher, 0, len(f.Publishers))
	for _, p := range f.Publishers {
		der, err := base64.StdEncoding.DecodeString(p.SPKI)
		if err != nil || p.KID == "" {
			return nil, errors.New("a publisher needs a kid and the base64 of its SubjectPublicKeyInfo")
		}
		pub, err := policy.PublisherFromSPKI(p.KID, der, p.CoSigns...)
		if err != nil {
			return nil, err
		}
		out = append(out, pub)
	}
	return out, nil
}

// checkSet is the writer's own check of a set before the loader applies it: the catalogue as a start reads it.
func checkSet(s *config.Set) error {
	return writerd.CheckCatalogue(catalogueOf(s.AuditCatalogue()))
}

// openDocuments reads, verifies and checks the documents once, and returns the writer's Documents over the set in force.
func (h *host) openDocuments(ctx context.Context, f flags) (writerd.Documents, error) {
	pins, err := readPins(f.publisherPins)
	if err != nil {
		return nil, fmt.Errorf("%w: --publisher-pins: %w", errUsage, err)
	}
	so := config.SourceOptions{ConfigDir: f.configDir, AppConfig: f.sourceAppConfig}
	if f.sourceAppConfig != "" {
		if so.AppConfigAPI, err = newAppConfigClient(ctx); err != nil {
			return nil, fmt.Errorf("the AWS configuration: %w", err)
		}
	}
	src, stop, err := config.OpenSource(so)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	h.closers = append(h.closers, stop)
	l, err := config.New(ctx, config.Options{Source: src, Publishers: pins, Project: f.project, Scope: f.scope, Check: checkSet})
	if err != nil {
		return nil, err
	}
	return loaded{l}, nil
}

// loaded is the writer's Documents over the set in force of a loader.
type loaded struct{ l *config.Loader }

func (d loaded) AuditLog(context.Context) (writerd.AuditLog, error) {
	al := d.l.Current().AuditLog()
	if al == nil {
		return writerd.AuditLog{}, errors.New("no AuditLog in force")
	}
	out := writerd.AuditLog{Scope: al.GetScope(), Project: al.GetProject(), LockMode: al.GetBucket().GetLockMode()}
	for _, l := range al.GetLogs() {
		out.Logs = append(out.Logs, writerd.LogDecl{Kind: l.GetKind(), ID: l.GetId(), Origin: l.GetOrigin()})
	}
	return out, nil
}

func (d loaded) AuditCatalogue(context.Context) (writerd.AuditCatalogue, error) {
	c := d.l.Current().AuditCatalogue()
	if c == nil {
		return writerd.AuditCatalogue{}, errors.New("no AuditCatalogue in force")
	}
	return catalogueOf(c), nil
}

// catalogueOf is the writer's AuditCatalogue of the kind's message.
func catalogueOf(c *configv1alpha1.AuditCatalogue) writerd.AuditCatalogue {
	out := writerd.AuditCatalogue{Release: c.GetRelease(), Policy: c.GetPolicy(), Actions: slices.Clone(c.GetActions()), Schemas: map[string]string{}}
	for _, s := range c.GetSchemas() {
		out.Schemas[s.GetName()] = s.GetJson()
	}
	return out
}
