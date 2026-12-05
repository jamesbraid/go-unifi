package behavior

import (
	"fmt"
	"maps"
	"slices"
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
}

// sweepFields is the set of fields the sweep measured on every branch it
// measured, leaving out a field refused on all of them: a value every
// branch refuses says more about the value the probe derived than about
// where the field applies, so it is treated as unmeasured.
func (s ApplicabilitySweep) sweepFields() map[string]bool {
	if len(s.Measured) == 0 {
		return nil
	}
	count, refused := map[string]int{}, map[string]int{}
	for _, fields := range s.Measured {
		for f, a := range fields {
			count[f]++
			if a.Refused {
				refused[f]++
			}
		}
	}
	out := map[string]bool{}
	for f, n := range count {
		if n == len(s.Measured) && refused[f] < n {
			out[f] = true
		}
	}
	return out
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
// it owns, keeping what other probes recorded for theirs.
//
// A field stays in AppliesWhen only while it is measured on every branch
// listed: so it needs an entry from the other probes (or there are none)
// and a measurement on every branch this sweep measured.
//
// ReadOnly and SecretInClear hold a field only when every branch that
// stores it measured it so. A sweep that measured otherwise removes it. A
// sweep that measured it so adds it when no other branch stores it, or
// keeps it when it was already listed, which means the other branches
// agreed. When the artifact cannot say whether another branch stores it
// (the field is unmeasured there), only an existing entry keeps it.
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
	isOther := func(b string) bool { return slices.Contains(other, b) }

	measured := slices.Sorted(maps.Keys(s.Measured))
	branches := slices.Sorted(slices.Values(append(slices.Clone(other), measured...)))
	branches = slices.Compact(branches)

	mine := s.sweepFields()
	applies := map[string][]string{}
	candidates := map[string]bool{}
	for f := range w.AppliesWhen {
		candidates[f] = true
	}
	for f := range mine {
		candidates[f] = true
	}
	for f := range candidates {
		_, recorded := w.AppliesWhen[f]
		if len(other) > 0 && !recorded {
			continue
		}
		if len(measured) > 0 && !mine[f] {
			continue
		}
		if len(branches) == 0 {
			continue
		}
		list := []string{}
		for _, b := range w.AppliesWhen[f] {
			if isOther(b) {
				list = append(list, b)
			}
		}
		for _, b := range measured {
			if s.Measured[b][f].Stored {
				list = append(list, b)
			}
		}
		slices.Sort(list)
		applies[f] = list
	}

	// storedElsewhere answers whether a branch outside the sweep stores f:
	// "yes", "no", or "unknown" when f is unmeasured there.
	storedElsewhere := func(f string) string {
		if len(other) == 0 {
			return "no"
		}
		list, recorded := w.AppliesWhen[f]
		if !recorded {
			return "unknown"
		}
		if slices.ContainsFunc(list, isOther) {
			return "yes"
		}
		return "no"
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
				if !set[f] && storedElsewhere(f) == "no" {
					set[f] = true
				}
			default:
				// This sweep no longer stores it. An entry it made alone
				// goes; one another branch backs stays.
				if storedElsewhere(f) == "no" {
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
	w.AppliesWhen = applies
	if len(applies) == 0 {
		w.AppliesWhen = nil
	}
	w.ReadOnly = fold(w.ReadOnly, func(a FieldApplicability) *bool { return a.ReadOnly })
	w.SecretInClear = fold(w.SecretInClear, func(a FieldApplicability) *bool { return a.InClear })
	return w
}

// ApplicabilityDrift lists how re-recording s would change w's four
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
	return out
}
