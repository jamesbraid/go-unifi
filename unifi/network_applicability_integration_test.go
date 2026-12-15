//go:build integration

package unifi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
	"github.com/ubiquiti-community/go-unifi/internal/probe"
)

// These probes measure which networkconf fields each branch of a network
// stores, for WriteContract.Branches and AppliesWhen. The field definitions
// are one flat list for every purpose, and a WireGuard client accepts the
// whole body and keeps a fraction of it, so a consumer cannot tell from the
// definitions which fields mean anything on the network it is building.
//
// For each branch, two creates of the branch's base body are read back:
// they say what the branch holds with no candidate set, which fields
// differ between two identical creates (a key the controller generates),
// and which fields the controller filled in itself (ControllerPopulates).
// Then every candidate field gets its own create, of the base body plus
// that one field at a value derived from the field's own validation
// pattern, and the stored network is read back:
//
//   - stored: the read returns the value written, or (for a field that is
//     the same on both base creates) a value that differs from the base;
//   - stripped: the create was accepted and the read returns what the base
//     holds, or nothing;
//   - refused: the create was refused, other than for the probe's own
//     scaffolding (see prereqErrorMarkers);
//   - unmeasured: no value could be derived from the pattern, the derived
//     value is the branch's default and no second one exists, the
//     scaffolding was refused, or the field is volatile and came back as
//     neither.
//
// A field the branch stores gets a second write, a PUT of a different
// valid value, which says whether it is read-only, and one more create, of
// the base body with the field at a value of the same JSON type its
// pattern refuses, which says whether the branch validates it
// (ValidatedOn). A boolean, or a field whose pattern accepts anything, has
// no such value and is skipped. A stored secret
// (SensitiveFieldsByCollection) is checked for coming back verbatim. Every
// outcome goes into FieldOutcomes. A refusal there quotes the value sent,
// which the pattern derived, except for a secret, which only gets its
// length; no secret value is ever logged or recorded.
//
// Values come from the pattern alone (probe.Alternatives, probe.Sample): a
// boolean is written true, an enumeration its first alternative, a number
// or a constrained string a value the pattern matches, and a field with no
// pattern the string "probe". A field whose definition is an object is
// unmeasured.
//
// The branches are split across six tests of one or two branches, so each
// fits the applicability legs' -timeout with its UniFi OS boot (see the
// budgets above the tests). All share a prefix so the integration shards
// can place them on legs of their own.

// applicabilityBranch is one branch an applicability probe measures.
type applicabilityBranch struct {
	selector map[string]string
	// bases are the base bodies to try, in order; the first the controller
	// stores is the branch's base. Each call returns a fresh map.
	bases []func() map[string]any
	// unbuildable, when set, says why no base body can be tried at all.
	unbuildable string
}

// applicabilityCandidate is one field the probes write, with the values
// derived for it: the first is written, the second is the different value a
// read-only check writes. A field with no values carries why. invalid is a
// value of the same JSON type the field's pattern refuses, or, when there
// is none, noInvalid says why.
type applicabilityCandidate struct {
	wire       string
	values     []any
	unmeasured string
	invalid    any
	noInvalid  string
}

// applicabilityRun measures branches of networkconf on one site and
// records or compares the sweep.
type applicabilityRun struct {
	ctx        context.Context
	t          *testing.T
	s          *controllertest.Session
	site       string
	path       string
	root       string
	running    string
	candidates []applicabilityCandidate
	sensitive  map[string]bool
	sweep      behavior.ApplicabilitySweep
	summary    []string
}

func newApplicabilityRun(ctx context.Context, t *testing.T, s *controllertest.Session, site string) *applicabilityRun {
	t.Helper()
	root, _, running := behaviorGate(ctx, t, s, site)
	r := &applicabilityRun{
		ctx: ctx, t: t, s: s, site: site,
		path:       "/api/s/" + site + "/rest/networkconf",
		root:       root,
		running:    running,
		candidates: networkApplicabilityCandidates(t, root, running),
		sensitive:  map[string]bool{},
		sweep: behavior.ApplicabilitySweep{
			Measured:  map[string]map[string]behavior.FieldApplicability{},
			Populates: map[string][]string{},
			Outcomes:  map[string]map[string]string{},
			Bodies:    map[string][]string{},
		},
	}
	for _, f := range SensitiveFieldsByCollection["networkconf"] {
		r.sensitive[f] = true
	}
	var unmeasured []string
	for _, c := range r.candidates {
		if c.unmeasured != "" {
			unmeasured = append(unmeasured, c.wire+" ("+c.unmeasured+")")
		}
	}
	t.Logf("%d networkconf candidates; %d have no derivable value and are unmeasured on every branch: %s",
		len(r.candidates), len(unmeasured), strings.Join(unmeasured, "; "))
	return r
}

// networkDefinitionsPath picks the field definitions of the release
// running: the floor's tracked copy, or the captured release's staged by
// generation, falling back to the merged definitions of both, whose extra
// fields the captured release then simply does not store.
func networkDefinitionsPath(root, running string) string {
	floor, _ := os.ReadFile(filepath.Join(root, "schemas", "FLOOR_VERSION"))
	if strings.TrimSpace(string(floor)) == running {
		return filepath.Join(root, "schemas", "floor", "fields", "NetworkConf.json")
	}
	staged := filepath.Join(root, "schemas", "fields", "NetworkConf.json")
	if _, err := os.Stat(staged); err == nil {
		return staged
	}
	return filepath.Join(root, "schemas", "union", "fields", "NetworkConf.json")
}

// networkApplicabilityCandidates derives a value for every field the
// running release defines, sorted by wire name.
func networkApplicabilityCandidates(t *testing.T, root, running string) []applicabilityCandidate {
	t.Helper()
	path := networkDefinitionsPath(root, running)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the networkconf definitions: %v", err)
	}
	var defs map[string]any
	if err := json.Unmarshal(raw, &defs); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	kinds := networkWireTypes()
	var out []applicabilityCandidate
	for _, wire := range slices.Sorted(maps.Keys(defs)) {
		values, why := applicabilityValues(defs[wire], kinds[wire])
		if wireguardKeyField(wire) {
			values, why = wireguardKeyValues(), ""
		}
		c := applicabilityCandidate{wire: wire, values: values, unmeasured: why}
		if why == "" {
			c.invalid, c.noInvalid = applicabilityInvalid(defs[wire], values[0])
		}
		out = append(out, c)
	}
	return out
}

// networkWireTypes maps each top-level wire name of Network to its Go type,
// pointers removed, so a value is written as the JSON kind the SDK sends.
func networkWireTypes() map[string]reflect.Type {
	out := map[string]reflect.Type{}
	typ := reflect.TypeFor[Network]()
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		out[name] = ft
	}
	return out
}

// applicabilityValues derives up to two different values for a field from
// its definition, or says why none can be.
func applicabilityValues(def any, typ reflect.Type) ([]any, string) {
	switch d := def.(type) {
	case map[string]any:
		return nil, "an object; no single value follows from its patterns"
	case []any:
		if len(d) != 1 {
			return nil, "a list definition without one element pattern"
		}
		pattern, ok := d[0].(string)
		if !ok {
			return nil, "a list of objects; no single value follows from its patterns"
		}
		values, why := stringValues(pattern)
		var lists []any
		for _, v := range values {
			lists = append(lists, []any{v})
		}
		return lists, why
	case string:
		kind := reflect.String
		if typ != nil {
			kind = typ.Kind()
		} else if alts, ok := probe.Alternatives(d); ok && slices.Contains(alts, "true") && slices.Contains(alts, "false") {
			kind = reflect.Bool
		}
		switch kind {
		case reflect.Bool:
			return []any{true, false}, ""
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return intValues(d)
		case reflect.String:
			values, why := stringValues(d)
			out := make([]any, len(values))
			for i, v := range values {
				out[i] = v
			}
			return out, why
		}
		return nil, fmt.Sprintf("a %s field with a string pattern", kind)
	}
	return nil, fmt.Sprintf("a definition of type %T", def)
}

// applicabilityInvalid derives a value of the same JSON type as valid that
// the field's pattern refuses, or says why none exists. A value of another
// type would be refused by deserialization on every branch, which says
// nothing about where the field is validated.
func applicabilityInvalid(def, valid any) (any, string) {
	switch valid := valid.(type) {
	case bool:
		return nil, "a boolean has no invalid value of its type"
	case int64:
		pattern, _ := def.(string)
		n, why := probe.InvalidInteger(pattern, valid)
		if why != "" {
			return nil, why
		}
		return n, ""
	case string:
		pattern, _ := def.(string)
		v, why := probe.InvalidString(pattern)
		if why != "" {
			return nil, why
		}
		return v, ""
	case []any:
		list, _ := def.([]any)
		pattern, _ := list[0].(string)
		v, why := probe.InvalidString(pattern)
		if why != "" {
			return nil, "its elements: " + why
		}
		return []any{v}, ""
	}
	return nil, fmt.Sprintf("no invalid value is derived for a %T", valid)
}

// stringValues derives string values: "probe" where the pattern allows it
// or there is none, an enumeration's first alternatives, or samples.
func stringValues(pattern string) ([]string, string) {
	if pattern == "" {
		return []string{"probe", "probe2"}, ""
	}
	if match, readable := probe.Matches(pattern, "probe"); readable && match {
		if again, _ := probe.Matches(pattern, "probe2"); again {
			return []string{"probe", "probe2"}, ""
		}
		return []string{"probe"}, ""
	}
	if alts, ok := probe.Alternatives(pattern); ok {
		return alts[:min(2, len(alts))], ""
	}
	first, err := probe.Sample(pattern, 0)
	if err != nil {
		return nil, err.Error()
	}
	out := []string{first}
	if second, err := probe.Sample(pattern, 1); err == nil && second != first {
		out = append(out, second)
	}
	return out, ""
}

// intValues derives integers: an enumeration's first two alternatives, or
// samples, with one more than the first as the second value when the
// samples agree and the pattern allows it.
func intValues(pattern string) ([]any, string) {
	if pattern == "" {
		return nil, "an integer with no pattern"
	}
	var texts []string
	if alts, ok := probe.Alternatives(pattern); ok {
		texts = alts[:min(2, len(alts))]
	} else {
		first, err := probe.Sample(pattern, 0)
		if err != nil {
			return nil, err.Error()
		}
		texts = []string{first}
		if second, err := probe.Sample(pattern, 1); err == nil && second != first {
			texts = append(texts, second)
		}
	}
	var out []any
	for _, text := range texts {
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil, fmt.Sprintf("the pattern's value %q is not an integer", text)
		}
		out = append(out, n)
	}
	if len(out) == 1 {
		next := out[0].(int64) + 1
		if match, _ := probe.Matches(pattern, strconv.FormatInt(next, 10)); match {
			out = append(out, next)
		}
	}
	return out, ""
}

// create posts body and returns the stored network's id and document, or
// the refusal. A transport failure ends the test.
func (r *applicabilityRun) create(body map[string]any) (id string, stored map[string]any, status int, reply any) {
	reply, status, err := r.s.PostJSON(r.ctx, r.path, body)
	mustTransport(r.t, err)
	if status/100 != 2 {
		return "", nil, status, reply
	}
	id = objectID(firstData(r.t, reply))
	if id == "" {
		return "", nil, status, reply
	}
	return id, fetchNetwork(r.ctx, r.t, r.s, r.site, id), status, reply
}

// settledCreate is create with the stored network read only once it
// settles. The base reads decide what the controller populates, and the
// controller can fill a default in after the create returns. Measured
// 2026-12-06: on a heavily loaded seeded console, the guest branch's
// mdns_enabled was missing from a base read, where every other run had
// found it.
func (r *applicabilityRun) settledCreate(body map[string]any) (id string, stored map[string]any, status int, reply any) {
	id, stored, status, reply = r.create(body)
	if id != "" && stored != nil {
		stored = settledReader(func() map[string]any { return fetchNetwork(r.ctx, r.t, r.s, r.site, id) })()
	}
	return id, stored, status, reply
}

// remove deletes a probe network and reports whether it went. A network
// left behind holds its VLAN, subnet or peer address, and the next create
// would collide with it and read as a refusal of the field.
func (r *applicabilityRun) remove(id string) bool {
	body, status, err := r.s.DeleteJSON(r.ctx, r.path+"/"+id)
	if err != nil || status/100 != 2 {
		r.t.Errorf("cleanup of networkconf %s failed (HTTP %d, %v): %s", id, status, err, jsonText(body))
		return false
	}
	return true
}

// budgetLeft is how long the run may keep creating before it has to stop
// and record what it has.
func (r *applicabilityRun) budgetLeft() time.Duration {
	deadline, ok := r.ctx.Deadline()
	if !ok {
		return time.Hour
	}
	return time.Until(deadline) - 2*time.Minute
}

// branch measures one branch. A branch whose base body is refused, whose
// base is stored under another branch, or that runs out of budget is left
// out of the sweep, and the reason logged.
func (r *applicabilityRun) branch(b applicabilityBranch) {
	t := r.t
	key := createBranchKey(b.selector)
	r.sweep.Owned = append(r.sweep.Owned, key)
	unmeasured := func(why string) {
		t.Logf("LOUD: branch %s is unmeasured: %s", key, why)
		r.summary = append(r.summary, fmt.Sprintf("%s: unmeasured (%s)", key, why))
	}
	if b.unbuildable != "" {
		unmeasured(b.unbuildable)
		return
	}

	// The base: the first body the controller stores on this branch, twice,
	// so a field that differs between identical creates is known volatile.
	var base func() map[string]any
	var baseline [2]map[string]any
	var refusals []string
	for _, candidate := range b.bases {
		id, stored, status, reply := r.settledCreate(candidate())
		if id == "" || stored == nil {
			why := verdict(status, reply)
			if status/100 == 2 {
				why = "accepted, but no stored network to read"
			}
			refusals = append(refusals, why)
			if id != "" && !r.remove(id) {
				unmeasured("a base network could not be removed")
				return
			}
			continue
		}
		if !r.remove(id) {
			unmeasured("a base network could not be removed")
			return
		}
		base, baseline[0] = candidate, stored
		break
	}
	if base == nil {
		unmeasured("every base body was refused: " + strings.Join(refusals, "; "))
		return
	}
	for f, want := range b.selector {
		if got := fmt.Sprint(baseline[0][f]); got != want {
			unmeasured(fmt.Sprintf("the base body was stored with %s=%s, not %s", f, got, want))
			return
		}
	}
	id, stored, status, reply := r.settledCreate(base())
	if id == "" || stored == nil {
		unmeasured("the base body was stored once and then refused: " + verdict(status, reply))
		return
	}
	baseline[1] = stored
	if !r.remove(id) {
		unmeasured("a base network could not be removed")
		return
	}
	volatile := map[string]bool{}
	for f := range baseline[0] {
		if !jsonEqual(baseline[0][f], baseline[1][f]) {
			volatile[f] = true
		}
	}
	for f := range baseline[1] {
		if _, ok := baseline[0][f]; !ok {
			volatile[f] = true
		}
	}
	var diffs []string
	for _, f := range slices.Sorted(maps.Keys(volatile)) {
		// Every create gets its own ids, so these always differ.
		if f == "_id" || f == "external_id" {
			continue
		}
		diffs = append(diffs, fmt.Sprintf("%s (%s vs %s)", f, jsonText(baseline[0][f]), jsonText(baseline[1][f])))
	}
	if len(diffs) > 0 {
		t.Logf("branch %s: the two base reads disagree on %s", key, strings.Join(diffs, ", "))
	}

	skip := map[string]bool{}
	for f := range base() {
		skip[f] = true
	}
	for f := range b.selector {
		skip[f] = true
	}
	// What the controller filled in on its own: the base reads agree on it,
	// it is not blank, and the base body did not send it.
	populates := behavior.ControllerPopulated(baseline, skip)

	results := map[string]behavior.FieldApplicability{}
	outcomes := map[string]string{}
	var storedFields, strippedFields, readOnly, readOnlyUnmeasured, inClear, notInClear []string
	var validated, notValidated []string
	refusedBy := map[string][]string{}
	var skipped []string
	unmeasuredField := func(wire, why string) {
		skipped = append(skipped, wire+" ("+why+")")
		outcomes[wire] = behavior.OutcomeUnmeasured(why)
	}
	started := time.Now()
	creates := 0
	for _, c := range r.candidates {
		if skip[c.wire] {
			continue
		}
		if c.unmeasured != "" {
			// Logged once for every branch by newApplicabilityRun.
			outcomes[c.wire] = behavior.OutcomeUnmeasured(c.unmeasured)
			continue
		}
		if r.budgetLeft() <= 0 {
			unmeasured(fmt.Sprintf("the work budget ran out after %d candidates in %s", creates, time.Since(started).Round(time.Second)))
			return
		}
		values := slices.Clone(c.values)
		if old, ok := baseline[0][c.wire]; ok && jsonEqual(values[0], old) {
			if len(values) < 2 {
				unmeasuredField(c.wire, "its only derived value is the branch's default")
				continue
			}
			values[0], values[1] = values[1], values[0]
		}
		body := base()
		body[c.wire] = values[0]
		creates++
		id, stored, status, reply := r.create(body)
		if status/100 != 2 {
			if marker := prereqErrorMarker(reply); marker != "" {
				unmeasuredField(c.wire, "the scaffolding was refused: "+marker)
				continue
			}
			code := verdict(status, reply)
			refusedBy[code] = append(refusedBy[code], c.wire)
			results[c.wire] = behavior.FieldApplicability{Refused: true}
			outcomes[c.wire] = refusalOutcome(status, reply, values[0], r.sensitive[c.wire])
			continue
		}
		if id == "" || stored == nil {
			unmeasuredField(c.wire, "accepted, but no stored network to read")
			if id != "" && !r.remove(id) {
				unmeasured("a probe network could not be removed")
				return
			}
			continue
		}

		got, present := stored[c.wire]
		old, inBase := baseline[0][c.wire]
		var a behavior.FieldApplicability
		switch {
		case present && jsonEqual(got, values[0]):
			a.Stored = true
		case volatile[c.wire]:
			unmeasuredField(c.wire, "differs between identical creates and came back as neither")
			if !r.remove(id) {
				unmeasured("a probe network could not be removed")
				return
			}
			continue
		case present && (!inBase || !jsonEqual(got, old)):
			a.Stored = true // rewritten, but it moved off the base's value
		}
		if a.Stored {
			storedFields = append(storedFields, c.wire)
			outcomes[c.wire] = behavior.OutcomeStored
			switch {
			case len(values) < 2 || jsonEqual(values[1], got):
				readOnlyUnmeasured = append(readOnlyUnmeasured, c.wire+" (no second value)")
			default:
				var why string
				a.ReadOnly, why = r.readOnly(id, stored, c.wire, values[1], got)
				switch {
				case a.ReadOnly == nil:
					readOnlyUnmeasured = append(readOnlyUnmeasured, c.wire+" ("+why+")")
				case *a.ReadOnly:
					readOnly = append(readOnly, c.wire)
				}
			}
			if r.sensitive[c.wire] {
				verbatim := jsonEqual(got, values[0])
				a.InClear = &verbatim
				if verbatim {
					inClear = append(inClear, c.wire)
				} else {
					notInClear = append(notInClear, c.wire+" ("+secretShape(got, present)+")")
				}
			}
		} else {
			strippedFields = append(strippedFields, c.wire)
			outcomes[c.wire] = behavior.OutcomeStripped
		}
		results[c.wire] = a
		if !r.remove(id) {
			unmeasured("a probe network could not be removed")
			return
		}
		if a.Stored {
			outcome, ok := r.invalidTry(base, c)
			if !ok {
				unmeasured("a probe network could not be removed")
				return
			}
			outcomes[c.wire+behavior.InvalidSuffix] = outcome
			switch {
			case strings.HasPrefix(outcome, "refused"):
				validated = append(validated, c.wire)
			case outcome == behavior.OutcomeStored || outcome == behavior.OutcomeNotAsSent:
				notValidated = append(notValidated, c.wire)
			}
		}
	}
	r.sweep.Measured[key] = results
	r.sweep.Populates[key] = populates
	r.sweep.Outcomes[key] = outcomes
	r.sweep.Bodies[key] = slices.Sorted(maps.Keys(skip))

	elapsed := time.Since(started)
	var refusedLines []string
	for _, code := range slices.Sorted(maps.Keys(refusedBy)) {
		refusedLines = append(refusedLines, fmt.Sprintf("%s: %s", code, strings.Join(refusedBy[code], " ")))
	}
	t.Logf("branch %s: %d creates in %s (%.1fs each)", key, creates, elapsed.Round(time.Second),
		elapsed.Seconds()/float64(max(creates, 1)))
	t.Logf("branch %s STORED %d: %s", key, len(storedFields), strings.Join(storedFields, " "))
	t.Logf("branch %s STRIPPED %d: %s", key, len(strippedFields), strings.Join(strippedFields, " "))
	t.Logf("branch %s POPULATES %d: %s", key, len(populates), strings.Join(populates, " "))
	t.Logf("branch %s REFUSED %d: %s", key, len(results)-len(storedFields)-len(strippedFields), strings.Join(refusedLines, "; "))
	t.Logf("branch %s UNMEASURED %d: %s", key, len(skipped), strings.Join(skipped, "; "))
	t.Logf("branch %s READ-ONLY: %s; second write unmeasured: %s", key,
		strings.Join(readOnly, " "), strings.Join(readOnlyUnmeasured, "; "))
	t.Logf("branch %s SECRETS IN CLEAR: %s; NOT IN CLEAR: %s", key,
		strings.Join(inClear, " "), strings.Join(notInClear, "; "))
	t.Logf("branch %s VALIDATED %d: %s; INVALID ACCEPTED %d: %s", key,
		len(validated), strings.Join(validated, " "), len(notValidated), strings.Join(notValidated, " "))
	r.summary = append(r.summary, fmt.Sprintf("%s: %d stored, %d stripped, %d refused, %d unmeasured",
		key, len(storedFields), len(strippedFields), len(results)-len(storedFields)-len(strippedFields), len(skipped)))
}

// invalidTry creates the base body with c at a value its pattern refuses
// and returns the FieldOutcomes entry for it. ok is false only when an
// accepted network could not be removed, which ends the branch.
func (r *applicabilityRun) invalidTry(base func() map[string]any, c applicabilityCandidate) (outcome string, ok bool) {
	if c.noInvalid != "" {
		return behavior.OutcomeSkipped(c.noInvalid), true
	}
	body := base()
	body[c.wire] = c.invalid
	id, stored, status, reply := r.create(body)
	if status/100 != 2 {
		if marker := prereqErrorMarker(reply); marker != "" {
			return behavior.OutcomeSkipped("the scaffolding was refused: " + marker), true
		}
		return refusalOutcome(status, reply, c.invalid, r.sensitive[c.wire]), true
	}
	if id == "" || stored == nil {
		if id != "" && !r.remove(id) {
			return "", false
		}
		return behavior.OutcomeSkipped("accepted, but no stored network to read"), true
	}
	if !r.remove(id) {
		return "", false
	}
	if got, present := stored[c.wire]; present && jsonEqual(got, c.invalid) {
		return behavior.OutcomeStored, true
	}
	return behavior.OutcomeNotAsSent, true
}

// refusalOutcome spells a refused create for FieldOutcomes, with the
// controller's code as verdict reads it.
func refusalOutcome(status int, reply, sent any, secret bool) string {
	code := strings.TrimSpace(strings.TrimPrefix(verdict(status, reply), fmt.Sprintf("rejected %d", status)))
	return behavior.OutcomeRefused(status, code, sent, secret)
}

// readOnly writes alt to a stored field and reads it back: true when the
// stored value did not move, false when it did, nil with the reason when
// the write was refused or the read failed, which measures nothing.
func (r *applicabilityRun) readOnly(id string, stored map[string]any, wire string, alt, was any) (*bool, string) {
	body := clone(stored)
	body[wire] = alt
	reply, status, err := r.s.PutJSON(r.ctx, r.path+"/"+id, body)
	mustTransport(r.t, err)
	if status/100 != 2 {
		return nil, "the update was " + verdict(status, reply)
	}
	after := fetchNetwork(r.ctx, r.t, r.s, r.site, id)
	if after == nil {
		return nil, "the updated network could not be read"
	}
	unchanged := jsonEqual(after[wire], was)
	return &unchanged, ""
}

// secretShape describes a secret's read without its value.
func secretShape(v any, present bool) string {
	switch s := v.(type) {
	case nil:
		if present {
			return "null"
		}
		return "absent"
	case string:
		return fmt.Sprintf("a different string of length %d", len(s))
	}
	return fmt.Sprintf("a %T", v)
}

// finish records the sweep under BEHAVIOR_WRITE, or compares it with the
// artifact of the release running: a branch the artifact has never seen is
// UNPINNED, and any difference re-recording would make is drift.
func (r *applicabilityRun) finish(probeName string) {
	t := r.t
	for _, line := range r.summary {
		t.Logf("%s [%s, Network %s] %s", probeName, lane(), r.running, line)
	}
	if behaviorWriteRequested() {
		mergeBehaviorArtifact(t, r.root, r.running, func(a *behavior.Artifact) {
			if a.Writes == nil {
				a.Writes = map[string]behavior.WriteContract{}
			}
			merged := behavior.MergeApplicability(a.Writes["Network"], r.sweep)
			// Every candidate is tried on every branch, so a field with no
			// outcome must be one the branch's own body sent. Anything else
			// went unrecorded, and is not written as a fact.
			if gaps := behavior.UnexplainedGaps(merged); len(gaps) > 0 {
				t.Fatalf("applicability left fields unrecorded on a branch whose body did not send them: %s",
					strings.Join(gaps, "; "))
			}
			a.Writes["Network"] = merged
		})
		return
	}
	art, _, err := behavior.Load(r.root)
	if err != nil {
		t.Fatalf("load %s: %v", behavior.Active(), err)
	}
	recorded := art.Writes["Network"]
	pinned := false
	for key := range r.sweep.Measured {
		if slices.Contains(recorded.Branches, key) {
			pinned = true
		}
	}
	if !pinned && len(r.sweep.Measured) > 0 {
		t.Errorf("UNPINNED %s on lane %s (Network %s): %s records none of the branches measured; "+
			"record with BEHAVIOR_WRITE=1", probeName, lane(), r.running, behavior.Active())
		return
	}
	for _, line := range behavior.ApplicabilityDrift(recorded, r.sweep) {
		t.Errorf("%s on lane %s drifted from %s: %s", probeName, lane(), behavior.Active(), line)
	}
}

// applicabilityBase turns a seed into a base body builder.
func applicabilityBase(seed map[string]any) func() map[string]any {
	return func() map[string]any { return clone(seed) }
}

// createBranchSeed returns the networkCreateBranches seed for selector.
func createBranchSeed(t *testing.T, branches []createBranch, selector map[string]string) map[string]any {
	t.Helper()
	for _, b := range branches {
		if maps.Equal(b.selector, selector) {
			return b.seed
		}
	}
	t.Fatalf("networkCreateBranches has no branch %s", createBranchKey(selector))
	return nil
}

// The sweeps below take at most two branches each. A branch costs about
// 250 creates with a read and a delete each, and for every field it stores
// a PUT and read for the read-only check and one more create, read and
// delete for the invalid value: up to about twice the work of the first
// two kinds alone. So each branch is budgeted 30m of work, and no test more
// than 60m, which with the 36m UniFi OS boot and the 5m margin fits the
// applicability legs' 105m -timeout.

// TestIntegrationApplicabilityNetworkWireGuardClient measures the WireGuard
// client in manual and in file mode.
//
// File mode takes the tunnel from a configuration file. The probe tries it
// with no file, then with a configuration as plain text and as base64, and
// leaves the branch unmeasured if the controller wants an upload instead.
func TestIntegrationApplicabilityNetworkWireGuardClient(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 60*time.Minute)
	run := newApplicabilityRun(ctx, t, s, c.Site)

	// A key of its own: the public key the controller derives from it
	// would otherwise differ between creates and read as a stored field.
	clientKey := randomWireGuardKey(t)
	manual := createBranchSeed(t, networkCreateBranches("", staticWANInfo{}),
		map[string]string{"purpose": PurposeVPNClient, "vpn_type": "wireguard-client"})
	manual = clone(manual)
	manual["x_wireguard_private_key"] = clientKey
	run.branch(applicabilityBranch{
		selector: map[string]string{
			"purpose": PurposeVPNClient, "vpn_type": "wireguard-client", "wireguard_client_mode": "manual",
		},
		bases: []func() map[string]any{applicabilityBase(manual)},
	})

	config := strings.Join([]string{
		"[Interface]",
		"PrivateKey = " + clientKey,
		"Address = 10.198.1.2/32",
		"DNS = 1.1.1.1",
		"",
		"[Peer]",
		"PublicKey = " + manual["wireguard_client_peer_public_key"].(string),
		"Endpoint = 203.0.113.21:51820",
		"AllowedIPs = 0.0.0.0/0",
		"",
	}, "\n")
	file := map[string]any{
		"name": "x", "purpose": PurposeVPNClient, "enabled": true,
		"vpn_type": "wireguard-client", "wireguard_client_mode": "file",
	}
	withFile := func(content string) func() map[string]any {
		return func() map[string]any {
			body := clone(file)
			body["wireguard_client_configuration_file"] = content
			body["wireguard_client_configuration_filename"] = "probe.conf"
			return body
		}
	}
	run.branch(applicabilityBranch{
		selector: map[string]string{
			"purpose": PurposeVPNClient, "vpn_type": "wireguard-client", "wireguard_client_mode": "file",
		},
		bases: []func() map[string]any{
			applicabilityBase(file),
			withFile(config),
			withFile(base64.StdEncoding.EncodeToString([]byte(config))),
		},
	})

	run.finish("ApplicabilityNetworkWireGuardClient")
}

// TestIntegrationApplicabilityNetworkWireGuardServer measures the WireGuard
// server, from the base body the WireGuardPeer probes create their server
// with.
func TestIntegrationApplicabilityNetworkWireGuardServer(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 30*time.Minute)
	run := newApplicabilityRun(ctx, t, s, c.Site)
	run.branch(applicabilityBranch{
		selector: map[string]string{"purpose": PurposeUserVPN, "vpn_type": "wireguard-server"},
		bases: []func() map[string]any{applicabilityBase(map[string]any{
			"name": "x", "purpose": PurposeUserVPN, "enabled": true,
			"vpn_type": "wireguard-server", "ip_subnet": "10.199.0.1/24", "local_port": 51822,
			"x_wireguard_private_key": randomWireGuardKey(t),
		})},
	})
	run.finish("ApplicabilityNetworkWireGuardServer")
}

// TestIntegrationApplicabilityNetworkLAN measures the corporate and guest
// branches, from the bases the network write-contract probe creates them
// with.
func TestIntegrationApplicabilityNetworkLAN(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 60*time.Minute)
	run := newApplicabilityRun(ctx, t, s, c.Site)
	seeds := networkCreateBranches("", staticWANInfo{})
	hotspot := hotspotZoneID(ctx, t, s, c.Site)
	for _, purpose := range []string{PurposeCorporate, PurposeGuest} {
		selector := map[string]string{"purpose": purpose}
		seed := clone(createBranchSeed(t, seeds, selector))
		asGuest(seed, hotspot)
		run.branch(applicabilityBranch{selector: selector, bases: []func() map[string]any{applicabilityBase(seed)}})
	}
	run.finish("ApplicabilityNetworkLAN")
}

// TestIntegrationApplicabilityNetworkVLANOnlyAndWAN measures the VLAN-only
// and WAN branches, from the bases the network write-contract probe
// creates them with. The WAN base takes the first free WAN slot.
func TestIntegrationApplicabilityNetworkVLANOnlyAndWAN(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 60*time.Minute)
	run := newApplicabilityRun(ctx, t, s, c.Site)
	seeds := networkCreateBranches("", staticWANInfo{})

	vlan := map[string]string{"purpose": PurposeVLANOnly}
	run.branch(applicabilityBranch{
		selector: vlan,
		bases:    []func() map[string]any{applicabilityBase(createBranchSeed(t, seeds, vlan))},
	})

	wan := applicabilityBranch{selector: map[string]string{"purpose": PurposeWAN}}
	seed := clone(createBranchSeed(t, seeds, wan.selector))
	if slot := freeWANSlot(ctx, t, s, c.Site); slot == "" {
		wan.unbuildable = "the site has no free WAN slot"
	} else {
		seed["wan_networkgroup"] = slot
		wan.bases = []func() map[string]any{applicabilityBase(seed)}
	}
	run.branch(wan)

	run.finish("ApplicabilityNetworkVLANOnlyAndWAN")
}

// TestIntegrationApplicabilityNetworkSiteVPN measures the IPsec
// site-to-site branches, with and without dynamic routing, from the bases
// the network write-contract probe creates them with. Dynamic routing needs
// a static WAN whose address the tunnel can name as its own. The site's
// RADIUS server is on, as it was when these branches shared a test with
// the OpenVPN server, so the conditions they are measured under are the
// same.
func TestIntegrationApplicabilityNetworkSiteVPN(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 60*time.Minute)
	run := newApplicabilityRun(ctx, t, s, c.Site)
	setSiteRadiusEnabled(ctx, t, s, c.Site, true)
	wan, err := ensureStaticWAN(ctx, t, s, c.Site)
	if err != nil {
		t.Fatalf("seed a static WAN for the dynamic-routing branch: %v", err)
	}
	seeds := networkCreateBranches("", wan)
	for _, selector := range []map[string]string{
		{"purpose": PurposeSiteVPN, "vpn_type": "ipsec-vpn"},
		{"ipsec_dynamic_routing": "true", "purpose": PurposeSiteVPN, "vpn_type": "ipsec-vpn"},
	} {
		seed := createBranchSeed(t, seeds, selector)
		run.branch(applicabilityBranch{selector: selector, bases: []func() map[string]any{applicabilityBase(seed)}})
	}
	run.finish("ApplicabilityNetworkSiteVPN")
}

// TestIntegrationApplicabilityNetworkOpenVPN measures the OpenVPN server,
// from the base the network write-contract probe creates it with, which
// needs the site's RADIUS server on.
func TestIntegrationApplicabilityNetworkOpenVPN(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 30*time.Minute)
	run := newApplicabilityRun(ctx, t, s, c.Site)
	setSiteRadiusEnabled(ctx, t, s, c.Site, true)
	selector := map[string]string{"purpose": PurposeUserVPN, "vpn_type": "openvpn-server"}
	seed := createBranchSeed(t, networkCreateBranches(builtinRadiusProfileID(ctx, t, s, c.Site), staticWANInfo{}), selector)
	run.branch(applicabilityBranch{selector: selector, bases: []func() map[string]any{applicabilityBase(seed)}})
	run.finish("ApplicabilityNetworkOpenVPN")
}

// freeWANSlot returns the first wan_networkgroup after WAN no network on
// the site holds, or "".
func freeWANSlot(ctx context.Context, t *testing.T, s *controllertest.Session, site string) string {
	t.Helper()
	nets, err := listNetworks(ctx, s, site)
	if err != nil {
		t.Fatalf("list networkconf: %v", err)
	}
	used := map[string]bool{}
	for _, n := range nets {
		if group, _ := n["wan_networkgroup"].(string); group != "" {
			used[strings.ToUpper(group)] = true
		}
	}
	for _, group := range wanNetworkGroups[1:] {
		if !used[group] {
			return group
		}
	}
	return ""
}

// wireguardKeyField reports whether a networkconf field holds a WireGuard
// key. Their definitions carry no pattern, so the derived value would be
// "probe", but the controller checks the key's form on some branches:
// measured 2026-12-06 on 11.0.104, wireguard_public_key on a WireGuard
// server is refused with api.err.WireguardInvalidKey. That refusal is of the
// value, not the field, and would read as the branch refusing the field.
func wireguardKeyField(wire string) bool {
	return strings.Contains(wire, "wireguard") && strings.HasSuffix(wire, "_key")
}

// wireguardKeyValues are two keys of the form WireGuard uses, 32 bytes in
// standard base64.
func wireguardKeyValues() []any {
	return []any{
		base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x11}, 32)),
		base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, 32)),
	}
}
