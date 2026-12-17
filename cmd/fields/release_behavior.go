package main

import (
	"bytes"
	"fmt"
	"go/format"
	"maps"
	"slices"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
)

// releaseBehavior is one release's measured-behaviour artifact and where it
// lives in the module.
type releaseBehavior struct {
	Release  string
	Artifact string
	Measured behavior.Artifact
	// Declared is the branches the release's classes declare for its
	// polymorphic v2 objects, published beside the measured ones.
	Declared map[string]declaredApplicability
	// UISendsWhen is what the release's UI bundle says about when it sends
	// each field, per generated type.
	UISendsWhen map[string]map[string][]map[string]string
	// DeclaredReadOnly is the fields the release's classes declare
	// read-only, per generated type.
	DeclaredReadOnly map[string][]string
}

// loadReleaseBehaviors reads the floor's artifact and the captured release's,
// oldest first. A release whose artifact is missing is left out, so a module
// without a floor serves only the captured release.
func loadReleaseBehaviors(root, floorVersion, currentVersion string) ([]releaseBehavior, error) {
	var out []releaseBehavior
	for _, r := range []struct{ version, path string }{
		{floorVersion, behavior.FloorPath},
		{currentVersion, behavior.Path},
	} {
		if r.version == "" {
			continue
		}
		a, ok, err := behavior.LoadAt(root, r.path)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, releaseBehavior{Release: r.version, Artifact: r.path, Measured: a})
		}
	}
	return out, nil
}

// sharedWriteContracts is the write contract the generated types follow when
// one set of types serves every release. A Go field carries one json tag, so
// it drops omitempty only when every release that serves the resource
// requires the field on create. A release that does not serve the resource
// has no say: 11.0.104 no longer stores firewall rules, so FirewallRule
// keeps 10.6.109's action and ruleset.
//
// Requiring a field in one release only is not enough. Network 11 requires
// name on seven resources 10.6 also serves, and measured on both releases
// an empty name is no better sent than omitted: 10.6.109 stores an omitted
// name and refuses "" on five of them, and 11.0.104 refuses both. Sending
// the zero value would have broken 10.6 creates and fixed nothing on 11.
//
// Everything else -- the create verb and path -- comes from the newest
// release that measured the resource, since that is the endpoint shape the
// template emits.
func sharedWriteContracts(releases []releaseBehavior) map[string]behavior.WriteContract {
	out := map[string]behavior.WriteContract{}
	required := map[string]map[string]bool{}
	for _, r := range releases {
		for name, w := range r.Measured.Writes {
			out[name] = w
			if w.NotServed != "" {
				continue
			}
			mine := map[string]bool{}
			for _, f := range w.RequiredOnCreate {
				mine[f] = true
			}
			if prev, seen := required[name]; seen {
				for f := range prev {
					if !mine[f] {
						delete(prev, f)
					}
				}
			} else {
				required[name] = mine
			}
		}
	}
	for name, w := range out {
		w.RequiredOnCreate = slices.Sorted(maps.Keys(required[name]))
		if len(w.RequiredOnCreate) == 0 {
			w.RequiredOnCreate = nil
		}
		out[name] = w
	}
	return out
}

// generateReleaseBehaviorFile renders BehaviorByRelease and BehaviorFor: the
// per-release answers the single union type set cannot carry. A consumer
// that must know what one controller requires, rewrites or refuses picks
// the release it is talking to instead of reading the newest release's
// answer for every controller.
func generateReleaseBehaviorFile(releases []releaseBehavior) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`// Code generated from schemas/behavior.json and schemas/behavior.floor.json
// DO NOT EDIT.

package unifi

// ReleaseBehavior is what one UniFi Network release was measured to do on a
// write.
type ReleaseBehavior struct {
	// Release is the controller build the probes measured.
	Release string

	// Artifact is the module-relative path of the full measurement, for a
	// consumer that needs more than the tables below.
	Artifact string

	// RequiredOnCreate lists, per generated type, the wire paths the
	// controller refuses a create without. Nested fields are dotted, and an
	// array element is marked "[]" ("areas[].network_ids").
	RequiredOnCreate map[string][]string

	// RequiredOnCreateWhen lists, per generated type, the fields a create
	// needs only on some branch of the resource, keyed by that branch: the
	// wire fields and values that select it, sorted and comma-separated
	// ("purpose=site-vpn,vpn_type=ipsec-vpn"). A create on that branch is
	// refused without them; RequiredOnCreate holds what every branch needs.
	RequiredOnCreateWhen map[string]map[string][]string

	// FieldRanges gives, per generated type and wire field, the measured
	// span of an integer field: the smallest and largest value a create
	// stores as written, each with its outside neighbour refused.
	FieldRanges map[string]map[string]IntRange

	// RequiredOnUpdateWhen lists, per generated type, the fields a write to
	// an existing object or setting is refused without on one branch, keyed
	// as RequiredOnCreateWhen is.
	RequiredOnUpdateWhen map[string]map[string][]string

	// FactoryDefaults gives, per generated type, the measured value a fresh
	// site holds for fields whose default decides what a write must carry.
	FactoryDefaults map[string]map[string]string

	// RequiresDeviceCapability gives, per generated type, the capability an
	// adopted device must have stored before a write is accepted.
	RequiresDeviceCapability map[string]string

	// RefusedOnPlatform gives, per generated type and product ("standalone",
	// "unifi-os"), the reply a write got, or "accepted".
	RefusedOnPlatform map[string]map[string]string

	// SourceVerdictsWhen gives, per generated type, branch and field, what a
	// create got for each kind of value.
	SourceVerdictsWhen map[string]map[string]map[string]map[string]string

	// ValueVerdicts gives, per generated type and field, what a create got
	// for each kind of value on every branch: "stored" when it was stored
	// and read back as written, otherwise the refusal.
	ValueVerdicts map[string]map[string]map[string]string

	// AbsentWhenUnset lists, per generated type, fields a read leaves out
	// entirely while they hold no value, so a missing key means unset.
	AbsentWhenUnset map[string][]string

	// FieldEnums gives, per generated type and dotted wire path, the
	// measured spellings of an enum-typed field: what a create stored for
	// each spelling and what a read returned, the spellings refused, and
	// the constants no create could carry. FieldValidationPatterns holds
	// only what every release round-trips; this is each release's own.
	FieldEnums map[string]map[string]EnumVocabulary

	// Branches lists, per generated type, the branches AppliesWhen speaks
	// for, keyed as RequiredOnCreateWhen is
	// ("purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=manual").
	// A v1 type's come from a measured sweep. A polymorphic v2 type's come
	// from its classes, one key per subtype with the discriminator's dotted
	// path ("type=WIRED", "source.matching_target=IP"); a type with two
	// discriminators has keys for both, and an object matches one of each.
	Branches map[string][]string

	// AppliesWhen gives, per generated type and wire field, the branches in
	// Branches that store the field: stored on this branch, including the
	// fields the branch's base body sends. A branch that drops, refuses or
	// could not measure the field is not listed for it. An empty list means
	// the field was tried and no branch stores it; a field absent here was
	// stored or dropped by none, or never tried. Branch keys can overlap
	// (a dynamic-routing site-to-site network matches the plain IPsec key
	// too), so read the most specific key an object matches.
	//
	// For a v2 type the lists say which subtypes declare the field, and a
	// list only names keys of the discriminator above the field. A field
	// outside every polymorphic object, and the discriminator itself, are
	// absent: no branch governs them.
	AppliesWhen map[string]map[string][]string

	// ReadOnly lists, per generated type, fields a branch stores but that
	// a second write of a different value left unchanged.
	ReadOnly map[string][]string

	// SecretInClear lists, per generated type, the secrets
	// (SensitiveFieldsByCollection) a read returns exactly as written.
	SecretInClear map[string][]string

	// ControllerPopulates gives, per generated type and branch in
	// Branches, the wire fields the controller fills in on its own when a
	// network is created from that branch's minimal body: the defaults it
	// chose for that kind of network. Storage is a weak signal, since a
	// branch stores nearly every field; this says what the branch itself
	// sets. A field is listed when two identical creates read it back with
	// the same value that is not null, "", false, 0, [] or {}; fields the
	// body sent, the branch key's fields, and values that differ between
	// creates (ids, timestamps, generated keys) are never listed. An empty
	// list means measured and nothing filled in.
	ControllerPopulates map[string]map[string][]string

	// FieldOutcomes gives, per generated type, branch and wire field, what
	// the applicability sweep saw, so "stripped" can be told from "never
	// measured": "stored", "stripped", "refused <status> <code> (sent
	// <value>)" or "unmeasured: <reason>". A field missing for a branch was
	// part of the branch's own body or key. A stored field has a second
	// key, "<field> invalid", for a create with a value its pattern
	// refuses: "refused ...", "stored", "accepted, not stored as sent" or
	// "skipped: <reason>". A secret's refusal gives only the length of the
	// value sent.
	FieldOutcomes map[string]map[string]map[string]string

	// ValidatedOn gives, per generated type and wire field, the branches
	// that refused a value the field's pattern rules out, among those that
	// stored a valid one: where the controller validates the field's value,
	// a per-branch signal storage cannot give. An empty list means tried
	// and accepted on every branch that stores the field; a field never
	// tried (a boolean, no pattern) is absent.
	ValidatedOn map[string]map[string][]string

	// UISendsWhen gives, per generated type and wire field, the conditions
	// under which the controller's own web UI sends the field: each a set
	// of wire field = value pairs that all hold, such as {vpn_type:
	// wireguard-client, wireguard_client_mode: manual}. It is read from the
	// release's UI bundle, not measured, and it is positive only. A field
	// listed for a condition belongs to objects that meet it, while a field
	// not listed says nothing either way, since the API accepts fields the
	// UI never sends. A condition the reader could not resolve completely
	// is left out rather than guessed.
	UISendsWhen map[string]map[string][]map[string]string

	// StoredWhenWritten gives, per generated type and wire field path that
	// no branch governs, what a write of a valid value did to it, in
	// FieldOutcomes' terms: "stored" and "accepted, not stored as sent" are
	// evidence a client can set it, "stripped" and a refusal say it cannot,
	// and "unmeasured: <reason>" says nothing either way.
	StoredWhenWritten map[string]map[string]string

	// Mirrors gives, per generated type and wire field, the field of
	// another type the controller stores as the same value, measured by
	// writing each side and reading the other, or "none" when the write
	// moved nothing elsewhere. A consumer manages one side only.
	Mirrors map[string]map[string]string

	// SideEffects gives, per generated type and wire field, the fields of
	// other types a write of it also changed, one way only, as
	// comma-separated "<Go type>.<wire field>", or "none". A consumer
	// managing one of those fields elsewhere has a second writer of it.
	SideEffects map[string]map[string]string

	// NeverAssigned lists, per generated type, fields the controller leaves
	// unset for good when a create omits them, so a caller that needs a
	// value has to choose one.
	NeverAssigned map[string][]string

	// CoercionFloors is keyed as FieldCoercionFloors is: the value the
	// controller stored when a below-range value was written.
	CoercionFloors map[string]map[string]string

	// NotServed lists the types this release no longer serves, with the
	// reply a known-good create got.
	NotServed map[string]string
}

// IntRange is the smallest and largest value an integer field accepts.
type IntRange struct {
	Min int64
	Max int64
}

// EnumVocabulary is what one enum-typed field was measured to take.
type EnumVocabulary struct {
	// Accepted maps each spelling a create stored to the value a read then
	// returned; a spelling mapped to itself round-trips.
	Accepted map[string]string

	// Refused lists the spellings refused on account of the value itself.
	Refused []string

	// Unmeasured lists the class constants no create could carry, so
	// whether the controller takes them is unknown.
	Unmeasured []string
}

// BehaviorByRelease is the measured behaviour of every release the SDK
// serves, oldest first. The generated types always send a field only when
// every release serving the resource requires it on create, so the
// difference between releases lives here. Use BehaviorFor to pick by the
// controller's reported version.
var BehaviorByRelease = []ReleaseBehavior{
`)
	for _, r := range releases {
		fmt.Fprintf(&b, "\t{\n\t\tRelease: %q,\n\t\tArtifact: %q,\n", r.Release, r.Artifact)

		b.WriteString("\t\tRequiredOnCreate: map[string][]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			req := r.Measured.Writes[name].RequiredOnCreate
			if len(req) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {", name)
			for i, f := range slices.Sorted(slices.Values(req)) {
				if i > 0 {
					b.WriteString(", ")
				}
				fmt.Fprintf(&b, "%q", f)
			}
			b.WriteString("},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tRequiredOnCreateWhen: map[string]map[string][]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			when := r.Measured.Writes[name].RequiredOnCreateWhen
			if len(when) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, branch := range slices.Sorted(maps.Keys(when)) {
				fmt.Fprintf(&b, "\t\t\t\t%q: {", branch)
				for i, f := range slices.Sorted(slices.Values(when[branch])) {
					if i > 0 {
						b.WriteString(", ")
					}
					fmt.Fprintf(&b, "%q", f)
				}
				b.WriteString("},\n")
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tFieldRanges: map[string]map[string]IntRange{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			ranges := r.Measured.Writes[name].Ranges
			if len(ranges) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, f := range slices.Sorted(maps.Keys(ranges)) {
				fmt.Fprintf(&b, "\t\t\t\t%q: {Min: %d, Max: %d},\n", f, ranges[f].Min, ranges[f].Max)
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tRequiredOnUpdateWhen: map[string]map[string][]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			when := r.Measured.Writes[name].RequiredOnUpdateWhen
			if when == nil {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, branch := range slices.Sorted(maps.Keys(when)) {
				fmt.Fprintf(&b, "\t\t\t\t%q: {", branch)
				for i, f := range slices.Sorted(slices.Values(when[branch])) {
					if i > 0 {
						b.WriteString(", ")
					}
					fmt.Fprintf(&b, "%q", f)
				}
				b.WriteString("},\n")
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tFactoryDefaults: map[string]map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			defaults := r.Measured.Writes[name].FactoryDefaults
			if len(defaults) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, f := range slices.Sorted(maps.Keys(defaults)) {
				fmt.Fprintf(&b, "\t\t\t\t%q: %q,\n", f, defaults[f])
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tRequiresDeviceCapability: map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			if c := r.Measured.Writes[name].RequiresDeviceCapability; c != "" {
				fmt.Fprintf(&b, "\t\t\t%q: %q,\n", name, c)
			}
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tRefusedOnPlatform: map[string]map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			by := r.Measured.Writes[name].RefusedOnPlatform
			if len(by) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, p := range slices.Sorted(maps.Keys(by)) {
				fmt.Fprintf(&b, "\t\t\t\t%q: %q,\n", p, by[p])
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tSourceVerdictsWhen: map[string]map[string]map[string]map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			when := r.Measured.Writes[name].SourceVerdictsWhen
			if len(when) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, branch := range slices.Sorted(maps.Keys(when)) {
				fmt.Fprintf(&b, "\t\t\t\t%q: {\n", branch)
				for _, field := range slices.Sorted(maps.Keys(when[branch])) {
					fmt.Fprintf(&b, "\t\t\t\t\t%q: {\n", field)
					for _, src := range slices.Sorted(maps.Keys(when[branch][field])) {
						fmt.Fprintf(&b, "\t\t\t\t\t\t%q: %q,\n", src, when[branch][field][src])
					}
					b.WriteString("\t\t\t\t\t},\n")
				}
				b.WriteString("\t\t\t\t},\n")
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tValueVerdicts: map[string]map[string]map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			verdicts := r.Measured.Writes[name].ValueVerdicts
			if len(verdicts) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, field := range slices.Sorted(maps.Keys(verdicts)) {
				fmt.Fprintf(&b, "\t\t\t\t%q: {\n", field)
				for _, kind := range slices.Sorted(maps.Keys(verdicts[field])) {
					fmt.Fprintf(&b, "\t\t\t\t\t%q: %q,\n", kind, verdicts[field][kind])
				}
				b.WriteString("\t\t\t\t},\n")
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tAbsentWhenUnset: map[string][]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			absent := r.Measured.Writes[name].AbsentWhenUnset
			if len(absent) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {", name)
			for i, f := range slices.Sorted(slices.Values(absent)) {
				if i > 0 {
					b.WriteString(", ")
				}
				fmt.Fprintf(&b, "%q", f)
			}
			b.WriteString("},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tFieldEnums: map[string]map[string]EnumVocabulary{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			enums := r.Measured.Writes[name].Enums
			if len(enums) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, path := range slices.Sorted(maps.Keys(enums)) {
				v := enums[path]
				fmt.Fprintf(&b, "\t\t\t\t%q: {", path)
				if len(v.Accepted) > 0 {
					b.WriteString("Accepted: map[string]string{")
					for i, s := range slices.Sorted(maps.Keys(v.Accepted)) {
						if i > 0 {
							b.WriteString(", ")
						}
						fmt.Fprintf(&b, "%q: %q", s, v.Accepted[s])
					}
					b.WriteString("}, ")
				}
				if len(v.Refused) > 0 {
					fmt.Fprintf(&b, "Refused: []string{%s}, ", quotedList(slices.Sorted(slices.Values(v.Refused))))
				}
				if len(v.Unmeasured) > 0 {
					fmt.Fprintf(&b, "Unmeasured: []string{%s}, ", quotedList(slices.Sorted(slices.Values(v.Unmeasured))))
				}
				b.WriteString("},\n")
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		branches, applies, err := releaseApplicability(r)
		if err != nil {
			return nil, err
		}
		writeListsByType(&b, "Branches", branches)
		b.WriteString("\t\tAppliesWhen: map[string]map[string][]string{\n")
		for _, name := range slices.Sorted(maps.Keys(applies)) {
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, field := range slices.Sorted(maps.Keys(applies[name])) {
				fmt.Fprintf(&b, "\t\t\t\t%q: {%s},\n", field, quotedList(slices.Sorted(slices.Values(applies[name][field]))))
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		readOnly, err := releaseReadOnly(r)
		if err != nil {
			return nil, err
		}
		inClear := map[string][]string{}
		for name, w := range r.Measured.Writes {
			inClear[name] = w.SecretInClear
		}
		writeListsByType(&b, "ReadOnly", readOnly)
		writeListsByType(&b, "SecretInClear", inClear)

		populates, outcomes, validated := map[string]map[string][]string{}, map[string]map[string]map[string]string{}, map[string]map[string][]string{}
		for name, w := range r.Measured.Writes {
			populates[name], outcomes[name], validated[name] = w.ControllerPopulates, w.FieldOutcomes, w.ValidatedOn
		}
		writeListMapsByType(&b, "ControllerPopulates", populates)
		b.WriteString("\t\tFieldOutcomes: map[string]map[string]map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(outcomes)) {
			if len(outcomes[name]) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, branch := range slices.Sorted(maps.Keys(outcomes[name])) {
				fmt.Fprintf(&b, "\t\t\t\t%q: {\n", branch)
				for _, key := range slices.Sorted(maps.Keys(outcomes[name][branch])) {
					fmt.Fprintf(&b, "\t\t\t\t\t%q: %q,\n", key, outcomes[name][branch][key])
				}
				b.WriteString("\t\t\t\t},\n")
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")
		writeListMapsByType(&b, "ValidatedOn", validated)
		writeStringMapsByType(&b, "Mirrors", r.Measured.Writes, func(w behavior.WriteContract) map[string]string { return w.Mirrors })
		writeStringMapsByType(&b, "SideEffects", r.Measured.Writes, func(w behavior.WriteContract) map[string]string { return w.SideEffects })
		b.WriteString("\t\tStoredWhenWritten: map[string]map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			sww := r.Measured.Writes[name].StoredWhenWritten
			if len(sww) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, field := range slices.Sorted(maps.Keys(sww)) {
				fmt.Fprintf(&b, "\t\t\t\t%q: %q,\n", field, sww[field])
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")
		b.WriteString("\t\tUISendsWhen: map[string]map[string][]map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.UISendsWhen)) {
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, field := range slices.Sorted(maps.Keys(r.UISendsWhen[name])) {
				fmt.Fprintf(&b, "\t\t\t\t%q: {", field)
				for _, cond := range r.UISendsWhen[name][field] {
					b.WriteString("{")
					for _, k := range slices.Sorted(maps.Keys(cond)) {
						fmt.Fprintf(&b, "%q: %q, ", k, cond[k])
					}
					b.WriteString("}, ")
				}
				b.WriteString("},\n")
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tNeverAssigned: map[string][]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			never := r.Measured.Writes[name].NeverAssigned
			if len(never) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\t\t\t%q: {", name)
			for i, f := range slices.Sorted(slices.Values(never)) {
				if i > 0 {
					b.WriteString(", ")
				}
				fmt.Fprintf(&b, "%q", f)
			}
			b.WriteString("},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tCoercionFloors: map[string]map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Coercions)) {
			fmt.Fprintf(&b, "\t\t\t%q: {\n", name)
			for _, f := range slices.Sorted(maps.Keys(r.Measured.Coercions[name])) {
				fmt.Fprintf(&b, "\t\t\t\t%q: %q,\n", f, r.Measured.Coercions[name][f].Stored)
			}
			b.WriteString("\t\t\t},\n")
		}
		b.WriteString("\t\t},\n")

		b.WriteString("\t\tNotServed: map[string]string{\n")
		for _, name := range slices.Sorted(maps.Keys(r.Measured.Writes)) {
			if ns := r.Measured.Writes[name].NotServed; ns != "" {
				fmt.Fprintf(&b, "\t\t\t%q: %q,\n", name, ns)
			}
		}
		b.WriteString("\t\t},\n\t},\n")
	}
	b.WriteString(`}

// BehaviorFor returns the behaviour measured on the newest release at or
// below version, or on the oldest release when version is older than all of
// them or cannot be read -- the same rule as PreferencesFor. Pass
// ApiClient.Version().
func BehaviorFor(version string) ReleaseBehavior {
	if len(BehaviorByRelease) == 0 {
		return ReleaseBehavior{}
	}
	pick := BehaviorByRelease[0]
	for _, r := range BehaviorByRelease {
		if compareReleases(r.Release, version) <= 0 {
			pick = r
		}
	}
	return pick
}
`)
	return format.Source(b.Bytes())
}

// writeListMapsByType renders one ReleaseBehavior field of type
// map[string]map[string][]string, each list sorted. A type with nothing in
// it is left out, but an empty list stays: it is a measurement.
func writeListMapsByType(b *bytes.Buffer, field string, byType map[string]map[string][]string) {
	fmt.Fprintf(b, "\t\t%s: map[string]map[string][]string{\n", field)
	for _, name := range slices.Sorted(maps.Keys(byType)) {
		if len(byType[name]) == 0 {
			continue
		}
		fmt.Fprintf(b, "\t\t\t%q: {\n", name)
		for _, key := range slices.Sorted(maps.Keys(byType[name])) {
			fmt.Fprintf(b, "\t\t\t\t%q: {%s},\n", key, quotedList(slices.Sorted(slices.Values(byType[name][key]))))
		}
		b.WriteString("\t\t\t},\n")
	}
	b.WriteString("\t\t},\n")
}

// writeListsByType renders one ReleaseBehavior field of type
// map[string][]string, each list sorted, leaving out a type with nothing in
// it.
func writeListsByType(b *bytes.Buffer, field string, byType map[string][]string) {
	fmt.Fprintf(b, "\t\t%s: map[string][]string{\n", field)
	for _, name := range slices.Sorted(maps.Keys(byType)) {
		if len(byType[name]) == 0 {
			continue
		}
		fmt.Fprintf(b, "\t\t\t%q: {%s},\n", name, quotedList(slices.Sorted(slices.Values(byType[name]))))
	}
	b.WriteString("\t\t},\n")
}

// writeStringMapsByType renders one map[string]map[string]string field of a
// release, per generated type, leaving out types with nothing in it.
func writeStringMapsByType(b *bytes.Buffer, field string, writes map[string]behavior.WriteContract, pick func(behavior.WriteContract) map[string]string) {
	fmt.Fprintf(b, "\t\t%s: map[string]map[string]string{\n", field)
	for _, name := range slices.Sorted(maps.Keys(writes)) {
		m := pick(writes[name])
		if len(m) == 0 {
			continue
		}
		fmt.Fprintf(b, "\t\t\t%q: {\n", name)
		for _, k := range slices.Sorted(maps.Keys(m)) {
			fmt.Fprintf(b, "\t\t\t\t%q: %q,\n", k, m[k])
		}
		b.WriteString("\t\t\t},\n")
	}
	b.WriteString("\t\t},\n")
}
