// Package config loads audit's configuration kinds (records 0015, 0020 and 0023): AuditLog, AuditCatalogue, AuditWitnesses and
// Meter, as the protobuf messages of audit.config.v1alpha1 (package configv1alpha1 under gen/).
//
// A host reads the documents through atoom's source port, from a directory (source/file, `--config-dir`) or from AWS AppConfig
// (source/appconfig, `--source-appconfig APP/ENV`), exactly one (OpenSource). Each document is the signed config format that atoom's
// policy loader verifies: the loader calls policy.VerifyDocument with the kind and the publisher pins of the installation, refuses a
// document that does not verify, whose seq went back or that does not fit its kind, and keeps the last good set when a reload fails.
// New fails when there is no valid set: a host does not start without one.
//
// The documents of one Set are applied together: a pass that refuses one document changes none of them.
package config
