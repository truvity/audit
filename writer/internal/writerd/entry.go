package writerd

import (
	"encoding/base64"
	"sort"

	audit "github.com/truvity/audit/emitter"
)

// An entry of the log is RFC 8785 canonical JSON of one of two kinds (0029, "Sealing" and "Encryption").
//
// A record entry is the clear envelope of a record plus the record sealed under the tenant's evidence key. The
// envelope uses the OCSF names of the record (metadata.uid, time, metadata.tenant_uid, class_uid, activity_id,
// status_id, actor.user.type_id) and is a projection of the record computed before sealing, so a reader that opens
// the record can check the two agree. It leaves out metadata.event_code, which says more than the class does. The
// writer adds its stamps, "writer.instance" and "writer.recorded_at" (milliseconds), to the envelope and never to
// the record. The boundary and the project are the log's own, so no field names them.
//
// A seal entry ends every batch. It is in clear because it holds no tenant data: the number of records, of
// duplicates and of refusals of the batch, the writer instance, its stamp and the observed clock offset
// (REQ-AUDIT-017, REQ-AUDIT-036), and, for a writer under a lease, the lease's epoch (audit's record 0020).
//
// A usage entry is the clear envelope of a usage event plus the event sealed under the tenant's evidence key, in the usage log
// (record 0029): the event's id, the record's metadata.uid and tenant, the time of use, the meter ("type"), and the writer's stamps.
const (
	entryRecord = "record"
	entrySeal   = "seal"
	entryUsage  = "usage"
)

// usageEntry builds the entry of one sealed usage event. tenant is the tenant its record names; with none, the envelope has no
// metadata.tenant_uid and the event is sealed under the scope's own evidence key, as its record is (record 0025).
func usageEntry(info recordInfo, ev usageEvent, tenant string, sealed []byte, instance string, recordedMS int64) ([]byte, error) {
	md := map[string]any{"uid": info.uid}
	if tenant != "" {
		md["tenant_uid"] = tenant
	}
	return audit.Canonical(map[string]any{
		"entry":    entryUsage,
		"id":       ev.id,
		"time":     info.timeMS,
		"type":     ev.meter,
		"metadata": md,
		"sealed":   base64.StdEncoding.EncodeToString(sealed),
		"writer":   map[string]any{"instance": instance, "recorded_at": recordedMS},
	})
}

// recordEntry builds the entry of one sealed record. tenant is the tenant the record names; a record that names none has
// no metadata.tenant_uid in its envelope either, and is sealed under the scope's own evidence key (audit's record 0020).
func recordEntry(info recordInfo, tenant string, sealed []byte, instance string, recordedMS int64) ([]byte, error) {
	md := map[string]any{"uid": info.uid}
	if tenant != "" {
		md["tenant_uid"] = tenant
	}
	return audit.Canonical(map[string]any{
		"entry":       entryRecord,
		"time":        info.timeMS,
		"class_uid":   info.classUID,
		"activity_id": info.activityID,
		"status_id":   info.statusID,
		"actor":       map[string]any{"user": map[string]any{"type_id": info.actorTypeID}},
		"metadata":    md,
		"sealed":      base64.StdEncoding.EncodeToString(sealed),
		"writer":      map[string]any{"instance": instance, "recorded_at": recordedMS},
	})
}

// clockObservation is what the writer saw of its clock when it sealed a batch.
type clockObservation struct {
	Observed     bool  // the kernel was asked and answered
	Synced       bool  // the kernel says its clock is synchronised
	OffsetMicros int64 // the kernel's estimate of the offset, in microseconds
}

func (c clockObservation) value() map[string]any {
	if !c.Observed {
		return map[string]any{"observed": false}
	}
	return map[string]any{"observed": true, "synced": c.Synced, "offset_us": c.OffsetMicros}
}

// batchCounts are the numbers a seal entry states.
type batchCounts struct {
	records, duplicates, refused int
	// reasons counts the refused messages by the reason of the refusal; nil when none was refused.
	reasons map[string]int
	// timeChecks says whether the checks by the clock ran for the batch, and why not when they did not.
	timeChecks map[string]any
	// void are the ids of usage events that a start adopted without their record and whose message was then refused: the usage
	// log holds them, and no record ever will (record 0030). Only a seal entry of the usage log has them; nil otherwise.
	void []string
}

// sealEntry builds the seal entry of a batch. A writer under a lease names its epoch in writer.epoch; one without a lease (epoch
// 0) writes the entry it wrote before the lease.
func sealEntry(n batchCounts, instance string, epoch uint64, recordedMS int64, clock clockObservation) ([]byte, error) {
	writer := map[string]any{"instance": instance, "recorded_at": recordedMS}
	if epoch > 0 {
		writer["epoch"] = int64(epoch) //nolint:gosec // a version of the store, far below 2^63
	}
	m := map[string]any{
		"entry":       entrySeal,
		"records":     int64(n.records),
		"duplicates":  int64(n.duplicates),
		"refused":     int64(n.refused),
		"clock":       clock.value(),
		"time_checks": n.timeChecks,
		"writer":      writer,
	}
	if len(n.reasons) > 0 {
		// Only a batch that refused something has it, so the seal entry of a batch that refused nothing is what it was.
		// A list, in the order of the reasons, so that a reason is a value here and never a member name.
		names := make([]string, 0, len(n.reasons))
		for r := range n.reasons {
			names = append(names, r)
		}
		sort.Strings(names)
		by := make([]any, 0, len(names))
		for _, r := range names {
			by = append(by, map[string]any{"reason": r, "count": int64(n.reasons[r])})
		}
		m["refused_by"] = by
	}
	if len(n.void) > 0 {
		// Only a usage log's seal entry of a batch that voided events has it, so every other seal entry is what it was.
		void := make([]any, len(n.void))
		for i, id := range n.void {
			void[i] = id
		}
		m["void"] = void
	}
	return audit.Canonical(m)
}
