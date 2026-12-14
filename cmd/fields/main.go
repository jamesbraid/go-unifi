package main

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"unicode"

	"github.com/iancoleman/strcase"
	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/capturelock"
	"github.com/ubiquiti-community/go-unifi/internal/fields"
	"github.com/ubiquiti-community/go-unifi/internal/rebuild"
	"golang.org/x/tools/imports"
)

type replacement struct {
	Old string
	New string
}

var fieldReps = []replacement{
	{"Dhcpdv6", "DHCPDV6"},

	{"Dhcpd", "DHCPD"},
	{"Idx", "IDX"},
	{"Ipsec", "IPSec"},
	{"Ipv6", "IPV6"},
	{"Openvpn", "OpenVPN"},
	{"Tftp", "TFTP"},
	{"Wlangroup", "WLANGroup"},

	{"FrrBgpdConfig", "Config"},
	{"BgpConfig", "BGPConfig"},

	{"Bc", "Broadcast"},
	{"Dhcp", "DHCP"},
	{"Dns", "DNS"},
	{"Dpi", "DPI"},
	{"Dtim", "DTIM"},
	{"Firewallgroup", "FirewallGroup"},
	{"Fixedip", "FixedIP"},
	{"Icmp", "ICMP"},
	{"Id", "ID"},
	{"Igmp", "IGMP"},
	{"Ip", "IP"},
	{"Leasetime", "LeaseTime"},
	{"Mac", "MAC"},
	{"Mcastenhance", "MulticastEnhance"},
	{"Minrssi", "MinRSSI"},
	{"Monthdays", "MonthDays"},
	{"Nat", "NAT"},
	{"Networkconf", "Network"},
	{"Networkgroup", "NetworkGroup"},
	{"Pd", "PD"},
	{"Pmf", "PMF"},
	{"pnp", "PnP"},
	{"Portconf", "PortProfile"},
	{"Qos", "QOS"},
	{"Radiusprofile", "RADIUSProfile"},
	{"Radius", "RADIUS"},
	{"Ssid", "SSID"},
	{"Smartq", "SmartQ"},
	{"Startdate", "StartDate"},
	{"Starttime", "StartTime"},
	{"Stopdate", "StopDate"},
	{"Stoptime", "StopTime"},
	{"Supression", "Suppression"}, //nolint:misspell
	{"Tcp", "TCP"},
	{"Udp", "UDP"},
	{"Usergroup", "UserGroup"},
	{"Utc", "UTC"},
	{"Vlan", "VLAN"},
	{"Vpn", "VPN"},
	{"Wan", "WAN"},
	{"Wep", "WEP"},
	{"Wlan", "WLAN"},
	{"Wpa", "WPA"},
	{"XWireguardPrivateKey", "WireguardPrivateKey"},
	{"XSsh", "SSH"},
	{"XMgmt", "Mgmt"},
	{"UnifiIDp", "UniFiIdentityProvider"},
	{"PortStop", "Stop"},
	{"PortStart", "Start"},
	{"IPStart", "Start"},
	{"IPStop", "Stop"},
	{"IPVersion", "Version"},
	{"IPOrSubnet", "Address"},
}

var fileReps = []replacement{
	{"WlanConf", "WLAN"},
	{"Dhcp", "DHCP"},
	{"Wlan", "WLAN"},
	{"NetworkConf", "Network"},
	{"PortConf", "PortProfile"},
	{"RadiusProfile", "RADIUSProfile"},
	{"ApGroups", "APGroup"},
	{"DnsRecord", "DNSRecord"},
	{"BgpConfig", "BGPConfig"},
	{"User", "Client"},
	{"UserGroup", "ClientGroup"},
}

type ResourceInfo struct {
	StructName string
	// ResourcePath is the REST path segment, which several resources
	// override; Collection keeps the controller's collection name (the
	// lowercased schema file base name) for sensitive_metadata lookups.
	ResourcePath string
	// ListResourcePath is the collection path used by the list call, for the
	// rare resource whose list endpoint differs from the one every other
	// verb uses. Defaults to ResourcePath.
	ListResourcePath string
	// CreateResourcePath is the path the generated Create writes to, for the
	// resource whose create endpoint is not the collection. Defaults to
	// ResourcePath and is otherwise taken from the measured write contract.
	CreateResourcePath string
	Collection         string
	// CreateMethod is the HTTP verb the generated Create issues. POST unless
	// the measured write contract (schemas/behavior.json) recorded the
	// controller accepting creates only over PUT.
	CreateMethod   string
	Types          map[string]*FieldInfo
	FieldProcessor func(name string, f *FieldInfo) error
	// Lifecycle is which releases carry each top-level field that the floor
	// and current captures do not share, keyed by wire name. Empty without
	// a floor lock.
	Lifecycle map[string]lifecycle
}

type FieldInfo struct {
	FieldName           string
	JSONName            string
	FieldType           string
	IsPointer           bool
	FieldValidation     string
	OmitEmpty           bool
	IsArray             bool
	Fields              map[string]*FieldInfo
	CustomUnmarshalType string
	CustomUnmarshalFunc string
	// UnmarshalWhole decodes a list field as one CustomUnmarshalType value
	// rather than a list of them; see FieldOverride.UnmarshalWhole.
	UnmarshalWhole bool
	// ReadOnly marks a field the controller sends but refuses on a write.
	// It still unmarshals; the generated MarshalJSON drops it, so a value
	// read from the controller can be edited and written straight back.
	ReadOnly bool
	// Doc renders as a doc comment above the generated field (e.g. a
	// "Deprecated:" marker on compat pins); set from overrides/fields.toml.
	Doc string
	// NilAsEmpty makes the generated MarshalJSON send [] rather than null
	// for a nil slice. A slice serialized unconditionally otherwise puts
	// null on the wire whenever the caller left it alone, and the
	// controller rejects null for several of these (measured by
	// TestIntegrationNullWrites).
	NilAsEmpty bool
}

// HasReadOnly reports whether any of the type's fields is read-only, i.e.
// whether the generated type needs a MarshalJSON that drops them.
func (f *FieldInfo) HasReadOnly() bool {
	for _, child := range f.Fields {
		if child != nil && child.ReadOnly {
			return true
		}
	}
	return false
}

// HasNilAsEmpty reports whether any of the type's fields needs a nil slice
// rendered as [], i.e. whether the generated type needs a MarshalJSON for it.
func (f *FieldInfo) HasNilAsEmpty() bool {
	for _, child := range f.Fields {
		if child != nil && child.NilAsEmpty {
			return true
		}
	}
	return false
}

// Controller envelope JSON keys the generator adds to every resource
// itself (see baseType.Fields below). This is the single source of truth
// for them: drift.go's driftIgnoredKeys is derived from envelopeJSONKeys
// so the schema-drift probe can never fall out of sync with what the
// generator actually emits.
const (
	envelopeIDKey       = "_id"
	envelopeSiteIDKey   = "site_id"
	envelopeHiddenKey   = "attr_hidden"
	envelopeHiddenIDKey = "attr_hidden_id"
	envelopeNoDeleteKey = "attr_no_delete"
	envelopeNoEditKey   = "attr_no_edit"
)

var envelopeJSONKeys = []string{
	envelopeIDKey,
	envelopeSiteIDKey,
	envelopeHiddenKey,
	envelopeHiddenIDKey,
	envelopeNoDeleteKey,
	envelopeNoEditKey,
}

func NewResource(structName string, resourcePath string) *ResourceInfo {
	baseType := NewFieldInfo(structName, resourcePath, "struct", "", false, false, false, "")
	resource := &ResourceInfo{
		StructName:   structName,
		ResourcePath: resourcePath,
		Collection:   resourcePath,
		CreateMethod: "POST",
		Types: map[string]*FieldInfo{
			structName: baseType,
		},
		FieldProcessor: func(name string, f *FieldInfo) error { return nil },
	}

	// Since template files iterate through map keys in sorted order, these initial fields
	// are named such that they stay at the top for consistency. The spacer items create a
	// blank line in the resulting generated file.
	//
	// This hack is here for stability of the generatd code, but can be removed if desired.
	baseType.Fields = map[string]*FieldInfo{
		"   ID":      NewFieldInfo("ID", envelopeIDKey, fields.String, "", true, false, false, ""),
		"   SiteID":  NewFieldInfo("SiteID", envelopeSiteIDKey, fields.String, "", true, false, false, ""),
		"   _Spacer": nil,

		"  Hidden":   NewFieldInfo("Hidden", envelopeHiddenKey, fields.Bool, "", true, false, false, ""),
		"  HiddenID": NewFieldInfo("HiddenID", envelopeHiddenIDKey, fields.String, "", true, false, false, ""),
		"  NoDelete": NewFieldInfo("NoDelete", envelopeNoDeleteKey, fields.Bool, "", true, false, false, ""),
		"  NoEdit":   NewFieldInfo("NoEdit", envelopeNoEditKey, fields.Bool, "", true, false, false, ""),
		"  _Spacer":  nil,

		" _Spacer": nil,
	}

	switch {
	case resource.IsSetting():
		resource.ResourcePath = strcase.ToSnake(strings.TrimPrefix(structName, "Setting"))
		resource.ListResourcePath = resource.ResourcePath
		baseType.Fields[" Key"] = NewFieldInfo("Key", "key", fields.String, "", false, false, false, "")
	case resource.StructName == "FirewallPolicy":
		resource.FieldProcessor = func(name string, f *FieldInfo) error {
			// The source/destination `port` is not a single number: the
			// firmware stores and expects it as a string, and it may carry a
			// comma-separated list (e.g. "80,443"). Model it as a string and
			// decode either wire form (bare number or quoted string) through
			// types.Number. An empty string is dropped by omitempty, which is
			// what the controller expects for port_matching_type ANY
			// (terraform-provider-unifi #288, #286).
			if name == "Port" {
				f.FieldType = fields.String
				f.IsPointer = false
				f.OmitEmpty = true
				f.FieldValidation = ""
				f.CustomUnmarshalType = fields.Number
				f.CustomUnmarshalFunc = ""
			}
			return nil
		}
	case resource.StructName == "Device":
		// Keyed with a leading space so it sorts to the top of the struct;
		// stays here rather than overrides/fields.toml for that reason.
		baseType.Fields[" MAC"] = NewFieldInfo("MAC", "mac", fields.String, "", true, false, false, "")
	case resource.StructName == "Client":
		// No validation: the controller has no schema for this field, and
		// the validation slot is for what the controller's own validator
		// says. A note there would be published as a rule -- as a pattern in
		// FieldValidationPatterns, and as a RegexMatches in the generated
		// specification that accepts only the note's own text.
		baseType.Fields[" DisplayName"] = NewFieldInfo("DisplayName", "display_name", fields.String, "", true, false, false, "")
	}

	// REST paths that differ from the schema name come from
	// overrides/fields.toml.
	override := resourceOverrides()[structName]
	if override.Path != "" {
		resource.ResourcePath = override.Path
	}
	resource.ListResourcePath = resource.ResourcePath
	resource.CreateResourcePath = resource.ResourcePath
	if override.ListPath != "" {
		resource.ListResourcePath = override.ListPath
	}

	return resource
}

// jsonNameRe bounds what a schema wire name may contain. Names are rendered
// into struct tags (inside backtick-quoted literals) and identifiers, so
// anything outside this set could inject Go source into the generated code,
// which CI compiles and runs.
var jsonNameRe = regexp.MustCompile(`^[A-Za-z0-9_.:+-]+$`)

// newlineRe collapses line breaks in validation strings, which are rendered
// into // comments in the generated code — a newline there would escape the
// comment.
var newlineRe = regexp.MustCompile(`[\r\n\x60]+`)

// nonValidatorNotes are strings that have been used to explain a field
// rather than to validate it. They are refused where a validator is
// expected, because everything downstream treats that slot as a regex.
var nonValidatorNotes = map[string]struct{}{
	"non-generated field": {},
}

func NewFieldInfo(
	fieldName string,
	jsonName string,
	fieldType string,
	fieldValidation string,
	omitempty bool,
	isArray bool,
	isPointer bool,
	customUnmarshalType string,
) *FieldInfo {
	if !jsonNameRe.MatchString(jsonName) {
		panic(fmt.Sprintf("refusing to generate code for unsafe schema field name %q", jsonName))
	}
	// A field the controller does not describe has no validation, and saying
	// so in prose puts the prose where a validator belongs: it reaches
	// FieldValidationPatterns as a pattern and the generated specification as
	// a validator matching only that sentence. Leave it empty instead.
	if _, prose := nonValidatorNotes[fieldValidation]; prose {
		panic(fmt.Sprintf(
			"field %q carries the note %q where its validator belongs; leave the validation "+
				"empty and put the note in the field's doc", jsonName, fieldValidation))
	}

	return &FieldInfo{
		FieldName:           fieldName,
		JSONName:            jsonName,
		FieldType:           fieldType,
		FieldValidation:     newlineRe.ReplaceAllString(fieldValidation, " "),
		OmitEmpty:           omitempty,
		IsArray:             isArray,
		IsPointer:           isPointer,
		CustomUnmarshalType: customUnmarshalType,
	}
}

func cleanName(name string, reps []replacement) string {
	for _, rep := range reps {
		name = strings.ReplaceAll(name, rep.Old, rep.New)
	}

	if strings.HasPrefix(name, "X") && len(name) > 1 && unicode.IsUpper(rune(name[1])) {
		name = name[1:]
	}

	return name
}

func buildLockedSchemas(
	schemasDir, fieldsDir, metadataDir, customDir string,
	v2 []v2Resource,
	artifactPath string,
	expectedNetworkVersion string,
	expectedSnapshots *capturelock.Snapshots,
) (string, capturelock.Snapshots, error) {
	tmpRoot := filepath.Join(filepath.Dir(schemasDir), ".tmp")
	if err := os.MkdirAll(tmpRoot, 0o755); err != nil {
		return "", capturelock.Snapshots{}, err
	}
	workDir, err := os.MkdirTemp(tmpRoot, "schema-run-")
	if err != nil {
		return "", capturelock.Snapshots{}, err
	}
	defer os.RemoveAll(workDir)

	arts, err := extractArtifacts(artifactPath, workDir)
	if err != nil {
		return "", capturelock.Snapshots{}, err
	}
	networkVersion, err := readNetworkVersion(arts.aceJar)
	if err != nil {
		return "", capturelock.Snapshots{}, fmt.Errorf("unable to determine UniFi Network version: %w", err)
	}
	if expectedNetworkVersion != "" && networkVersion != expectedNetworkVersion {
		return "", capturelock.Snapshots{}, fmt.Errorf(
			"artifact reports UniFi Network %s, lock requires %s",
			networkVersion,
			expectedNetworkVersion,
		)
	}

	defsJar, err := resolveDefsJar(arts, workDir)
	if err != nil {
		return "", capturelock.Snapshots{}, err
	}
	stagingFields := filepath.Join(workDir, "fields")
	stagingMetadata := filepath.Join(workDir, "metadata")
	if err := extractSchemas(defsJar, stagingFields, stagingMetadata, customDir, v2); err != nil {
		return "", capturelock.Snapshots{}, err
	}
	if arts.uiDir == "" {
		return "", capturelock.Snapshots{}, fmt.Errorf("the artifact carries no UI bundle")
	}
	if err := extractUISendsWhen(arts.uiDir, stagingFields); err != nil {
		return "", capturelock.Snapshots{}, err
	}
	structuralDigest, fieldDocuments, err := capturelock.DigestSnapshot(stagingFields)
	if err != nil {
		return "", capturelock.Snapshots{}, fmt.Errorf("digest structural snapshot: %w", err)
	}
	sensitivityDigest, err := capturelock.DigestFile(filepath.Join(stagingMetadata, "sensitive_metadata.json"))
	if err != nil {
		return "", capturelock.Snapshots{}, fmt.Errorf("digest sensitivity snapshot: %w", err)
	}
	snapshots := capturelock.Snapshots{
		StructuralSHA256:  structuralDigest,
		SensitivitySHA256: sensitivityDigest,
		FieldDocuments:    fieldDocuments,
	}
	if expectedSnapshots != nil {
		if structuralDigest != expectedSnapshots.StructuralSHA256 {
			return "", capturelock.Snapshots{}, fmt.Errorf(
				"structural snapshot SHA-256 is %s, lock requires %s",
				structuralDigest,
				expectedSnapshots.StructuralSHA256,
			)
		}
		if sensitivityDigest != expectedSnapshots.SensitivitySHA256 {
			return "", capturelock.Snapshots{}, fmt.Errorf(
				"sensitivity snapshot SHA-256 is %s, lock requires %s",
				sensitivityDigest,
				expectedSnapshots.SensitivitySHA256,
			)
		}
		// The tree digest just agreed, and it covers exactly these bytes,
		// so a mismatch here means the lock's two descriptions of one
		// snapshot disagree: a hand-edited entry, or a lock assembled from
		// two different captures. Anything that pins a single document reads
		// these per-document entries without ever seeing the tree, so this is
		// the only place that disagreement is visible at all.
		if err := verifyFieldDocuments(expectedSnapshots.FieldDocuments, fieldDocuments); err != nil {
			return "", capturelock.Snapshots{}, err
		}
	}

	for _, swap := range []struct{ from, to string }{
		{stagingFields, fieldsDir},
		{stagingMetadata, metadataDir},
	} {
		if err := os.RemoveAll(swap.to); err != nil {
			return "", capturelock.Snapshots{}, err
		}
		if err := os.MkdirAll(filepath.Dir(swap.to), 0o755); err != nil {
			return "", capturelock.Snapshots{}, err
		}
		if err := os.Rename(swap.from, swap.to); err != nil {
			return "", capturelock.Snapshots{}, err
		}
	}
	return networkVersion, snapshots, nil
}

// verifyFieldDocuments reports the first way the lock's per-document digests
// differ from the snapshot just measured, naming the document rather than only
// saying that something moved.
//
// Naming it is most of the value. A whole-tree digest that has changed says
// only that one of eighty-two definitions is different, which is what made an
// unrelated firewall-policy override look like a dns_record problem.
func verifyFieldDocuments(want, got map[string]string) error {
	names := make([]string, 0, len(got))
	for name := range got {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		locked, ok := want[name]
		if !ok {
			return fmt.Errorf("field document %s is absent from the lock's snapshots.field_documents", name)
		}
		if locked != got[name] {
			return fmt.Errorf("field document %s SHA-256 is %s, lock requires %s", name, got[name], locked)
		}
	}
	missing := make([]string, 0)
	for name := range want {
		if _, ok := got[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf(
			"lock pins snapshots.field_documents entries the capture does not produce: %s",
			strings.Join(missing, ", "),
		)
	}
	return nil
}

// stampGeneratedTree re-records what a finished generation run produced: the
// lock's input digests, then the generated-output digest -- lock first,
// because the output digest covers the lock. The lock's two values are replaced
// textually; round-tripping the JSON would reorder its keys.
func stampGeneratedTree(moduleRoot, lockPath string) error {
	inputs, err := capturelock.ComputeInputDigests(moduleRoot)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return err
	}
	for field, value := range map[string]string{
		"extraction_rules_sha256": inputs.ExtractionRulesSHA256,
		"generator_inputs_sha256": inputs.GeneratorInputsSHA256,
	} {
		re := regexp.MustCompile(`("` + field + `"\s*:\s*")[0-9a-f]{64}(")`)
		if !re.Match(raw) {
			return fmt.Errorf("%s not found in %s", field, lockPath)
		}
		raw = re.ReplaceAll(raw, []byte(`${1}`+value+`${2}`))
	}
	if err := os.WriteFile(lockPath, raw, 0o644); err != nil {
		return err
	}
	digest, err := rebuild.OutputDigest(moduleRoot)
	if err != nil {
		return err
	}
	return os.WriteFile(
		filepath.Join(moduleRoot, "schemas", "GENERATED_SHA256"),
		[]byte(digest+"\n"),
		0o644,
	)
}

var handWrittenTypesCache = map[string]map[string]string{}

// handWrittenTypes returns every type declared by non-generated .go files in
// dir (any declaration form, via go/parser), mapped to the declaring file
// name. Results are cached per directory.
func handWrittenTypes(dir string) map[string]string {
	if cached, ok := handWrittenTypesCache[dir]; ok {
		return cached
	}

	decls := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		handWrittenTypesCache[dir] = decls
		return decls
	}

	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || filepath.Ext(name) != ".go" || strings.HasSuffix(name, ".generated.go") {
			continue
		}

		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			panic(fmt.Sprintf("unable to parse %s for the type-collision check: %v", filepath.Join(dir, name), err))
		}
		for _, decl := range file.Decls {
			genDecl, ok := decl.(*ast.GenDecl)
			if !ok || genDecl.Tok != token.TYPE {
				continue
			}
			for _, spec := range genDecl.Specs {
				if typeSpec, ok := spec.(*ast.TypeSpec); ok {
					decls[typeSpec.Name.Name] = name
				}
			}
		}
	}

	handWrittenTypesCache[dir] = decls
	return decls
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

func main() {
	outputDirFlag := flag.String(
		"output-dir",
		"unifi",
		"The output directory of the generated Go code",
	)
	extractOnly := flag.Bool(
		"extract-only",
		false,
		"Only verify the lock and extract the fields JSON directory",
	)
	verifyLockOnly := flag.Bool(
		"verify-lock-only",
		false,
		"Verify lock structure and generator-input digests without resolving the retained artifact",
	)
	lockPathFlag := flag.String(
		"lock",
		"",
		"Capture lock path (default: schemas/capture.lock.json under the module root)",
	)
	contentStoreFlag := flag.String(
		"content-store",
		os.Getenv("GO_UNIFI_CONTENT_STORE"),
		"Restricted content-addressed artifact store (or GO_UNIFI_CONTENT_STORE)",
	)
	snapshotOutput := flag.String(
		"snapshot-output",
		"",
		"Capture helper: inspect a draft lock and write snapshot digests without updating the lock",
	)
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Print("error: generation accepts no version argument; capture a new lock separately\n\n")
		flag.Usage()
		os.Exit(1)
	}

	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}

	moduleRoot := findModuleRoot(wd)
	if moduleRoot == "" {
		panic("unable to locate the module root (go.mod)")
	}

	schemasDir := filepath.Join(moduleRoot, "schemas")
	fieldsDir := filepath.Join(schemasDir, "fields")
	metadataDir := filepath.Join(schemasDir, "metadata")
	customDir := filepath.Join(moduleRoot, "overrides", "resources")
	outDir := filepath.Join(wd, *outputDirFlag)
	lockPath := *lockPathFlag
	if lockPath == "" {
		lockPath = filepath.Join(schemasDir, "capture.lock.json")
	}
	var lock capturelock.Lock
	if *snapshotOutput != "" {
		lock, err = capturelock.LoadDraftFile(lockPath)
	} else {
		lock, err = capturelock.LoadFile(lockPath)
	}
	if err != nil {
		panic(err)
	}
	// Generation re-stamps the input digests when it succeeds, so only
	// explicit verification checks the recorded values against the tree; a
	// pre-check would refuse exactly the runs that exist to update them.
	if *verifyLockOnly {
		inputs, err := capturelock.ComputeInputDigests(moduleRoot)
		if err != nil {
			panic(err)
		}
		if inputs != lock.Inputs {
			panic(fmt.Sprintf("tree computes %+v, lock records %+v", inputs, lock.Inputs))
		}
		fmt.Println("Capture lock inputs verified!")
		return
	}
	artifactPath, err := capturelock.ResolveArtifact(*contentStoreFlag, lock)
	if err != nil {
		panic(err)
	}
	var expectedSnapshots *capturelock.Snapshots
	if *snapshotOutput == "" {
		expectedSnapshots = &lock.Snapshots
	}
	v2, err := v2Resources(resourceOverrides())
	if err != nil {
		panic(err)
	}
	unifiVersion, snapshots, err := buildLockedSchemas(
		schemasDir,
		fieldsDir,
		metadataDir,
		customDir,
		v2,
		artifactPath,
		lock.Controller.NetworkVersion,
		expectedSnapshots,
	)
	if err != nil {
		panic(err)
	}
	if *snapshotOutput != "" {
		if err := capturelock.WriteInspectionFile(*snapshotOutput, capturelock.Inspection{
			NetworkVersion: unifiVersion,
			Snapshots:      snapshots,
		}); err != nil {
			panic(err)
		}
		return
	}
	if err := capturelock.WriteCompatibilityProjections(schemasDir, lock); err != nil {
		panic(err)
	}

	// A floor lock names the oldest release the SDK still serves. Its
	// definitions are merged with the current ones, so one type set carries
	// every field either release has, each marked with the releases it
	// spans; see mergeFieldDirs.
	genFieldsDir := fieldsDir
	var lifecycles map[string]map[string]lifecycle
	var floorVersion, floorFieldsDir string
	floorLockPath := filepath.Join(schemasDir, floorLockName)
	if fileExists(floorLockPath) {
		floorLock, err := capturelock.LoadFile(floorLockPath)
		if err != nil {
			panic(fmt.Errorf("load floor lock: %w", err))
		}
		floorArtifact, err := capturelock.ResolveArtifact(*contentStoreFlag, floorLock)
		if err != nil {
			panic(fmt.Errorf("floor artifact: %w", err))
		}
		floorVersion = floorLock.Controller.NetworkVersion
		floorDir := filepath.Join(schemasDir, "floor")
		floorFields := filepath.Join(floorDir, "fields")
		floorFieldsDir = floorFields
		if _, _, err := buildLockedSchemas(schemasDir, floorFields, filepath.Join(floorDir, "metadata"), customDir, v2,
			floorArtifact, floorLock.Controller.NetworkVersion, &floorLock.Snapshots); err != nil {
			panic(fmt.Errorf("floor capture: %w", err))
		}
		// The classic harnesses boot the floor: Network 11 has no
		// standalone or simulation build, so the floor is the newest
		// release they can run. CI and the default-image check read it here.
		if err := os.WriteFile(filepath.Join(schemasDir, "FLOOR_VERSION"),
			[]byte(floorLock.Controller.NetworkVersion+"\n"), 0o644); err != nil {
			panic(err)
		}
		genFieldsDir = filepath.Join(schemasDir, "union", "fields")
		lifecycles, err = mergeFieldDirs(floorFields, fieldsDir, genFieldsDir,
			floorLock.Controller.NetworkVersion, lock.Controller.NetworkVersion)
		if err != nil {
			panic(err)
		}
	}

	if *extractOnly {
		fmt.Println("Fields JSON ready!")
		return
	}

	fieldsFiles, err := os.ReadDir(genFieldsDir)
	if err != nil {
		panic(err)
	}

	// Tracks every .generated.go written this run so files whose schema
	// disappeared upstream can be removed afterwards.
	writtenGenerated := map[string]bool{}
	writeGenerated := func(path string, code []byte) {
		if err := os.WriteFile(path, code, 0o644); err != nil {
			panic(err)
		}
		writtenGenerated[path] = true
	}

	// Resources this run actually produced, so a preference table naming a
	// resource the schema no longer defines is reported rather than emitted
	// against nothing.
	generatedResources := map[string]bool{}
	unifiResources := map[string]resourceIndexEntry{}

	// Schema validation patterns, accumulated across every resource and
	// written out per package once the loop finishes.
	var unifiValidation, settingsValidation []validationEntry

	sensitive, err := loadSensitiveMetadata(filepath.Join(metadataDir, "sensitive_metadata.json"))
	if err != nil {
		panic(err)
	}

	// The measured-behaviour artifact, if the probes have written one.
	// Missing means nothing measured: write contracts stay at their
	// defaults and the coercion map emits empty.
	measured, _, err := behavior.Load(moduleRoot)
	if err != nil {
		panic(err)
	}
	releaseBehaviors, err := loadReleaseBehaviors(moduleRoot, floorVersion, lock.Controller.NetworkVersion)
	if err != nil {
		panic(err)
	}
	// Each release's own capture says which branches its polymorphic v2
	// objects declare, and which constants and spellings its enum fields
	// have: the floor's side files under schemas/floor, the captured
	// release's staged under schemas/fields.
	for i := range releaseBehaviors {
		dir := fieldsDir
		if releaseBehaviors[i].Release == floorVersion {
			dir = floorFieldsDir
		}
		if releaseBehaviors[i].Declared, err = loadDeclaredBranches(dir); err != nil {
			panic(err)
		}
		if releaseBehaviors[i].DeclaredReadOnly, err = loadDeclaredReadOnly(dir); err != nil {
			panic(err)
		}
		if releaseBehaviors[i].UISendsWhen, err = loadUISendsWhen(dir); err != nil {
			panic(err)
		}
		candidates, err := loadEnumCandidates(dir)
		if err != nil {
			panic(err)
		}
		releaseBehaviors[i].markUnresolvedConstants(candidates)
	}
	sharedWrites := sharedWriteContracts(releaseBehaviors)

	// Per Go type, which releases carry each field the floor and current
	// captures do not share; written out as FieldLifecycle once the loop
	// finishes.
	lifecycleTable := map[string]map[string]lifecycle{}

	for _, fieldsFile := range fieldsFiles {
		name := fieldsFile.Name()

		switch name {
		case "AuthenticationRequest.json", "Setting.json", "Wall.json":
			continue
		}

		if filepath.Ext(name) != ".json" {
			continue
		}

		name = strings.TrimSuffix(name, ".json")

		urlPath := strings.ToLower(name)
		structName := cleanName(name, fileReps)

		goFile := strcase.ToSnake(structName) + ".generated.go"
		if after, ok := strings.CutPrefix(structName, "Setting"); ok {
			goFile = strcase.ToSnake(after) + ".generated.go"
		}
		fieldsFilePath := filepath.Join(genFieldsDir, fieldsFile.Name())
		b, err := os.ReadFile(fieldsFilePath)
		if err != nil {
			fmt.Printf("skipping file %s: %s", fieldsFile.Name(), err)
			continue
		}

		resource := NewResource(structName, urlPath)
		if life := lifecycles[fieldsFile.Name()]; len(life) > 0 {
			resource.Lifecycle = topLevelLifecycle(life)
			lifecycleTable[structName] = life
		}

		switch resource.StructName {
		case "Account":
			resource.FieldProcessor = func(name string, f *FieldInfo) error {
				// ip's validator admits "" (a trailing |^$ branch), which
				// the schema path reads as always-serialize; keep the field
				// omitted when unset instead.
				if name == "IP" {
					f.OmitEmpty = true
				}
				return nil
			}
		case "Device":
			resource.FieldProcessor = func(name string, f *FieldInfo) error {
				switch name {
				case "StpPriority":
					f.FieldType = fields.Int
					f.CustomUnmarshalType = fields.Number
				case "Ht":
					// Field within DeviceRadioTable nested type
					f.CustomUnmarshalType = "types.Number"
					f.CustomUnmarshalFunc = "types.ToInt64Pointer"
				}

				f.OmitEmpty = true
				switch name {
				case "PortOverrides":
					f.OmitEmpty = false
				}

				return nil
			}
		case "Network":
			resource.FieldProcessor = func(name string, f *FieldInfo) error {
				switch name {
				case "InternetAccessEnabled":
					if f.FieldType == fields.Bool {
						f.CustomUnmarshalType = "*bool"
						f.CustomUnmarshalFunc = "emptyBoolToTrue"
					}
				case "Enabled":
					// Stored rest/networkconf documents carry no enabled key
					// at all (measured on live 10.6.101), so decoding absence
					// as false made every network read back as disabled --
					// and writing that back onto a default network draws
					// api.err.DisablingDefaultNetworkNotAllowed. An absent
					// key means enabled, like the two fields above.
					if f.FieldType == fields.Bool {
						f.CustomUnmarshalType = "*bool"
						f.CustomUnmarshalFunc = "emptyBoolToTrue"
					}
				case "DHCPDEnabled":
					// Some controllers (UniFi Network 10.x) return "true"/"false"
					// as JSON strings for this flag, which breaks a plain bool.
					// Decode through the tolerant types.Bool. See
					// terraform-provider-unifi #65.
					if f.FieldType == fields.Bool {
						f.CustomUnmarshalType = "*types.Bool"
						f.CustomUnmarshalFunc = "boolValue"
					}
				case "IPSecEspLifetime", "IPSecIkeLifetime":
					f.FieldType = fields.Int
					f.IsPointer = true
				case "WANDNS1", "WANDNS2", "WANIPV6DNS1", "WANIPV6DNS2", "DHCPDStart", "DHCPDStop", "DHCPDUnifiController",
					"DHCPDTFTPServer", "DHCPDWins1", "DHCPDWins2", "DHCPDWPAdUrl", "DomainName", "DHCPDGateway", "DHCPDNtp1", "DHCPDNtp2",
					"DHCPDDNS1", "DHCPDDNS2", "DHCPDDNS3", "DHCPDDNS4":
					// A pointer so the field carries three states, not two.
					//
					// The DHCP slots used to be plain strings, pinned that way
					// for type stability. Measured on 10.6.101, that made them
					// impossible to clear: sending "" is the only thing that
					// clears a slot -- omitting the key leaves the stored value
					// alone -- and a plain string with omitempty cannot put ""
					// on the wire. A caller emptying a DNS list had no way to
					// say so.
					//
					// nil is "leave it alone" and a pointer to "" is "clear it".
					f.OmitEmpty = true
					f.IsPointer = true
				case "Purpose":
					f.OmitEmpty = false
					f.IsPointer = false
				}
				if f.OmitEmpty && !f.IsArray {
					switch f.FieldType {
					case fields.Bool, fields.String:
						f.IsPointer = true
					}
				}
				return nil
			}
		case "SettingGlobalAp":
			resource.FieldProcessor = func(name string, f *FieldInfo) error {
				if strings.HasPrefix(name, "6E") {
					f.FieldName = strings.Replace(f.FieldName, "6E", "SixE", 1)
				}

				return nil
			}
		case "SettingMgmt":
			sshKeyField := NewFieldInfo(resource.StructName+"SSHKeys", "x_ssh_keys", "struct", "", false, false, false, "")
			sshKeyField.Fields = map[string]*FieldInfo{
				"name":        NewFieldInfo("Name", "name", fields.String, "", false, false, false, ""),
				"keyType":     NewFieldInfo("KeyType", "type", fields.String, "", false, false, false, ""),
				"key":         NewFieldInfo("Key", "key", fields.String, "", false, false, false, ""),
				"comment":     NewFieldInfo("Comment", "comment", fields.String, "", false, false, false, ""),
				"date":        NewFieldInfo("Date", "date", fields.String, "", false, false, false, ""),
				"fingerprint": NewFieldInfo("Fingerprint", "fingerprint", fields.String, "", false, false, false, ""),
			}
			resource.Types[sshKeyField.FieldName] = sshKeyField

			resource.FieldProcessor = func(name string, f *FieldInfo) error {
				if name == "SSHKeys" {
					f.FieldType = sshKeyField.FieldName
				}
				return nil
			}
		case "SettingUsg":
			resource.FieldProcessor = func(name string, f *FieldInfo) error {
				if strings.HasSuffix(name, "Timeout") && name != "ArpCacheTimeout" {
					f.FieldType = fields.Int
					f.CustomUnmarshalType = fields.Number
				}
				return nil
			}
		case "Client":
			resource.FieldProcessor = func(name string, f *FieldInfo) error {
				switch name {
				case "Blocked":
					f.FieldType = fields.Bool
					f.IsPointer = true
					// Some controllers return "true"/"false" as JSON strings
					// for this flag, which breaks a plain *bool. Decode through
					// the tolerant types.Bool. See terraform-provider-unifi #132.
					f.CustomUnmarshalType = "*types.Bool"
					f.CustomUnmarshalFunc = "boolPtrValue"
				case "VirtualNetworkOverrideEnabled":
					f.FieldType = fields.Bool
					f.IsPointer = true
					f.OmitEmpty = true
				case "LastSeen":
					f.FieldType = fields.Int
					f.IsPointer = true
				}
				return nil
			}
		}

		// After the resource's own processor, so one that installs its own
		// does not lose the rule -- and so a hand-written decision, which
		// runs first, still wins.
		resource.FieldProcessor = withNumberOrWordDecoding(resource.FieldProcessor)

		// The measured write contract wraps last of all, because unlike the
		// rules above it outranks a hand-written decision: what the probes
		// recorded the controller doing is not a guess to be overridden.
		// What every serving release agrees on, because one struct tag
		// serves every controller; see sharedWriteContracts.
		applyWriteContract(resource, sharedWrites[resource.StructName])

		err = resource.processJSON(b)
		if err != nil {
			fmt.Printf("skipping file %s: %s", fieldsFile.Name(), err)
			continue
		}

		// Add fields not present in the JAR schema to nested types.
		if resource.StructName == "Device" {
			if portOverrides, ok := resource.Types["DevicePortOverrides"]; ok {
				portOverrides.Fields["TaggedNetworkIDs"] = NewFieldInfo("TaggedNetworkIDs", "tagged_networkconf_ids", fields.String, "", true, true, false, "")
			}
		}

		if err := resource.applyOverrides(); err != nil {
			panic(err)
		}
		if sensitive == nil {
			sensitive = sensitiveIndex{}
		}
		if err := addSensitiveOverrides(sensitive, resource); err != nil {
			panic(err)
		}
		// A v2 enum field's measured spellings become its validator, after
		// every hand-written rule; see sharedEnumValues.
		enums := sharedEnumValues(releaseBehaviors, resource.StructName, lifecycles[fieldsFile.Name()])
		if err := applyMeasuredEnums(resource, enums); err != nil {
			panic(err)
		}
		generatedResources[resource.StructName] = true
		// A settings document's envelope is BaseSetting, which the settings
		// package declares by hand, so only unifi resources are indexed.
		if !resource.IsSetting() {
			unifiResources[resource.StructName] = resourceIndex(resource)
		}

		// Capture the schema's validation patterns before the template
		// renders them into comments, so they can be emitted as consumable
		// Go alongside the structs.
		if resource.IsSetting() {
			settingsValidation = append(settingsValidation, collectValidation(resource)...)
		} else {
			unifiValidation = append(unifiValidation, collectValidation(resource)...)
		}

		var targetDir string
		if resource.IsSetting() {
			targetDir = filepath.Join(outDir, "settings")
			if err := os.MkdirAll(targetDir, 0o755); err != nil {
				panic(err)
			}
		} else {
			targetDir = outDir
		}

		var code string
		if code, err = resource.generateCode(filepath.Join(targetDir, goFile)); err != nil {
			panic(err)
		}

		// A schema update can start defining a type that was previously
		// hand-written (e.g. IgmpSnooping when 10.x added its schema). Fail
		// with the resolution instead of leaving a duplicate declaration for
		// the compiler to trip over.
		for typeName := range resource.Types {
			if declFile, ok := handWrittenTypes(targetDir)[typeName]; ok {
				panic(fmt.Sprintf(
					"generated type %s (from %s) collides with the hand-written declaration in %s; the schema now defines it - remove or rename the hand-written type",
					typeName, fieldsFile.Name(), declFile,
				))
			}
		}

		_ = os.Remove(filepath.Join(targetDir, goFile))
		writeGenerated(filepath.Join(targetDir, goFile), []byte(code))
	}

	versionGo := fmt.Appendf(nil, `
// Generated code. DO NOT EDIT.

package unifi

// UnifiVersion is the newest UniFi Network release the SDK was generated
// from, and FloorVersion the oldest it still serves. Together they are the
// span the generated types cover; behaviour that differs between them is in
// BehaviorByRelease and PreferenceOwnedFieldsByRelease.
const (
	UnifiVersion = %q
	FloorVersion = %q
)
`, unifiVersion, cmp.Or(floorVersion, unifiVersion))

	versionGo, err = format.Source(versionGo)
	if err != nil {
		panic(err)
	}

	writeGenerated(filepath.Join(outDir, "version.generated.go"), versionGo)

	notServedGo, err := generateNotServedFile(measured)
	if err != nil {
		panic(err)
	}
	writeGenerated(filepath.Join(outDir, "not_served.generated.go"), notServedGo)

	releaseBehaviorGo, err := generateReleaseBehaviorFile(releaseBehaviors)
	if err != nil {
		panic(err)
	}
	writeGenerated(filepath.Join(outDir, "release_behavior.generated.go"), releaseBehaviorGo)

	lifecycleGo, err := generateLifecycleFile(lifecycleTable)
	if err != nil {
		panic(err)
	}
	writeGenerated(filepath.Join(outDir, "lifecycle.generated.go"), lifecycleGo)

	preferenceGo, err := generatePreferenceFile(generatedResources)
	if err != nil {
		panic(err)
	}
	writeGenerated(filepath.Join(outDir, "preference.generated.go"), preferenceGo)

	// Write the validation patterns and enumeration values per package.
	for _, target := range []struct {
		pkg     string
		dir     string
		entries []validationEntry
	}{
		{pkg: "unifi", dir: outDir, entries: unifiValidation},
		{pkg: "settings", dir: filepath.Join(outDir, "settings"), entries: settingsValidation},
	} {
		if len(target.entries) == 0 {
			continue
		}
		validationGo, err := renderValidationFile(target.pkg, target.entries)
		if err != nil {
			panic(fmt.Errorf("render %s validation file: %w", target.pkg, err))
		}
		writeGenerated(filepath.Join(target.dir, "validation.generated.go"), validationGo)
	}

	// The controller's own sensitive-field list, so the client redacts by
	// name instead of guessing from substrings.
	sensitiveGo, err := renderSensitiveFile("unifi", sensitive)
	if err != nil {
		panic(fmt.Errorf("render sensitive file: %w", err))
	}
	writeGenerated(filepath.Join(outDir, "sensitive.generated.go"), sensitiveGo)

	// Each resource's collection and envelope, which cmd/wirecontract
	// publishes, so a consumer need not rebuild either from the Go types.
	resourcesGo, err := renderResourcesFile("unifi", unifiResources)
	if err != nil {
		panic(fmt.Errorf("render resources file: %w", err))
	}
	writeGenerated(filepath.Join(outDir, "resources.generated.go"), resourcesGo)

	// The measured coercion floors, exported so a caller can know before
	// writing that the controller will silently rewrite a value.
	coercionsGo, err := renderCoercionsFile("unifi", measured.Coercions)
	if err != nil {
		panic(fmt.Errorf("render coercions file: %w", err))
	}
	writeGenerated(filepath.Join(outDir, "coercions.generated.go"), coercionsGo)

	// A resource that left the schema must also leave the SDK, or the public
	// API silently diverges from the controller (and apidiff never sees the
	// removal). Delete generated files no schema produced this run, and fail
	// when a hand-written companion would be orphaned so a maintainer
	// removes it deliberately.
	var orphans []string
	for _, dir := range []string{outDir, filepath.Join(outDir, "settings")} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".generated.go") || writtenGenerated[filepath.Join(dir, name)] {
				continue
			}

			fmt.Printf("removing %s: its schema no longer exists upstream\n", name)
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				panic(err)
			}

			companion := strings.TrimSuffix(name, ".generated.go") + ".go"
			if fileExists(filepath.Join(dir, companion)) {
				orphans = append(orphans, filepath.Join(dir, companion))
			}
		}
	}
	if len(orphans) > 0 {
		panic(fmt.Sprintf(
			"hand-written files reference resources whose schema was removed upstream; delete them (and their tests) to match: %s",
			strings.Join(orphans, ", "),
		))
	}

	// A successful run leaves the tree consistent, so an input edit is
	// committed together with its regenerate and nothing else.
	if err := stampGeneratedTree(moduleRoot, lockPath); err != nil {
		panic(err)
	}

	fmt.Printf("%s\n", outDir)
}

func (r *ResourceInfo) IsSetting() bool {
	return strings.HasPrefix(r.StructName, "Setting")
}

// IsV2 reports whether the generated client targets the v2 API surface.
// Derived from the measured write contract; see isV2 in behavior.go.
func (r *ResourceInfo) IsV2() bool {
	return isV2(r.StructName, writeContracts()[r.StructName])
}

// handWrittenCRUD names the CRUD methods whose exported form the
// hand-written client owns, because what this SDK publishes for them is not
// the generic shape. The generator never publishes those names. The value
// says whether the hand-written method calls the generated implementation,
// which is then emitted unexported, or issues its own request, in which case
// the generator emits nothing for that verb.
var handWrittenCRUD = map[string]map[string]bool{
	"Client": {
		"List": true, // publishes the list endpoint's query pass-through
		// A client is forgotten through stamgr (DeleteClientByMAC); no REST
		// delete of a client object is published.
		"Delete": false,
	},
	"ContentFiltering": {
		"List": true, // publishes the list endpoint's query pass-through
	},
	"Device": {
		// The device read endpoint is keyed by MAC, so the published
		// GetDevice filters the list by id and the generated by-MAC read
		// stays internal (GetDeviceByMAC, rereadDevice, UpdateDevice).
		"Get": true,
		// UpdateDevice writes only the difference from the stored object.
		"Update": false,
	},
	"Nat": {
		"List": true, // publishes the list endpoint's query pass-through
	},
	"Network": {
		"List": true, // published with a parameter the implementation ignores
		// DeleteNetwork sends the network name in the request body.
		"Delete": false,
	},
	"NetworkMembersGroup": {
		// Published as ListNetworkMembersGroups, reads the per-id path
		// instead of filtering the list, clears the id on create, and
		// deletes with no request body.
		"List":   false,
		"Get":    false,
		"Create": false,
		"Update": false,
		"Delete": false,
	},
	"Site": {
		// Not a REST object: read via api/self/sites, written via the
		// sitemgr command. None of the generic CRUD shapes apply.
		"List":   false,
		"Get":    false,
		"Create": false,
		"Update": false,
		"Delete": false,
	},
	"WireGuardPeer": {
		// The controller exposes only batch create/update/delete; there is
		// no per-peer endpoint at all, so every verb stays hand-written.
		"List":   false,
		"Get":    false,
		"Create": false,
		"Update": false,
		"Delete": false,
	},
	"DeviceTag": {
		// The only published verbs are ListDeviceTags and the
		// device-tag-assignment command; no single-tag get/create/update/
		// delete has ever been measured, so none of the generic CRUD
		// shapes are emitted for it.
		"List":   false,
		"Get":    false,
		"Create": false,
		"Update": false,
		"Delete": false,
	},
	"GlobalConfigNetwork": {
		// One object per site at one path, read with GET and replaced with
		// PUT (the controller's route declarations): no list, no id, and
		// no create or delete. See global_config_network.go.
		"List":   false,
		"Get":    false,
		"Create": false,
		"Update": false,
		"Delete": false,
	},
	"SiteHealth": {
		"List":   false,
		"Get":    false,
		"Create": false,
		"Update": false,
		"Delete": false,
	},
	"ClientInfo": {
		// Three different read endpoints (clients/active, clients/local/
		// {mac}, clients/history), each with its own fixed query
		// parameters -- none of the generic CRUD shapes fit, and there is
		// no create, update or delete at all. ListClientInfo, GetClientInfo
		// and ListClientHistory stay entirely hand-written.
		"List":   false,
		"Get":    false,
		"Create": false,
		"Update": false,
		"Delete": false,
	},
}

// Exports reports whether the generator publishes the exported form of a CRUD
// verb, rather than leaving that name to the hand-written client.
func (r *ResourceInfo) Exports(verb string) bool {
	_, handWritten := handWrittenCRUD[r.StructName][verb]
	return !handWritten
}

// Emits reports whether the generator emits the verb at all: a hand-written
// method that issues its own request needs no generated implementation.
func (r *ResourceInfo) Emits(verb string) bool {
	return r.Exports(verb) || handWrittenCRUD[r.StructName][verb]
}

// Method is the name the generator emits for a CRUD verb.
func (r *ResourceInfo) Method(verb string) string {
	if r.Exports(verb) {
		return verb + r.StructName
	}
	return strings.ToLower(verb[:1]) + verb[1:] + r.StructName
}

func (r *ResourceInfo) CleanStructName() string {
	if r.IsSetting() {
		return strings.TrimPrefix(r.StructName, "Setting")
	}
	return r.StructName
}

func (r *ResourceInfo) fieldInfoFromValidation(name string, validation any) (*FieldInfo, error) {
	fieldName := strcase.ToCamel(name)
	fieldName = cleanName(fieldName, fieldReps)

	var fieldInfo *FieldInfo

	switch validation := validation.(type) {
	case []any:
		if len(validation) == 0 {
			fieldInfo = NewFieldInfo(fieldName, name, fields.String, "", false, true, false, "")
			err := r.FieldProcessor(fieldName, fieldInfo)
			return fieldInfo, err
		}
		if len(validation) > 1 {
			return nil, fmt.Errorf("unknown validation %#v", validation)
		}

		// A list of lists (a v2 DTO's List<List<Integer>>). The inner list
		// becomes the element type; its elements decode as plain JSON
		// values, since the per-element decoders work on one level only.
		if inner, ok := validation[0].([]any); ok {
			elem, err := r.fieldInfoFromValidation(name, inner)
			if err != nil {
				return nil, err
			}
			if len(elem.Fields) > 0 || strings.HasPrefix(elem.FieldType, "[]") {
				return nil, fmt.Errorf("%s: lists nested deeper than two levels, or of objects, are not supported", name)
			}
			fieldInfo := NewFieldInfo(fieldName, name, "[]"+elem.FieldType, "", true, true, false, "")
			return fieldInfo, r.FieldProcessor(fieldName, fieldInfo)
		}

		fieldInfo, err := r.fieldInfoFromValidation(name, validation[0])
		if err != nil {
			return nil, err
		}

		fieldInfo.OmitEmpty = true
		fieldInfo.IsArray = true
		fieldInfo.IsPointer = false

		err = r.FieldProcessor(fieldName, fieldInfo)
		return fieldInfo, err

	case map[string]any:
		if elemValidation, ok := validation[mapKeyNotation]; ok {
			return r.mapFieldInfo(name, fieldName, elemValidation, len(validation))
		}
		typeName := r.StructName + fieldName

		result := NewFieldInfo(fieldName, name, typeName, "", true, false, true, "")
		result.Fields = make(map[string]*FieldInfo)

		for name, fv := range validation {
			child, err := r.fieldInfoFromValidation(name, fv)
			if err != nil {
				return nil, err
			}

			result.Fields[child.FieldName] = child
		}

		err := r.FieldProcessor(fieldName, result)
		r.Types[typeName] = result
		return result, err

	case string:
		fieldValidation := validation
		normalized := normalizeValidation(validation)

		omitEmpty := false

		switch normalized {
		case "falsetrue", "truefalse":
			fieldInfo = NewFieldInfo(fieldName, name, fields.Bool, "", omitEmpty, false, false, "")
			return fieldInfo, r.FieldProcessor(fieldName, fieldInfo)
		default:
			if _, err := strconv.ParseFloat(normalized, 64); err == nil {
				if normalized == "09" || normalized == "09.09" {
					fieldValidation = ""
				}

				if strings.Contains(normalized, ".") {
					if strings.Contains(validation, "\\.){3}") {
						break
					}

					// A float can arrive quoted. Measured on 11.0.104: a
					// hotspotpackage trial_reset sent as the number 24 is
					// stored and read back as the string "24". Decoding
					// through types.Number accepts both shapes.
					omitEmpty = true
					fieldInfo = NewFieldInfo(fieldName, name, "float64", fieldValidation, omitEmpty, false, false, fields.Number)
					return fieldInfo, r.FieldProcessor(fieldName, fieldInfo)
				}

				omitEmpty = true
				fieldInfo = NewFieldInfo(fieldName, name, fields.Int, fieldValidation, omitEmpty, false, true, fields.Number)
				return fieldInfo, r.FieldProcessor(fieldName, fieldInfo)
			}
		}
		if validation != "" && normalized != "" {
			fmt.Printf("normalize %q to %q\n", validation, normalized)
		}

		omitEmpty = omitEmpty || (!strings.Contains(validation, "^$") && !strings.HasSuffix(fieldName, "Id"))
		fieldInfo = NewFieldInfo(fieldName, name, fields.String, fieldValidation, omitEmpty, false, false, "")
		return fieldInfo, r.FieldProcessor(fieldName, fieldInfo)
	}

	return nil, fmt.Errorf("unable to determine type from validation %q", validation)
}

func (r *ResourceInfo) processJSON(b []byte) error {
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}

	t := r.Types[r.StructName]
	for name, validation := range fields {
		fieldInfo, err := r.fieldInfoFromValidation(name, validation)
		if err != nil {
			continue
		}
		if l, ok := r.Lifecycle[name]; ok {
			fieldInfo.Doc = lifecycleDoc(l)
		}
		t.Fields[fieldInfo.FieldName] = fieldInfo
	}
	return nil
}

//go:embed api.go.tmpl
var apiGoTemplate string

var tmplFuncs = template.FuncMap{"trimPrefix": strings.TrimPrefix}

var apiTpl = template.Must(template.New("api.go.tmpl").Funcs(tmplFuncs).Parse(apiGoTemplate))

// generateCode renders the resource into Go source for path. The template
// imports everything any of its branches can emit, so the result goes through
// goimports rather than gofmt: it drops the imports this resource does not
// actually use, which is what keeps each generated file compiling.
func (r *ResourceInfo) generateCode(path string) (string, error) {
	var buf bytes.Buffer
	if err := apiTpl.Execute(&buf, r); err != nil {
		return "", fmt.Errorf("failed to render template: %w", err)
	}

	src, err := imports.Process(path, buf.Bytes(), nil)
	if err != nil {
		return "", fmt.Errorf("failed to format source: %w", err)
	}

	return string(src), nil
}

func normalizeValidation(re string) string {
	re = strings.ReplaceAll(re, "\\d", "[0-9]")
	re = strings.ReplaceAll(re, "[-+]?", "")
	re = strings.ReplaceAll(re, "[+-]?", "")
	re = strings.ReplaceAll(re, "[-]?", "")
	re = strings.ReplaceAll(re, "\\.", ".")
	re = strings.ReplaceAll(re, "[.]?", ".")

	quants := regexp.MustCompile(`\{\d*,?\d*\}|\*|\+|\?`)
	re = quants.ReplaceAllString(re, "")

	control := regexp.MustCompile(`[\(\[\]\)\|\-\$\^]`)
	re = control.ReplaceAllString(re, "")

	re = strings.TrimPrefix(re, "^")
	re = strings.TrimSuffix(re, "$")

	return re
}

// mapFieldInfo is a field whose definition is the map notation
// {"<key>": <value>}: a JSON object with string keys, generated as
// map[string] of the value's Go type. Only a scalar value is modelled; the
// class reader refuses anything else, and so does this.
func (r *ResourceInfo) mapFieldInfo(name, fieldName string, elemValidation any, keys int) (*FieldInfo, error) {
	if keys != 1 {
		return nil, fmt.Errorf("%s.%s: the map notation %q must be the object's only key", r.StructName, name, mapKeyNotation)
	}
	elem, err := r.fieldInfoFromValidation(name, elemValidation)
	if err != nil {
		return nil, err
	}
	if elem.IsArray || elem.Fields != nil {
		return nil, fmt.Errorf("%s.%s: a map of %s is not modelled", r.StructName, name, elem.FieldType)
	}
	result := NewFieldInfo(fieldName, name, "map[string]"+elem.FieldType, "", true, false, false, "")
	err = r.FieldProcessor(fieldName, result)
	return result, err
}
