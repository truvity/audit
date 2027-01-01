package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/truvity/audit/config"
	configv1alpha1 "github.com/truvity/audit/config/gen/audit/config/v1alpha1"
	"github.com/truvity/audit/writer/internal/published"
	"github.com/truvity/audit/writer/internal/writerd"
)

// The writer's documents come from audit's configuration loader (github.com/truvity/audit/config, record 0023): it reads AuditLog,
// AuditCatalogue and the Meter document through the source of the flags as plain documents (record 0041: no signature, and no pins),
// refuses an AuditLog of another project or scope, and checks the catalogue as a start of the writer does. No writer starts without
// that set. The Meter document is required when the AuditLog declares a usage log, and optional otherwise, so that a project
// without usage starts without one (REQ-AUDIT-249).

// checkSet is the writer's own check of a set before the loader applies it: the catalogue as a start reads it, and the bucket of the
// AuditLog against the blob switch.
func checkSet(f flags) func(*config.Set) error {
	return func(s *config.Set) error {
		if err := writerd.CheckCatalogue(published.CatalogueOf(s.AuditCatalogue())); err != nil {
			return err
		}
		if err := checkMeters(s); err != nil {
			return err
		}
		return checkBucket(s.AuditLog().GetBucket(), f)
	}
}

// checkMeters refuses a set whose AuditLog declares a usage log and that has no Meter document: the writer checks every usage event
// against the Meter documents (record 0007).
func checkMeters(s *config.Set) error {
	if _, ok := s.Document(config.KindMeter); ok {
		return nil
	}
	if slices.ContainsFunc(s.AuditLog().GetLogs(), func(l *configv1alpha1.Log) bool { return l.GetKind() == "usage" }) {
		return errors.New("meter: the AuditLog declares a usage log, and no Meter document is served")
	}
	return nil
}

// checkBucket compares the AuditLog's bucket with the blob switch (record 0023: the document's bucket is what the flags are checked
// against). --blob-s3 BUCKET is the driver s3 and the bucket BUCKET. A driver beside the process (--blob-socket) does not say which it
// is, so that switch is not compared yet.
func checkBucket(b *configv1alpha1.Bucket, f flags) error {
	if f.blobS3 == "" {
		return nil
	}
	if b.GetDriver() != "s3" || b.GetName() != f.blobS3 {
		return errors.New("auditlog: bucket: the bucket is not the one of --blob-s3")
	}
	return nil
}

// openDocuments reads and checks the documents once, and returns the writer's Documents over the set in force.
func (h *host) openDocuments(ctx context.Context, f flags) (writerd.Documents, error) {
	so := config.SourceOptions{ConfigDir: f.configDir, AppConfig: f.sourceAppConfig}
	if f.sourceAppConfig != "" {
		var err error
		if so.AppConfigAPI, err = newAppConfigClient(ctx); err != nil {
			return nil, fmt.Errorf("the AWS configuration: %w", err)
		}
	}
	src, stop, err := config.OpenSource(so)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	h.closers = append(h.closers, stop)
	l, err := config.New(ctx, config.Options{Source: src, Project: f.project, Scope: f.scope, Check: checkSet(f),
		Kinds: []config.Kind{config.KindAuditLog, config.KindAuditCatalogue, config.KindMeter}, Optional: []config.Kind{config.KindMeter}})
	if err != nil {
		return nil, err
	}
	return loaded{l}, nil
}

// openErased reads the installation's AuditErasure document from the directory of the flags, when it holds one, and returns the
// tenants whose evidence keys are erased: those whose records the writer refuses (record 0048). given is false when the
// directory holds no such document. Only try reads it: the running writer learns it from the seal host.
func (h *host) openErased(ctx context.Context, f flags) (erased map[string]bool, given bool, err error) {
	// The loader has no set of nothing, so a directory without the document is not given to it.
	if _, err := os.Stat(filepath.Join(f.configDir, config.KindAuditErasure.Name()+".json")); errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	src, stop, err := config.OpenSource(config.SourceOptions{ConfigDir: f.configDir})
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", errUsage, err)
	}
	h.closers = append(h.closers, stop)
	l, err := config.New(ctx, config.Options{Source: src, Scope: f.scope, Kinds: []config.Kind{config.KindAuditErasure}})
	if err != nil {
		return nil, false, err
	}
	erased = map[string]bool{}
	for _, t := range l.Current().AuditErasure().GetTenants() {
		if t.GetEvidence() != "" {
			erased[t.GetTenant()] = true
		}
	}
	return erased, true, nil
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
	return published.CatalogueOf(c), nil
}

func (d loaded) Meters(context.Context) (map[string]writerd.MeterDecl, error) {
	return published.MetersOf(d.l.Current().Meters()), nil
}
