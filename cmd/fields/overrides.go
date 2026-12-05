package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
	"github.com/ubiquiti-community/go-unifi/internal/fields"
)

// fieldOverride is one [Resource.field.<wire>] entry from
// overrides/fields.toml.
type fieldOverride struct {
	Add           bool   `toml:"add"`
	Remove        bool   `toml:"remove"`
	Name          string `toml:"name"`
	JSON          string `toml:"json"`
	Type          string `toml:"type"`
	Validation    string `toml:"validation"`
	OmitEmpty     *bool  `toml:"omitempty"`
	ReadOnly      bool   `toml:"readonly"`
	Pointer       *bool  `toml:"pointer"`
	Array         *bool  `toml:"array"`
	UnmarshalType string `toml:"unmarshal_type"`
	UnmarshalFunc string `toml:"unmarshal_func"`
	// UnmarshalWhole decodes a list field's whole value into
	// UnmarshalType, instead of each element, for a controller that sends
	// something other than a list there.
	UnmarshalWhole bool   `toml:"unmarshal_whole"`
	Doc            string `toml:"doc"`
	NilAsEmpty     bool   `toml:"nil_as_empty"`
	// Sensitive marks a field as secret material for the redaction list
	// and SensitiveFieldsByCollection. The controller's
	// sensitive_metadata.json is the source for every v1 collection; it
	// describes no v2 object, so a v2 field the controller was measured
	// returning in clear text is marked here instead.
	Sensitive bool `toml:"sensitive"`
}

// resourceOverride is one [Resource] table from overrides/fields.toml.
type resourceOverride struct {
	Path string `toml:"path"`
	// ListPath overrides the collection path for the list call alone. The
	// v2 network members group needs it: every other verb is served by the
	// singular path, and only the list is served by the plural one.
	ListPath string `toml:"list_path"`
	// V2Route is the controller's own mapping for a v2 object's collection,
	// as its classes declare it, without the /v2 prefix the client adds:
	// "/api/site/{site}/firewall-policies". Placeholders match by position,
	// whatever the controller names them. The definition is read from the
	// DTOs this route's controller methods take and return (see
	// v2classes.go), so the route only says where to look; every field
	// still comes from the classes.
	V2Route string `toml:"v2_route"`
	// V2Document names the snapshot document a v2 route produces, when it
	// differs from the table name: cleanName rewrites some document names
	// (DnsRecord generates DNSRecord), and the document name is what the
	// generator derives the default REST path and the lifecycle keys from.
	V2Document string                   `toml:"v2_document"`
	Field      map[string]fieldOverride `toml:"field"`
}

var (
	resourceOverridesOnce sync.Once
	resourceOverridesMap  map[string]resourceOverride
)

// resourceOverrides lazily loads overrides/fields.toml from the module root.
func resourceOverrides() map[string]resourceOverride {
	resourceOverridesOnce.Do(func() {
		wd, err := os.Getwd()
		if err != nil {
			panic(err)
		}
		root := findModuleRoot(wd)
		if root == "" {
			panic("unable to locate the module root (go.mod) for overrides/fields.toml")
		}

		path := filepath.Join(root, "overrides", "fields.toml")
		overrides := map[string]resourceOverride{}
		md, err := toml.DecodeFile(path, &overrides)
		if err != nil {
			panic(fmt.Sprintf("unable to load %s: %v", path, err))
		}
		// TOML ignores a key no struct field claims, so a misspelling is
		// accepted in silence and the property it meant to set stays at its
		// zero value: "omitemtpy" leaves the field serializing however the
		// schema left it, and nothing says so. Nothing in the file is
		// legitimately undecoded, so any leftover is a typo.
		if undecoded := md.Undecoded(); len(undecoded) > 0 {
			keys := make([]string, 0, len(undecoded))
			for _, key := range undecoded {
				keys = append(keys, key.String())
			}
			slices.Sort(keys)
			panic(fmt.Sprintf("%s has %d key(s) nothing reads: %s.\n\nEach is a misspelling or a "+
				"property this tool does not support. A key nothing reads sets nothing, and TOML "+
				"will not complain about it.", path, len(keys), strings.Join(keys, ", ")))
		}
		resourceOverridesMap = overrides
	})
	return resourceOverridesMap
}

// applyOverrides applies the resource's overrides/fields.toml entries to its
// top-level struct fields. It runs after schema parsing and the resource's
// FieldProcessor, so declared overrides always win; a field the schema also
// defines keeps its schema validation and only has the explicitly-set
// properties overridden, while an absent field is created when add = true
// (the compat-field case).
func (r *ResourceInfo) applyOverrides() error {
	// Every type this resource declares, not only the top-level one. A table
	// named for a nested struct addresses that struct: [FirewallPolicySchedule.
	// field.time_all_day] reaches the schedule, which nothing could previously
	// do. Before this, a table naming a nested type decoded happily -- the
	// overrides map accepts any key -- and was then never looked up, so it was
	// ignored in silence, which is the failure mode these tables exist to
	// document.
	//
	// Sorted so two types claiming the same override apply in a fixed order
	// rather than whichever way the map iterated.
	for _, typeName := range slices.Sorted(maps.Keys(r.Types)) {
		override, ok := resourceOverrides()[typeName]
		if !ok {
			continue
		}
		if err := r.applyOverrideToType(typeName, override); err != nil {
			return err
		}
	}
	// After every override is in, so the ownership entries are checked
	// against the struct the generator actually emits.
	return r.validatePreferences(preferenceTables()[r.StructName])
}

func (r *ResourceInfo) applyOverrideToType(typeName string, override resourceOverride) error {
	base := r.Types[typeName]
	keysByJSON := map[string]string{}
	for key, f := range base.Fields {
		if f != nil {
			keysByJSON[f.JSONName] = key
		}
	}

	// Deterministic application: removals first, then everything else in
	// wire-name order — map iteration order must never decide the outcome
	// of a remove/rename interaction.
	names := slices.Sorted(maps.Keys(override.Field))
	for _, jsonName := range names {
		fo := override.Field[jsonName]
		if !fo.Remove {
			continue
		}
		if key, exists := keysByJSON[jsonName]; exists {
			// Envelope fields the resource's wire format doesn't carry
			// (true-v2 objects lack _id/site_id/attr_*).
			delete(base.Fields, key)
			delete(keysByJSON, jsonName)
		}
	}

	for _, jsonName := range names {
		fo := override.Field[jsonName]
		if fo.Remove {
			continue
		}
		key, exists := keysByJSON[jsonName]
		switch {
		case exists:
			f := base.Fields[key]
			if fo.Name != "" && fo.Name != f.FieldName {
				if _, taken := base.Fields[fo.Name]; taken {
					return fmt.Errorf("%s field %q: rename target %q already exists", typeName, jsonName, fo.Name)
				}
				delete(base.Fields, key)
				f.FieldName = fo.Name
				base.Fields[fo.Name] = f
			}
			if fo.JSON != "" && fo.JSON != f.JSONName {
				// Retag the wire name (true-v2 objects use "id", not "_id").
				if !jsonNameRe.MatchString(fo.JSON) {
					return fmt.Errorf("%s field %q: unsafe json retag %q", typeName, jsonName, fo.JSON)
				}
				f.JSONName = fo.JSON
			}
			if fo.Type != "" {
				f.FieldType = fo.Type
			}
			if fo.OmitEmpty != nil {
				f.OmitEmpty = *fo.OmitEmpty
			}
			if fo.ReadOnly {
				f.ReadOnly = true
			}
			if fo.Pointer != nil {
				f.IsPointer = *fo.Pointer
			}
			if fo.Array != nil {
				f.IsArray = *fo.Array
			}
			if fo.UnmarshalType != "" {
				f.CustomUnmarshalType = fo.UnmarshalType
			}
			if fo.UnmarshalFunc != "" {
				f.CustomUnmarshalFunc = fo.UnmarshalFunc
			}
			if fo.UnmarshalWhole {
				f.UnmarshalWhole = true
			}
			if fo.Doc != "" {
				f.Doc = newlineRe.ReplaceAllString(fo.Doc, " ")
			}
			if fo.NilAsEmpty {
				f.NilAsEmpty = true
			}
		case fo.Add:
			if fo.Name == "" || fo.Type == "" {
				return fmt.Errorf("%s field %q: add requires name and type", typeName, jsonName)
			}
			if _, taken := base.Fields[fo.Name]; taken {
				return fmt.Errorf("%s field %q: add target %q already exists", typeName, jsonName, fo.Name)
			}
			f := NewFieldInfo(
				fo.Name, jsonName, fo.Type, fo.Validation,
				fo.OmitEmpty != nil && *fo.OmitEmpty,
				fo.Array != nil && *fo.Array,
				fo.Pointer != nil && *fo.Pointer,
				fo.UnmarshalType,
			)
			f.ReadOnly = fo.ReadOnly
			f.CustomUnmarshalFunc = fo.UnmarshalFunc
			f.Doc = newlineRe.ReplaceAllString(fo.Doc, " ")
			base.Fields[f.FieldName] = f
			keysByJSON[jsonName] = f.FieldName
		default:
			fmt.Printf("warning: override %s.%s matches no schema field (set add = true to create it)\n", typeName, jsonName)
		}
	}

	// Final uniqueness validation: overrides must never leave two fields
	// sharing a Go name or a wire name (encoding/json silently drops
	// same-depth duplicate tags).
	seenName := map[string]string{}
	seenJSON := map[string]string{}
	for _, f := range base.Fields {
		if f == nil {
			continue
		}
		if prev, dup := seenName[f.FieldName]; dup {
			return fmt.Errorf("%s: overrides left duplicate field name %q (wire %q and %q)", typeName, f.FieldName, prev, f.JSONName)
		}
		seenName[f.FieldName] = f.JSONName
		if prev, dup := seenJSON[f.JSONName]; dup {
			return fmt.Errorf("%s: overrides left duplicate wire name %q (fields %q and %q)", typeName, f.JSONName, prev, f.FieldName)
		}
		seenJSON[f.JSONName] = f.FieldName
	}

	return nil
}

// validatePreferences checks that every wire name in the resource's
// ownership entries resolves to a field the generator emits.
//
// A schema change that drops a field the artifact still records must stop
// generation rather than emit a name the struct no longer has. Fields are
// matched after removals and adds, so the names must match the struct the
// generator actually emits.
//
// A key may name a mode nested inside a sub-object, as
// "port_overrides.setting_preference". Everything in owns is then resolved in
// that same sub-object: a mode governs its own object, and for an array
// container there is no single path to a sibling anyway, because ownership
// holds per element.
func (r *ResourceInfo) validatePreferences(prefs map[string]fields.Preference) error {
	for _, key := range slices.Sorted(maps.Keys(prefs)) {
		container, mode := splitPreferenceKey(key)

		scope, err := r.resolveContainer(container)
		if err != nil {
			return fmt.Errorf("%s preference %q: %w", r.StructName, key, err)
		}

		if _, ok := scope[mode]; !ok {
			return fmt.Errorf("%s preference %q: no such field on %s",
				r.StructName, key, containerLabel(r.StructName, container))
		}
		for _, owned := range prefs[key].Owns {
			if strings.Contains(owned, ".") {
				return fmt.Errorf("%s preference %q: owns %q, but owned names are relative to %s "+
					"-- a mode governs its own object",
					r.StructName, key, owned, containerLabel(r.StructName, container))
			}
			if _, ok := scope[owned]; !ok {
				return fmt.Errorf("%s preference %q: owns %q, which is not a field on %s",
					r.StructName, key, owned, containerLabel(r.StructName, container))
			}
			if owned == mode {
				return fmt.Errorf("%s preference %q: lists itself in owns", r.StructName, key)
			}
		}

		for _, excluded := range prefs[key].UOSExcludes {
			if !slices.Contains(prefs[key].Owns, excluded) {
				return fmt.Errorf("%s preference %q: uos_pins names %q, which is not in owns. "+
					"A pin says the console takes a field the mode owns elsewhere, so one that "+
					"names an unowned field describes nothing -- re-measure both harnesses",
					r.StructName, key, excluded)
			}
		}
	}
	return nil
}

// splitPreferenceKey splits a preference key into its container path and the
// mode's own wire name. A key with no dots has an empty container, meaning
// the mode sits on the resource itself.
func splitPreferenceKey(key string) (container, mode string) {
	idx := strings.LastIndex(key, ".")
	if idx < 0 {
		return "", key
	}
	return key[:idx], key[idx+1:]
}

// resolveContainer walks a dotted container path and returns the wire names
// declared at the end of it, keyed by wire name.
//
// An array descends to its element type: IsArray changes how many of the
// object there are, not where its fields live.
func (r *ResourceInfo) resolveContainer(container string) (map[string]*FieldInfo, error) {
	current := r.Types[r.StructName]
	if current == nil {
		return nil, fmt.Errorf("resource has no base type")
	}

	walked := ""
	if container != "" {
		for segment := range strings.SplitSeq(container, ".") {
			byWire := wireIndex(current)
			next, ok := byWire[segment]
			if !ok {
				return nil, fmt.Errorf("no field %q on %s", segment, containerLabel(r.StructName, walked))
			}
			resolved := r.nestedType(next)
			if resolved == nil {
				return nil, fmt.Errorf("field %q on %s carries no sub-object to nest into",
					segment, containerLabel(r.StructName, walked))
			}
			current = resolved
			if walked == "" {
				walked = segment
			} else {
				walked += "." + segment
			}
		}
	}

	return wireIndex(current), nil
}

// nestedType returns the type a field nests into, whether it carries its
// fields inline or names a type declared alongside the resource.
func (r *ResourceInfo) nestedType(field *FieldInfo) *FieldInfo {
	if len(field.Fields) > 0 {
		return field
	}
	if named, ok := r.Types[field.FieldType]; ok && named != nil && len(named.Fields) > 0 {
		return named
	}
	return nil
}

// wireIndex keys a type's fields by wire name.
func wireIndex(t *FieldInfo) map[string]*FieldInfo {
	out := make(map[string]*FieldInfo, len(t.Fields))
	for _, f := range t.Fields {
		if f != nil {
			out[f.JSONName] = f
		}
	}
	return out
}

// containerLabel names the object a path resolved to, for error messages.
func containerLabel(structName, container string) string {
	if container == "" {
		return "the resource"
	}
	return structName + "." + container
}
