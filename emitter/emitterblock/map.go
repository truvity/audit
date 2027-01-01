package emitterblock

import (
	"time"

	"github.com/truvity/audit/emitter"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

// eventOf turns the message into the Go value of the same name, field for field. It checks nothing and defaults nothing: a message
// that leaves a field unset is the Go event with that field at its zero value, and the emitter refuses what it refuses.
func eventOf(m *pb.Event) emitter.Event {
	ev := emitter.Event{
		Action: emitter.Action{
			Name: m.GetAction().GetName(), ClassUID: int(m.GetAction().GetClassUid()), ActivityID: int(m.GetAction().GetActivityId()),
			ActivityName: m.GetAction().GetActivityName(),
		},
		Status:            emitter.Status(m.GetStatus()),
		StatusCode:        m.GetStatusCode(),
		Tenant:            m.GetTenant(),
		Facts:             m.GetFacts(),
		Caller:            m.GetCaller(),
		Operation:         m.GetOperation(),
		SubjectBestEffort: m.GetSubjectBestEffort(),
		MessageID:         m.GetMessageId(),
		OriginalID:        m.GetOriginalId(),
		Release:           m.GetRelease(),
		CorrelationID:     m.GetCorrelationId(),
	}
	if c := m.GetCallerLost(); c != nil {
		ev.CallerLost = &emitter.CallerLost{Process: c.GetProcess(), Total: c.GetTotal(), Since: c.GetSince()}
	}
	if t := m.GetOccurredAt(); t != nil {
		ev.OccurredAt = t.AsTime()
		if t.CheckValid() != nil || ev.OccurredAt.IsZero() {
			// A time that is given is never read as none: one that is no time, and the zero time of Go, which the library reads
			// as none, go on as a time of the first year, which the emitter refuses as it refuses any time so far back.
			ev.OccurredAt = time.Time{}.Add(time.Nanosecond)
		}
	}
	if s := m.GetSubject(); s != nil {
		ev.Subject = &emitter.Subject{Tenant: s.GetTenant(), Kind: s.GetKind(), Value: s.GetValue(), Pseudonym: s.GetPseudonym()}
	}
	if p := m.GetPolicy(); p != nil {
		ev.Policy = &emitter.PolicyRef{
			DecisionID: p.GetDecisionId(), Digest: p.GetDigest(), PolicyIDs: p.GetPolicyIds(), Decision: emitter.Decision(p.GetDecision()),
		}
	}
	if o := m.GetProductObject(); o != nil {
		ev.ProductObject = objectOf(o)
	}
	if e := m.GetEntity(); e != nil {
		ev.Entity = &emitter.Entity{Type: e.GetType(), Name: e.GetName(), UID: e.GetUid(), Version: e.GetVersion()}
	}
	if u := m.GetUsage(); u != nil {
		out := &emitter.Usage{
			CustomerID: u.GetCustomerId(), ProductID: u.GetProductId(), RequestID: u.GetRequestId(), Key: u.GetKey(),
			Uses: make([]emitter.Use, 0, len(u.GetUses())),
		}
		if u.OrganizationId != nil {
			// Set and empty stays set and empty: the emitter refuses it, as it refuses a pointer to "" (record 0017).
			org := u.GetOrganizationId()
			out.OrganizationID = &org
		}
		for _, use := range u.GetUses() {
			out.Uses = append(out.Uses, emitter.Use{Meter: use.GetMeter(), Amount: use.GetAmount()})
		}
		ev.Usage = out
	}
	return ev
}

// objectOf is a product object as the Go map of emitter.Event.ProductObject. A value with no member of its oneof set becomes nil, which
// the emitter refuses by the name of the member.
func objectOf(o *pb.ProductObject) map[string]any {
	m := make(map[string]any, len(o.GetMembers()))
	for k, v := range o.GetMembers() {
		m[k] = valueOf(v)
	}
	return m
}

func valueOf(v *pb.ProductValue) any {
	switch x := v.GetKind().(type) {
	case *pb.ProductValue_StringValue:
		return x.StringValue
	case *pb.ProductValue_BoolValue:
		return x.BoolValue
	case *pb.ProductValue_IntValue:
		return x.IntValue
	case *pb.ProductValue_StringList:
		return append([]string{}, x.StringList.GetValues()...)
	case *pb.ProductValue_Object:
		return objectOf(x.Object)
	}
	return nil
}
