package main

import (
	"encoding/json"
	"fmt"
	"go/format"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// lifecycle says which controller releases carry a field or a resource. An
// empty Since means the floor release already had it; an empty Until means
// the current release still does.
type lifecycle struct {
	Since string
	Until string
}

// fieldKind is the Go shape a definition generates, reduced to what decides
// compatibility: bool, int, float, string, an object, or an array of one of
// those. It mirrors fieldInfoFromValidation's choices, because a definition
// whose kind differs between two releases generates two different Go types,
// and no single field can be right for both.
func fieldKind(v any) string {
	switch v := v.(type) {
	case []any:
		if len(v) == 0 {
			return "[]string"
		}
		return "[]" + fieldKind(v[0])
	case map[string]any:
		return "object"
	case string:
		n := normalizeValidation(v)
		if n == "falsetrue" || n == "truefalse" {
			return "bool"
		}
		if _, err := strconv.ParseFloat(n, 64); err == nil {
			if strings.Contains(n, ".") {
				if strings.Contains(v, "\\.){3}") {
					return "string"
				}
				return "float"
			}
			return "int"
		}
		return "string"
	}
	return fmt.Sprintf("%T", v)
}

// mergeDefinitions builds one definition that serves both releases: every
// field either release defines, with the current release's validation where
// both have the field. A field only the floor has is kept and marked as
// ending with the current release; a field only the current release has is
// marked as starting with it. A field both define with different kinds is an
// error, collected for every such field so one run names them all.
func mergeDefinitions(floor, current map[string]any, floorVer, currentVer, prefix string,
	life map[string]lifecycle, retyped *[]string,
) map[string]any {
	merged := make(map[string]any, len(current))
	for _, name := range slices.Sorted(maps.Keys(unionKeys(floor, current))) {
		path := prefix + name
		f, inFloor := floor[name]
		c, inCurrent := current[name]
		switch {
		case inFloor && !inCurrent:
			merged[name] = f
			life[path] = lifecycle{Until: currentVer}
		case inCurrent && !inFloor:
			merged[name] = c
			life[path] = lifecycle{Since: currentVer}
		default:
			fk, ck := fieldKind(f), fieldKind(c)
			if fk != ck {
				*retyped = append(*retyped, fmt.Sprintf("%s: %s on %s, %s on %s", path, fk, floorVer, ck, currentVer))
				merged[name] = c
				continue
			}
			fm, fObj := objectOf(f)
			cm, cObj := objectOf(c)
			if fObj && cObj {
				nested := mergeDefinitions(fm, cm, floorVer, currentVer, path+".", life, retyped)
				if _, isArray := c.([]any); isArray {
					merged[name] = []any{nested}
				} else {
					merged[name] = nested
				}
				continue
			}
			merged[name] = c
		}
	}
	return merged
}

// objectOf returns the object a definition describes, whether it is the
// object itself or a one-element array of it.
func objectOf(v any) (map[string]any, bool) {
	if arr, ok := v.([]any); ok && len(arr) == 1 {
		v = arr[0]
	}
	m, ok := v.(map[string]any)
	return m, ok
}

func unionKeys(a, b map[string]any) map[string]struct{} {
	keys := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		keys[k] = struct{}{}
	}
	for k := range b {
		keys[k] = struct{}{}
	}
	return keys
}

// mergeFieldDirs writes the union of two releases' field documents into out
// and returns, per document, the lifecycle of every field that is not in
// both. A document only one release has is copied whole, and its lifecycle
// is recorded under the empty path. Any field whose kind changed between the
// releases fails the merge, listing every one.
func mergeFieldDirs(floorDir, currentDir, out, floorVer, currentVer string) (map[string]map[string]lifecycle, error) {
	floorDocs, err := readFieldDocs(floorDir)
	if err != nil {
		return nil, err
	}
	currentDocs, err := readFieldDocs(currentDir)
	if err != nil {
		return nil, err
	}
	if err := os.RemoveAll(out); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, err
	}

	lifecycles := map[string]map[string]lifecycle{}
	var retyped []string
	for _, file := range slices.Sorted(maps.Keys(unionDocs(floorDocs, currentDocs))) {
		f, inFloor := floorDocs[file]
		c, inCurrent := currentDocs[file]
		life := map[string]lifecycle{}
		var merged map[string]any
		switch {
		case inFloor && !inCurrent:
			merged = f
			life[""] = lifecycle{Until: currentVer}
		case inCurrent && !inFloor:
			merged = c
			life[""] = lifecycle{Since: currentVer}
		default:
			var fileRetyped []string
			merged = mergeDefinitions(f, c, floorVer, currentVer, "", life, &fileRetyped)
			for _, r := range fileRetyped {
				retyped = append(retyped, strings.TrimSuffix(file, ".json")+"."+r)
			}
		}
		if len(life) > 0 {
			lifecycles[file] = life
		}
		raw, err := json.MarshalIndent(merged, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(out, file), raw, 0o644); err != nil {
			return nil, err
		}
	}
	if len(retyped) > 0 {
		return nil, fmt.Errorf("%d field(s) change type between %s and %s, so no one Go type serves both; "+
			"decide each one (usually a decoder that accepts both shapes) before generating:\n  %s",
			len(retyped), floorVer, currentVer, strings.Join(retyped, "\n  "))
	}
	return lifecycles, nil
}

func readFieldDocs(dir string) (map[string]map[string]any, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	docs := map[string]map[string]any{}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			// Not a field document (the extraction manifest, for one);
			// it has no fields to merge.
			continue
		}
		docs[e.Name()] = doc
	}
	return docs, nil
}

func unionDocs(a, b map[string]map[string]any) map[string]struct{} {
	keys := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		keys[k] = struct{}{}
	}
	for k := range b {
		keys[k] = struct{}{}
	}
	return keys
}

// floorLockName is the lock for the oldest release the SDK still serves.
// Unlike capture.lock.json it generates nothing by itself: its definitions
// are merged into the current ones.
const floorLockName = "floor.lock.json"

// topLevelLifecycle keeps the entries for top-level fields, which are the
// ones a generated struct field can carry as a doc comment.
func topLevelLifecycle(life map[string]lifecycle) map[string]lifecycle {
	out := map[string]lifecycle{}
	for path, l := range life {
		if path != "" && !strings.Contains(path, ".") {
			out[path] = l
		}
	}
	return out
}

func lifecycleDoc(l lifecycle) string {
	switch {
	case l.Since != "":
		return "Only on UniFi Network " + l.Since + " and later."
	case l.Until != "":
		return "Removed in UniFi Network " + l.Until + "; only older controllers carry it."
	}
	return ""
}

// generateLifecycleFile renders FieldLifecycle, the table of every field and
// resource only one of the floor and current releases defines. A consumer
// that targets both releases reads it to keep a field off a controller that
// does not have it. It is empty without a floor lock.
func generateLifecycleFile(table map[string]map[string]lifecycle) ([]byte, error) {
	var b strings.Builder
	b.WriteString(`// Code generated from ace.jar fields *.json files
// DO NOT EDIT.

package unifi

// Lifecycle names the UniFi Network releases that carry a field. Since is the
// first release that has it and Until the first that no longer does; empty
// means the field reaches that end of the range the SDK serves.
type Lifecycle struct {
	Since string
	Until string
}

// FieldLifecycle lists, per generated type, every field that the oldest and
// newest controllers this SDK serves do not both define, keyed by wire path
// (nested fields joined with "."). The empty path is the type itself, for a
// resource one release lacks entirely. A field absent from this table exists
// on every release in range.
var FieldLifecycle = map[string]map[string]Lifecycle{
`)
	for _, typ := range slices.Sorted(maps.Keys(table)) {
		fmt.Fprintf(&b, "\t%q: {\n", typ)
		for _, path := range slices.Sorted(maps.Keys(table[typ])) {
			l := table[typ][path]
			fmt.Fprintf(&b, "\t\t%q: {Since: %q, Until: %q},\n", path, l.Since, l.Until)
		}
		b.WriteString("\t},\n")
	}
	b.WriteString("}\n")
	return format.Source([]byte(b.String()))
}
