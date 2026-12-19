package config

import (
	"reflect"
	"strings"
	"testing"
)

// TestParseCanonicalisesAbsentCollections pins the other half of what
// FuzzParse found (#122): a collection spelled empty and the same collection
// left out decode differently -- present-but-empty and nil -- while the
// recorded document collapses the two. A baseline recorded from one spelling
// and a proposal parsed from the other must still compare equal, or a day-two
// apply reports a change the operator never made.
func TestParseCanonicalisesAbsentCollections(t *testing.T) {
	t.Parallel()

	// The null list item: `addons:` with an entry that says nothing.
	parsed, err := Parse([]byte("role: single\naddons:\n  -\n"))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if parsed.Addons != nil {
		t.Errorf("Addons = %#v, want nil: an empty collection and an absent one are the same absence", parsed.Addons)
	}

	// A required collection, which always marshals and therefore settles on
	// the present-but-empty form: the round trip returns it, not nil.
	withoutVdevs, err := Parse([]byte("role: single\nzfs:\n  - name: pool\n"))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if withoutVdevs.ZFS[0].Vdevs == nil {
		t.Error("Vdevs = nil, want present-but-empty: the recorded document always carries a vdevs key")
	}

	for _, cfg := range []*Config{parsed, withoutVdevs} {
		document, err := cfg.Document()
		if err != nil {
			t.Fatalf("Document() error = %v", err)
		}

		roundTripped, err := Parse(document)
		if err != nil {
			t.Fatalf("reparsing the document: %v", err)
		}

		if !reflect.DeepEqual(cfg, roundTripped) {
			t.Errorf("the round trip changed the configuration:\n--- parsed ---\n%+v\n--- re-parsed ---\n%+v\n--- document ---\n%s",
				cfg, roundTripped, document)
		}
	}
}

// TestParseCanonicalisesWholeFloatKeys pins what the FuzzParse round trip
// found (#122): a whole number written with leading zeros and the same
// number without them decode differently -- a float, then an int -- while
// rendering identically. A node records its configuration through one and
// diffs the next apply against the other, so the comparison has to see the
// same tree both times, or it reports a change the operator never made.
func TestParseCanonicalisesWholeFloatKeys(t *testing.T) {
	t.Parallel()

	parsed, err := Parse([]byte(
		"role: single\n" +
			"k0s:\n" +
			"  patch:\n" +
			"    some-map:\n" +
			"      000000008: x\n"))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	// The key decoded as a float, because of the leading zeros; canonicalised
	// to the int the same number written plainly decodes as.
	inner := parsed.K0s.Patch["some-map"].(map[any]any)

	for key := range inner {
		if _, ok := key.(int); !ok {
			t.Errorf("the whole key decoded as %T, want an int", key)
		}
	}

	// The round trip the node's own baseline depends on.
	document, err := parsed.Document()
	if err != nil {
		t.Fatalf("Document() error = %v", err)
	}

	if !strings.Contains(string(document), "8: x") {
		t.Errorf("the canonical key did not render plainly:\n%s", document)
	}

	roundTripped, err := Parse(document)
	if err != nil {
		t.Fatalf("reparsing the document: %v", err)
	}

	if !reflect.DeepEqual(parsed, roundTripped) {
		t.Errorf("the round trip changed the configuration:\n--- parsed ---\n%+v\n--- re-parsed ---\n%+v",
			parsed, roundTripped)
	}
}
