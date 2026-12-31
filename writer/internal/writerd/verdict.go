package writerd

// The judgement of one message: the split of its envelope, its record, its usage part, its time rules and whether its tenant's
// keys are erased. The running writer (processBatch) and audit-writer try (trial.go) both call message, so that what one refuses
// the other refuses.

// message makes every check of one delivery that needs the documents, the clock and the erased tenants alone. It returns the
// projection of the record, the security record and the usage events of a message that passed, or why it is refused. usageLog
// says whether the AuditLog declares a usage log. erased holds the tenants whose evidence keys are erased (record 0048). A
// rejection of reason reasonRetry is not a refusal yet: the caller decides (see validate), and the rules after it are then not
// applied. trusted says whether the clock that gave nowMS can be believed (timeRefusal).
func (c checker) message(uid, emitter string, payload []byte, usageLog bool, erased map[string]bool, nowMS int64, trusted bool) (recordInfo, []byte, []usageEvent, *rejection) {
	rec, events, rej := splitPayload(payload, usageLog)
	if rej != nil {
		return recordInfo{}, nil, nil, rej
	}
	info, rej := c.check(uid, emitter, rec)
	if rej != nil {
		return info, rec, nil, rej
	}
	// A usage part that fails its checks fails its whole message, the security part included (record 0006).
	usage, rej := c.checkUsage(info, events)
	if rej != nil {
		return info, rec, nil, rej
	}
	rej = timeRefusal(info, uid, nowMS, trusted)
	if rej == nil && erased[info.tenant] {
		rej = &rejection{reasonErased, "metadata.tenant_uid"}
	}
	return info, rec, usage, rej
}
