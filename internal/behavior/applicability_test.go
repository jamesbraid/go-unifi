package behavior

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func flag(v bool) *bool { return &v }

var (
	stored   = FieldApplicability{Stored: true}
	stripped = FieldApplicability{}
	refused  = FieldApplicability{Refused: true}
)

// sweepOf builds the sweep a probe owning owned would hand over for the
// outcomes it recorded: Measured follows from the outcomes, as the probe
// fills both from one try.
func sweepOf(owned []string, outcomes map[string]map[string]string) ApplicabilitySweep {
	s := ApplicabilitySweep{
		Owned:    owned,
		Measured: map[string]map[string]FieldApplicability{},
		Outcomes: outcomes,
	}
	for b, byField := range outcomes {
		s.Measured[b] = map[string]FieldApplicability{}
		for f, o := range byField {
			switch {
			case strings.HasSuffix(f, InvalidSuffix), strings.HasPrefix(o, outcomeUnmeasuredPrefix):
			case o == OutcomeStored:
				s.Measured[b][f] = stored
			case o == OutcomeStripped:
				s.Measured[b][f] = stripped
			default:
				s.Measured[b][f] = refused
			}
		}
	}
	return s
}

var refusal = OutcomeRefused(400, "api.err.Invalid", "probe", false)

// TestMergeApplicabilityFirstSweep checks what one sweep records into an
// empty contract: a branch lists a field it stored or that its base body
// sent, one stored nowhere gets an empty list, and one every branch refused
// is left out.
func TestMergeApplicabilityFirstSweep(t *testing.T) {
	got := MergeApplicability(WriteContract{}, sweepOf([]string{"k=a", "k=b", "k=c"}, map[string]map[string]string{
		"k=a": {
			"kept": OutcomeStored, "dropped": OutcomeStripped, "refused": refusal,
			"partial": OutcomeStored, "split": refusal, "base": OutcomeStored,
		},
		"k=b": {
			"kept": OutcomeStored, "dropped": OutcomeStripped, "refused": refusal,
			"partial": OutcomeUnmeasured("no value"), "split": OutcomeStored,
		},
	}))
	want := map[string][]string{
		"kept":    {"k=a", "k=b"},
		"dropped": {},
		"partial": {"k=a"},
		"split":   {"k=b"},
		"base":    {"k=a", "k=b"},
	}
	if !slices.Equal(got.Branches, []string{"k=a", "k=b"}) {
		t.Errorf("branches = %v, want the two measured ones", got.Branches)
	}
	if !reflect.DeepEqual(got.AppliesWhen, want) {
		t.Errorf("applies_when = %v, want %v", got.AppliesWhen, want)
	}
}

// TestMergeApplicabilityKeepsOtherProbesBranches checks two probes that
// split a resource's branches: the second keeps the first's branches, and
// each field's list is drawn from both probes' outcomes.
func TestMergeApplicabilityKeepsOtherProbesBranches(t *testing.T) {
	firstSweep := sweepOf([]string{"k=a"}, map[string]map[string]string{
		"k=a": {"x": OutcomeStored, "y": OutcomeStripped, "z": OutcomeUnmeasured("no value")},
	})
	first := MergeApplicability(WriteContract{}, firstSweep)
	second := MergeApplicability(first, sweepOf([]string{"k=b"}, map[string]map[string]string{
		"k=b": {"x": OutcomeStripped, "y": OutcomeStored, "z": OutcomeStored},
	}))
	want := map[string][]string{"x": {"k=a"}, "y": {"k=b"}, "z": {"k=b"}}
	if !slices.Equal(second.Branches, []string{"k=a", "k=b"}) || !reflect.DeepEqual(second.AppliesWhen, want) {
		t.Errorf("got branches %v applies_when %v, want both branches and %v", second.Branches, second.AppliesWhen, want)
	}
	if drift := ApplicabilityDrift(second, firstSweep); len(drift) != 0 {
		t.Errorf("re-measuring the first probe's branch unchanged reports drift: %v", drift)
	}

	// The first probe's branch stops creating: it leaves the artifact, and
	// so does everything only it backed.
	gone := MergeApplicability(second, ApplicabilitySweep{Owned: []string{"k=a"}})
	if want := map[string][]string{"x": {}, "y": {"k=b"}, "z": {"k=b"}}; !slices.Equal(gone.Branches, []string{"k=b"}) ||
		!reflect.DeepEqual(gone.AppliesWhen, want) {
		t.Errorf("after k=a went unmeasured: branches %v applies_when %v, want k=b and %v",
			gone.Branches, gone.AppliesWhen, want)
	}
}

// TestDeriveAppliesWhenBaseBody checks a branch lists the fields its base
// body sent, which have no outcome there, and that a branch with no
// outcomes recorded says nothing.
func TestDeriveAppliesWhenBaseBody(t *testing.T) {
	got := DeriveAppliesWhen([]string{"k=client", "k=lan", "k=old"}, map[string]map[string]string{
		// peer_ip is in the client's base body, so it has no outcome there.
		"k=client": {"mtu": OutcomeStripped},
		"k=lan": {
			"peer_ip": OutcomeStripped, "mtu": OutcomeStored,
			"mtu" + InvalidSuffix: refusal,
		},
	}, nil)
	want := map[string][]string{"peer_ip": {"k=client"}, "mtu": {"k=lan"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("applies_when = %v, want %v", got, want)
	}
}

// TestUnexplainedGapsNeedARecordedBody checks the gap rule once bodies are
// recorded: a field with no outcome on a branch whose body sent it is
// stored there, and one the body did not send is neither listed nor
// silently counted, but named.
func TestUnexplainedGapsNeedARecordedBody(t *testing.T) {
	w := WriteContract{
		Branches: []string{"k=client", "k=lan"},
		FieldOutcomes: map[string]map[string]string{
			// peer_ip is in the client body; dns has no outcome on the
			// client and the body did not send it.
			"k=client": {"mtu": OutcomeStripped},
			"k=lan":    {"peer_ip": OutcomeStripped, "mtu": OutcomeStored, "dns": OutcomeStored},
		},
		BranchBodies: map[string][]string{
			"k=client": {"k", "peer_ip"},
			"k=lan":    {"k"},
		},
	}
	got := DeriveAppliesWhen(w.Branches, w.FieldOutcomes, w.BranchBodies)
	want := map[string][]string{"peer_ip": {"k=client"}, "mtu": {"k=lan"}, "dns": {"k=lan"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("applies_when = %v, want %v", got, want)
	}
	if gaps := UnexplainedGaps(w); !reflect.DeepEqual(gaps, []string{"k=client: dns"}) {
		t.Errorf("gaps = %v, want [k=client: dns]", gaps)
	}

	// A branch recorded before bodies were kept is not checked.
	w.BranchBodies = nil
	if gaps := UnexplainedGaps(w); gaps != nil {
		t.Errorf("gaps without bodies = %v, want none", gaps)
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

// TestMergeApplicabilityPerBranchFacts runs two probes that split the
// branches: each replaces only its own branches' ControllerPopulates and
// FieldOutcomes, a measured branch that filled in nothing keeps an empty
// list, and a branch that stops being measured takes its entries with it.
func TestMergeApplicabilityPerBranchFacts(t *testing.T) {
	a := sweepOf([]string{"k=a"}, map[string]map[string]string{
		"k=a": {"x": OutcomeStored, "y": OutcomeUnmeasured("an object"), "z": OutcomeStripped},
	})
	a.Populates = map[string][]string{"k=a": {"mtu", "dhcpd_start"}}
	b := sweepOf([]string{"k=b", "k=c"}, map[string]map[string]string{
		"k=b": {"x": OutcomeStripped, "y": OutcomeUnmeasured("an object"), "z": OutcomeStripped},
	})
	got := MergeApplicability(MergeApplicability(WriteContract{}, a), b)
	wantPop := map[string][]string{"k=a": {"dhcpd_start", "mtu"}, "k=b": {}}
	wantOut := map[string]map[string]string{
		"k=a": {"x": "stored", "y": "unmeasured: an object", "z": "stripped"},
		"k=b": {"x": "stripped", "y": "unmeasured: an object", "z": "stripped"},
	}
	if !reflect.DeepEqual(got.ControllerPopulates, wantPop) {
		t.Errorf("controller_populates = %#v, want %#v", got.ControllerPopulates, wantPop)
	}
	if !reflect.DeepEqual(got.FieldOutcomes, wantOut) {
		t.Errorf("field_outcomes = %v, want %v", got.FieldOutcomes, wantOut)
	}
	if drift := ApplicabilityDrift(got, a); len(drift) != 0 {
		t.Errorf("re-measuring k=a unchanged reports drift: %v", drift)
	}
	if drift := ApplicabilityDrift(got, b); len(drift) != 0 {
		t.Errorf("re-measuring k=b unchanged reports drift: %v", drift)
	}

	// The second probe re-runs: k=b now fills in mtu, refuses x and stores
	// z, and k=a, which it does not own, is left as the first probe
	// recorded it.
	b2 := sweepOf([]string{"k=b", "k=c"}, map[string]map[string]string{"k=b": {
		"x": refusal,
		"y": OutcomeUnmeasured("an object"),
		"z": OutcomeStored,
	}})
	b2.Populates = map[string][]string{"k=b": {"mtu"}}
	wantDrift := []string{
		`applies_when z: recorded [], measured ["k=b"]`,
		`controller_populates k=b: recorded [], measured ["mtu"]`,
		`field_outcomes k=b x: recorded "stripped", measured "refused 400 api.err.Invalid (sent \"probe\")"`,
		`field_outcomes k=b z: recorded "stripped", measured "stored"`,
	}
	if drift := ApplicabilityDrift(got, b2); !slices.Equal(drift, wantDrift) {
		t.Errorf("drift =\n  %q\nwant\n  %q", drift, wantDrift)
	}
	again := MergeApplicability(got, b2)
	if !slices.Equal(again.ControllerPopulates["k=a"], []string{"dhcpd_start", "mtu"}) ||
		!reflect.DeepEqual(again.FieldOutcomes["k=a"], wantOut["k=a"]) {
		t.Errorf("k=a changed when another probe recorded: %v %v", again.ControllerPopulates, again.FieldOutcomes)
	}

	// k=a stops creating: one line per per-branch fact says it went.
	gone := ApplicabilitySweep{Owned: []string{"k=a"}}
	wantDrift = []string{
		`branches: recorded ["k=a" "k=b"], measured ["k=b"]`,
		`applies_when x: recorded ["k=a"], measured []`,
		`controller_populates k=a: recorded ["dhcpd_start" "mtu"], now unmeasured`,
		`field_outcomes k=a: recorded 3 fields, now unmeasured`,
	}
	if drift := ApplicabilityDrift(got, gone); !slices.Equal(drift, wantDrift) {
		t.Errorf("drift =\n  %q\nwant\n  %q", drift, wantDrift)
	}
	after := MergeApplicability(got, gone)
	if _, ok := after.ControllerPopulates["k=a"]; ok {
		t.Errorf("controller_populates kept the unmeasured k=a: %v", after.ControllerPopulates)
	}
	if _, ok := after.FieldOutcomes["k=a"]; ok {
		t.Errorf("field_outcomes kept the unmeasured k=a: %v", after.FieldOutcomes)
	}
}

// TestOutcomeRefused checks a refusal quotes a short value, cuts a long one
// short, and never quotes a secret.
func TestOutcomeRefused(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
		sent   any
		secret bool
		want   string
	}{
		{400, "api.err.InvalidPayload", int64(7), false, "refused 400 api.err.InvalidPayload (sent 7)"},
		{400, "api.err.InvalidPayload", []any{"probe"}, false, `refused 400 api.err.InvalidPayload (sent ["probe"])`},
		{500, "", true, false, "refused 500 (sent true)"},
		{
			400, "api.err.X", strings.Repeat("a", 70), false,
			`refused 400 api.err.X (sent "` + strings.Repeat("a", 63) + `...)`,
		},
		{400, "api.err.X", "hunter2", true, "refused 400 api.err.X (sent a 7-character value)"},
	} {
		if got := OutcomeRefused(tc.status, tc.code, tc.sent, tc.secret); got != tc.want {
			t.Errorf("OutcomeRefused(%d, %q, %v, %v) = %q, want %q", tc.status, tc.code, tc.sent, tc.secret, got, tc.want)
		}
	}
}

// TestControllerPopulated checks which fields of a base create count as
// filled in by the controller.
func TestControllerPopulated(t *testing.T) {
	first := map[string]any{
		"_id": "a1", "site_id": "s1", "attr_no_delete": true, "purpose": "corporate", "name": "x",
		"mtu": float64(1500), "dhcpd_start": "192.168.1.6", "igmp_snooping": true,
		"dhcpd_dns_1": "", "enabled_v6": false, "lease": float64(0), "zero": json.Number("0"),
		"dns": []any{}, "opts": map[string]any{}, "unset": nil, "list": []any{"a"},
		"only_first": "y",
	}
	second := maps.Clone(first)
	second["_id"] = "b2"
	delete(second, "only_first")
	got := ControllerPopulated([2]map[string]any{first, second}, map[string]bool{"purpose": true, "name": true})
	if want := []string{"dhcpd_start", "igmp_snooping", "list", "mtu"}; !slices.Equal(got, want) {
		t.Errorf("ControllerPopulated = %q, want %q", got, want)
	}
	if got := ControllerPopulated([2]map[string]any{{"a": ""}, {"a": ""}}, nil); got == nil || len(got) != 0 {
		t.Errorf("ControllerPopulated with nothing filled in = %#v, want an empty list", got)
	}
}

// TestMergeApplicabilityValidatedOn checks ValidatedOn is assembled from
// each probe's branches: a refusal lists the branch, an accepted invalid
// value leaves the field listed with that branch out, and a skipped try
// counts as untried.
func TestMergeApplicabilityValidatedOn(t *testing.T) {
	refusedVLAN := OutcomeRefused(400, "api.err.VlanInvalid", int64(-1), false)
	a := ApplicabilitySweep{
		Owned:    []string{"k=a"},
		Measured: map[string]map[string]FieldApplicability{"k=a": {"vlan": stored, "mtu": stored, "flag": stored}},
		Outcomes: map[string]map[string]string{"k=a": {
			"vlan": OutcomeStored, "vlan" + InvalidSuffix: refusedVLAN,
			"mtu": OutcomeStored, "mtu" + InvalidSuffix: OutcomeStored,
			"flag": OutcomeStored, "flag" + InvalidSuffix: OutcomeSkipped("a boolean has no invalid value"),
		}},
	}
	b := ApplicabilitySweep{
		Owned:    []string{"k=b"},
		Measured: map[string]map[string]FieldApplicability{"k=b": {"vlan": stored, "mtu": stripped}},
		Outcomes: map[string]map[string]string{"k=b": {
			"vlan": OutcomeStored, "vlan" + InvalidSuffix: OutcomeNotAsSent,
			"mtu": OutcomeStripped,
		}},
	}
	want := map[string][]string{"vlan": {"k=a"}, "mtu": {}}
	for order, got := range map[string]WriteContract{
		"a then b": MergeApplicability(MergeApplicability(WriteContract{}, a), b),
		"b then a": MergeApplicability(MergeApplicability(WriteContract{}, b), a),
	} {
		if !reflect.DeepEqual(got.ValidatedOn, want) {
			t.Errorf("%s: validated_on = %v, want %v", order, got.ValidatedOn, want)
		}
	}

	got := MergeApplicability(MergeApplicability(WriteContract{}, a), b)
	b.Outcomes["k=b"]["vlan"+InvalidSuffix] = OutcomeRefused(400, "api.err.VlanInvalid", int64(-1), false)
	wantDrift := []string{
		`validated_on vlan: recorded ["k=a"], measured ["k=a" "k=b"]`,
		`field_outcomes k=b vlan invalid: recorded "accepted, not stored as sent", ` +
			`measured "refused 400 api.err.VlanInvalid (sent -1)"`,
	}
	if drift := ApplicabilityDrift(got, b); !slices.Equal(drift, wantDrift) {
		t.Errorf("drift =\n  %q\nwant\n  %q", drift, wantDrift)
	}
}
