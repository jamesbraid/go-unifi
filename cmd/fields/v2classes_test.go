package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	cf "github.com/Slummp/classfileparser"
	"github.com/stretchr/testify/require"
	"github.com/ubiquiti-community/go-unifi/internal/fields"
)

// Class files are awkward to commit, so these tests build the decoded form
// (javaClass) directly and exercise the mapping on it. decodeClass is the
// only part they leave out, and the lock's snapshot digests pin what it
// produces from the real jar.

type mapClasses map[string]*javaClass

func (m mapClasses) class(name string) (*javaClass, error) {
	c, ok := m[name]
	if !ok {
		return nil, errNoClass
	}
	return c, nil
}

func ann(typ string, kv ...any) annotation {
	a := annotation{typ: typ, vals: map[string]any{}}
	for i := 0; i < len(kv); i += 2 {
		a.vals[kv[i].(string)] = kv[i+1]
	}
	return a
}

func prop(wire string) annotation { return ann(annJSONProperty, "value", wire) }

func field(name, typ string, anns ...annotation) javaMember {
	return javaMember{name: name, typ: typ, annotations: anns}
}

func mapOne(t *testing.T, src mapClasses, name string) (*dtoMapper, map[string]any, error) {
	t.Helper()
	m := newDTOMapper(src)
	def, err := m.object(name, "", []string{name})
	if err != nil {
		return m, nil, err
	}
	return m, def.render().(map[string]any), nil
}

func TestV2ResourcesDeriveTheDocumentName(t *testing.T) {
	got, err := v2Resources(map[string]resourceOverride{
		"FirewallPolicy": {V2Route: "/api/site/{site}/firewall-policies"},
		"DNSRecord":      {V2Route: "/api/site/{site}/static-dns", V2Document: "DnsRecord"},
		"Network":        {Path: "networkconf"},
	})
	require.NoError(t, err)
	require.Equal(t, []v2Resource{
		{Document: "DnsRecord", Route: "/api/site/{site}/static-dns"},
		{Document: "FirewallPolicy", Route: "/api/site/{site}/firewall-policies"},
	}, got)

	// ApGroup generates ApGroup, not the table's APGroup.
	_, err = v2Resources(map[string]resourceOverride{"APGroup": {V2Route: "/api/site/{site}/apgroups", V2Document: "ApGroup"}})
	require.ErrorContains(t, err, "set v2_document")

	_, err = v2Resources(map[string]resourceOverride{"Nat": {V2Route: "api/site/{site}/nat"}})
	require.ErrorContains(t, err, "must start with /")

	_, err = v2Resources(map[string]resourceOverride{"Nat": {V2Document: "Nat"}})
	require.ErrorContains(t, err, "without v2_route")
}

// The checked-in table must resolve, and route every v2 document the
// generator used to read from overrides/resources.
func TestV2ResourcesFromFieldsToml(t *testing.T) {
	got, err := v2Resources(resourceOverrides())
	require.NoError(t, err)
	var docs []string
	for _, r := range got {
		docs = append(docs, r.Document)
	}
	require.Equal(t, []string{
		"ApGroups", "BgpConfig", "ClientInfo", "ContentFiltering", "DeviceTag", "DnsRecord",
		"FirewallPolicy", "FirewallZone", "GlobalConfigNetwork", "Nat", "NetworkMembersGroup", "OSPFRouter",
		"TrafficRoute", "WireGuardPeer",
	}, slices.Sorted(slices.Values(docs)))
}

// Every v2 object is read from the controller's classes. A definition typed
// into overrides/resources would replace what the classes say, so only the
// two legacy v1 objects with neither a field spec nor a route may live there.
func TestOverridesResourcesHoldOnlyLegacyDefinitions(t *testing.T) {
	root := fields.ModuleRoot()
	require.NotEmpty(t, root)
	entries, err := os.ReadDir(filepath.Join(root, "overrides", "resources"))
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	require.Equal(t, []string{"Site.json", "SiteHealth.json"}, names,
		"a v2 object's definition comes from its v2_route in overrides/fields.toml, not a hand-written file")
}

func TestExtractSchemasRefusesAHandWrittenV2Definition(t *testing.T) {
	customDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(customDir, "Nat.json"), []byte(`{}`), 0o644))
	dir := t.TempDir()
	err := extractSchemas(filepath.Join(dir, "unused.jar"), filepath.Join(dir, "fields"), filepath.Join(dir, "metadata"),
		customDir, []v2Resource{{Document: "Nat", Route: "/api/site/{site}/nat"}})
	require.ErrorContains(t, err, "remove Nat.json")
}

func TestExtractV2DefinitionsNeedsRoutes(t *testing.T) {
	restoreMin := minFieldFiles
	minFieldFiles = 1
	t.Cleanup(func() { minFieldFiles = restoreMin })

	jar := writeTempArtifact(t, buildZip(t, map[string][]byte{"api/fields/User.json": fieldsUserJSON()}))
	dir := t.TempDir()
	err := extractSchemas(jar, filepath.Join(dir, "fields"), filepath.Join(dir, "metadata"), t.TempDir(),
		[]v2Resource{{Document: "Nat", Route: "/api/site/{site}/nat"}})
	require.ErrorContains(t, err, "declares no controller routes")
}

func TestRouteShape(t *testing.T) {
	require.Equal(t, "/api/site/{}/firewall/zone/{}", routeShape("/api/site/{siteName}/firewall/zone/{zoneId}"))
	require.Equal(t, routeShape("/api/site/{site}/wireguard/{network}/users"),
		routeShape("/api/site/{siteName}/wireguard/{networkId}/users/"))
	require.Equal(t, "/api/site/{site}/nat", joinRoute("/api/site/{site}/", "/nat"))
	require.Equal(t, "/api/site/{site}", joinRoute("/api/site/{site}", ""))
	require.Equal(t, "/api/x", joinRoute("", "api/x"))
}

func TestClassRoutes(t *testing.T) {
	c := &javaClass{
		name:        "com/x/Controller",
		annotations: []annotation{ann(annRequestMap, "value", "/api/site/{siteName}")},
		methods: []javaMember{
			{
				name: "list", typ: "Ljava/util/List<Lcom/x/Read;>;",
				annotations: []annotation{ann(annSpring+"GetMapping;", "value", []any{"/nat"})},
			},
			{
				name: "update", typ: "Lcom/x/Read;",
				params:           []string{"Ljava/lang/String;", "Ljava/lang/String;", "Lcom/x/Write;"},
				paramAnnotations: [][]annotation{nil, nil, {ann(annRequestBody)}},
				annotations:      []annotation{ann(annSpring+"PutMapping;", "path", "/nat/{id}")},
			},
			{
				name: "legacy", typ: "V",
				params:           []string{"Lcom/x/Write;"},
				paramAnnotations: [][]annotation{{ann(annRequestBody)}},
				annotations: []annotation{ann(annRequestMap, "value", "/nat/legacy",
					"method", []any{"Lorg/springframework/web/bind/annotation/RequestMethod;.POST"})},
			},
			{name: "helper", typ: "V"},
		},
	}
	got, err := classRoutes(c)
	require.NoError(t, err)
	require.Equal(t, []route{
		{verb: "GET", path: "/api/site/{siteName}/nat", ret: "Ljava/util/List<Lcom/x/Read;>;"},
		{verb: "PUT", path: "/api/site/{siteName}/nat/{id}", body: "Lcom/x/Write;", ret: "Lcom/x/Read;"},
		{verb: "POST", path: "/api/site/{siteName}/nat/legacy", body: "Lcom/x/Write;", ret: "V"},
	}, got)

	// javac leaves synthetic parameters out of the parameter annotations;
	// with the counts disagreeing the body index means nothing.
	c.methods = []javaMember{{
		name: "inner", typ: "V",
		params:           []string{"Lcom/x/Outer;", "Lcom/x/Write;"},
		paramAnnotations: [][]annotation{{ann(annRequestBody)}},
		annotations:      []annotation{ann(annSpring+"PostMapping;", "value", "/nat")},
	}}
	_, err = classRoutes(c)
	require.ErrorContains(t, err, "cannot tell which is the request body")
}

func TestRouteDTOs(t *testing.T) {
	routes := []route{
		{verb: "GET", path: "/api/site/{siteName}/firewall-policies", ret: "Ljava/util/List<Lcom/x/Policy;>;"},
		{verb: "PUT", path: "/api/site/{siteName}/firewall-policies/batch", body: "Ljava/util/List<Lcom/x/Batch;>;", ret: "V"},
		{verb: "PUT", path: "/api/site/{siteName}/firewall-policies/{id}", body: "Lcom/x/Policy;", ret: "Lcom/x/Policy;"},
		{verb: "POST", path: "/api/site/{siteName}/firewall-policies", body: "Lcom/x/Create;", ret: "Lcom/x/Policy;"},
		{verb: "GET", path: "/api/site/{siteName}/firewall-policies/{id}", ret: "Lorg/springframework/http/ResponseEntity<Lcom/x/Policy;>;"},
		// Not one of the write paths: a batch delete takes ids.
		{verb: "POST", path: "/api/site/{siteName}/firewall-policies/batch-delete", body: "Ljava/util/List<Ljava/lang/String;>;", ret: "V"},
		{verb: "DELETE", path: "/api/site/{siteName}/firewall-policies/{id}", ret: "V"},
	}
	write, read, err := routeDTOs("/api/site/{site}/firewall-policies", routes)
	require.NoError(t, err)
	// Collection POST, then item PUT, then batch: the merge order.
	require.Equal(t, []string{"com/x/Create", "com/x/Policy", "com/x/Batch"}, write)
	require.Equal(t, []string{"com/x/Policy"}, read)

	_, _, err = routeDTOs("/api/site/{site}/nothing-here", routes)
	require.ErrorContains(t, err, "no controller method serves")

	_, _, err = routeDTOs("/api/site/{site}/firewall-policies", []route{
		{verb: "POST", path: "/api/site/{siteId}/firewall-policies", body: "Ljava/util/Map<Ljava/lang/String;Ljava/lang/Object;>;"},
	})
	require.ErrorContains(t, err, "is not a DTO")
}

func TestSplitMethodSignature(t *testing.T) {
	params, ret, err := splitMethodSignature(
		"<T:Ljava/lang/Object;>(Ljava/lang/String;Ljava/util/List<+Lcom/x/A;>;[IJ)Ljava/util/List<TT;>;^Ljava/io/IOException;")
	require.NoError(t, err)
	require.Equal(t, []string{"Ljava/lang/String;", "Ljava/util/List<+Lcom/x/A;>;", "[I", "J"}, params)
	require.Equal(t, "Ljava/util/List<TT;>;", ret)

	_, _, err = splitMethodSignature("(Lunterminated")
	require.Error(t, err)
}

func TestTypeMapping(t *testing.T) {
	src := mapClasses{
		"com/x/Dto": {name: "com/x/Dto", fields: []javaMember{
			field("flag", "Z"),
			field("boxed", "Ljava/lang/Boolean;"),
			field("count", "I"),
			field("big", "Ljava/lang/Long;"),
			field("ratio", "D"),
			field("name", "Ljava/lang/String;", ann(annSize, "min", int32(1), "max", int32(128))),
			field("atLeast", "Ljava/lang/String;", ann(annSize, "min", int32(2))),
			field("code", "Ljava/lang/String;", ann(annPattern, "regexp", "[a-z]+"), ann(annSize, "max", int32(9))),
			field("day", "Ljava/time/LocalDate;"),
			field("maybe", "Ljava/util/Optional<Ljava/lang/Integer;>;"),
			{name: "macs", typ: "Ljava/util/List<Ljava/lang/String;>;", elemAnnotations: []annotation{ann(annSize, "max", int32(17))}},
			field("grid", "Ljava/util/List<Ljava/util/List<Ljava/lang/Integer;>;>;"),
			field("child", "Lcom/x/Child;"),
			field("hidden", "Ljava/lang/String;", ann(annJSONIgnore)),
			field("renamed", "Ljava/lang/String;", prop("wire_name")),
			{name: "CONSTANT", typ: "Ljava/lang/String;", static: true},
		}},
		"com/x/Child": {name: "com/x/Child", fields: []javaMember{field("leaf", "Ljava/lang/String;")}},
	}
	_, got, err := mapOne(t, src, "com/x/Dto")
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"flag":      "true|false",
		"boxed":     "true|false",
		"count":     "[0-9]+",
		"big":       "[0-9]+",
		"ratio":     `[0-9]+\.[0-9]+`,
		"name":      ".{1,128}",
		"atLeast":   ".{2,}",
		"code":      "[a-z]+",
		"day":       "",
		"maybe":     "[0-9]+",
		"macs":      []any{".{0,17}"},
		"grid":      []any{[]any{"[0-9]+"}},
		"child":     map[string]any{"leaf": ""},
		"wire_name": "",
	}, got)
}

func TestTypeMappingFailsLoudly(t *testing.T) {
	for name, tc := range map[string]struct {
		classes mapClasses
		want    string
	}{
		"JDK type": {
			classes: mapClasses{"com/x/Dto": {name: "com/x/Dto", fields: []javaMember{field("m", "Ljava/time/Duration;")}}},
			want:    "no mapping for JDK type java/time/Duration",
		},
		"missing class": {
			classes: mapClasses{"com/x/Dto": {name: "com/x/Dto", fields: []javaMember{field("c", "Lcom/x/Gone;")}}},
			want:    "class not in the definitions jar",
		},
		"recursion": {
			classes: mapClasses{"com/x/Dto": {name: "com/x/Dto", fields: []javaMember{field("self", "Lcom/x/Dto;")}}},
			want:    "contains itself",
		},
		"type variable": {
			classes: mapClasses{"com/x/Dto": {name: "com/x/Dto", fields: []javaMember{field("v", "TT;")}}},
			want:    "not a concrete class",
		},
		"empty object": {
			classes: mapClasses{"com/x/Dto": {name: "com/x/Dto"}},
			want:    "declares no properties",
		},
		"naming strategy": {
			classes: mapClasses{"com/x/Dto": {
				name:        "com/x/Dto",
				annotations: []annotation{ann(annJSONNaming, "value", "Lcom/fasterxml/jackson/databind/PropertyNamingStrategies$KebabCaseStrategy;")},
				fields:      []javaMember{field("a", "I")},
			}},
			want: "does not implement",
		},
		"unwrapped": {
			classes: mapClasses{"com/x/Dto": {name: "com/x/Dto", fields: []javaMember{field("a", "I", ann(annJackson+"JsonUnwrapped;"))}}},
			want:    "does not model",
		},
		"custom serializer": {
			classes: mapClasses{"com/x/Dto": {name: "com/x/Dto", fields: []javaMember{
				field("a", "I", ann("Lcom/fasterxml/jackson/databind/annotation/JsonSerialize;", "using", "Lcom/x/Ser;")),
			}}},
			want: "does not model",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := mapOne(t, tc.classes, "com/x/Dto")
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestDTOShapes(t *testing.T) {
	src := mapClasses{
		// A record: the component carries the annotation, merged into its
		// field.
		"com/x/Rec": {
			name: "com/x/Rec", super: "java/lang/Record",
			fields: []javaMember{field("ipV6Address", "Ljava/lang/String;", prop("ipv6_address"))},
		},
		// An Immutables-style interface: no fields, abstract accessors with
		// @JsonProperty, inheriting another interface's properties.
		"com/x/Imm": {
			name: "com/x/Imm", interfaces: []string{"com/x/Base"},
			// as = names the generated implementation; it reshapes nothing.
			annotations: []annotation{ann("Lcom/fasterxml/jackson/databind/annotation/JsonDeserialize;", "as", "Lcom/x/ImmutableImm;")},
			methods: []javaMember{
				{name: "enabled", typ: "Z", abstract: true, annotations: []annotation{prop("enabled")}},
				{name: "getPort", typ: "I", abstract: true, annotations: []annotation{prop("")}},
				{name: "isUp", typ: "Z", abstract: true, annotations: []annotation{prop("")}},
				{name: "notAProperty", typ: "I", abstract: true},
				{name: "withArg", typ: "I", params: []string{"I"}, annotations: []annotation{prop("x")}},
			},
		},
		"com/x/Base": {name: "com/x/Base", methods: []javaMember{
			{name: "description", typ: "Ljava/lang/String;", abstract: true, annotations: []annotation{prop("description")}},
		}},
		// Snake-case naming with a superclass whose field the subclass
		// shadows, and a class-level ignore list.
		"com/x/Snake": {
			name: "com/x/Snake", super: "com/x/Parent",
			annotations: []annotation{
				ann(annJSONNaming, "value", "Lcom/fasterxml/jackson/databind/PropertyNamingStrategies$SnakeCaseStrategy;"),
				ann(annJSONIgnoreAll, "value", []any{"secret_value"}),
			},
			fields: []javaMember{
				field("macURL", "Ljava/lang/String;"),
				field("shared", "I"),
				field("secretValue", "Ljava/lang/String;"),
			},
		},
		"com/x/Parent": {name: "com/x/Parent", fields: []javaMember{
			field("shared", "Ljava/lang/String;"),
			field("inherited", "Z"),
		}},
	}

	_, got, err := mapOne(t, src, "com/x/Rec")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"ipv6_address": ""}, got)

	_, got, err = mapOne(t, src, "com/x/Imm")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"enabled": "true|false", "port": "[0-9]+", "up": "true|false", "description": ""}, got)

	_, got, err = mapOne(t, src, "com/x/Snake")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"mac_url": "", "shared": "[0-9]+", "inherited": "true|false"}, got)
}

func TestEnumsAreStringsWithCandidates(t *testing.T) {
	src := mapClasses{
		"com/x/Dto": {name: "com/x/Dto", fields: []javaMember{
			field("mode", "Lcom/x/Mode;"),
			field("days", "Ljava/util/List<Lcom/x/Day;>;"),
			field("inner", "Lcom/x/Inner;"),
		}},
		"com/x/Inner": {name: "com/x/Inner", fields: []javaMember{field("mode", "Lcom/x/Mode;")}},
		// @JsonValue on an accessor: the literal after each constant's name
		// is its candidate spelling.
		"com/x/Mode": {
			name: "com/x/Mode", enum: true,
			fields: []javaMember{
				{name: "AUTO", typ: "Lcom/x/Mode;", static: true, enumConstant: true},
				{name: "MANUAL", typ: "Lcom/x/Mode;", static: true, enumConstant: true},
				{name: "value", typ: "Ljava/lang/String;"},
			},
			methods:      []javaMember{{name: "getValue", typ: "Ljava/lang/String;", annotations: []annotation{ann(annJSONValue)}}},
			enumLiterals: map[string]string{"AUTO": "auto", "MANUAL": "manual"},
		},
		// No @JsonValue: the literals are not spellings, but a constant's
		// own @JsonProperty is.
		"com/x/Day": {
			name: "com/x/Day", enum: true,
			fields: []javaMember{
				{name: "MON", typ: "Lcom/x/Day;", static: true, enumConstant: true, annotations: []annotation{prop("mon")}},
				{name: "TUE", typ: "Lcom/x/Day;", static: true, enumConstant: true},
			},
			enumLiterals: map[string]string{"MON": "Monday"},
		},
	}
	m, got, err := mapOne(t, src, "com/x/Dto")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"mode": "", "days": []any{""}, "inner": map[string]any{"mode": ""}}, got)

	mode := enumCandidates{Constants: []string{"AUTO", "MANUAL"}, JSONValue: map[string]string{"AUTO": "auto", "MANUAL": "manual"}}
	require.Equal(t, map[string]*enumCandidates{
		"mode":       &mode,
		"inner.mode": &mode,
		"days":       {Constants: []string{"MON", "TUE"}, JSONProperty: map[string]string{"MON": "mon"}},
	}, m.enums)
}

func TestEnumLiterals(t *testing.T) {
	code := cf.Code{Code: []any{
		cf.Ldc{Value: "AUTO"},
		cf.Ldc{Value: "auto"},
		cf.Putstatic{Fieldref: cf.Fieldref{Name: "AUTO"}},
		cf.LdcW{Value: "MANUAL"},
		cf.LdcW{Value: "manual"},
		cf.LdcW{Value: "ignored"},
		cf.Putstatic{Fieldref: cf.Fieldref{Name: "MANUAL"}},
		// A constant with no argument beyond its name.
		cf.Ldc{Value: "OFF"},
		cf.Putstatic{Fieldref: cf.Fieldref{Name: "OFF"}},
		// $VALUES is stored without a name literal before it.
		cf.Ldc{Value: cf.Class("com/x/Mode")},
		cf.Putstatic{Fieldref: cf.Fieldref{Name: "$VALUES"}},
	}}
	require.Equal(t, map[string]string{"AUTO": "auto", "MANUAL": "manual"}, enumLiterals([]cf.Attribute{code}))
}

func TestSubtypesUnionAndRecordBranches(t *testing.T) {
	src := mapClasses{
		"com/x/Policy": {name: "com/x/Policy", fields: []javaMember{field("source", "Lcom/x/Endpoint;")}},
		"com/x/Endpoint": {
			name: "com/x/Endpoint",
			annotations: []annotation{
				ann(annJSONTypeInfo, "use", "Lcom/fasterxml/jackson/annotation/JsonTypeInfo$Id;.NAME", "property", "matching_target"),
				ann(annJSONSubTypes, "value", []any{
					ann("Lcom/fasterxml/jackson/annotation/JsonSubTypes$Type;", "value", "Lcom/x/ByIP;", "name", "IP"),
					ann("Lcom/fasterxml/jackson/annotation/JsonSubTypes$Type;", "value", "Lcom/x/ByMAC;", "names", []any{"MAC", "CLIENT"}),
				}),
			},
			fields: []javaMember{field("zone_id", "Ljava/lang/String;")},
		},
		"com/x/ByIP":  {name: "com/x/ByIP", super: "com/x/Endpoint", fields: []javaMember{field("ips", "Ljava/util/List<Ljava/lang/String;>;")}},
		"com/x/ByMAC": {name: "com/x/ByMAC", super: "com/x/Endpoint", fields: []javaMember{field("macs", "Ljava/util/List<Ljava/lang/String;>;")}},
	}
	m, got, err := mapOne(t, src, "com/x/Policy")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"source": map[string]any{
		"zone_id": "", "ips": []any{""}, "macs": []any{""}, "matching_target": "",
	}}, got)
	require.Equal(t, map[string]map[string][]string{"source.matching_target": {
		"IP":     {"source.ips", "source.zone_id"},
		"MAC":    {"source.macs", "source.zone_id"},
		"CLIENT": {"source.macs", "source.zone_id"},
	}}, m.branches)
	require.Equal(t, []string{"IP", "MAC", "CLIENT"}, m.enums["source.matching_target"].SubtypeNames)

	// Two branches typing one property differently cannot share a Go type.
	src["com/x/ByMAC"].fields = append(src["com/x/ByMAC"].fields, field("ips", "I"))
	_, _, err = mapOne(t, src, "com/x/Policy")
	require.ErrorContains(t, err, "source.ips is a list in one DTO and an integer in another")
}

func TestReadV2DefinitionMergesWriteFirstAndDropsTheEnvelope(t *testing.T) {
	src := mapClasses{
		"com/x/Write": {name: "com/x/Write", fields: []javaMember{
			field("_id", "Ljava/lang/String;"),
			field("name", "Ljava/lang/String;", ann(annSize, "min", int32(1), "max", int32(64))),
			field("schedule", "Lcom/x/WriteSchedule;"),
		}},
		"com/x/WriteSchedule": {name: "com/x/WriteSchedule", fields: []javaMember{field("mode", "Ljava/lang/String;")}},
		"com/x/Read": {name: "com/x/Read", fields: []javaMember{
			field("_id", "Ljava/lang/String;"),
			field("site_id", "Ljava/lang/String;"),
			field("id", "Ljava/lang/String;"),
			field("name", "Ljava/lang/String;"),
			field("schedule", "Lcom/x/ReadSchedule;"),
			field("hits", "J"),
		}},
		"com/x/ReadSchedule": {name: "com/x/ReadSchedule", fields: []javaMember{
			field("mode", "Ljava/lang/String;"),
			field("time_all_day", "Z"),
		}},
	}
	routes := []route{
		{verb: "POST", path: "/api/site/{siteName}/things", body: "Lcom/x/Write;", ret: "Lcom/x/Read;"},
		{verb: "GET", path: "/api/site/{siteName}/things", ret: "Ljava/util/List<Lcom/x/Read;>;"},
	}
	def, err := readV2Definition(src, routes, v2Resource{Document: "Thing", Route: "/api/site/{site}/things"})
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		// The generator's envelope supplies _id and site_id; a DTO's own id
		// is a field like any other.
		"id":       "",
		"name":     ".{1,64}",
		"schedule": map[string]any{"mode": "", "time_all_day": "true|false"},
		"hits":     "[0-9]+",
	}, def.fields.render())

	src["com/x/ReadSchedule"].fields[0] = field("mode", "I")
	_, err = readV2Definition(src, routes, v2Resource{Document: "Thing", Route: "/api/site/{site}/things"})
	require.ErrorContains(t, err, "schedule.mode is a string in one DTO and an integer in another")
}

func TestJacksonSnakeCase(t *testing.T) {
	for in, want := range map[string]string{
		"name":        "name",
		"ipV6Address": "ip_v6_address",
		"macURL":      "mac_url",
		"URLValue":    "urlvalue",
		"_private":    "private",
		"already_ok":  "already_ok",
		"a_B":         "a_b",
	} {
		require.Equal(t, want, jacksonSnakeCase(in), in)
	}
}

// A v2 DTO's List<List<Integer>> renders as [["[0-9]+"]]; the generator
// types it as a slice of slices and decodes it as plain JSON.
func TestNestedListField(t *testing.T) {
	r := NewResource("Thing", "thing")
	f, err := r.fieldInfoFromValidation("grid", []any{[]any{"[0-9]+"}})
	require.NoError(t, err)
	require.True(t, f.IsArray)
	require.Equal(t, "[]int64", f.FieldType)
	require.Empty(t, f.CustomUnmarshalType)

	_, err = r.fieldInfoFromValidation("cube", []any{[]any{[]any{"[0-9]+"}}})
	require.ErrorContains(t, err, "not supported")
}

// READ_ONLY is recorded at the property's wire path, nested or not; any other
// access, or none, is not.
func TestReadOnlyAccessIsRecorded(t *testing.T) {
	readOnly := ann(annJSONProperty, "value", "report_flow_supported",
		"access", "Lcom/fasterxml/jackson/annotation/JsonProperty$Access;.READ_ONLY")
	writeOnly := ann(annJSONProperty, "value", "secret",
		"access", "Lcom/fasterxml/jackson/annotation/JsonProperty$Access;.WRITE_ONLY")
	src := mapClasses{
		"com/x/Policy": {name: "com/x/Policy", methods: []javaMember{
			{name: "reportFlowSupported", typ: "Z", abstract: true, annotations: []annotation{readOnly}},
			{name: "secret", typ: "Ljava/lang/String;", abstract: true, annotations: []annotation{writeOnly}},
			{name: "name", typ: "Ljava/lang/String;", abstract: true, annotations: []annotation{prop("name")}},
			{name: "source", typ: "Lcom/x/Side;", abstract: true, annotations: []annotation{prop("source")}},
		}},
		"com/x/Side": {name: "com/x/Side", methods: []javaMember{
			{name: "hits", typ: "J", abstract: true, annotations: []annotation{
				ann(annJSONProperty, "value", "hits", "access", "Lcom/fasterxml/jackson/annotation/JsonProperty$Access;.READ_ONLY"),
			}},
		}},
	}
	m, _, err := mapOne(t, src, "com/x/Policy")
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"report_flow_supported": true, "source.hits": true}, m.readOnly)
}

// A String-keyed map of a scalar renders in the map notation. Any other key,
// or a value with structure, is refused.
func TestMapTypes(t *testing.T) {
	ok := mapClasses{"com/x/Guest": {name: "com/x/Guest", fields: []javaMember{
		field("customFields", "Ljava/util/Map<Ljava/lang/String;Ljava/lang/String;>;", prop("custom_fields")),
		field("counts", "Ljava/util/Map<Ljava/lang/String;Ljava/lang/Integer;>;", prop("counts")),
	}}}
	_, got, err := mapOne(t, ok, "com/x/Guest")
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"custom_fields": map[string]any{mapKeyNotation: ""},
		"counts":        map[string]any{mapKeyNotation: "[0-9]+"},
	}, got)

	for name, typ := range map[string]string{
		"integer key":  "Ljava/util/Map<Ljava/lang/Integer;Ljava/lang/String;>;",
		"list value":   "Ljava/util/Map<Ljava/lang/String;Ljava/util/List<Ljava/lang/String;>;>;",
		"object value": "Ljava/util/Map<Ljava/lang/String;Lcom/x/Leaf;>;",
	} {
		src := mapClasses{
			"com/x/Bad":  {name: "com/x/Bad", fields: []javaMember{field("m", typ, prop("m"))}},
			"com/x/Leaf": {name: "com/x/Leaf", fields: []javaMember{field("x", "Ljava/lang/String;")}},
		}
		_, _, err := mapOne(t, src, "com/x/Bad")
		require.Error(t, err, name)
	}
}

func TestMapNotationGeneratesAMap(t *testing.T) {
	r := NewResource("ClientInfo", "clientinfo")
	f, err := r.fieldInfoFromValidation("custom_fields", map[string]any{mapKeyNotation: ""})
	require.NoError(t, err)
	require.Equal(t, "map[string]string", f.FieldType)
	require.True(t, f.OmitEmpty)

	_, err = r.fieldInfoFromValidation("bad", map[string]any{mapKeyNotation: "", "other": ""})
	require.ErrorContains(t, err, "only key")
}
