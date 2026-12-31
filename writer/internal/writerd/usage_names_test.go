package writerd

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

// The writer holds the product, the customer and the organisation of a usage event to the form of the emitters
// (emitter/vectors/usage-names.json).
//
// verifies: REQ-AUDIT-297
func TestUsageNames(t *testing.T) {
	b, err := os.ReadFile("../../../emitter/vectors/usage-names.json")
	if err != nil {
		t.Fatal(err)
	}
	type values struct{ Accept, Refuse []string }
	var f struct {
		ProductID  values `json:"product_id"`
		CustomerID values `json:"customer_id"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		values
		form *regexp.Regexp
	}{"product_id": {f.ProductID, usageProductRE}, "customer_id": {f.CustomerID, usagePayerRE}} {
		if len(c.Accept) == 0 || len(c.Refuse) == 0 {
			t.Fatalf("%s: no values", name)
		}
		for _, v := range c.Accept {
			if !usageIdent(c.form, v) {
				t.Errorf("%s %q is refused", name, v)
			}
		}
		for _, v := range c.Refuse {
			if usageIdent(c.form, v) {
				t.Errorf("%s %q is accepted", name, v)
			}
		}
	}
}
