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

// A v2 object's classes mark some properties @JsonProperty(access =
// READ_ONLY): Jackson writes them into a response and never reads them from
// a request, so a client cannot set them. The capture writes their wire
// paths beside the definition as fields/v2/<Document>.read-only.json, and
// here they join the measured read-only fields BehaviorFor publishes. Like
// the declared branches, it is structure the classes state and needs no
// probe.

// loadDeclaredReadOnly reads every read-only side file under fieldsDir's v2
// facts directory, keyed by the Go type the document generates. A release
// whose capture wrote none has none, which is not an error.
func loadDeclaredReadOnly(fieldsDir string) (map[string][]string, error) {
	dir := filepath.Join(fieldsDir, v2FactsDir)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, e := range entries {
		doc, ok := strings.CutSuffix(e.Name(), declaredReadOnlySuffix)
		if !ok || e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var paths []string
		if err := json.Unmarshal(raw, &paths); err != nil {
			return nil, fmt.Errorf("parse %s: %w", e.Name(), err)
		}
		out[cleanName(doc, fileReps)] = paths
	}
	return out, nil
}

// releaseReadOnly is what BehaviorFor publishes as ReadOnly for one release:
// the fields a measurement found read-only, and those the release's classes
// declare read-only. Where a type has both, the declared fields must be
// among the measured ones. A declared field a measurement found writable
// would mean the two sources disagree, and that fails generation rather
// than publishing either.
func releaseReadOnly(r releaseBehavior) (map[string][]string, error) {
	out := map[string][]string{}
	for name, w := range r.Measured.Writes {
		if len(w.ReadOnly) > 0 {
			out[name] = w.ReadOnly
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.DeclaredReadOnly)) {
		declared := r.DeclaredReadOnly[name]
		measured, ok := out[name]
		if !ok {
			out[name] = slices.Sorted(slices.Values(declared))
			continue
		}
		for _, field := range declared {
			if !slices.Contains(measured, field) {
				return nil, fmt.Errorf("%s: the classes declare %s.%s read-only, but %s records it writable",
					r.Release, name, field, r.Artifact)
			}
		}
	}
	return out, nil
}
