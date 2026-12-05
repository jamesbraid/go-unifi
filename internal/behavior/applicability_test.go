package behavior

import (
	"reflect"
	"slices"
	"testing"
)

func flag(v bool) *bool { return &v }

var (
	stored   = FieldApplicability{Stored: true}
	stripped = FieldApplicability{}
	refused  = FieldApplicability{Refused: true}
)

// TestMergeApplicabilityFirstSweep checks what one sweep records into an
// empty contract: a field lands only when every measured branch measured
// it, and one every branch refused is left unmeasured.
func TestMergeApplicabilityFirstSweep(t *testing.T) {
	got := MergeApplicability(WriteContract{}, ApplicabilitySweep{
		Owned: []string{"k=a", "k=b", "k=c"},
		Measured: map[string]map[string]FieldApplicability{
			"k=a": {"kept": stored, "dropped": stripped, "refused": refused, "partial": stored, "split": refused},
			"k=b": {"kept": stored, "dropped": stripped, "refused": refused, "split": stored},
		},
	})
	want := map[string][]string{
		"kept":    {"k=a", "k=b"},
		"dropped": {},
		"split":   {"k=b"},
	}
	if !slices.Equal(got.Branches, []string{"k=a", "k=b"}) {
		t.Errorf("branches = %v, want the two measured ones", got.Branches)
	}
	if !reflect.DeepEqual(got.AppliesWhen, want) {
		t.Errorf("applies_when = %v, want %v", got.AppliesWhen, want)
	}
}

// TestMergeApplicabilityKeepsOtherProbesBranches checks two probes that
// split a resource's branches: the second keeps the first's branches and
// lists, and a field the first never measured stays out.
func TestMergeApplicabilityKeepsOtherProbesBranches(t *testing.T) {
	first := MergeApplicability(WriteContract{}, ApplicabilitySweep{
		Owned:    []string{"k=a"},
		Measured: map[string]map[string]FieldApplicability{"k=a": {"x": stored, "y": stripped}},
	})
	second := MergeApplicability(first, ApplicabilitySweep{
		Owned:    []string{"k=b"},
		Measured: map[string]map[string]FieldApplicability{"k=b": {"x": stripped, "y": stored, "z": stored}},
	})
	want := map[string][]string{"x": {"k=a"}, "y": {"k=b"}}
	if !slices.Equal(second.Branches, []string{"k=a", "k=b"}) || !reflect.DeepEqual(second.AppliesWhen, want) {
		t.Errorf("got branches %v applies_when %v, want both branches and %v", second.Branches, second.AppliesWhen, want)
	}
	if drift := ApplicabilityDrift(second, ApplicabilitySweep{
		Owned:    []string{"k=a"},
		Measured: map[string]map[string]FieldApplicability{"k=a": {"x": stored, "y": stripped}},
	}); len(drift) != 0 {
		t.Errorf("re-measuring the first probe's branch unchanged reports drift: %v", drift)
	}

	// The first probe's branch stops creating: it leaves the artifact, and
	// so does everything only it backed.
	gone := MergeApplicability(second, ApplicabilitySweep{Owned: []string{"k=a"}})
	if want := map[string][]string{"x": {}, "y": {"k=b"}}; !slices.Equal(gone.Branches, []string{"k=b"}) ||
		!reflect.DeepEqual(gone.AppliesWhen, want) {
		t.Errorf("after k=a went unmeasured: branches %v applies_when %v, want k=b and %v",
			gone.Branches, gone.AppliesWhen, want)
	}
}

// TestMergeApplicabilityFlagsDoNotDependOnOrder runs two probes in both
// orders. A field read-only on one branch and writable on the other must
// not be listed, and one read-only on both must, whichever recorded first.
func TestMergeApplicabilityFlagsDoNotDependOnOrder(t *testing.T) {
	sweep := func(branch string, readOnly, inClear bool) ApplicabilitySweep {
		return ApplicabilitySweep{
			Owned: []string{branch},
			Measured: map[string]map[string]FieldApplicability{branch: {
				"f":        {Stored: true, ReadOnly: flag(readOnly)},
				"x_secret": {Stored: true, ReadOnly: flag(false), InClear: flag(inClear)},
			}},
		}
	}
	for _, tc := range []struct {
		name         string
		a, b         ApplicabilitySweep
		readOnly     []string
		secretsClear []string
	}{
		{"disagree", sweep("k=a", true, true), sweep("k=b", false, false), nil, nil},
		{"agree", sweep("k=a", true, true), sweep("k=b", true, true), []string{"f"}, []string{"x_secret"}},
	} {
		ab := MergeApplicability(MergeApplicability(WriteContract{}, tc.a), tc.b)
		ba := MergeApplicability(MergeApplicability(WriteContract{}, tc.b), tc.a)
		for order, got := range map[string]WriteContract{"a then b": ab, "b then a": ba} {
			if !slices.Equal(got.ReadOnly, tc.readOnly) || !slices.Equal(got.SecretInClear, tc.secretsClear) {
				t.Errorf("%s, %s: read_only %v secret_in_clear %v, want %v and %v",
					tc.name, order, got.ReadOnly, got.SecretInClear, tc.readOnly, tc.secretsClear)
			}
		}
	}

	// A stored field whose second write could not be measured is not
	// claimed read-only.
	got := MergeApplicability(WriteContract{}, ApplicabilitySweep{
		Owned:    []string{"k=a"},
		Measured: map[string]map[string]FieldApplicability{"k=a": {"f": stored}},
	})
	if len(got.ReadOnly) != 0 {
		t.Errorf("read_only = %v for a field whose second write was never measured", got.ReadOnly)
	}
}
