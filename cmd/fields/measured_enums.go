package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/fields"
)

// The v2 objects come from the controller's compiled classes, which name an
// enum's constants but not how the wire spells them, so their enum fields
// are generated as plain strings with no validator. A probe that round-trips
// each candidate spelling records what the controller took and what it read
// back (behavior.WriteContract.Enums), and that measurement becomes the
// field's validator here -- the slot a v1 field's pattern fills from the
// controller's own schema -- so FieldValidationPatterns, the <Type><Field>
// Values variables and FieldConstraints all carry it the way they carry a v1
// enumeration.

// enumCandidatesSuffix names the side file the capture writes for a v2
// object with enum fields: per dotted path (no "[]" markers), the class's
// constants and their @JsonValue strings.
const enumCandidatesSuffix = ".enum-candidates.json"

// loadEnumCandidates reads every enum candidates side file under
// fieldsDir's v2 facts directory, keyed by the Go type the document
// generates and then by dotted path. A release whose capture wrote none has
// none, which is not an error.
func loadEnumCandidates(fieldsDir string) (map[string]map[string]enumCandidates, error) {
	dir := filepath.Join(fieldsDir, v2FactsDir)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]enumCandidates{}
	for _, e := range entries {
		doc, ok := strings.CutSuffix(e.Name(), enumCandidatesSuffix)
		if !ok || e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var byPath map[string]enumCandidates
		if err := json.Unmarshal(raw, &byPath); err != nil {
			return nil, fmt.Errorf("parse %s: %w", e.Name(), err)
		}
		out[cleanName(doc, fileReps)] = byPath
	}
	return out, nil
}

// markUnresolvedConstants adds to each of the release's measured
// vocabularies the class constants unresolvedConstants finds, so every
// consumer below -- the shared validator and the per-release FieldEnums --
// sees them as Unmeasured. The artifact on disk is not touched: it keeps
// what the probe recorded, and this is how the generator reads it.
func (r *releaseBehavior) markUnresolvedConstants(candidates map[string]map[string]enumCandidates) {
	for resource, w := range r.Measured.Writes {
		if len(w.Enums) == 0 {
			continue
		}
		enums := make(map[string]behavior.EnumVocabulary, len(w.Enums))
		for path, v := range w.Enums {
			v = applyCollectionVerdicts(v, w.ValueVerdicts[path])
			c := candidates[resource][strings.ReplaceAll(path, "[]", "")]
			if missing := unresolvedConstants(v, c); len(missing) > 0 {
				v.Unmeasured = slices.Sorted(slices.Values(append(slices.Clone(v.Unmeasured), missing...)))
				v.Unmeasured = slices.Compact(v.Unmeasured)
			}
			enums[path] = v
		}
		w.Enums = enums
		r.Measured.Writes[resource] = w
	}
}

// unresolvedConstants lists the class constants of a measured field that
// the vocabulary does not account for: no spelling of the constant was
// stored, and not every spelling was refused for its value.
//
// The probe tries each constant as its name and then as its @JsonValue
// string, and records only the spellings that measured something: a stored
// one in Accepted, one refused for its value in Refused. A spelling refused
// for some other reason (OSPF's md5, refused for a missing authentication
// key the probe does not send) lands in neither. So a constant whose name
// is in Refused and whose @JsonValue string is nowhere was not measured,
// even though the vocabulary names it: the spelling the controller takes
// may be the one that measured nothing. Only a constant with a stored
// spelling, or with every spelling refused, is resolved.
//
// A field with no candidates (a plain string, a constant only the
// controller's own listing names) has nothing to check.
func unresolvedConstants(v behavior.EnumVocabulary, c enumCandidates) []string {
	refused := map[string]bool{}
	for _, s := range v.Refused {
		refused[s] = true
	}
	var out []string
	for _, constant := range c.Constants {
		spellings := []string{constant}
		if j := c.JSONValue[constant]; j != "" && j != constant {
			spellings = append(spellings, j)
		}
		stored := slices.ContainsFunc(spellings, func(s string) bool { _, ok := v.Accepted[s]; return ok })
		allRefused := !slices.ContainsFunc(spellings, func(s string) bool { return !refused[s] })
		if !stored && !allRefused && !slices.Contains(v.Unmeasured, constant) {
			out = append(out, constant)
		}
	}
	slices.Sort(out)
	return out
}

// sharedEnumValues returns, per dotted wire path of one resource, the
// spellings every release that carries the field was measured to store and
// read back as written. One set of types, and one validation table, serves
// every release, so the published list is the stricter answer: a spelling
// only one release round-trips is left out, the way sharedWriteContracts
// keeps a field required only when every serving release requires it.
//
// A release has no say when it does not serve the resource, or when its
// definitions lack the field (life says which releases carry each field the
// floor and current captures do not share). Every other release must have
// measured the field completely: one with no measurement, or with a constant
// it could not create, means some value's acceptance is unknown there, and a
// closed list would reject it. A field that fails that publishes nothing.
// The constants markUnresolvedConstants adds count as ones it could not
// create.
//
// Only a spelling that round-trips is published. One the controller stores
// under a different spelling is accepted, but a client sending it reads
// back something else; one it rewrites to another value (an unknown ICMP
// type name stored as ANY) is not that value at all.
func sharedEnumValues(releases []releaseBehavior, resource string, life map[string]lifecycle) map[string][]string {
	paths := map[string]bool{}
	for _, r := range releases {
		for path := range r.Measured.Writes[resource].Enums {
			paths[path] = true
		}
	}
	out := map[string][]string{}
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		var agreed map[string]bool
		complete := true
		for _, r := range releases {
			w := r.Measured.Writes[resource]
			if w.NotServed != "" || !carriesField(life, path, r.Release) {
				continue
			}
			v, measured := w.Enums[path]
			if !measured || len(v.Unmeasured) > 0 {
				complete = false
				break
			}
			mine := map[string]bool{}
			for written, read := range v.Accepted {
				if written == read {
					mine[written] = true
				}
			}
			if agreed == nil {
				agreed = mine
				continue
			}
			for s := range agreed {
				if !mine[s] {
					delete(agreed, s)
				}
			}
		}
		if complete && len(agreed) > 0 {
			out[path] = slices.Sorted(maps.Keys(agreed))
		}
	}
	return out
}

// carriesField reports whether release defines the field at the dotted wire
// path, by the lifecycle the floor and current definitions were merged with:
// a field, or any object above it, that starts or ends at a release is
// absent on the other side of it. A path with no lifecycle entry is in both.
// "[]" array markers are dropped, since lifecycle paths do not carry them.
func carriesField(life map[string]lifecycle, path, release string) bool {
	parts := strings.Split(strings.ReplaceAll(path, "[]", ""), ".")
	for i := 0; i <= len(parts); i++ {
		l, ok := life[strings.Join(parts[:i], ".")]
		if !ok {
			continue
		}
		if l.Since != "" && compareDotted(release, l.Since) < 0 {
			return false
		}
		if l.Until != "" && compareDotted(release, l.Until) >= 0 {
			return false
		}
	}
	return true
}

// compareDotted orders dotted numeric versions ("10.6.109" < "11.0.104"),
// as the generated compareReleases does.
func compareDotted(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// enumPattern renders measured spellings as a validator in the shape the
// controller's own enumerations take (a bare alternation), each spelling
// quoted so a character regex treats specially still matches only itself.
// enumValues splits it back into the Values list; a spelling that needed
// quoting keeps the pattern and yields no list, as such a v1 pattern does.
func enumPattern(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = regexp.QuoteMeta(v)
	}
	return strings.Join(quoted, "|")
}

// applyMeasuredEnums makes each measured vocabulary its field's validator.
// It runs after the overrides, because a measurement outranks anything
// hand-written. A path no generated field answers to is an error: the probe
// recorded a field these types do not have, and dropping the measurement in
// silence is the one thing the artifact must never see.
func applyMeasuredEnums(r *ResourceInfo, values map[string][]string) error {
	if len(values) == 0 {
		return nil
	}
	byPath := fieldsByWirePath(r)
	for _, path := range slices.Sorted(maps.Keys(values)) {
		f, ok := byPath[path]
		if !ok {
			return fmt.Errorf("%s: the behaviour artifact measures an enum at %q, which no generated field "+
				"answers to; re-record the probe rather than re-key the artifact by hand", r.StructName, path)
		}
		if f.FieldType != fields.String {
			return fmt.Errorf("%s.%s: a measured enum spelling is a string, but the field generates as %s",
				r.StructName, path, f.FieldType)
		}
		f.FieldValidation = enumPattern(values[path])
	}
	return nil
}

// fieldsByWirePath indexes a resource's generated fields by the dotted wire
// path the artifact names them by: nested objects join with ".", and a list
// of objects is marked "[]" ("areas[].area_type"). A list of scalars is the
// field itself, with no marker.
func fieldsByWirePath(r *ResourceInfo) map[string]*FieldInfo {
	out := map[string]*FieldInfo{}
	var walk func(typeName, prefix string, seen map[string]bool)
	walk = func(typeName, prefix string, seen map[string]bool) {
		typ := r.Types[typeName]
		if typ == nil {
			return
		}
		for _, f := range typ.Fields {
			if f == nil || f.JSONName == "" {
				continue
			}
			path := prefix + f.JSONName
			if nested := r.Types[f.FieldType]; nested != nil && !seen[f.FieldType] {
				if f.IsArray {
					path += "[]"
				}
				next := maps.Clone(seen)
				next[f.FieldType] = true
				walk(f.FieldType, path+".", next)
				continue
			}
			out[path] = f
		}
	}
	walk(r.StructName, "", map[string]bool{r.StructName: true})
	return out
}

// applyCollectionVerdicts settles the constants a value verdict says more
// about than the spelling probe could. A create the controller stores but
// that leaves the collection unlistable could not be read back, so the probe
// leaves the constant unmeasured, and one unmeasured constant keeps the
// whole field's list unpublished. The verdict settles it either way: a
// release that keeps listing accepts it as written, and one that breaks
// counts it refused, since a client must not send it. Either way the rest
// of the field's constants can publish.
func applyCollectionVerdicts(v behavior.EnumVocabulary, verdicts map[string]string) behavior.EnumVocabulary {
	for _, value := range slices.Sorted(maps.Keys(verdicts)) {
		verdict := verdicts[value]
		switch {
		case verdict == behavior.VerdictCollectionKept:
			v.Accepted = maps.Clone(v.Accepted)
			if v.Accepted == nil {
				v.Accepted = map[string]string{}
			}
			v.Accepted[value] = value
		case strings.HasPrefix(verdict, behavior.VerdictCollectionBrokenPrefix):
			if !slices.Contains(v.Refused, value) {
				v.Refused = slices.Sorted(slices.Values(append(slices.Clone(v.Refused), value)))
			}
		default:
			continue
		}
		v.Unmeasured = slices.DeleteFunc(slices.Clone(v.Unmeasured), func(c string) bool { return c == value })
	}
	return v
}
