//go:build integration

package unifi

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// The v2 objects are read from the controller's classes, which name each
// enum's constants but not always how the wire spells them: a constant can
// be written by name, by its @JsonValue string, or through a serializer the
// class does not show (Nat setting_preference declares AUTO and MANUAL and
// reads back auto and manual). So the generated fields are plain strings,
// and these probes measure the spelling: every candidate spelling of every
// constant is written on a create, the stored object is read back, and the
// outcome is recorded into WriteContract.Enums for the generator to publish.
//
// A spelling's outcome is one of three:
//
//   - stored, with whatever a fresh read returned for it; a returned
//     spelling the candidates did not include is then written too, so a
//     value a client reads back is also measured as a value it can send;
//   - refused, when the controller could not read the value at all (its
//     deserializer's error);
//   - unmeasured, when the create failed for any other reason -- the
//     constant's branch needs an object or a field this probe does not
//     build -- which says nothing about the spelling.
//
// Some constants are only written beside another enum's value (a weekly
// schedule beside its days, CUSTOM connection states beside the states). The
// needed value is spelled the way the controller takes it: each of its
// candidate spellings is tried in turn and the first one stored is used for
// the rest of the run. When none is stored, the constant is unmeasured and
// its fact names the spellings tried.
//
// A constant none of whose spellings was stored or refused is recorded as
// Unmeasured, and the generator then publishes no list for the field.

// v2EnumCandidates returns what the classes of the running release say an
// enum-typed field may carry. The captured release's side files are staged
// under schemas/fields/v2 by generation and are not in the tree, so a run
// without them reads the floor's tracked copy; a constant only the captured
// release has is then found by the controller's own constant list instead
// (see v2EnumField's oracle). ok is false when the side file read names no
// such field.
func v2EnumCandidates(t *testing.T, running, document, path string) (constants []string, jsonValues map[string]string, ok bool) {
	t.Helper()
	root, captured := capturedBehaviorVersion(t)
	file := filepath.Join(root, "schemas", "floor", "fields", "v2", document+".enum-candidates.json")
	if running == captured {
		staged := filepath.Join(root, "schemas", "fields", "v2", document+".enum-candidates.json")
		if _, err := os.Stat(staged); err == nil {
			file = staged
		}
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read the class enum candidates: %v", err)
	}
	var doc map[string]struct {
		Constants []string          `json:"constants"`
		JSONValue map[string]string `json:"json_value"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode %s: %v", file, err)
	}
	entry, found := doc[path]
	if !found || len(entry.Constants) == 0 {
		return nil, nil, false
	}
	return entry.Constants, entry.JSONValue, true
}

// v2Spellings lists a constant's candidate spellings: its name, then its
// @JsonValue string when the class has one that differs.
func v2Spellings(constant string, jsonValues map[string]string) []string {
	out := []string{constant}
	if v := jsonValues[constant]; v != "" && v != constant {
		out = append(out, v)
	}
	return out
}

// v2AcceptedSpelling returns the first candidate spelling of a base
// payload's enum field that a create stores, for a probe whose base body
// needs a value before it can measure anything else. only limits the search
// to one constant's spellings, for a base body that suits only that one; ""
// tries every constant. try creates the base with the spelling, cleans up,
// and reports whether it was stored.
func v2AcceptedSpelling(t *testing.T, running, document, path, only string, try func(spelling string) bool) string {
	t.Helper()
	constants, jsonValues, ok := v2EnumCandidates(t, running, document, path)
	if !ok {
		t.Fatalf("the classes name no constants for %s.%s; the base body cannot be built", document, path)
	}
	for _, constant := range constants {
		if only != "" && constant != only {
			continue
		}
		for _, spelling := range v2Spellings(constant, jsonValues) {
			if try(spelling) {
				return spelling
			}
		}
	}
	t.Fatalf("no candidate spelling of %s.%s made the base body create; nothing can be measured on it", document, path)
	return ""
}

// v2EnumCollection is a v2 collection a spelling probe writes to.
type v2EnumCollection struct {
	resource string // artifact key, the generated type name
	create   string // the path a create is POSTed to
	list     string // the collection read back to find what was stored
	item     string // the base a created object's id is appended to for DELETE
	// base returns a fresh known-good body, unique for n where the
	// controller refuses duplicates.
	base func(n int) map[string]any
	// enumPaths lists every enum-typed wire path the probe measures, so an
	// unreadable value is only blamed on the field under test when no other
	// enum field was set beside it.
	enumPaths []string
}

// v2EnumField is one enum-typed field a spelling probe measures.
type v2EnumField struct {
	document  string // the class side file, by document name ("FirewallPolicy")
	candidate string // the field's path in that file ("areas.area_type")
	wire      string // the artifact key, dotted with [] for a list of objects
	list      bool   // the field is a list of the enum, written with one element
	// needs returns what a create carrying the constant needs beside it,
	// by dotted path; a nil value removes the key, and a v2EnumNeed is
	// another enum's constant, written in whichever spelling the controller
	// takes. Nil needs nothing.
	needs func(constant string) map[string]any
}

// v2EnumNeed is a needs value that is another enum's constant. Its spelling
// is measured too, so the probe does not assume it: a create tries the
// constant's candidate spellings in turn, and the first one stored is used
// for the rest of the run.
type v2EnumNeed struct {
	document string // the class side file of the needed field
	path     string // the needed field's path in that file
	constant string
	list     bool // the needed field is a list of the enum, written with one element
}

func enumNeed(document, path, constant string) v2EnumNeed {
	return v2EnumNeed{document: document, path: path, constant: constant}
}

func enumNeedList(document, path, constant string) v2EnumNeed {
	return v2EnumNeed{document: document, path: path, constant: constant, list: true}
}

func (n v2EnumNeed) key() string { return n.document + "." + n.path + " " + n.constant }

// value is what the body carries for the need in one spelling.
func (n v2EnumNeed) value(spelling string) any {
	if n.list {
		return []string{spelling}
	}
	return spelling
}

// v2SetPath sets value at a dotted path in doc, creating objects on the way.
// A segment ending in "[]" addresses the first element of a list of
// objects, created when absent. A nil value deletes the key.
func v2SetPath(doc map[string]any, path string, value any) {
	parts := strings.Split(path, ".")
	cur := doc
	for _, part := range parts[:len(parts)-1] {
		name, isList := strings.CutSuffix(part, "[]")
		if !isList {
			next, _ := cur[name].(map[string]any)
			if next == nil {
				next = map[string]any{}
				cur[name] = next
			}
			cur = next
			continue
		}
		var first map[string]any
		switch l := cur[name].(type) {
		case []any:
			if len(l) > 0 {
				first, _ = l[0].(map[string]any)
			}
		case []map[string]any:
			if len(l) > 0 {
				first = l[0]
			}
		}
		if first == nil {
			first = map[string]any{}
		}
		cur[name] = []any{first}
		cur = first
	}
	last := parts[len(parts)-1]
	if value == nil {
		delete(cur, last)
		return
	}
	cur[last] = value
}

// v2ReadPath reads the value at a dotted path the way v2SetPath writes it,
// taking the first element of any list on the way, the leaf included.
func v2ReadPath(doc map[string]any, path string) any {
	var cur any = doc
	for _, part := range strings.Split(path, ".") {
		m, _ := cur.(map[string]any)
		if m == nil {
			return nil
		}
		cur = m[strings.TrimSuffix(part, "[]")]
		if l, ok := cur.([]any); ok {
			if len(l) == 0 {
				return nil
			}
			cur = l[0]
		}
	}
	return cur
}

// unreadableValue reports whether a refused v2 write was refused because
// the controller could not read a value at all -- Jackson's deserialization
// failure, which names the type it could not build -- rather than by a
// validator that read the body and objected to something in it.
func unreadableValue(body map[string]any) bool {
	msg := v2ErrMessage(body)
	if enumClassRe.MatchString(msg) {
		return true
	}
	lower := strings.ToLower(msg)
	for _, marker := range []string{"cannot deserialize", "json parse error", "cannot construct instance"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// v2EnumRun measures enum spellings on one collection and gathers the facts
// and vocabularies a probe checks and records.
type v2EnumRun struct {
	ctx     context.Context
	t       *testing.T
	s       *controllertest.Session
	running string
	c       v2EnumCollection
	n       int
	facts   map[string]string
	vocab   map[string]behavior.EnumVocabulary
	// needSpelling holds, by v2EnumNeed.key, the spelling of a needed
	// constant that a create stored.
	needSpelling map[string]string
	// broken is set once the listing stops answering and deleting what
	// broke it did not bring it back. No create after it is attempted:
	// nothing it stored could be read back.
	broken string
	// lastListing is what the listing answered after the latest create, ""
	// for a JSON 200.
	lastListing string
	// attempts holds, by fact key, the status the spelling's last create was
	// answered with and lastListing after it, for a verdict a probe draws
	// from one spelling (FirewallPolicy EXTERNAL_SOURCE).
	attempts map[string]v2EnumAttempt
}

// v2EnumAttempt is one spelling's last create: its status and what the
// listing answered after it.
type v2EnumAttempt struct {
	status  int
	listing string
}

func newV2EnumRun(ctx context.Context, t *testing.T, s *controllertest.Session, running string, c v2EnumCollection) *v2EnumRun {
	return &v2EnumRun{
		ctx: ctx, t: t, s: s, running: running, c: c,
		facts: map[string]string{}, vocab: map[string]behavior.EnumVocabulary{},
		needSpelling: map[string]string{}, attempts: map[string]v2EnumAttempt{},
	}
}

// needSpellings lists the spellings a create tries for a needed constant:
// the one a create already stored, or else its name, its lowercase form and
// its @JsonValue string.
func (r *v2EnumRun) needSpellings(n v2EnumNeed) []string {
	if s, ok := r.needSpelling[n.key()]; ok {
		return []string{s}
	}
	_, jsonValues, _ := v2EnumCandidates(r.t, r.running, n.document, n.path)
	out := []string{n.constant}
	for _, s := range []string{strings.ToLower(n.constant), jsonValues[n.constant]} {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// needCombos splits needs into its fixed values and every combination of
// spellings for its v2EnumNeed values, in the order a create tries them.
// There is always at least one combination, empty when nothing is an enum
// need.
func (r *v2EnumRun) needCombos(needs map[string]any) (fixed map[string]any, combos []map[string]string) {
	fixed = map[string]any{}
	combos = []map[string]string{{}}
	for _, path := range slices.Sorted(maps.Keys(needs)) {
		n, ok := needs[path].(v2EnumNeed)
		if !ok {
			fixed[path] = needs[path]
			continue
		}
		var next []map[string]string
		for _, combo := range combos {
			for _, s := range r.needSpellings(n) {
				c := maps.Clone(combo)
				c[path] = s
				next = append(next, c)
			}
		}
		combos = next
	}
	return fixed, combos
}

// find reads the collection back and returns the stored object with id, or
// nil, or what the listing answered instead of a JSON 200. Not every v2
// collection has a by-id GET, so the listing is the one read every
// collection shares.
func (r *v2EnumRun) find(id string) (stored map[string]any, broken string) {
	items, broken := v2Listing(r.ctx, r.s, r.c.list)
	if broken != "" {
		return nil, broken
	}
	for _, item := range items {
		if m, _ := item.(map[string]any); m != nil && objectID(m) == id {
			return m, ""
		}
	}
	return nil, ""
}

// remove deletes a created object. A leftover one can collide with every
// later create (OSPF allows one router), turning the rest of the run into
// verdicts about the leftover, so a failed delete stops the test.
func (r *v2EnumRun) remove(id string) {
	if body, status, err := r.s.DeleteJSON(r.ctx, r.c.item+"/"+id); status/100 != 2 {
		r.t.Fatalf("delete %s/%s (HTTP %d): %v %v", r.c.item, id, status, body, err)
	}
}

// create posts doc and, when it was stored, reads the stored object back and
// deletes it. stored is nil when the create was refused.
//
// A create can leave the listing answering HTTP 500: one the controller
// crashed on may still have stored something, and one it accepted may have
// stored what the listing then fails on. That is the create's outcome, said
// in its refusal message. An accepted object is deleted by id and the
// listing read again; when it stays broken, or the create gave no id to
// delete by, the run stops creating and every later outcome is unmeasured.
func (r *v2EnumRun) create(doc map[string]any) (status int, refusal map[string]any, stored map[string]any) {
	if r.broken != "" {
		return 0, map[string]any{"message": "not attempted: " + r.broken}, nil
	}
	body, status, err := r.s.PostJSON(r.ctx, r.c.create, doc)
	if status == 0 {
		r.t.Fatalf("transport to %s: %v", r.c.create, err)
	}
	r.lastListing = ""
	m, _ := body.(map[string]any)
	if status/100 != 2 {
		if status/100 == 5 {
			if _, b := v2Listing(r.ctx, r.s, r.c.list); b != "" {
				r.lastListing = b
				r.broken = fmt.Sprintf("the listing answers %s since a create answered HTTP %d", b, status)
				r.t.Logf("%s", r.broken)
				return status, map[string]any{"message": fmt.Sprintf("%s; the listing answers %s from then on", v2ErrMessage(m), b)}, nil
			}
		}
		return status, m, nil
	}
	id := objectID(firstData(r.t, body))
	if id == "" {
		return status, map[string]any{"message": "accepted with no id"}, nil
	}
	stored, broken := r.find(id)
	r.remove(id)
	if broken != "" {
		r.lastListing = broken
		msg := fmt.Sprintf("accepted, then the listing answers %s until it is deleted", broken)
		if _, again := v2Listing(r.ctx, r.s, r.c.list); again != "" {
			r.broken = fmt.Sprintf("the listing answers %s since a create was accepted", again)
			r.t.Logf("%s", r.broken)
			msg = fmt.Sprintf("accepted, then the listing answers %s, still after deleting it", broken)
		}
		return status, map[string]any{"message": msg}, nil
	}
	if stored == nil {
		return status, map[string]any{"message": "accepted but absent on reread"}, nil
	}
	return status, nil, stored
}

// body builds the n-th base body with the given dotted-path overrides.
func (r *v2EnumRun) body(set map[string]any) map[string]any {
	r.n++
	doc := r.c.base(r.n)
	for _, path := range slices.Sorted(maps.Keys(set)) {
		v2SetPath(doc, path, set[path])
	}
	return doc
}

// oracle asks the controller to name the field's constants by handing it a
// value it cannot read. A field the classes declare an enum but whose write
// DTO takes any string (the ICMP type names) stores the bogus value instead,
// which is logged as its own fact.
func (r *v2EnumRun) oracle(f v2EnumField) []string {
	bogus := any("NOT_A_VALID_VALUE_XYZ")
	if f.list {
		bogus = []string{"NOT_A_VALID_VALUE_XYZ"}
	}
	status, refusal, stored := r.create(r.body(map[string]any{f.wire: bogus}))
	key := f.wire + " oracle"
	if stored != nil {
		r.facts[key] = fmt.Sprintf("stored an unknown value as %v", v2ReadPath(stored, f.wire))
		return nil
	}
	match := enumClassRe.FindStringSubmatch(v2ErrMessage(refusal))
	if match == nil {
		r.facts[key] = fmt.Sprintf("no constant list (HTTP %d %s)", status, v2Rejection(refusal))
		return nil
	}
	names := strings.Split(match[1], ", ")
	slices.Sort(names)
	r.facts[key] = strings.Join(names, "|")
	return names
}

// measure records one field's vocabulary, or nothing when neither the
// classes nor the controller name any constant for it.
func (r *v2EnumRun) measure(f v2EnumField) {
	t := r.t
	constants, jsonValues, _ := v2EnumCandidates(t, r.running, f.document, f.candidate)
	// The controller lists constants as the wire spells them, so a listed
	// name is the class's constant when it matches the name or the
	// @JsonValue string, ignoring case if need be; only one that matches no
	// constant is new. Its listed name is the one spelling it has.
	listed, classLacks, _ := matchEnumNames(constants, jsonValues, r.oracle(f))
	for _, c := range classLacks {
		t.Logf("%s: the controller names constant %s, which the class side file read lacks", f.wire, c)
		constants = append(constants, c)
	}
	if len(constants) == 0 {
		r.facts[f.wire] = "no candidate constants"
		return
	}
	// A returned spelling that belongs to another constant (an unknown ICMP
	// type stored as ANY) is that constant's to measure, not this one's.
	// A constant's candidates are its name, its @JsonValue string, and the
	// spelling the controller's own refusal lists for it, verbatim: Nat's
	// setting_preference lists AUTO and MANUAL as auto and manual, which
	// neither of the first two is.
	spellings := func(c string) []string {
		out := v2Spellings(c, jsonValues)
		if l := listed[c]; l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
		return out
	}
	owner := map[string]string{}
	for _, c := range constants {
		for _, s := range spellings(c) {
			owner[s] = c
		}
	}

	vocab := behavior.EnumVocabulary{Accepted: map[string]string{}}
	tried := map[string]bool{}
	for _, constant := range constants {
		var needs map[string]any
		if f.needs != nil {
			needs = f.needs(constant)
		}
		blameable := true
		for path := range needs {
			if slices.Contains(r.c.enumPaths, path) {
				blameable = false
			}
		}
		// measured is set by a spelling stored or refused for its value,
		// accepted by one stored, and unsure by one that measured neither.
		// A constant with no spelling stored and one unsure is unmeasured:
		// the unsure spelling may be the one the controller takes (OSPF
		// md5 needs a key the probe does not send, while MD5 is refused).
		measured, accepted, unsure := false, false, false
		queue := spellings(constant)
		for len(queue) > 0 {
			spelling := queue[0]
			queue = queue[1:]
			if tried[spelling] {
				continue
			}
			tried[spelling] = true

			// Each combination of the needed constants' spellings is tried
			// until one is stored. A refusal is not the spelling's while a
			// needed spelling may be at fault, so it moves on to the next.
			fixed, combos := r.needCombos(needs)
			var (
				status  int
				refusal map[string]any
				stored  map[string]any
			)
			triedNeeds := map[string][]string{}
			for _, combo := range combos {
				set := maps.Clone(fixed)
				for path, s := range combo {
					set[path] = needs[path].(v2EnumNeed).value(s)
					if !slices.Contains(triedNeeds[path], s) {
						triedNeeds[path] = append(triedNeeds[path], s)
					}
				}
				if f.list {
					set[f.wire] = []string{spelling}
				} else {
					set[f.wire] = spelling
				}
				status, refusal, stored = r.create(r.body(set))
				if stored != nil {
					for path, s := range combo {
						r.needSpelling[needs[path].(v2EnumNeed).key()] = s
					}
					break
				}
				if blameable && unreadableValue(refusal) {
					break
				}
				if len(combos) > 1 {
					t.Logf("%s %s with %v: %s", f.wire, spelling, combo, v2ErrMessage(refusal))
				}
			}
			key := f.wire + " " + spelling
			if status != 0 {
				r.attempts[key] = v2EnumAttempt{status: status, listing: r.lastListing}
			}
			switch {
			case stored != nil:
				read := v2ReadPath(stored, f.wire)
				returned := fmt.Sprint(read)
				vocab.Accepted[spelling] = returned
				r.facts[key] = "stored as " + returned
				measured, accepted = true, true
				// A later field that needs this constant can use the
				// spelling straight away.
				own := v2EnumNeed{document: f.document, path: f.candidate, constant: constant}.key()
				if _, ok := r.needSpelling[own]; !ok {
					r.needSpelling[own] = spelling
				}
				// Only a string read back is a spelling to try in turn; a
				// missing key reads as <nil> and is no value at all.
				str, isString := read.(string)
				if o, ok := owner[str]; isString && str != "" && (!ok || o == constant) && !tried[str] {
					queue = append(queue, str)
				}
			case status/100 != 2 && blameable && unreadableValue(refusal):
				vocab.Refused = append(vocab.Refused, spelling)
				r.facts[key] = fmt.Sprintf("refused %d unreadable", status)
				measured = true
				t.Logf("%s: refused: %s", key, v2ErrMessage(refusal))
			default:
				unsure = true
				r.facts[key] = fmt.Sprintf("unmeasured %d %s", status, v2Rejection(refusal))
				// A needed constant none of whose spellings was stored is
				// the likelier reason, so the fact names what was tried.
				for _, path := range slices.Sorted(maps.Keys(triedNeeds)) {
					r.facts[key] += fmt.Sprintf(" with %s as %s", path, strings.Join(triedNeeds[path], "|"))
				}
				t.Logf("%s: unmeasured: %s", key, v2ErrMessage(refusal))
			}
		}
		if !measured || (unsure && !accepted) {
			vocab.Unmeasured = append(vocab.Unmeasured, constant)
		}
	}
	if len(vocab.Accepted) == 0 {
		vocab.Accepted = nil
	}
	r.vocab[f.wire] = vocab
}

// finish records the vocabularies under BEHAVIOR_WRITE and checks the facts
// against recorded, the answers pinned for each lane. Each field's vocabulary
// replaces what was recorded for it: a spelling that stopped being accepted
// has to leave the artifact.
func (r *v2EnumRun) finish(probe string, recorded map[string]map[string]string) {
	t := r.t
	if behaviorWriteRequested() && len(r.vocab) > 0 {
		root, _ := capturedBehaviorVersion(t)
		mergeBehaviorArtifact(t, root, r.running, func(a *behavior.Artifact) {
			if a.Writes == nil {
				a.Writes = map[string]behavior.WriteContract{}
			}
			w := a.Writes[r.c.resource]
			if w.Enums == nil {
				w.Enums = map[string]behavior.EnumVocabulary{}
			}
			maps.Copy(w.Enums, r.vocab)
			a.Writes[r.c.resource] = w
		})
		t.Logf("recorded %d %s enum vocabularies", len(r.vocab), r.c.resource)
	}
	checkFacts(t, probe, r.running, r.facts, recorded)
}

// v2EnumPaths lists the artifact keys of fields, for v2EnumCollection.enumPaths.
func v2EnumPaths(fields []v2EnumField) []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = f.wire
	}
	return out
}

// scheduleNeeds is what a schedule mode other than ALWAYS is given: every
// time and date field any mode reads, so a mode is refused only for the
// mode. day is a repeat_on_days candidate constant of document's class.
func scheduleNeeds(document, prefix, constant, day string) map[string]any {
	if constant == "ALWAYS" {
		return nil
	}
	return map[string]any{
		prefix + "time_all_day":     false,
		prefix + "time_range_start": "09:00",
		prefix + "time_range_end":   "17:00",
		prefix + "date":             "2027-01-15",
		prefix + "date_start":       "2027-01-01",
		prefix + "date_end":         "2027-12-31",
		prefix + "repeat_on_days":   enumNeedList(document, prefix+"repeat_on_days", day),
	}
}

// firstConstant returns a field's first class constant, for a needs value
// that has to be some valid member of another enum.
func firstConstant(t *testing.T, running, document, path string) string {
	t.Helper()
	constants, _, ok := v2EnumCandidates(t, running, document, path)
	if !ok {
		t.Fatalf("the classes name no constants for %s.%s", document, path)
	}
	return constants[0]
}

// TestIntegrationV2EnumFirewallPolicy measures the spelling of every enum
// field a firewall policy carries. The policy runs from the internal zone to
// the external one, the zone kinds that admit network and web matching (a
// custom zone refuses them before reading anything else). A record run also
// writes the source EXTERNAL_SOURCE create's outcome into FirewallPolicy
// value_verdicts (see externalSourceVerdict).
func TestIntegrationV2EnumFirewallPolicy(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 40*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	zones := migrateToZoneBasedFirewall(ctx, t, s, c.Site)
	internal, external := zones["internal"], zones["external"]
	lan := firstNetworkIDForPurpose(ctx, t, s, c.Site, PurposeCorporate)
	path := "/v2/api/site/" + c.Site + "/firewall-policies"

	action := ""
	base := func(n int) map[string]any {
		doc := firewallPolicyProbeBase(fmt.Sprintf("enum-spelling-%d", n), 26000+n, internal, external)
		doc["create_allow_respond"] = false
		if action != "" {
			doc["action"] = action
		}
		return doc
	}
	coll := v2EnumCollection{resource: "FirewallPolicy", create: path, list: path, item: path, base: base}
	run := newV2EnumRun(ctx, t, s, running, coll)
	action = v2AcceptedSpelling(t, running, "FirewallPolicy", "action", "", func(spelling string) bool {
		doc := run.body(nil)
		doc["action"] = spelling
		_, _, stored := run.create(doc)
		return stored != nil
	})
	t.Logf("base policies use action %s", action)

	day := firstConstant(t, running, "FirewallPolicy", "schedule.repeat_on_days")
	state := firstConstant(t, running, "FirewallPolicy", "connection_states")
	specific := func(side string) v2EnumNeed {
		return enumNeed("FirewallPolicy", side+".matching_target_type", "SPECIFIC")
	}
	ipVersion := func(constant string) v2EnumNeed { return enumNeed("FirewallPolicy", "ip_version", constant) }
	targets := func(side string) func(string) map[string]any {
		return func(constant string) map[string]any {
			p := side + "."
			switch constant {
			case "IP":
				return map[string]any{p + "matching_target_type": specific(side), p + "ips": []string{"192.0.2.10"}}
			case "NETWORK":
				return map[string]any{p + "matching_target_type": specific(side), p + "network_ids": []string{lan}}
			case "REGION":
				return map[string]any{p + "regions": []string{"US"}}
			case "WEB":
				return map[string]any{p + "matching_target_type": specific(side), p + "web_domains": []string{"example.com"}}
			case "CLIENT":
				return map[string]any{p + "client_macs": []string{"02:00:00:00:00:01"}}
			case "MAC":
				return map[string]any{p + "macs": []string{"02:00:00:00:00:01"}}
			case "IID":
				return map[string]any{p + "iid": "::1:2:3:4/::ffff:ffff:ffff:ffff", "ip_version": ipVersion("IPV6")}
			}
			return nil
		}
	}
	targetType := func(side string) func(string) map[string]any {
		return func(string) map[string]any {
			return map[string]any{
				side + ".matching_target": enumNeed("FirewallPolicy", side+".matching_target", "IP"),
				side + ".ips":             []string{"192.0.2.10"},
			}
		}
	}
	portType := func(side string) func(string) map[string]any {
		return func(constant string) map[string]any {
			set := map[string]any{"protocol": "tcp"}
			if constant == "SPECIFIC" {
				set[side+".port"] = "443"
			}
			return set
		}
	}
	fields := []v2EnumField{
		{document: "FirewallPolicy", candidate: "action", wire: "action"},
		{
			document: "FirewallPolicy", candidate: "connection_state_type", wire: "connection_state_type",
			needs: func(constant string) map[string]any {
				if constant == "CUSTOM" {
					return map[string]any{"connection_states": enumNeedList("FirewallPolicy", "connection_states", state)}
				}
				return nil
			},
		},
		{
			document: "FirewallPolicy", candidate: "connection_states", wire: "connection_states", list: true,
			needs: func(string) map[string]any {
				return map[string]any{"connection_state_type": enumNeed("FirewallPolicy", "connection_state_type", "CUSTOM")}
			},
		},
		{document: "FirewallPolicy", candidate: "ip_version", wire: "ip_version"},
		{
			document: "FirewallPolicy", candidate: "match_ip_sec_type", wire: "match_ip_sec_type",
			needs: func(string) map[string]any { return map[string]any{"match_ip_sec": true} },
		},
		{
			document: "FirewallPolicy", candidate: "icmp_typename", wire: "icmp_typename",
			needs: func(string) map[string]any {
				return map[string]any{"protocol": "icmp", "ip_version": ipVersion("IPV4")}
			},
		},
		{
			document: "FirewallPolicy", candidate: "icmp_v6_typename", wire: "icmp_v6_typename",
			needs: func(string) map[string]any {
				return map[string]any{"protocol": "icmpv6", "ip_version": ipVersion("IPV6")}
			},
		},
		{document: "FirewallPolicy", candidate: "origin_type", wire: "origin_type"},
		{
			document: "FirewallPolicy", candidate: "schedule.mode", wire: "schedule.mode",
			needs: func(constant string) map[string]any {
				return scheduleNeeds("FirewallPolicy", "schedule.", constant, day)
			},
		},
		{
			document: "FirewallPolicy", candidate: "schedule.repeat_on_days", wire: "schedule.repeat_on_days", list: true,
			needs: func(string) map[string]any {
				set := scheduleNeeds("FirewallPolicy", "schedule.", "EVERY_WEEK", day)
				delete(set, "schedule.repeat_on_days")
				set["schedule.mode"] = enumNeed("FirewallPolicy", "schedule.mode", "EVERY_WEEK")
				return set
			},
		},
		{document: "FirewallPolicy", candidate: "destination.matching_target", wire: "destination.matching_target", needs: targets("destination")},
		{document: "FirewallPolicy", candidate: "source.matching_target_type", wire: "source.matching_target_type", needs: targetType("source")},
		{document: "FirewallPolicy", candidate: "destination.matching_target_type", wire: "destination.matching_target_type", needs: targetType("destination")},
		{document: "FirewallPolicy", candidate: "source.port_matching_type", wire: "source.port_matching_type", needs: portType("source")},
		{document: "FirewallPolicy", candidate: "destination.port_matching_type", wire: "destination.port_matching_type", needs: portType("destination")},
		{
			document: "FirewallPolicy", candidate: "destination.web_matching_type", wire: "destination.web_matching_type",
			needs: func(constant string) map[string]any {
				set := map[string]any{
					"destination.matching_target":      enumNeed("FirewallPolicy", "destination.matching_target", "WEB"),
					"destination.matching_target_type": specific("destination"),
				}
				if constant == "CUSTOM" {
					set["destination.web_domains"] = []string{"example.com"}
				}
				return set
			},
		},
		// Last: on 10.6.109 and 11.0.104 the listing was seen answering
		// HTTP 500 straight after an EXTERNAL_SOURCE create the controller
		// answered without a JSON body, and nothing after a broken listing
		// can be read back.
		{document: "FirewallPolicy", candidate: "source.matching_target", wire: "source.matching_target", needs: targets("source")},
	}
	run.c.enumPaths = v2EnumPaths(fields)
	for _, f := range fields {
		run.measure(f)
	}
	if a, ok := run.attempts["source.matching_target EXTERNAL_SOURCE"]; ok && behaviorWriteRequested() {
		if v, ok := externalSourceVerdict(a.status, a.listing); ok {
			recordExternalSourceVerdict(t, root, running, v)
		}
	}
	run.finish("V2EnumFirewallPolicy", v2EnumFirewallPolicyFacts)
}

// TestIntegrationV2EnumNat measures the spelling of every enum field a NAT
// rule carries, address_matching_type included on a release whose classes
// or controller name it.
func TestIntegrationV2EnumNat(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 25*time.Minute)
	_, _, running := behaviorGate(ctx, t, s, c.Site)
	wanID := ensureWANNetwork(ctx, t, s, c.Site)
	if wanID == "" {
		t.Fatal("no WAN network; every NAT create would fail for the wrong reason")
	}
	lan := firstNetworkIDForPurpose(ctx, t, s, c.Site, PurposeCorporate)
	group := seedAddressGroup(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/nat"

	filter := func() map[string]any {
		return map[string]any{"filter_type": "NONE", "firewall_group_ids": []string{}, "invert_address": false, "invert_port": false}
	}
	// branch is what each type needs beside its own value; MASQUERADE's is
	// the base the other fields are measured on.
	branch := func(constant string) map[string]any {
		switch constant {
		case "SNAT":
			return map[string]any{"out_interface": wanID, "ip_address": "203.0.113.7"}
		case "DNAT":
			return natDNATBranch(wanID)
		}
		return map[string]any{"out_interface": wanID}
	}
	natType := ""
	base := func(n int) map[string]any {
		return map[string]any{
			"enabled": true, "type": natType, "ip_version": "IPV4", "protocol": "all",
			"out_interface": wanID, "description": fmt.Sprintf("enum-spelling-%d", n),
			"rule_index":    32000 + n,
			"source_filter": filter(), "destination_filter": filter(),
		}
	}
	coll := v2EnumCollection{resource: "Nat", create: path, list: path, item: path, base: base}
	run := newV2EnumRun(ctx, t, s, running, coll)
	// The base is MASQUERADE's body, so only that constant's spellings can
	// stand in it.
	natType = v2AcceptedSpelling(t, running, "Nat", "type", "MASQUERADE", func(spelling string) bool {
		doc := run.body(nil)
		doc["type"] = spelling
		_, _, stored := run.create(doc)
		return stored != nil
	})
	t.Logf("base rules use type %s", natType)

	filterNeeds := func(side string) func(string) map[string]any {
		return func(constant string) map[string]any {
			p := side + "."
			switch constant {
			case "ADDRESS_AND_PORT":
				return map[string]any{p + "address": "192.0.2.0/24"}
			case "NETWORK_CONF":
				return map[string]any{p + "network_conf_id": lan}
			case "FIREWALL_GROUPS":
				return map[string]any{p + "firewall_group_ids": []string{group}}
			case "IID_AND_PORT":
				return map[string]any{p + "iid": "::1:2:3:4/::ffff:ffff:ffff:ffff", "ip_version": "IPV6"}
			}
			return nil
		}
	}
	addressNeeds := func(side string) func(string) map[string]any {
		return func(string) map[string]any {
			return map[string]any{side + ".filter_type": "ADDRESS_AND_PORT", side + ".address": "192.0.2.0/24"}
		}
	}
	fields := []v2EnumField{
		{document: "Nat", candidate: "type", wire: "type", needs: branch},
		{document: "Nat", candidate: "ip_version", wire: "ip_version"},
		{document: "Nat", candidate: "setting_preference", wire: "setting_preference"},
		{document: "Nat", candidate: "source_filter.filter_type", wire: "source_filter.filter_type", needs: filterNeeds("source_filter")},
		{document: "Nat", candidate: "destination_filter.filter_type", wire: "destination_filter.filter_type", needs: filterNeeds("destination_filter")},
		{document: "Nat", candidate: "source_filter.address_matching_type", wire: "source_filter.address_matching_type", needs: addressNeeds("source_filter")},
		{document: "Nat", candidate: "destination_filter.address_matching_type", wire: "destination_filter.address_matching_type", needs: addressNeeds("destination_filter")},
	}
	run.c.enumPaths = v2EnumPaths(fields)
	for _, f := range fields {
		run.measure(f)
	}
	run.finish("V2EnumNat", v2EnumNatFacts)
}

// seedAddressGroup creates a v1 address group for a filter that matches on
// firewall groups, and removes it when the test ends.
func seedAddressGroup(ctx context.Context, t *testing.T, s *controllertest.Session, site string) string {
	t.Helper()
	body, status, err := s.PostJSON(ctx, "/api/s/"+site+"/rest/firewallgroup", map[string]any{
		"name": "enum-spelling-group", "group_type": "address-group", "group_members": []string{"192.0.2.1"},
	})
	if status/100 != 2 {
		t.Logf("no address group to match on (HTTP %d, %v): FIREWALL_GROUPS will be unmeasured", status, err)
		return ""
	}
	id := objectID(firstData(t, body))
	t.Cleanup(func() {
		s.DeleteJSON(context.WithoutCancel(ctx), "/api/s/"+site+"/rest/firewallgroup/"+id) //nolint:errcheck
	})
	return id
}

// TestIntegrationV2EnumDNSRecord measures the record_type spellings, each
// with a value its type can hold. The type bodies follow what 10.6.109 and
// 11.0.104 refuse with api.err.StaticDnsRecordInvalidParameters: MX and TXT
// take no ttl, an NS target must be an IP address, and an SRV key's first
// two labels must name a service and a protocol, each starting with an
// underscore.
func TestIntegrationV2EnumDNSRecord(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 15*time.Minute)
	_, _, running := behaviorGate(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/static-dns"

	base := func(n int) map[string]any {
		return map[string]any{
			"enabled": true, "record_type": "A", "ttl": 3600,
			"key": fmt.Sprintf("e%d.enum-spelling.example.com", n), "value": "192.0.2.10",
		}
	}
	values := map[string]map[string]any{
		"AAAA":  {"value": "2001:db8::10"},
		"CNAME": {"value": "target.example.com"},
		"MX":    {"value": "mail.example.com", "priority": 10, "ttl": nil},
		"NS":    {"value": "192.0.2.53"},
		"SRV": {
			"key": "_sip._tcp.srv.enum-spelling.example.com", "value": "srv.example.com",
			"port": 5060, "priority": 10, "weight": 20,
		},
		"TXT": {"value": "probe", "ttl": nil},
	}
	fields := []v2EnumField{{
		document: "DnsRecord", candidate: "record_type", wire: "record_type",
		needs: func(constant string) map[string]any { return values[constant] },
	}}
	coll := v2EnumCollection{resource: "DNSRecord", create: path, list: path, item: path, base: base, enumPaths: v2EnumPaths(fields)}
	run := newV2EnumRun(ctx, t, s, running, coll)
	for _, f := range fields {
		run.measure(f)
	}
	run.finish("V2EnumDNSRecord", v2EnumDNSRecordFacts)
}

// TestIntegrationV2EnumTrafficRoute measures the traffic route's enum
// spellings on the body the write-contract probe creates, which carries a
// value in every filter list.
func TestIntegrationV2EnumTrafficRoute(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 20*time.Minute)
	_, _, running := behaviorGate(ctx, t, s, c.Site)
	wanID := seedTrafficRouteWAN(ctx, t, s, c.Site)
	lanID := firstNetworkIDForPurpose(ctx, t, s, c.Site, PurposeCorporate)
	path := "/v2/api/site/" + c.Site + "/trafficroutes"

	base := func(n int) map[string]any {
		return map[string]any{
			"description":         fmt.Sprintf("enum-spelling-%d", n),
			"enabled":             true,
			"network_id":          wanID,
			"kill_switch_enabled": true,
			"matching_target":     "IP",
			"next_hop":            "192.0.2.1",
			"domains": []any{map[string]any{
				"domain": "example.com", "ports": []any{8080},
			}},
			"ip_addresses": []any{map[string]any{
				"ip_or_subnet": "192.0.2.0/24", "ip_version": "v4", "ports": []any{443},
			}},
			"ip_ranges": []any{map[string]any{
				"ip_start": "198.51.100.10", "ip_stop": "198.51.100.20", "ip_version": "v4",
			}},
			"regions":        []any{"US"},
			"target_devices": []any{map[string]any{"type": "NETWORK", "network_id": lanID}},
		}
	}
	fields := []v2EnumField{
		{
			document: "TrafficRoute", candidate: "matching_target", wire: "matching_target",
			needs: func(constant string) map[string]any {
				if constant == "INTERNET" {
					return map[string]any{"domains": nil, "ip_addresses": nil, "ip_ranges": nil, "regions": nil}
				}
				return nil
			},
		},
		{
			document: "TrafficRoute", candidate: "ip_addresses.ip_version", wire: "ip_addresses[].ip_version",
			needs: func(constant string) map[string]any {
				if constant == "V6" {
					return map[string]any{"ip_addresses[].ip_or_subnet": "2001:db8::/64"}
				}
				return nil
			},
		},
		{
			document: "TrafficRoute", candidate: "ip_ranges.ip_version", wire: "ip_ranges[].ip_version",
			needs: func(constant string) map[string]any {
				if constant == "V6" {
					return map[string]any{"ip_ranges[].ip_start": "2001:db8::10", "ip_ranges[].ip_stop": "2001:db8::20"}
				}
				return nil
			},
		},
		{
			document: "TrafficRoute", candidate: "target_devices.type", wire: "target_devices[].type",
			needs: func(constant string) map[string]any {
				switch constant {
				case "ALL_CLIENTS":
					return map[string]any{"target_devices[].network_id": nil}
				case "CLIENT":
					return map[string]any{"target_devices[].network_id": nil, "target_devices[].client_mac": "02:00:00:00:00:01"}
				}
				return nil
			},
		},
		{document: "TrafficRoute", candidate: "origin_type", wire: "origin_type"},
	}
	coll := v2EnumCollection{resource: "TrafficRoute", create: path, list: path, item: path, base: base, enumPaths: v2EnumPaths(fields)}
	run := newV2EnumRun(ctx, t, s, running, coll)
	for _, f := range fields {
		run.measure(f)
	}
	run.finish("V2EnumTrafficRoute", v2EnumTrafficRouteFacts)
}

// TestIntegrationV2EnumOSPFRouter measures the OSPF router's enum spellings.
// The controller allows one router per site, so each create is deleted
// before the next, and a failed delete stops the run.
func TestIntegrationV2EnumOSPFRouter(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 15*time.Minute)
	_, _, running := behaviorGate(ctx, t, s, c.Site)
	lanID := defaultLANNetworkID(ctx, t, s, c.Site)
	if lanID == "" {
		t.Fatal("no corporate network to put in the OSPF area")
	}
	path := "/v2/api/site/" + c.Site + "/ospf/router"

	base := func(int) map[string]any {
		return map[string]any{
			"enabled":                       true,
			"router_id":                     "0.0.0.1",
			"announce_default_route":        false,
			"redistribute_bgp_routes":       false,
			"redistribute_connected_routes": false,
			"redistribute_static_routes":    false,
			"interfaces":                    []any{},
			"areas": []any{map[string]any{
				"area_id": "0.0.0.0", "area_type": "normal", "name": "enum-spelling", "network_ids": []string{lanID},
			}},
		}
	}
	metric := func(kind string) v2EnumField {
		wire := "redistribute_" + kind + "_routes_metric_type"
		return v2EnumField{
			document: "OSPFRouter", candidate: wire, wire: wire,
			needs: func(string) map[string]any { return map[string]any{"redistribute_" + kind + "_routes": true} },
		}
	}
	fields := []v2EnumField{
		{
			document: "OSPFRouter", candidate: "areas.area_type", wire: "areas[].area_type",
			needs: func(constant string) map[string]any {
				// The backbone area may only be normal, so the other
				// flavours go on a non-backbone area id.
				if constant != "NORMAL" {
					return map[string]any{"areas[].area_id": "0.0.0.51"}
				}
				return nil
			},
		},
		{
			document: "OSPFRouter", candidate: "interfaces.authentication_type", wire: "interfaces[].authentication_type",
			needs: func(string) map[string]any {
				return map[string]any{
					// Each of the four numbers has a minimum of 1, and an
					// omitted one is read as 0 and refused.
					"interfaces[].network_id": lanID, "interfaces[].passive_interface": false,
					"interfaces[].cost": 10, "interfaces[].hello_interval": 10, "interfaces[].dead_interval": 40,
					"interfaces[].priority": 1,
				}
			},
		},
		metric("bgp"),
		metric("connected"),
		metric("static"),
	}
	coll := v2EnumCollection{resource: "OSPFRouter", create: path, list: path, item: path, base: base, enumPaths: v2EnumPaths(fields)}
	run := newV2EnumRun(ctx, t, s, running, coll)
	for _, f := range fields {
		run.measure(f)
	}
	run.finish("V2EnumOSPFRouter", v2EnumOSPFRouterFacts)
}

// TestIntegrationV2EnumNetworkMembersGroup measures the members group's type
// spellings. The group is created on the singular path and listed on the
// plural one.
func TestIntegrationV2EnumNetworkMembersGroup(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 10*time.Minute)
	_, _, running := behaviorGate(ctx, t, s, c.Site)
	single := "/v2/api/site/" + c.Site + "/network-members-group"

	base := func(n int) map[string]any {
		return map[string]any{"name": fmt.Sprintf("enum-spelling-%d", n), "type": "CLIENTS", "members": []any{}}
	}
	fields := []v2EnumField{{document: "NetworkMembersGroup", candidate: "type", wire: "type"}}
	coll := v2EnumCollection{
		resource: "NetworkMembersGroup", create: single, list: single + "s", item: single,
		base: base, enumPaths: v2EnumPaths(fields),
	}
	run := newV2EnumRun(ctx, t, s, running, coll)
	for _, f := range fields {
		run.measure(f)
	}
	run.finish("V2EnumNetworkMembersGroup", v2EnumNetworkMembersGroupFacts)
}

// TestIntegrationV2EnumContentFiltering measures the content-filtering
// rule's enum spellings, every category included. The create lives on a
// /create sub-path; the collection serves the read and the delete.
func TestIntegrationV2EnumContentFiltering(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 30*time.Minute)
	_, _, running := behaviorGate(ctx, t, s, c.Site)
	lanID := defaultLANNetworkID(ctx, t, s, c.Site)
	if lanID == "" {
		t.Fatal("no corporate network on the site; a rule naming no network would fail for the wrong reason")
	}
	collection := "/v2/api/site/" + c.Site + "/content-filtering"
	category := firstConstant(t, running, "ContentFiltering", "categories")
	day := firstConstant(t, running, "ContentFiltering", "schedule.repeat_on_days")

	base := func(n int) map[string]any {
		return map[string]any{
			"name": fmt.Sprintf("enum-spelling-%d", n), "enabled": true,
			"categories":  []string{category},
			"network_ids": []string{lanID},
			"client_macs": []string{},
			"allow_list":  []string{},
			"block_list":  []string{},
			"safe_search": []string{},
			"schedule":    map[string]any{"mode": "ALWAYS"},
		}
	}
	fields := []v2EnumField{
		{document: "ContentFiltering", candidate: "categories", wire: "categories", list: true},
		{document: "ContentFiltering", candidate: "safe_search", wire: "safe_search", list: true},
		{
			document: "ContentFiltering", candidate: "schedule.mode", wire: "schedule.mode",
			needs: func(constant string) map[string]any {
				return scheduleNeeds("ContentFiltering", "schedule.", constant, day)
			},
		},
		{
			document: "ContentFiltering", candidate: "schedule.repeat_on_days", wire: "schedule.repeat_on_days", list: true,
			needs: func(string) map[string]any {
				set := scheduleNeeds("ContentFiltering", "schedule.", "EVERY_WEEK", day)
				delete(set, "schedule.repeat_on_days")
				set["schedule.mode"] = enumNeed("ContentFiltering", "schedule.mode", "EVERY_WEEK")
				return set
			},
		},
	}
	coll := v2EnumCollection{
		resource: "ContentFiltering", create: collection + "/create", list: collection, item: collection,
		base: base, enumPaths: v2EnumPaths(fields),
	}
	run := newV2EnumRun(ctx, t, s, running, coll)
	for _, f := range fields {
		run.measure(f)
	}
	run.finish("V2EnumContentFiltering", v2EnumContentFilteringFacts)
}
