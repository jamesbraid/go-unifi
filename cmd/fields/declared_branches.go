package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A v2 object whose class is polymorphic declares, through Jackson's
// @JsonSubTypes, which properties each subtype carries: ClientInfo's type
// picks a VPN, wired or wireless client, and each side of a FirewallPolicy
// picks its matching fields by matching_target. The capture writes that
// structure beside the definition as fields/v2/<Document>.branches.json --
// discriminator path, then subtype name, then the dotted paths the subtype
// declares -- and here it becomes the same applicability BehaviorFor
// publishes for a measured branch sweep. It is structure the classes
// state, so it needs no probe; nothing in it says what a controller does
// with a field it was sent.
//
// Each subtype becomes one branch key with a single pair,
// "<discriminator path>=<subtype name>" ("source.matching_target=IP"), the
// spelling RequiredOnCreateWhen uses. A field's list names the subtypes
// that declare it. The discriminator itself is left out: it is the key.
// A field no subtype declares (FirewallPolicy's action, or anything outside
// the polymorphic object) is absent, since no branch governs it.
//
// A type can have more than one discriminator. FirewallPolicy's source and
// destination are independent: an object is on one source branch and one
// destination branch at once, and a field's list only ever names keys of
// the one discriminator above it.

// declaredBranchesSuffix names the side file the capture writes for a
// polymorphic v2 object.
const declaredBranchesSuffix = ".branches.json"

// declaredApplicability is one type's class-declared branches, shaped as
// the measured WriteContract.Branches and AppliesWhen are.
type declaredApplicability struct {
	Branches    []string
	AppliesWhen map[string][]string
}

// loadDeclaredBranches reads every branches side file under fieldsDir's v2
// facts directory, keyed by the Go type the document generates. A release
// whose capture wrote none has none, which is not an error.
func loadDeclaredBranches(fieldsDir string) (map[string]declaredApplicability, error) {
	dir := filepath.Join(fieldsDir, v2FactsDir)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]declaredApplicability{}
	for _, e := range entries {
		doc, ok := strings.CutSuffix(e.Name(), declaredBranchesSuffix)
		if !ok || e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var byDiscriminator map[string]map[string][]string
		if err := json.Unmarshal(raw, &byDiscriminator); err != nil {
			return nil, fmt.Errorf("parse %s: %w", e.Name(), err)
		}
		d, err := declaredApplicabilityFrom(byDiscriminator)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		out[cleanName(doc, fileReps)] = d
	}
	return out, nil
}

// declaredApplicabilityFrom maps one side file onto branch keys. A
// discriminator path or subtype name holding "=" or "," would make a key
// that reads as several pairs, so it is refused rather than published.
func declaredApplicabilityFrom(byDiscriminator map[string]map[string][]string) (declaredApplicability, error) {
	out := declaredApplicability{AppliesWhen: map[string][]string{}}
	for _, discriminator := range slices.Sorted(maps.Keys(byDiscriminator)) {
		for _, tag := range slices.Sorted(maps.Keys(byDiscriminator[discriminator])) {
			if strings.ContainsAny(discriminator+tag, "=,") {
				return declaredApplicability{}, fmt.Errorf("branch %s=%s cannot be spelled as a branch key", discriminator, tag)
			}
			key := discriminator + "=" + tag
			out.Branches = append(out.Branches, key)
			for _, field := range byDiscriminator[discriminator][tag] {
				if field == discriminator {
					continue
				}
				out.AppliesWhen[field] = append(out.AppliesWhen[field], key)
			}
		}
	}
	slices.Sort(out.Branches)
	for field := range out.AppliesWhen {
		slices.Sort(out.AppliesWhen[field])
	}
	return out, nil
}

// releaseApplicability is what BehaviorFor publishes as Branches and
// AppliesWhen for one release: the measured sweeps, and the branches the
// release's classes declare. A type with both is an error. The two would
// have to agree to be merged, and nothing checks that they do, so the
// artifact entry is the one to take out until something does.
func releaseApplicability(r releaseBehavior) (map[string][]string, map[string]map[string][]string, error) {
	branches := map[string][]string{}
	applies := map[string]map[string][]string{}
	for name, w := range r.Measured.Writes {
		if len(w.Branches) > 0 {
			branches[name] = w.Branches
		}
		if len(w.AppliesWhen) > 0 {
			applies[name] = w.AppliesWhen
		}
	}
	for name, d := range r.Declared {
		if _, measured := branches[name]; measured {
			return nil, nil, fmt.Errorf("%s records measured branches for %s, whose classes declare their own; "+
				"publishing one would hide the other", r.Artifact, name)
		}
		if _, measured := applies[name]; measured {
			return nil, nil, fmt.Errorf("%s records applies_when for %s, whose classes declare their own branches",
				r.Artifact, name)
		}
		branches[name] = d.Branches
		applies[name] = d.AppliesWhen
	}
	return branches, applies, nil
}
