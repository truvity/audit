// Package config loads audit's configuration kinds (records 0015, 0020, 0023, 0041 and 0048): AuditLog, AuditCatalogue, AuditWitnesses,
// Meter and AuditErasure, as the protobuf messages of audit.config.v1alpha1 (package configv1alpha1 under gen/).
//
// A host reads the documents through atoom's source port, from a directory (`--config-dir`, which serves `<kind in kebab case>.json`) or
// from AWS AppConfig (source/appconfig, `--source-appconfig APP/ENV`), exactly one (OpenSource). Each document is a plain document: one
// JSON object with the members `kind`, `seq` and `payload` and no other (ParseDocument). No signature is carried or checked: trust in a
// document is who may write its source, and the review of the change in git (record 0041). The loader refuses a document that is not
// of that form, whose kind is not the one asked for, whose seq is lower than the one in force, or whose payload does not fit its kind,
// and keeps the last good set when a reload fails. New fails when there is no valid set: a host does not start without one.
//
// The documents of one Set are applied together: a pass that refuses one document changes none of them.
package config
