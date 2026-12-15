package behavior

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// FieldApplicability is what one candidate field did on one branch of an
// applicability sweep. A field the sweep could not measure on the branch
// (no value derivable, the probe's own scaffolding refused) has no entry.
type FieldApplicability struct {
	// Stored is true when a create on the branch stored the field: the read
	// returned the value written, or a value that differs from what the
	// branch holds without the field.
	Stored bool `json:"stored"`
	// Refused is true when the create carrying the field was refused for a
	// reason other than the probe's scaffolding. Neither flag means the
	// create was accepted and the field dropped.
	Refused bool `json:"refused,omitempty"`
	// ReadOnly is set for a stored field whose second write was measured:
	// true when a write of a different value left it unchanged.
	ReadOnly *bool `json:"read_only,omitempty"`
	// InClear is set for a stored secret: true when the read returned the
	// written value verbatim.
	InClear *bool `json:"in_clear,omitempty"`
}

// ApplicabilitySweep is one probe's measurement of some branches of a
// resource. Several probes can split a resource's branches between them, so
// each says which branches it owns: those it replaces in the artifact,
// whether or not it could measure them this time.
type ApplicabilitySweep struct {
	// Owned lists every branch key the probe tries.
	Owned []string
	// Measured holds, per branch the probe measured (its base body was
	// stored), the outcome of each candidate field.
	Measured map[string]map[string]FieldApplicability
	// Populates holds, per branch in Measured, the fields the controller
	// filled in on the base body (see ControllerPopulated).
	Populates map[string][]string
	// Outcomes holds, per branch in Measured, each candidate field's
	// outcome as WriteContract.FieldOutcomes spells it, including the
	// fields the branch could not measure.
	Outcomes map[string]map[string]string
	// Bodies holds, per branch in Measured, the wire fields its base create
	// sent (see WriteContract.BranchBodies).
	Bodies map[string][]string
}

// verdict folds a per-branch flag over the branches that stored the field:
// "in" when every one of them measured it true, "out" when any measured it
// false or could not measure it, "" when none stored it.
func (s ApplicabilitySweep) verdict(field string, flag func(FieldApplicability) *bool) string {
	stored := false
	for _, fields := range s.Measured {
		a, ok := fields[field]
		if !ok || !a.Stored {
			continue
		}
		stored = true
		if v := flag(a); v == nil || !*v {
			return "out"
		}
	}
	if stored {
		return "in"
	}
	return ""
}

// MergeApplicability returns w with the sweep's branches replacing the ones
// it owns, keeping what other probes recorded for theirs. AppliesWhen and
// ValidatedOn are then derived from the merged FieldOutcomes (see
// DeriveAppliesWhen), so they never depend on which probe recorded first.
//
// ReadOnly and SecretInClear hold a field only when every branch that
// stores it measured it so. A sweep that measured otherwise removes it. A
// sweep that measured it so adds it when no other branch stores it, or
// keeps it when it was already listed, which means the other branches
// agreed. When the artifact cannot say whether another branch stores it
// (the field is unmeasured there, or in its base body, where the flag was
// never tried), only an existing entry keeps it.
func MergeApplicability(w WriteContract, s ApplicabilitySweep) WriteContract {
	owned := map[string]bool{}
	for _, b := range s.Owned {
		owned[b] = true
	}
	var other []string
	for _, b := range w.Branches {
		if !owned[b] {
			other = append(other, b)
		}
	}

	measured := slices.Sorted(maps.Keys(s.Measured))
	branches := slices.Sorted(slices.Values(append(slices.Clone(other), measured...)))
	branches = slices.Compact(branches)

	// storedNowhereElse reports whether every branch outside the sweep
	// measured f as a candidate and none stored it.
	storedNowhereElse := func(f string) bool {
		for _, b := range other {
			o, ok := w.FieldOutcomes[b][f]
			if !ok || o == OutcomeStored || strings.HasPrefix(o, outcomeUnmeasuredPrefix) {
				return false
			}
		}
		return true
	}
	fold := func(old []string, flag func(FieldApplicability) *bool) []string {
		set := map[string]bool{}
		for _, f := range old {
			set[f] = true
		}
		fields := map[string]bool{}
		for _, byField := range s.Measured {
			for f := range byField {
				fields[f] = true
			}
		}
		for f := range set {
			fields[f] = true
		}
		for f := range fields {
			switch s.verdict(f, flag) {
			case "out":
				delete(set, f)
			case "in":
				if !set[f] && storedNowhereElse(f) {
					set[f] = true
				}
			default:
				// This sweep no longer stores it. An entry it made alone
				// goes; one another branch backs stays.
				if storedNowhereElse(f) {
					delete(set, f)
				}
			}
		}
		if len(set) == 0 {
			return nil
		}
		return slices.Sorted(maps.Keys(set))
	}

	w.Branches = branches
	if len(branches) == 0 {
		w.Branches = nil
	}
	w.ReadOnly = fold(w.ReadOnly, func(a FieldApplicability) *bool { return a.ReadOnly })
	w.SecretInClear = fold(w.SecretInClear, func(a FieldApplicability) *bool { return a.InClear })

	// The per-branch facts need no agreement between probes: each branch
	// has one owner, which replaces its entries outright.
	populates := map[string][]string{}
	outcomes := map[string]map[string]string{}
	for _, b := range other {
		if list, ok := w.ControllerPopulates[b]; ok {
			populates[b] = list
		}
		if o, ok := w.FieldOutcomes[b]; ok {
			outcomes[b] = o
		}
	}
	for _, b := range measured {
		populates[b] = slices.Sorted(slices.Values(s.Populates[b]))
		if populates[b] == nil {
			populates[b] = []string{}
		}
		if len(s.Outcomes[b]) > 0 {
			outcomes[b] = maps.Clone(s.Outcomes[b])
		}
	}
	w.ControllerPopulates = populates
	if len(populates) == 0 {
		w.ControllerPopulates = nil
	}
	w.FieldOutcomes = outcomes
	if len(outcomes) == 0 {
		w.FieldOutcomes = nil
	}
	bodies := map[string][]string{}
	for _, b := range branches {
		if body, ok := w.BranchBodies[b]; ok {
			bodies[b] = body
		}
	}
	for _, b := range measured {
		if body, ok := s.Bodies[b]; ok {
			bodies[b] = slices.Sorted(slices.Values(body))
		}
	}
	w.BranchBodies = bodies
	if len(bodies) == 0 {
		w.BranchBodies = nil
	}
	w.AppliesWhen = DeriveAppliesWhen(w.Branches, w.FieldOutcomes, w.BranchBodies)
	w.ValidatedOn = validatedOn(outcomes)
	return w
}

// Rederive returns w with AppliesWhen and ValidatedOn drawn again from its
// Branches and FieldOutcomes, the way MergeApplicability draws them. A
// contract with no FieldOutcomes was not recorded by a sweep and is
// returned as it is. cmd/rederive-applicability runs it over the recorded
// artifacts when the derivation changes, so they need no live run.
func Rederive(w WriteContract) WriteContract {
	if len(w.FieldOutcomes) == 0 {
		return w
	}
	w.AppliesWhen = DeriveAppliesWhen(w.Branches, w.FieldOutcomes, w.BranchBodies)
	w.ValidatedOn = validatedOn(w.FieldOutcomes)
	return w
}

// DeriveAppliesWhen gives, per field, the branches that store it: those
// where the field's outcome is "stored", and those whose base body sent it.
// A branch is listed in branches only because its base create was stored,
// so every field the base body sent is stored there too.
//
// The base body is read from the outcomes themselves. A sweep tries every
// candidate on every branch it measures and records an outcome for each,
// except the fields of the branch's base body and key, which it does not
// try. So a field that has an outcome on some branch but none on branch b
// was sent by b's base body (a key field is sent there too, and its value
// was checked when the base was stored). That is the base body the probe
// actually used, including one picked at run time from several (the
// WireGuard file-mode bodies) or extended for the site (a guest network's
// hotspot zone), which no fixed definition could say.
//
// A branch whose base body was recorded (bodies) is not left to that
// inference: a field with no outcome there counts as stored only when the
// recorded body sent it. A gap the body does not explain is not listed, and
// UnexplainedGaps names it. A branch recorded before bodies were kept falls
// back to the inference.
//
// A field is present when some branch stores it or stripped it. An empty
// list means it was tried and stored nowhere. A field every branch refused
// or could not measure is absent: a value every branch refuses says more
// about the value the probe derived than about where the field applies.
// A field no branch tried (one every base body sends, like name) is absent
// too, since nothing distinguishes the branches for it. A branch with no
// recorded outcomes says nothing about any field.
func DeriveAppliesWhen(branches []string, outcomes map[string]map[string]string, bodies map[string][]string) map[string][]string {
	fields := map[string]bool{}
	for _, b := range branches {
		for key := range outcomes[b] {
			if !strings.HasSuffix(key, InvalidSuffix) {
				fields[key] = true
			}
		}
	}
	out := map[string][]string{}
	for f := range fields {
		list, measured := []string{}, false
		for _, b := range branches {
			byField := outcomes[b]
			if len(byField) == 0 {
				continue
			}
			outcome, candidate := byField[f]
			if body, recorded := bodies[b]; !candidate && recorded && !slices.Contains(body, f) {
				continue
			}
			switch {
			case !candidate, outcome == OutcomeStored:
				list = append(list, b)
				measured = true
			case outcome == OutcomeStripped:
				measured = true
			}
		}
		if measured {
			slices.Sort(list)
			out[f] = list
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// UnexplainedGaps lists, as "branch: field", every field with an outcome on
// some branch but none on a branch whose recorded base body did not send it.
// The sweep tries every candidate on every branch it measures, so such a gap
// means a candidate went unrecorded, and AppliesWhen cannot say whether the
// branch stores it. Branches recorded without a body are not checked.
func UnexplainedGaps(w WriteContract) []string {
	fields := map[string]bool{}
	for _, b := range w.Branches {
		for key := range w.FieldOutcomes[b] {
			if !strings.HasSuffix(key, InvalidSuffix) {
				fields[key] = true
			}
		}
	}
	var gaps []string
	for _, b := range w.Branches {
		body, recorded := w.BranchBodies[b]
		if !recorded || len(w.FieldOutcomes[b]) == 0 {
			continue
		}
		for _, f := range slices.Sorted(maps.Keys(fields)) {
			if _, ok := w.FieldOutcomes[b][f]; !ok && !slices.Contains(body, f) {
				gaps = append(gaps, b+": "+f)
			}
		}
	}
	return gaps
}

// validatedOn derives ValidatedOn from FieldOutcomes: per field with an
// invalid-value try that measured something on some branch, the branches
// that refused it.
func validatedOn(outcomes map[string]map[string]string) map[string][]string {
	out := map[string][]string{}
	for b, byKey := range outcomes {
		for key, outcome := range byKey {
			field, ok := strings.CutSuffix(key, InvalidSuffix)
			if !ok || strings.HasPrefix(outcome, outcomeSkippedPrefix) {
				continue
			}
			if out[field] == nil {
				out[field] = []string{}
			}
			if strings.HasPrefix(outcome, outcomeRefusedPrefix) {
				out[field] = append(out[field], b)
			}
		}
	}
	for f := range out {
		slices.Sort(out[f])
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ApplicabilityDrift lists how re-recording s would change w's
// applicability fields, one line per difference, empty when w already says
// what s measured.
func ApplicabilityDrift(w WriteContract, s ApplicabilitySweep) []string {
	merged := MergeApplicability(w, s)
	var out []string
	if !slices.Equal(w.Branches, merged.Branches) {
		out = append(out, fmt.Sprintf("branches: recorded %q, measured %q", w.Branches, merged.Branches))
	}
	fields := map[string]bool{}
	for f := range w.AppliesWhen {
		fields[f] = true
	}
	for f := range merged.AppliesWhen {
		fields[f] = true
	}
	for _, f := range slices.Sorted(maps.Keys(fields)) {
		was, wasOK := w.AppliesWhen[f]
		now, nowOK := merged.AppliesWhen[f]
		switch {
		case wasOK && !nowOK:
			out = append(out, fmt.Sprintf("applies_when %s: recorded %q, now unmeasured", f, was))
		case !wasOK && nowOK:
			out = append(out, fmt.Sprintf("applies_when %s: unrecorded, measured %q", f, now))
		case !slices.Equal(was, now):
			out = append(out, fmt.Sprintf("applies_when %s: recorded %q, measured %q", f, was, now))
		}
	}
	if !slices.Equal(w.ReadOnly, merged.ReadOnly) {
		out = append(out, fmt.Sprintf("read_only: recorded %q, measured %q", w.ReadOnly, merged.ReadOnly))
	}
	if !slices.Equal(w.SecretInClear, merged.SecretInClear) {
		out = append(out, fmt.Sprintf("secret_in_clear: recorded %q, measured %q", w.SecretInClear, merged.SecretInClear))
	}
	for _, f := range unionKeys(w.ValidatedOn, merged.ValidatedOn) {
		was, wasOK := w.ValidatedOn[f]
		now, nowOK := merged.ValidatedOn[f]
		switch {
		case wasOK && !nowOK:
			out = append(out, fmt.Sprintf("validated_on %s: recorded %q, now untried", f, was))
		case !wasOK && nowOK:
			out = append(out, fmt.Sprintf("validated_on %s: unrecorded, measured %q", f, now))
		case !slices.Equal(was, now):
			out = append(out, fmt.Sprintf("validated_on %s: recorded %q, measured %q", f, was, now))
		}
	}
	for _, b := range unionKeys(w.ControllerPopulates, merged.ControllerPopulates) {
		was, wasOK := w.ControllerPopulates[b]
		now, nowOK := merged.ControllerPopulates[b]
		switch {
		case wasOK && !nowOK:
			out = append(out, fmt.Sprintf("controller_populates %s: recorded %q, now unmeasured", b, was))
		case !wasOK && nowOK:
			out = append(out, fmt.Sprintf("controller_populates %s: unrecorded, measured %q", b, now))
		case !slices.Equal(was, now):
			out = append(out, fmt.Sprintf("controller_populates %s: recorded %q, measured %q", b, was, now))
		}
	}
	for _, b := range unionKeys(w.FieldOutcomes, merged.FieldOutcomes) {
		was, wasOK := w.FieldOutcomes[b]
		now, nowOK := merged.FieldOutcomes[b]
		// A whole branch appearing or going is one line, not one per field.
		switch {
		case wasOK && !nowOK:
			out = append(out, fmt.Sprintf("field_outcomes %s: recorded %d fields, now unmeasured", b, len(was)))
			continue
		case !wasOK && nowOK:
			out = append(out, fmt.Sprintf("field_outcomes %s: unrecorded, measured %d fields", b, len(now)))
			continue
		}
		for _, f := range unionKeys(was, now) {
			before, beforeOK := was[f]
			after, afterOK := now[f]
			switch {
			case beforeOK && !afterOK:
				out = append(out, fmt.Sprintf("field_outcomes %s %s: recorded %q, now not a candidate", b, f, before))
			case !beforeOK && afterOK:
				out = append(out, fmt.Sprintf("field_outcomes %s %s: unrecorded, measured %q", b, f, after))
			case before != after:
				out = append(out, fmt.Sprintf("field_outcomes %s %s: recorded %q, measured %q", b, f, before, after))
			}
		}
	}
	return out
}

// unionKeys returns the keys of a and b, sorted.
func unionKeys[V any](a, b map[string]V) []string {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	return slices.Sorted(maps.Keys(keys))
}

// The outcomes FieldOutcomes records for a field that was not refused.
const (
	OutcomeStored   = "stored"
	OutcomeStripped = "stripped"
	// OutcomeNotAsSent is an invalid value the controller accepted and
	// read back as something else.
	OutcomeNotAsSent = "accepted, not stored as sent"
)

// InvalidSuffix turns a field name into its FieldOutcomes key for the try
// of an invalid value ("vlan" + InvalidSuffix).
const InvalidSuffix = " invalid"

const (
	outcomeRefusedPrefix    = "refused "
	outcomeSkippedPrefix    = "skipped: "
	outcomeUnmeasuredPrefix = "unmeasured: "
)

// OutcomeSkipped spells why no invalid value was tried on a branch, or why
// the try measured nothing.
func OutcomeSkipped(reason string) string { return outcomeSkippedPrefix + reason }

// outcomeValueLimit is how many characters of a refused value an outcome
// quotes before cutting it short.
const outcomeValueLimit = 64

// OutcomeRefused spells a refusal for FieldOutcomes: the status and the
// controller's code, then the value sent as JSON, cut short past
// outcomeValueLimit characters. For a secret only the value's length is
// given, so a recorded artifact never carries a credential.
func OutcomeRefused(status int, code string, sent any, secret bool) string {
	head := fmt.Sprintf("%s%d", outcomeRefusedPrefix, status)
	if code != "" {
		head += " " + code
	}
	text := fmt.Sprint(sent)
	if raw, err := json.Marshal(sent); err == nil {
		text = string(raw)
	}
	if s, ok := sent.(string); ok && secret {
		text = s
	}
	n := utf8.RuneCountInString(text)
	if secret {
		return fmt.Sprintf("%s (sent a %d-character value)", head, n)
	}
	if n > outcomeValueLimit {
		text = string([]rune(text)[:outcomeValueLimit]) + "..."
	}
	return fmt.Sprintf("%s (sent %s)", head, text)
}

// OutcomeUnmeasured spells why a candidate measured nothing on a branch.
func OutcomeUnmeasured(reason string) string { return outcomeUnmeasuredPrefix + reason }

// ControllerPopulated lists, sorted, the fields the controller filled in on
// a fresh document: present in both reads of two identical creates with
// the same non-blank value, and not among sent (the base body and the
// branch key). A field the two reads disagree on is volatile, a value the
// controller generates per document, and is left out.
func ControllerPopulated(reads [2]map[string]any, sent map[string]bool) []string {
	out := []string{}
	for f, v := range reads[0] {
		if sent[f] || envelopeKeys[f] || isBlank(v) {
			continue
		}
		if again, ok := reads[1][f]; !ok || !reflect.DeepEqual(v, again) {
			continue
		}
		out = append(out, f)
	}
	slices.Sort(out)
	return out
}

// envelopeKeys are the document envelope every networkconf object carries:
// its id, its site, and the controller's hidden and no-edit flags. The
// controller fills them in on every branch, so they say nothing about what
// a kind of network is given.
var envelopeKeys = map[string]bool{
	"_id": true, "site_id": true,
	"attr_hidden": true, "attr_hidden_id": true, "attr_no_delete": true, "attr_no_edit": true,
}

// isBlank reports whether a decoded JSON value carries nothing: null, "",
// false, zero, an empty list or an empty object.
func isBlank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case json.Number:
		f, err := x.Float64()
		return err == nil && f == 0
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map:
		return rv.Len() == 0
	}
	return rv.IsZero()
}
