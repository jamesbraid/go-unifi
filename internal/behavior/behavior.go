// Package behavior holds the measured-behaviour artifact: what the pinned
// controller actually does, recorded by probes at capture time and versioned
// beside the field definitions it complements.
//
// The field definitions say what the controller declares; this says what it
// was measured doing -- which fields a preference mode silently owns, which
// writes it accepts and discards, and whether an absent key and an empty
// string mean the same thing. Every entry here used to be a hand-pasted
// baseline inside an integration test, stamped with a controller version and
// forgotten until it went red. The probes write this file, the tests read it,
// and a controller bump re-measures it into a reviewable diff.
package behavior

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Artifact is the whole measured-behaviour record for one controller version.
// Maps are keyed for stable diffs; MarshalJSON is not needed because encoding/
// json sorts map keys, and the writer indents.
type Artifact struct {
	// ControllerVersion is the version the probes ran against, so a stale
	// artifact is obvious in the diff rather than silently trusted.
	ControllerVersion string `json:"controller_version"`

	// Ownership: per resource, per preference mode field, the wire names the
	// controller silently manages when that mode is set -- accepted on write,
	// stored as the controller's own value, never reported. Measured on the
	// standalone controller; the generator derives
	// unifi/preference.generated.go from this.
	Ownership map[string]map[string][]string `json:"ownership,omitempty"`

	// UOSPins: keyed like Ownership, the subset of a mode's owns the UniFi
	// OS console stores its own value for under BOTH modes -- fields neither
	// mode reaches inside UniFi OS. The ownership sweep records them when it
	// runs on the UOS harness; the generator publishes them as
	// Preference.UOSExcludes. A key absent here has no measured exclusions.
	UOSPins map[string]map[string][]string `json:"uos_pins,omitempty"`

	// OwnershipPlatform names the product the Ownership section was
	// measured on: "standalone" for the UniFi Network application, or
	// "unifi-os" for a release that has no standalone build, where the only
	// measurement is inside a console. Empty means standalone, the case for
	// every artifact written before Network 11.
	OwnershipPlatform string `json:"ownership_platform,omitempty"`

	// OwnershipUOSVersion is the UniFi OS release Ownership was measured
	// inside, when OwnershipPlatform is "unifi-os", and UOSPinsUOSVersion the
	// one UOSPins were. The console changes behaviour on its own schedule:
	// 10.6.101's pins came from UniFi OS 5.1.37 and 10.6.109's from 5.1.42,
	// so a difference between them is not the Network app's alone.
	OwnershipUOSVersion string `json:"ownership_uos_version,omitempty"`
	UOSPinsUOSVersion   string `json:"uos_pins_uos_version,omitempty"`

	// Discarded: per resource, wire names the controller accepts on create
	// and does not store -- the round-trip probe's finding. Replaces the
	// wantDiscarded baselines.
	Discarded map[string][]string `json:"discarded,omitempty"`

	// Empty: per resource, per field, how the controller treats an empty
	// string versus an absent key, in the clearing probe's vocabulary.
	//
	// One entry per field is only ever true when every branch of the
	// resource agrees. A field's disposition can turn on a discriminator
	// the same way a write contract's required set can (see
	// WriteContract.RequiredOnCreateWhen) -- nat.ip_address is EMPTY-
	// REJECTED on every type, but OMIT-REJECTED on DNAT and SNAT while
	// MASQUERADE accepts an absent key unconditionally because the field
	// can never hold a value there at all. Flattening that disagreement
	// into one branch's answer -- which is how nat.ip_address ended up
	// pinned OMIT-REJECTED, measured on SNAT alone -- tells the other
	// branch's callers something false. When EmptyWhen carries branches
	// for a field, this map holds only what every one of them agrees on,
	// so a consumer reading Empty alone is told less, never told wrong.
	Empty map[string]map[string]EmptySemantics `json:"empty,omitempty"`

	// EmptyWhen carries the Empty verdicts that hold only for part of a
	// resource, mirroring WriteContract.RequiredOnCreateWhen: keyed by
	// resource, then by field, then by the discriminator branch that
	// selects the verdict -- a comma-separated list of wire field and
	// value, sorted by field name ("type=MASQUERADE"), the same branch-key
	// spelling RequiredOnCreateWhen uses.
	//
	// A field absent from this map was measured the same across every
	// branch tried (or only one branch was ever measurable), and Empty
	// alone already says what that is. A field present here disagreed
	// across branches, and Empty holds only the intersection -- read this
	// map for the rest.
	EmptyWhen map[string]map[string]map[string]EmptySemantics `json:"empty_when,omitempty"`

	// Coercions: per resource, per field, a below-range value that was
	// written and the value the controller floored/clamped it to -- the
	// conntrack timeout floors and their kin.
	Coercions map[string]map[string]Coercion `json:"coercions,omitempty"`

	// Writes: per resource, the measured write contract -- the verb and path
	// the controller actually accepts, and which fields must be present on
	// create and on update. Replaces the codegen's guess-from-shape.
	Writes map[string]WriteContract `json:"writes,omitempty"`

	// UOSWrites: keyed like Writes, a write contract measured to hold only
	// on the UniFi OS harness -- the standalone controller answers the same
	// request differently (a discarded write, a crash, a rejection), so
	// filing it beside Writes would claim a create path the standalone
	// controller does not actually have. Mirrors the Ownership/UOSPins
	// split: a resource entirely absent from Writes is not "unmeasured", it
	// is "no working create path on the standalone controller", same as
	// today; this map is where a UOS-only path is recorded instead of
	// papering over the difference. DeviceTag is the first: its create
	// persists only on UOS, confirmed a no-op on the standalone harness
	// across five retries and three collection names.
	UOSWrites map[string]WriteContract `json:"uos_writes,omitempty"`

	// RejectedCreates: per resource, what a create the controller rejected
	// left behind -- the status it answered and whether the document was
	// stored anyway. A rejection that stores is why a client must never
	// replay a POST it saw fail: each replay can file another copy.
	RejectedCreates map[string]RejectedCreate `json:"rejected_creates,omitempty"`

	// Replays: per resource, what re-sending an identical write did -- the
	// measured ground under the transport's retry policy (replay PUT, never
	// POST).
	Replays map[string]Replay `json:"replays,omitempty"`

	// Capabilities: per resource, per combination of discriminator fields,
	// whether a create using that combination is accepted -- and if refused,
	// the controller's own message. Keyed like
	// WriteContract.RequiredOnCreateWhen: a comma-separated list of wire
	// field and value, sorted by field name ("ip_version=IPV4,protocol=tcp").
	//
	// This replaces a hand-maintained compatibility table with a measured
	// one: FirewallPolicy's (protocol, ip_version) matrix used to live as
	// ~60 literals in a downstream consumer, pinned by a comment naming a
	// controller version rather than anything checkable. The domain swept
	// into each key must come from the controller's own declarations -- the
	// generated Values slice for an enum field, the field's own validation
	// pattern for a pattern-typed one -- never from a list this project
	// maintains, so a controller that adds a value shows up here as a new
	// row instead of being silently skipped.
	Capabilities map[string]map[string]Capability `json:"capabilities,omitempty"`
}

// Capability is one branch's measured create outcome: accepted, or refused
// with the controller's own message. Error is empty when Accepted is true.
type Capability struct {
	Accepted bool   `json:"accepted"`
	Error    string `json:"error,omitempty"`
}

// RejectedCreate is the controller's answer to one deliberately invalid
// create: the rejection status, and whether the document turned up in the
// collection afterwards regardless.
type RejectedCreate struct {
	Status int  `json:"status"`
	Stored bool `json:"stored"`
}

// Replay records what an identical second write did. Create is "DUPLICATES"
// (a second document with its own id) or "REJECTED-<status>"; Update is
// "IDEMPOTENT" (accepted, document unchanged) or "CHANGED-<fields>".
type Replay struct {
	Create string `json:"create,omitempty"`
	Update string `json:"update,omitempty"`
}

// EmptySemantics records what a field did when written as "" and when its key
// was omitted (EMPTY-REJECTED / EMPTY-CLEARS / EMPTY-IGNORED, OMIT-CLEARS /
// OMIT-KEEPS / OMIT-REJECTED), and, where it was measured, when written as
// JSON null (NULL-REJECTED / NULL-CLEARS / NULL-KEEPS). Null is empty for a
// field nobody measured it on.
type EmptySemantics struct {
	Empty string `json:"empty"`
	Omit  string `json:"omit"`
	Null  string `json:"null,omitempty"`
}

// Coercion is a written value the controller refused to store verbatim, with
// what it stored instead.
type Coercion struct {
	Wrote  string `json:"wrote"`
	Stored string `json:"stored"`
}

// WriteContract is the measured verb/path and required-field sets for a
// resource's create and update. Nested fields are named by dotted path
// ("source.zone_id"), like the ownership section names them.
type WriteContract struct {
	// NotServed is set when this release no longer serves the collection:
	// the measured reply to a known-good create, kept as observed rather than
	// normalised -- a create answered ok that stores nothing, a refusal with
	// its error code, or a bare HTTP 500. Every other field is then empty.
	// A singleton has no create, so for one it is the reply to its GET.
	NotServed  string `json:"not_served,omitempty"`
	CreateVerb string `json:"create_verb"`
	CreatePath string `json:"create_path"`
	UpdateVerb string `json:"update_verb"`
	UpdatePath string `json:"update_path"`
	// RequiredOnCreate and RequiredOnUpdate say what the CONTROLLER
	// refuses, and nothing more. They are not a statement about any
	// consumer's schema: a consumer that supplies the field itself -- from
	// a default, or from another object it already holds -- can leave it
	// optional to its own users and still satisfy the controller. Compiling
	// one of these into "the user must provide this" is an inference this
	// artifact cannot support, and it has already broken a downstream
	// provider once by forcing a field its own code was filling in.
	RequiredOnCreate []string `json:"required_on_create,omitempty"`
	RequiredOnUpdate []string `json:"required_on_update,omitempty"`

	// RequiredOnCreateWhen carries the requirements that hold only for part
	// of a resource, keyed by the branch that selects them: a
	// comma-separated list of wire field and value, sorted by field name
	// ("purpose=site-vpn,vpn_type=ipsec-vpn", "security=wpaeap").
	//
	// A network's required set is not one set -- a WAN create may omit
	// everything, an IPsec site-to-site create may not -- and flattening the
	// branches into RequiredOnCreate would publish each branch's rules as
	// though every create had to obey them. When this map is populated,
	// RequiredOnCreate holds only what EVERY measured branch requires, so an
	// empty RequiredOnCreate beside a populated map reads as "nothing is
	// required unconditionally", not as "nobody measured it".
	//
	// Only RequiredOnCreate reaches the generator: a field required in one
	// branch is optional in another, and a struct tag cannot say "sometimes".
	RequiredOnCreateWhen map[string][]string `json:"required_on_create_when,omitempty"`

	// MinItems: per list field, the measured smallest length a present list
	// may carry. Distinct from RequiredOnCreate, which says whether the key
	// may be omitted at all.
	MinItems map[string]int `json:"min_items,omitempty"`

	// Ranges: per integer field, the measured span a create stores as
	// written. Each end was stored and its neighbour outside refused, so
	// both are edges, not just values that happened to work.
	Ranges map[string]IntRange `json:"ranges,omitempty"`

	// NeverAssigned lists fields a create may omit that the controller then
	// leaves unset for good, so a consumer that needs a value must choose
	// one (NAT rule_index: a rule created without one never gets one, and a
	// second such rule is refused as a duplicate).
	NeverAssigned []string `json:"never_assigned,omitempty"`

	// RequiredOnUpdateWhen is RequiredOnCreateWhen for a write to something
	// that already exists, such as a site setting: keyed by the stored or
	// written values that select the branch, it lists the fields the write
	// is refused without. Network 11 refuses an IGMP snooping write that
	// leaves the querier mode at PRIMARY_AND_FAILOVER without a primary
	// querier; 10.6.109 does not.
	RequiredOnUpdateWhen map[string][]string `json:"required_on_update_when,omitempty"`

	// FactoryDefaults: the values a fresh site holds, as read before any
	// write, for fields whose default decides what a write must carry.
	FactoryDefaults map[string]string `json:"factory_defaults,omitempty"`

	// RequiresDeviceCapability names the capability an adopted device must
	// have stored before the controller accepts a write, when it has one:
	// bgp/config refuses every write until a gateway's stored udapi_caps
	// carries the routing bit. Empty means no such gate was measured.
	RequiresDeviceCapability string `json:"requires_device_capability,omitempty"`

	// RefusedOnPlatform: per product ("standalone", "unifi-os"), the reply a
	// write got, or "accepted". A setting a UniFi OS console owns is refused
	// there on every Network release, so this is a platform rule, not a
	// release one.
	RefusedOnPlatform map[string]string `json:"refused_on_platform,omitempty"`

	// SourceVerdictsWhen: on a branch (keyed as RequiredOnCreateWhen is), per
	// field, what a create got for each kind of value: the site's static WAN
	// address, an address the site does not own, "any", and so on.
	SourceVerdictsWhen map[string]map[string]map[string]string `json:"source_verdicts_when,omitempty"`

	// ValueVerdicts: per field, what a create got for each kind of value,
	// on every branch of the resource: "stored" when the value was stored
	// and read back as written, otherwise the refusal. It is
	// SourceVerdictsWhen for a resource whose verdicts do not turn on a
	// branch, the way RequiredOnCreate stands beside RequiredOnCreateWhen.
	ValueVerdicts map[string]map[string]string `json:"value_verdicts,omitempty"`

	// AbsentWhenUnset lists fields a read leaves out entirely, rather than
	// carrying "" or null, while they hold no value. A consumer reading the
	// object has to treat the missing key as unset, not as a field this
	// release lacks.
	AbsentWhenUnset []string `json:"absent_when_unset,omitempty"`

	// Enums: per enum-typed field, named by dotted path as RequiredOnCreate
	// names it ("source.matching_target", "areas[].area_type"), the
	// spellings a create was measured with and what became of each. The
	// controller's classes name an enum's constants but not always how they
	// are written: setting_preference's class declares AUTO and MANUAL and
	// no @JsonValue, yet the field reads back as auto and manual through a
	// serializer the class does not show. So no spelling is published until
	// a create has carried it and a read has returned it.
	Enums map[string]EnumVocabulary `json:"enums,omitempty"`

	// Branches lists every branch the applicability sweep measured, keyed
	// as RequiredOnCreateWhen is: the wire fields and values that select
	// it, sorted by field name and comma-joined
	// ("purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=manual").
	// A branch whose base body the controller refused is not listed, since
	// nothing was measured on it.
	Branches []string `json:"branches,omitempty"`

	// AppliesWhen: per wire field, the branches in Branches that store it:
	// stored on this branch, including the fields the branch's base body
	// sends. A branch is listed only because the controller stored its base
	// create, so a field the base body sent is stored there, though it was
	// never tried as a candidate on that branch. A branch that accepted the
	// field and dropped it, refused it, or could not measure it is not
	// listed for it.
	//
	// A field is present when some branch stored or dropped it, so an empty
	// list means tried and stored nowhere. A field every branch refused or
	// could not measure is absent, as is one no branch tried. Derived from
	// FieldOutcomes when a sweep is merged (behavior.DeriveAppliesWhen),
	// never recorded on its own.
	//
	// Branch keys can overlap: a dynamic-routing site-to-site network
	// matches both "purpose=site-vpn,vpn_type=ipsec-vpn" and the key that
	// adds ipsec_dynamic_routing=true. Read the most specific key an object
	// matches.
	AppliesWhen map[string][]string `json:"applies_when,omitempty"`

	// ReadOnly lists fields some branch stores but that a second write of a
	// different value left unchanged, on every branch that stores them and
	// was measured.
	ReadOnly []string `json:"read_only,omitempty"`

	// SecretInClear lists the secrets (SensitiveFieldsByCollection) a read
	// returned exactly as written, on every branch that stores them and was
	// measured. A secret missing here was masked, rewritten or not stored
	// somewhere, or was never measured.
	SecretInClear []string `json:"secret_in_clear,omitempty"`

	// ControllerPopulates: per branch in Branches, the wire fields a fresh
	// network created from the branch's base body comes back holding,
	// though the create did not send them. These are the defaults the
	// controller chose for that kind of network, which tells branches
	// apart where AppliesWhen does not: the controller stores nearly every
	// field on every branch, but fills in only some on its own.
	//
	// A field is listed when two identical creates both read it back with
	// the same value and that value is not blank (null, "", false, 0, an
	// empty list or an empty object). The base body's fields and the
	// branch key's fields are never listed, nor is a field that differs
	// between the two creates (an id, a timestamp, a generated key). An
	// empty list means the branch was measured and nothing was filled in.
	ControllerPopulates map[string][]string `json:"controller_populates,omitempty"`

	// FieldOutcomes: per branch in Branches, what each candidate field did
	// there, the full record AppliesWhen and ValidatedOn are drawn from. An
	// outcome is "stored", "stripped" (accepted and dropped), "refused
	// <status> <code> (sent <value>)", or "unmeasured: <reason>". A field
	// with no entry on a branch was not a candidate there: it is in the
	// branch's base body or key.
	//
	// A field the branch stored also has a "<field> invalid" entry, for the
	// create that wrote it a value its validation pattern refuses, of the
	// same JSON type: "refused ...", "stored" (kept as sent), "accepted,
	// not stored as sent", or "skipped: <reason>" when no such value exists
	// (a boolean, a field with no pattern) or the try measured nothing. A
	// secret's refusal gives the length of the value sent, never the value.
	FieldOutcomes map[string]map[string]string `json:"field_outcomes,omitempty"`

	// ValidatedOn: per wire field, the branches in Branches that refused a
	// value the field's pattern rules out, among those that stored a valid
	// one. It marks where the controller checks the field's value, which
	// storage does not show: a branch can keep a field it never validates.
	// A field is present when an invalid value was tried on some branch
	// (see FieldOutcomes), so an empty list means tried and accepted
	// everywhere; a field never tried is absent. A branch where the try
	// was skipped is not listed. Derived from FieldOutcomes when a sweep is
	// merged, never recorded on its own.
	ValidatedOn map[string][]string `json:"validated_on,omitempty"`

	// BranchBodies: per branch in Branches, the wire fields its base create
	// sent, the base body and the branch key both. The sweep tries every
	// other candidate there, so a field with no outcome on a branch must be
	// one of these; AppliesWhen counts it as stored only when it is, and
	// UnexplainedGaps names any that is not.
	BranchBodies map[string][]string `json:"branch_bodies,omitempty"`

	// StoredWhenWritten: per wire field path outside any branch, what a
	// write of a valid value did to it on an otherwise valid object, in
	// FieldOutcomes' terms ("stored", "accepted, not stored as sent",
	// "stripped", "refused ...", "unmeasured: ..."). It is FieldOutcomes for
	// a field no branch governs, kept apart so every FieldOutcomes key
	// stays a branch.
	StoredWhenWritten map[string]string `json:"stored_when_written,omitempty"`

	// Mirrors: per wire field, whether the controller stores it as one
	// value with a field another endpoint writes, measured both ways: a
	// write through either side is read back through the other. The value
	// names the other field as "<Go type>.<wire field>"
	// ("SettingIgmpSnooping.flood_unknown_multicast_for_network_ids"), or
	// is "none" when a write moved nothing elsewhere. Two resources over
	// one value would undo each other's writes.
	Mirrors map[string]string `json:"mirrors,omitempty"`

	// SideEffects: per wire field, the fields of other endpoints a write of
	// it changed, as comma-separated "<Go type>.<wire field>" in sorted
	// order, or "none" when it changed nothing elsewhere. Unlike Mirrors
	// the change runs one way: writing the other field back does not move
	// this one. A consumer that manages both still has two writers of one
	// stored value.
	SideEffects map[string]string `json:"side_effects,omitempty"`
}

// EnumVocabulary is what one enum-typed field was measured to take.
//
// Every spelling tried lands in exactly one of Accepted and Refused, or
// leaves its constant in Unmeasured. A spelling is a candidate the classes
// give (a constant name, or its @JsonValue string), a spelling a read
// returned for one of those, or, for a field the classes type as a plain
// string (NAT protocol), a value from a vocabulary already recorded.
type EnumVocabulary struct {
	// Accepted maps each spelling a create stored to the value a fresh read
	// returned for it. A spelling that maps to itself round-trips; one that
	// maps elsewhere was stored under another spelling, or rewritten to
	// another value altogether, and a client sending it will read back
	// something it did not write.
	Accepted map[string]string `json:"accepted,omitempty"`

	// Refused lists spellings a create was refused for on account of the
	// value itself: the controller's deserializer could not read it, or a
	// body the controller stores with another value was refused with this
	// one. A refusal that could be about some other field is not a
	// refusal of the spelling, and leaves the constant Unmeasured instead.
	Refused []string `json:"refused,omitempty"`

	// Unmeasured lists class constants no create could carry: every
	// spelling was refused for a reason other than the value (the branch
	// needs another object, a field this probe does not build), so whether
	// the controller takes the constant is unknown. A vocabulary with any
	// Unmeasured constant is never published as a closed list.
	Unmeasured []string `json:"unmeasured,omitempty"`
}

// IntRange is the smallest and largest value an integer field accepts.
type IntRange struct {
	Min int64 `json:"min"`
	Max int64 `json:"max"`
}

// Path is the artifact for the captured release, the one generation reads.
const Path = "schemas/behavior.json"

// FloorPath is the artifact for the floor release, the oldest the SDK still
// serves. Behaviour is measured per release, so a test talking to a floor
// controller compares against this one instead.
const FloorPath = "schemas/behavior.floor.json"

// active is the artifact Load and Write use. A test binary talks to one
// controller, so it is chosen once per run by SelectFor and defaults to the
// captured release's.
var active = Path

// SelectFor points Load and Write at the artifact recorded for the release
// a test run is talking to: Path for the captured release in schemas/VERSION,
// FloorPath for the floor in schemas/FLOOR_VERSION. Any other release has no
// artifact, and that is an error rather than a fallback, because comparing
// against another release's measurements reports a version difference as
// drift.
func SelectFor(root, running string) error {
	read := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(root, "schemas", name))
		return strings.TrimSpace(string(raw))
	}
	captured, floor := read("VERSION"), read("FLOOR_VERSION")
	switch running {
	case captured:
		active = Path
	case floor:
		active = FloorPath
	default:
		return fmt.Errorf("no behaviour artifact for UniFi Network %s: the captured release is %s and the floor is %q",
			running, captured, floor)
	}
	return nil
}

// Active is the artifact path Load and Write currently use, for messages.
func Active() string { return active }

// Load reads the artifact from root. A missing file is not an error -- it
// returns a zero Artifact and false, so a consumer that predates the artifact
// degrades to "nothing measured" rather than failing.
func Load(root string) (Artifact, bool, error) {
	return LoadAt(root, active)
}

// LoadAt reads the artifact at rel under root, whichever release it is for.
// The generator uses it to read the captured release's and the floor's side
// by side; tests go through Load and the release SelectFor chose.
func LoadAt(root, rel string) (Artifact, bool, error) {
	raw, err := os.ReadFile(filepath.Join(root, rel))
	if os.IsNotExist(err) {
		return Artifact{}, false, nil
	}
	if err != nil {
		return Artifact{}, false, err
	}
	var a Artifact
	if err := json.Unmarshal(raw, &a); err != nil {
		return Artifact{}, false, fmt.Errorf("parse %s: %w", rel, err)
	}
	return a, true, nil
}

// Write renders the artifact to root deterministically: sorted keys (via
// encoding/json), two-space indent, trailing newline, so a re-measure that
// found nothing new is a zero-line diff.
func Write(root string, a Artifact) error {
	return WriteAt(root, active, a)
}

// WriteAt renders the artifact as Write does, to rel under root, whichever
// release it is for.
func WriteAt(root, rel string, a Artifact) error {
	// sort slice values so an unordered probe result still diffs stably.
	for _, byField := range a.Ownership {
		for k := range byField {
			sort.Strings(byField[k])
		}
	}
	for _, byField := range a.UOSPins {
		for k := range byField {
			sort.Strings(byField[k])
		}
	}
	for k := range a.Discarded {
		sort.Strings(a.Discarded[k])
	}
	for _, w := range a.Writes {
		sort.Strings(w.NeverAssigned)
		sort.Strings(w.RequiredOnCreate)
		sort.Strings(w.RequiredOnUpdate)
		for k := range w.RequiredOnCreateWhen {
			sort.Strings(w.RequiredOnCreateWhen[k])
		}
		for _, v := range w.Enums {
			sort.Strings(v.Refused)
			sort.Strings(v.Unmeasured)
		}
		sort.Strings(w.Branches)
		for k := range w.AppliesWhen {
			sort.Strings(w.AppliesWhen[k])
		}
		sort.Strings(w.ReadOnly)
		sort.Strings(w.SecretInClear)
		for k := range w.ControllerPopulates {
			sort.Strings(w.ControllerPopulates[k])
		}
		for k := range w.ValidatedOn {
			sort.Strings(w.ValidatedOn[k])
		}
		for k := range w.BranchBodies {
			sort.Strings(w.BranchBodies[k])
		}
	}
	for _, w := range a.UOSWrites {
		sort.Strings(w.RequiredOnCreate)
		sort.Strings(w.RequiredOnUpdate)
		for k := range w.RequiredOnCreateWhen {
			sort.Strings(w.RequiredOnCreateWhen[k])
		}
	}
	raw, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return os.WriteFile(filepath.Join(root, rel), raw, 0o644)
}

// Value verdicts for an enum constant whose create is stored but whose
// effect on the rest of the collection decides whether a client may send
// it. FirewallPolicy's source EXTERNAL_SOURCE is one: on 10.6.109 and
// 11.0.104 the create is answered without an id and the collection then
// answers HTTP 500 to every listing.
const (
	// VerdictCollectionKept: stored, and the collection still lists. The
	// constant is as usable as any accepted one.
	VerdictCollectionKept = "stored; collection still lists"
	// VerdictCollectionBrokenPrefix starts the verdict for a constant whose
	// create leaves the collection unlistable, followed by what the listing
	// answered. A client must not send it.
	VerdictCollectionBrokenPrefix = "stored; afterwards the collection lists "
)
