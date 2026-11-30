package config

import (
	"errors"
	"testing"
)

// Decode checks a payload by the rules of its kind, as a pass does, and holds the one document it decoded.
func TestDecodeChecksAPayloadByTheRulesOfItsKind(t *testing.T) {
	s, err := Decode(KindAuditLog, mustJSON(t, one(auditLogItem())))
	if err != nil {
		t.Fatal(err)
	}
	if s.AuditLog().GetProject() != testProject || s.AuditCatalogue() != nil {
		t.Fatalf("the set holds %v and %v", s.AuditLog(), s.AuditCatalogue())
	}
	if _, ok := s.Document(KindAuditLog); ok {
		t.Error("a decoded payload is not a document in force")
	}
	if s, err := Decode(KindMeter, mustJSON(t, map[string]any{"example.things": meterItem("example.things")})); err != nil || len(s.Meters()) != 1 {
		t.Fatalf("meters %v: %v", s, err)
	}

	bad := auditLogItem()
	bad["owner"] = "x"
	var inv *Invalid
	if _, err := Decode(KindAuditLog, mustJSON(t, one(bad))); !errors.As(err, &inv) {
		t.Fatalf("a member the kind does not have: %v", err)
	}
	if _, err := Decode(Kind("Boundary"), []byte("{}")); err == nil {
		t.Fatal("a kind that is not audit's was decoded")
	}
}
