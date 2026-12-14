package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	cf "github.com/Slummp/classfileparser"
)

// The v2 API (/v2/api/...) ships no api/fields definitions, so its objects
// are read from the controller's compiled classes instead. The class and
// member names are obfuscated, but the annotations Spring and Jackson read at
// runtime survive obfuscation: a controller method's mapping names its path,
// its @RequestBody parameter and return type name the DTO classes, and the
// DTOs' Jackson annotations give the wire names.
//
// The output is a definition document in the api/fields format, written into
// the staged structural snapshot beside the extracted ones, so the lock's
// snapshot digests cover it exactly as they cover the controller's own files.
// Two side files per resource record what the classes say but this change
// does not publish (see v2FactsDir).

// v2FactsDir is the snapshot subdirectory holding facts the classes state
// that the generated client does not use yet: the candidate wire spellings
// of every enum-typed field, which a measurement probe confirms before any
// are published (some enums are written through serializers the classes do
// not show), and which fields each @JsonSubTypes branch carries. A
// subdirectory keeps them out of the generator's document loop and out of
// syncCustom's stale-overlay cleanup, while the snapshot digest still covers
// them.
const v2FactsDir = "v2"

const (
	annSpring        = "Lorg/springframework/web/bind/annotation/"
	annRequestMap    = annSpring + "RequestMapping;"
	annRequestBody   = annSpring + "RequestBody;"
	annJackson       = "Lcom/fasterxml/jackson/annotation/"
	annJSONProperty  = annJackson + "JsonProperty;"
	annJSONIgnore    = annJackson + "JsonIgnore;"
	annJSONIgnoreAll = annJackson + "JsonIgnoreProperties;"
	annJSONValue     = annJackson + "JsonValue;"
	annJSONTypeInfo  = annJackson + "JsonTypeInfo;"
	annJSONSubTypes  = annJackson + "JsonSubTypes;"
	annJSONNaming    = "Lcom/fasterxml/jackson/databind/annotation/JsonNaming;"
	annSize          = "Ljakarta/validation/constraints/Size;"
	annPattern       = "Ljakarta/validation/constraints/Pattern;"
)

// unsupportedJackson are annotations that reshape a DTO's wire form in ways
// this reader does not model. Meeting one is an error rather than a
// definition that silently disagrees with the controller.
var unsupportedJackson = []string{
	annJackson + "JsonUnwrapped;",
	annJackson + "JsonAnyGetter;",
	annJackson + "JsonAnySetter;",
	annJackson + "JsonIdentityInfo;",
}

// customCodecs are the annotations that can hand a value to a custom
// serializer or deserializer. Only their using, contentUsing, keyUsing and
// converter elements do that; as and builder (an Immutables class names its
// generated implementation this way) leave the properties as declared.
var customCodecs = []string{
	"Lcom/fasterxml/jackson/databind/annotation/JsonSerialize;",
	"Lcom/fasterxml/jackson/databind/annotation/JsonDeserialize;",
}

// unmodelled reports the first annotation that reshapes a value's wire form
// beyond what this reader maps.
func unmodelled(as []annotation) (string, bool) {
	for _, a := range as {
		if slices.Contains(unsupportedJackson, a.typ) {
			return a.typ, true
		}
		if slices.Contains(customCodecs, a.typ) {
			for _, k := range []string{"using", "contentUsing", "keyUsing", "converter", "contentConverter"} {
				if _, ok := a.vals[k]; ok {
					return a.typ + " " + k, true
				}
			}
		}
	}
	return "", false
}

var routeVerbs = map[string]string{
	annSpring + "GetMapping;":    "GET",
	annSpring + "PostMapping;":   "POST",
	annSpring + "PutMapping;":    "PUT",
	annSpring + "DeleteMapping;": "DELETE",
	annSpring + "PatchMapping;":  "PATCH",
	annRequestMap:                "",
}

// v2Resource names one v2 object read from the classes: the snapshot
// document it becomes and the controller route that serves it.
type v2Resource struct {
	Document string
	Route    string
}

// v2Resources lists the resources overrides/fields.toml routes to the
// classes, sorted by document. A table is keyed by the generated struct name,
// which cleanName derives from the document name. The document defaults to
// the table name; v2_document keeps the name a document had before cleanName
// rewrote it (DnsRecord, not DNSRecord), since the default REST path and the
// lifecycle keys derive from it. Either way it must generate the table's
// struct.
func v2Resources(overrides map[string]resourceOverride) ([]v2Resource, error) {
	var out []v2Resource
	for _, structName := range slices.Sorted(maps.Keys(overrides)) {
		o := overrides[structName]
		if o.V2Route == "" {
			if o.V2Document != "" {
				return nil, fmt.Errorf("[%s] sets v2_document without v2_route", structName)
			}
			continue
		}
		doc := o.V2Document
		if doc == "" {
			doc = structName
		}
		if got := cleanName(doc, fileReps); got != structName {
			return nil, fmt.Errorf("[%s] v2 document %q generates %s, not %s; set v2_document to the "+
				"document name that generates %s", structName, doc, got, structName, structName)
		}
		if !strings.HasPrefix(o.V2Route, "/") {
			return nil, fmt.Errorf("[%s] v2_route %q must start with /", structName, o.V2Route)
		}
		out = append(out, v2Resource{Document: doc, Route: o.V2Route})
	}
	return out, nil
}

// annotation is one decoded runtime annotation. Element values are strings,
// numbers (int32, int64, float32, float64), nested annotations, or []any.
type annotation struct {
	typ  string
	vals map[string]any
}

func (a annotation) str(key string) string {
	s, _ := a.vals[key].(string)
	return s
}

// strs returns a string-array element, which the class file stores as a bare
// string when the source gave a single value.
func (a annotation) strs(key string) []string {
	switch v := a.vals[key].(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func findAnnotation(as []annotation, typ string) (annotation, bool) {
	for _, a := range as {
		if a.typ == typ {
			return a, true
		}
	}
	return annotation{}, false
}

func hasAnnotation(as []annotation, typ string) bool {
	_, ok := findAnnotation(as, typ)
	return ok
}

// javaMember is a field or method. For a field, typ is its type; for a
// method, typ is the return type and params the parameter types. Both use
// the generic Signature when the class records one, else the descriptor.
type javaMember struct {
	name   string
	typ    string
	params []string
	// annotations holds the member's own annotations plus the type
	// annotations on its top-level type (where @Size and @Pattern land when
	// they target TYPE_USE), and for a record, the component's.
	annotations []annotation
	// elemAnnotations are type annotations on the first type argument, the
	// element of a List<@Pattern String>.
	elemAnnotations  []annotation
	paramAnnotations [][]annotation
	static           bool
	synthetic        bool
	abstract         bool
	enumConstant     bool
}

// javaClass is the part of a class file this reader uses, decoded once.
type javaClass struct {
	name        string
	super       string
	interfaces  []string
	enum        bool
	annotations []annotation
	fields      []javaMember
	methods     []javaMember
	// enumLiterals maps each enum constant to the first string literal its
	// static initialiser passes the constructor after the constant's own
	// name: the value a @JsonValue accessor conventionally returns.
	enumLiterals map[string]string
}

// classSource resolves a class by its internal name (com/example/Foo).
type classSource interface {
	class(name string) (*javaClass, error)
}

// jarClasses reads classes from a jar on demand. Names are kept exactly as
// the archive spells them: the obfuscated packages differ only by case, which
// a case-insensitive filesystem would collapse, so nothing is extracted.
type jarClasses struct {
	files map[string]*zip.File
	cache map[string]*javaClass
}

func newJarClasses(zr *zip.Reader) *jarClasses {
	j := &jarClasses{files: map[string]*zip.File{}, cache: map[string]*javaClass{}}
	for _, f := range zr.File {
		if name, ok := strings.CutSuffix(f.Name, ".class"); ok {
			j.files[name] = f
		}
	}
	return j
}

var errNoClass = errors.New("class not in the definitions jar")

func (j *jarClasses) class(name string) (*javaClass, error) {
	if c, ok := j.cache[name]; ok {
		return c, nil
	}
	f, ok := j.files[name]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, errNoClass)
	}
	raw, err := readZipFile(f)
	if err != nil {
		return nil, err
	}
	c, err := decodeClass(raw)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	j.cache[name] = c
	return c, nil
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// routeClasses decodes every class that can declare a v2 route. A cheap byte
// test skips the rest: a mapping's path and the annotation's type name both
// sit in the constant pool as plain UTF-8.
func (j *jarClasses) routeClasses() ([]*javaClass, error) {
	var out []*javaClass
	for _, name := range slices.Sorted(maps.Keys(j.files)) {
		raw, err := readZipFile(j.files[name])
		if err != nil {
			return nil, err
		}
		if !bytes.Contains(raw, []byte("/api/")) || !bytes.Contains(raw, []byte(annSpring[1:])) {
			continue
		}
		c, err := j.class(name)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// decodeClass turns a class file into a javaClass.
func decodeClass(raw []byte) (*javaClass, error) {
	f, err := cf.Open(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	cp, err := f.GetConstantPool()
	if err != nil {
		return nil, err
	}
	s, err := f.GetClassFile()
	if err != nil {
		return nil, err
	}
	d := decoder{cp: cp}
	c := &javaClass{
		name:        s.ThisClass,
		super:       s.SuperClass,
		interfaces:  s.Interfaces,
		enum:        slices.Contains(s.Access, "ACC_ENUM"),
		annotations: d.annotations(s.Attributes),
	}

	components := map[string][]annotation{}
	for _, a := range s.Attributes {
		if r, ok := a.(cf.Record); ok {
			for _, rc := range r.Components {
				components[d.utf8(rc.NameIndex)] = d.annotations(rc.Attributes)
			}
		}
	}

	for _, fl := range s.Fields {
		typ := signature(fl.Attributes)
		if typ == "" {
			typ = fl.Type
		}
		c.fields = append(c.fields, javaMember{
			name:            fl.Name,
			typ:             typ,
			annotations:     append(d.annotations(fl.Attributes), components[fl.Name]...),
			elemAnnotations: d.elementAnnotations(fl.Attributes),
			static:          slices.Contains(fl.Access, "ACC_STATIC"),
			synthetic:       slices.Contains(fl.Access, "ACC_SYNTHETIC"),
			enumConstant:    slices.Contains(fl.Access, "ACC_ENUM"),
		})
	}

	for _, m := range s.Methods {
		params, ret := m.ParamsTypes, m.ReturnType
		if sig := signature(m.Attributes); sig != "" {
			params, ret, err = splitMethodSignature(sig)
			if err != nil {
				return nil, fmt.Errorf("method %s: %w", m.Name, err)
			}
		}
		member := javaMember{
			name:            m.Name,
			typ:             ret,
			params:          params,
			annotations:     d.annotations(m.Attributes),
			elemAnnotations: d.elementAnnotations(m.Attributes),
			static:          slices.Contains(m.Access, "ACC_STATIC"),
			synthetic:       slices.Contains(m.Access, "ACC_SYNTHETIC") || slices.Contains(m.Access, "ACC_BRIDGE"),
			abstract:        slices.Contains(m.Access, "ACC_ABSTRACT"),
		}
		for _, a := range m.Attributes {
			if pa, ok := a.(cf.RuntimeVisibleParameterAnnotations); ok {
				for _, p := range pa.ParameterAnnotations {
					var as []annotation
					for _, x := range p.Annotations {
						as = append(as, d.annotation(x))
					}
					member.paramAnnotations = append(member.paramAnnotations, as)
				}
			}
		}
		if m.Name == "<clinit>" && c.enum {
			c.enumLiterals = enumLiterals(m.Attributes)
		}
		c.methods = append(c.methods, member)
	}
	return c, nil
}

type decoder struct{ cp cf.ConstantPool }

func (d decoder) utf8(i uint16) string {
	if u, ok := d.cp[i].(cf.Utf8); ok {
		return string(u)
	}
	return ""
}

func (d decoder) value(v cf.ElementValue) any {
	switch v.Tag {
	case 's', 'c':
		return d.utf8(v.Value)
	case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z':
		return d.cp[v.Value]
	case 'e':
		return d.utf8(v.EnumValue.TypeNameIndex) + "." + d.utf8(v.EnumValue.ConstNameIndex)
	case '@':
		return d.annotation(*v.AnnotationValue)
	case '[':
		out := make([]any, 0, len(v.ArrayValue.Values))
		for _, e := range v.ArrayValue.Values {
			out = append(out, d.value(e))
		}
		return out
	}
	return nil
}

func (d decoder) annotation(a cf.Annotation) annotation {
	return d.pairs(d.utf8(a.TypeIndex), a.ElementValuePairs)
}

func (d decoder) pairs(typ string, pairs []cf.ElementValuePair) annotation {
	r := annotation{typ: typ, vals: map[string]any{}}
	for _, e := range pairs {
		r.vals[d.utf8(e.ElementNameIndex)] = d.value(e.Value)
	}
	return r
}

// annotations collects the runtime-visible annotations of a declaration and
// the type annotations on its top-level type.
func (d decoder) annotations(attrs []cf.Attribute) []annotation {
	var out []annotation
	for _, a := range attrs {
		switch r := a.(type) {
		case cf.RuntimeVisibleAnnotations:
			for _, x := range r.Annotations {
				out = append(out, d.annotation(x))
			}
		case cf.RuntimeVisibleTypeAnnotations:
			for _, x := range r.Annotations {
				if isDeclarationType(x.TargetType) && len(x.TargetPath.Path) == 0 {
					out = append(out, d.pairs(d.utf8(x.TypeIndex), x.ElementValuePairs))
				}
			}
		}
	}
	return out
}

// elementAnnotations collects the type annotations on a declaration's first
// type argument: the String of List<@Size(max = 64) String>.
func (d decoder) elementAnnotations(attrs []cf.Attribute) []annotation {
	var out []annotation
	for _, a := range attrs {
		if r, ok := a.(cf.RuntimeVisibleTypeAnnotations); ok {
			for _, x := range r.Annotations {
				p := x.TargetPath.Path
				// Kind 3 is a type argument.
				if isDeclarationType(x.TargetType) && len(p) == 1 && p[0].TypePathKind == 3 && p[0].TypeArgumentIndex == 0 {
					out = append(out, d.pairs(d.utf8(x.TypeIndex), x.ElementValuePairs))
				}
			}
		}
	}
	return out
}

// isDeclarationType reports whether a type annotation targets a field's type
// (0x13) or a method's return type (0x14), as opposed to a parameter, a
// local or an expression inside the body.
func isDeclarationType(target uint8) bool {
	return target == 0x13 || target == 0x14
}

func signature(attrs []cf.Attribute) string {
	for _, a := range attrs {
		if s, ok := a.(cf.Signature); ok {
			return string(s)
		}
	}
	return ""
}

// enumLiterals reads an enum's static initialiser. javac compiles each
// constant as: new, dup, ldc "NAME", the ordinal, the constructor's own
// arguments, invokespecial, putstatic NAME. The first string literal after
// the name is the argument a @JsonValue accessor conventionally returns.
func enumLiterals(attrs []cf.Attribute) map[string]string {
	out := map[string]string{}
	for _, a := range attrs {
		code, ok := a.(cf.Code)
		if !ok {
			continue
		}
		var pending []string
		for _, ins := range code.Code {
			switch i := ins.(type) {
			case cf.Ldc:
				if s, ok := i.Value.(string); ok {
					pending = append(pending, s)
				}
			case cf.LdcW:
				if s, ok := i.Value.(string); ok {
					pending = append(pending, s)
				}
			case cf.Putstatic:
				if len(pending) >= 2 && pending[0] == i.Name {
					out[i.Name] = pending[1]
				}
				pending = nil
			}
		}
	}
	return out
}

// splitMethodSignature splits a generic method signature, "<T:...>(A;B<C;>;I)R"
// or a plain descriptor, into its parameter types and return type. Throws
// clauses (^...) are dropped.
func splitMethodSignature(sig string) ([]string, string, error) {
	if strings.HasPrefix(sig, "<") {
		depth := 0
		end := -1
		for i := 0; i < len(sig) && end < 0; i++ {
			switch sig[i] {
			case '<':
				depth++
			case '>':
				depth--
				if depth == 0 {
					end = i
				}
			}
		}
		if end < 0 {
			return nil, "", fmt.Errorf("unbalanced type parameters in %q", sig)
		}
		sig = sig[end+1:]
	}
	if !strings.HasPrefix(sig, "(") {
		return nil, "", fmt.Errorf("malformed method signature %q", sig)
	}
	closing := strings.Index(sig, ")")
	if closing < 0 {
		return nil, "", fmt.Errorf("malformed method signature %q", sig)
	}
	params, err := splitTypes(sig[1:closing])
	if err != nil {
		return nil, "", err
	}
	ret := sig[closing+1:]
	if i := strings.Index(ret, "^"); i >= 0 {
		ret = ret[:i]
	}
	return params, ret, nil
}

// splitTypes splits a run of concatenated type signatures.
func splitTypes(s string) ([]string, error) {
	var out []string
	for s != "" {
		n, err := typeLen(s)
		if err != nil {
			return nil, err
		}
		out = append(out, s[:n])
		s = s[n:]
	}
	return out, nil
}

func typeLen(s string) (int, error) {
	switch s[0] {
	case '[':
		if len(s) < 2 {
			return 0, fmt.Errorf("truncated array type %q", s)
		}
		n, err := typeLen(s[1:])
		return n + 1, err
	case 'L', 'T':
		depth := 0
		for i := range len(s) {
			switch s[i] {
			case '<':
				depth++
			case '>':
				depth--
			case ';':
				if depth == 0 {
					return i + 1, nil
				}
			}
		}
		return 0, fmt.Errorf("unterminated type %q", s)
	case 'Z', 'B', 'C', 'S', 'I', 'J', 'F', 'D', 'V', '*':
		return 1, nil
	case '+', '-':
		// A wildcard bound: ? extends X, ? super X.
		if len(s) < 2 {
			return 0, fmt.Errorf("truncated wildcard %q", s)
		}
		n, err := typeLen(s[1:])
		return n + 1, err
	}
	return 0, fmt.Errorf("unknown type signature %q", s)
}

var classTypeRe = regexp.MustCompile(`^L([^<;]+)(?:<(.*)>)?;$`)

// classType splits "Ljava/util/List<Lcom/x/Y;>;" into the class name and its
// type arguments. ok is false for primitives, arrays and type variables.
func classType(t string) (name string, args []string, ok bool) {
	m := classTypeRe.FindStringSubmatch(t)
	if m == nil {
		return "", nil, false
	}
	if m[2] != "" {
		var err error
		if args, err = splitTypes(m[2]); err != nil {
			return "", nil, false
		}
	}
	return m[1], args, true
}

// route is one controller method mapping. body and ret are type signatures;
// body is empty when the method takes no @RequestBody.
type route struct {
	verb, path, body, ret string
}

// classRoutes lists the mappings a controller class declares: every
// class-level prefix joined with every method path.
func classRoutes(c *javaClass) ([]route, error) {
	prefixes := []string{""}
	if a, ok := findAnnotation(c.annotations, annRequestMap); ok {
		if p := append(a.strs("value"), a.strs("path")...); len(p) > 0 {
			prefixes = p
		}
	}
	var out []route
	for _, m := range c.methods {
		for _, a := range m.annotations {
			verb, ok := routeVerbs[a.typ]
			if !ok {
				continue
			}
			verbs := []string{verb}
			if a.typ == annRequestMap {
				verbs = nil
				for _, v := range a.strs("method") {
					verbs = append(verbs, v[strings.LastIndex(v, ".")+1:])
				}
				if len(verbs) == 0 {
					verbs = []string{"ANY"}
				}
			}
			paths := append(a.strs("value"), a.strs("path")...)
			if len(paths) == 0 {
				paths = []string{""}
			}
			body := ""
			for i, as := range m.paramAnnotations {
				if !hasAnnotation(as, annRequestBody) {
					continue
				}
				// javac omits synthetic parameters from the parameter
				// annotations, so a count that disagrees with the
				// signature leaves the index meaning nothing.
				if len(m.paramAnnotations) != len(m.params) {
					return nil, fmt.Errorf("%s.%s: %d parameter annotation sets for %d parameters; "+
						"cannot tell which is the request body", c.name, m.name, len(m.paramAnnotations), len(m.params))
				}
				body = m.params[i]
			}
			for _, p := range prefixes {
				for _, path := range paths {
					for _, v := range verbs {
						out = append(out, route{verb: v, path: joinRoute(p, path), body: body, ret: m.typ})
					}
				}
			}
		}
	}
	return out, nil
}

func joinRoute(prefix, path string) string {
	joined := strings.TrimSuffix(prefix, "/")
	if path != "" {
		joined += "/" + strings.TrimPrefix(path, "/")
	}
	if !strings.HasPrefix(joined, "/") {
		joined = "/" + joined
	}
	return joined
}

var placeholderRe = regexp.MustCompile(`\{[^}]*\}`)

// routeShape reduces a route to its shape: every placeholder becomes {}, so
// the site segment matches whether the controller calls it {siteName} or
// {siteId}, and an item segment whether it is {id}, {zoneId} or {routeId}.
func routeShape(p string) string {
	return placeholderRe.ReplaceAllString(strings.TrimSuffix(p, "/"), "{}")
}

// writeSuffixes are the paths under a collection whose POST or PUT bodies
// name the write DTO, in the order their DTOs are merged.
var writeSuffixes = []string{"", "/{}", "/batch", "/create"}

// readSuffixes are the paths whose GET return types name the read DTO.
var readSuffixes = []string{"", "/{}"}

// routeDTOs picks the write and read DTO classes for a collection route, in
// merge order and without duplicates.
func routeDTOs(collection string, routes []route) (write, read []string, err error) {
	base := routeShape(collection)
	matched := false
	for _, suffix := range writeSuffixes {
		for _, verb := range []string{"POST", "PUT"} {
			for _, r := range routes {
				if routeShape(r.path) != base+suffix || (r.verb != verb && r.verb != "ANY") {
					continue
				}
				matched = true
				if r.body == "" {
					continue
				}
				dto, err := dtoClass(r.body)
				if err != nil {
					return nil, nil, fmt.Errorf("%s %s request body: %w", r.verb, r.path, err)
				}
				if !slices.Contains(write, dto) {
					write = append(write, dto)
				}
			}
		}
	}
	for _, suffix := range readSuffixes {
		for _, r := range routes {
			if routeShape(r.path) != base+suffix || (r.verb != "GET" && r.verb != "ANY") {
				continue
			}
			matched = true
			dto, err := dtoClass(r.ret)
			if err != nil {
				return nil, nil, fmt.Errorf("GET %s response: %w", r.path, err)
			}
			if !slices.Contains(read, dto) {
				read = append(read, dto)
			}
		}
	}
	if !matched {
		return nil, nil, fmt.Errorf("no controller method serves %s", collection)
	}
	if len(write) == 0 && len(read) == 0 {
		return nil, nil, fmt.Errorf("%s has methods but none names a request body or a response type", collection)
	}
	return write, read, nil
}

// dtoClass unwraps a body or return type to the DTO class it carries: the
// element of a List, Set or Collection, or the body of a ResponseEntity. Any
// other JDK or Spring type is not a DTO this reader can map.
func dtoClass(t string) (string, error) {
	name, args, ok := classType(t)
	if !ok {
		return "", fmt.Errorf("type %q is not a class", t)
	}
	switch name {
	case "java/util/List", "java/util/Set", "java/util/Collection", "org/springframework/http/ResponseEntity":
		if len(args) != 1 {
			return "", fmt.Errorf("type %q carries no element type", t)
		}
		return dtoClass(args[0])
	}
	if strings.HasPrefix(name, "java/") || strings.HasPrefix(name, "javax/") || strings.HasPrefix(name, "org/springframework/") {
		return "", fmt.Errorf("type %q is not a DTO", t)
	}
	return name, nil
}

// v2Kind is the JSON shape of a DTO property.
type v2Kind int

const (
	kindString v2Kind = iota
	kindBool
	kindInt
	kindFloat
	kindList
	kindObject
	kindMap
)

// mapKeyNotation is the single key under which the api/fields notation
// renders a map's value type: {"<key>": "<value>"} is a JSON object with
// string keys and values of that type. No wire name can be spelled this way,
// so it cannot be mistaken for an object with one field.
const mapKeyNotation = "<key>"

// v2Type is the mapped type of a DTO property, before it is rendered into
// the api/fields notation.
type v2Type struct {
	kind v2Kind
	// pattern is the declared constraint of a string (@Pattern or @Size).
	pattern string
	elem    *v2Type
	fields  map[string]*v2Type
}

// render writes the type in the api/fields notation the generator reads: a
// validator string whose shape selects the Go type, a one-element list, or a
// nested object.
func (t *v2Type) render() any {
	switch t.kind {
	case kindBool:
		return "true|false"
	case kindInt:
		return "[0-9]+"
	case kindFloat:
		return `[0-9]+\.[0-9]+`
	case kindList:
		return []any{t.elem.render()}
	case kindObject:
		out := make(map[string]any, len(t.fields))
		for k, f := range t.fields {
			out[k] = f.render()
		}
		return out
	case kindMap:
		return map[string]any{mapKeyNotation: t.elem.render()}
	}
	return t.pattern
}

// merge folds b into a, a's properties first: a nested object gains the
// properties only b has, and a leaf keeps a's constraint. Two shapes that
// disagree are an error, because one Go type cannot hold both.
func (a *v2Type) merge(b *v2Type, path string) error {
	if a.kind != b.kind {
		return fmt.Errorf("%s is %s in one DTO and %s in another", path, a.kind, b.kind)
	}
	switch a.kind {
	case kindList, kindMap:
		return a.elem.merge(b.elem, path)
	case kindObject:
		for _, k := range slices.Sorted(maps.Keys(b.fields)) {
			if mine, ok := a.fields[k]; ok {
				if err := mine.merge(b.fields[k], joinPath(path, k)); err != nil {
					return err
				}
				continue
			}
			a.fields[k] = b.fields[k]
		}
	}
	return nil
}

func (k v2Kind) String() string {
	return [...]string{"a string", "a boolean", "an integer", "a number", "a list", "an object", "a map"}[k]
}

func joinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "." + name
}

// enumCandidates is what the classes say an enum-typed property may carry.
// None of it is published: the definition types the property as a plain
// string, and a probe measures which spelling the controller really writes.
type enumCandidates struct {
	// Constants are the enum's constant names, which Jackson writes unless
	// something says otherwise.
	Constants []string `json:"constants,omitempty"`
	// JSONProperty maps a constant to the name its own @JsonProperty gives.
	JSONProperty map[string]string `json:"json_property,omitempty"`
	// JSONValue maps a constant to the string its static initialiser passes
	// the constructor, when the enum marks a field or method @JsonValue.
	JSONValue map[string]string `json:"json_value,omitempty"`
	// SubtypeNames are the @JsonSubTypes names, for a discriminator.
	SubtypeNames []string `json:"subtype_names,omitempty"`
}

func (c *enumCandidates) merge(o enumCandidates) {
	for _, s := range o.Constants {
		if !slices.Contains(c.Constants, s) {
			c.Constants = append(c.Constants, s)
		}
	}
	for _, s := range o.SubtypeNames {
		if !slices.Contains(c.SubtypeNames, s) {
			c.SubtypeNames = append(c.SubtypeNames, s)
		}
	}
	c.JSONProperty = mergeStringMaps(c.JSONProperty, o.JSONProperty)
	c.JSONValue = mergeStringMaps(c.JSONValue, o.JSONValue)
}

func mergeStringMaps(a, b map[string]string) map[string]string {
	if len(b) == 0 {
		return a
	}
	if a == nil {
		a = map[string]string{}
	}
	for k, v := range b {
		if _, ok := a[k]; !ok {
			a[k] = v
		}
	}
	return a
}

// dtoMapper maps DTO classes to definitions and gathers the facts the
// definitions do not carry.
type dtoMapper struct {
	src   classSource
	enums map[string]*enumCandidates
	// branches maps a discriminator's wire path to each @JsonSubTypes name
	// and the wire paths of the properties that branch carries.
	branches map[string]map[string][]string
	// readOnly holds the wire paths of properties Jackson only writes out:
	// @JsonProperty(access = READ_ONLY). The controller never reads them
	// from a request.
	readOnly map[string]bool
}

func newDTOMapper(src classSource) *dtoMapper {
	return &dtoMapper{
		src: src, enums: map[string]*enumCandidates{},
		branches: map[string]map[string][]string{}, readOnly: map[string]bool{},
	}
}

func (m *dtoMapper) addEnum(path string, c enumCandidates) {
	if existing, ok := m.enums[path]; ok {
		existing.merge(c)
		return
	}
	m.enums[path] = &c
}

// typeOf maps a type signature. anns are the declaration's annotations and
// elemAnns those on its first type argument; seen guards against a DTO that
// contains itself.
func (m *dtoMapper) typeOf(t string, anns, elemAnns []annotation, path string, seen []string) (*v2Type, error) {
	switch t {
	case "Z":
		return &v2Type{kind: kindBool}, nil
	case "I", "J", "S", "B":
		return &v2Type{kind: kindInt}, nil
	case "D", "F":
		return &v2Type{kind: kindFloat}, nil
	case "C":
		return &v2Type{kind: kindString}, nil
	}
	if elem, ok := strings.CutPrefix(t, "["); ok {
		e, err := m.typeOf(elem, elemAnns, nil, path, seen)
		if err != nil {
			return nil, err
		}
		return &v2Type{kind: kindList, elem: e}, nil
	}
	name, args, ok := classType(t)
	if !ok {
		return nil, fmt.Errorf("%s: type %q is not a concrete class", path, t)
	}
	switch name {
	case "java/lang/Boolean":
		return &v2Type{kind: kindBool}, nil
	case "java/lang/Integer", "java/lang/Long", "java/lang/Short", "java/lang/Byte", "java/math/BigInteger":
		return &v2Type{kind: kindInt}, nil
	case "java/lang/Double", "java/lang/Float", "java/math/BigDecimal":
		return &v2Type{kind: kindFloat}, nil
	case "java/lang/String", "java/lang/Character", "java/util/UUID":
		p, err := stringConstraint(anns, path)
		if err != nil {
			return nil, err
		}
		return &v2Type{kind: kindString, pattern: p}, nil
	case "java/util/List", "java/util/Set", "java/util/Collection", "java/util/SortedSet", "java/util/LinkedHashSet":
		if len(args) != 1 {
			return nil, fmt.Errorf("%s: %s without an element type", path, name)
		}
		e, err := m.typeOf(args[0], elemAnns, nil, path, seen)
		if err != nil {
			return nil, err
		}
		return &v2Type{kind: kindList, elem: e}, nil
	case "java/util/Map", "java/util/SortedMap", "java/util/LinkedHashMap", "java/util/HashMap", "java/util/TreeMap":
		// JSON object keys are strings, so only a String-keyed map has a
		// wire shape, and only a scalar value has a Go type the notation
		// can name. Anything else is refused rather than guessed.
		if len(args) != 2 {
			return nil, fmt.Errorf("%s: %s without key and value types", path, name)
		}
		if key, _, _ := classType(args[0]); key != "java/lang/String" {
			return nil, fmt.Errorf("%s: %s keyed by %s, which JSON cannot carry", path, name, args[0])
		}
		e, err := m.typeOf(args[1], elemAnns, nil, path, seen)
		if err != nil {
			return nil, err
		}
		if e.kind == kindList || e.kind == kindObject || e.kind == kindMap {
			return nil, fmt.Errorf("%s: %s of %s, which this reader does not model", path, name, e.kind)
		}
		return &v2Type{kind: kindMap, elem: e}, nil
	case "java/util/Optional":
		if len(args) != 1 {
			return nil, fmt.Errorf("%s: Optional without a type argument", path)
		}
		return m.typeOf(args[0], append(slices.Clone(anns), elemAnns...), nil, path, seen)
	case "java/time/LocalDate", "java/time/LocalTime", "java/time/LocalDateTime":
		// Spring Boot's Jackson writes these as ISO-8601 strings
		// ("2024-05-01", "13:30"); the firewall policy and traffic route
		// schedules carry them that way on the wire.
		return &v2Type{kind: kindString}, nil
	}
	if strings.HasPrefix(name, "java/") || strings.HasPrefix(name, "javax/") {
		return nil, fmt.Errorf("%s: no mapping for JDK type %s", path, name)
	}
	c, err := m.src.class(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.enum {
		m.addEnum(path, enumCandidatesOf(c))
		return &v2Type{kind: kindString}, nil
	}
	if slices.Contains(seen, name) {
		return nil, fmt.Errorf("%s: %s contains itself", path, name)
	}
	return m.object(name, path, append(slices.Clone(seen), name))
}

// stringConstraint renders a string's declared constraint. @Pattern wins
// over @Size because it is the more specific statement; a size with no
// maximum still states its minimum.
func stringConstraint(anns []annotation, path string) (string, error) {
	if a, ok := findAnnotation(anns, annPattern); ok {
		if r := a.str("regexp"); r != "" {
			return r, nil
		}
	}
	a, ok := findAnnotation(anns, annSize)
	if !ok {
		return "", nil
	}
	lower, upper := int32(0), int32(-1)
	if v, ok := a.vals["min"]; ok {
		n, ok := v.(int32)
		if !ok {
			return "", fmt.Errorf("%s: @Size min is %T", path, v)
		}
		lower = n
	}
	if v, ok := a.vals["max"]; ok {
		n, ok := v.(int32)
		if !ok {
			return "", fmt.Errorf("%s: @Size max is %T", path, v)
		}
		upper = n
	}
	switch {
	case upper >= 0:
		return fmt.Sprintf(".{%d,%d}", lower, upper), nil
	case lower > 0:
		return fmt.Sprintf(".{%d,}", lower), nil
	}
	return "", nil
}

func enumCandidatesOf(c *javaClass) enumCandidates {
	var out enumCandidates
	jsonValue := false
	for _, f := range c.fields {
		if hasAnnotation(f.annotations, annJSONValue) {
			jsonValue = true
		}
		if !f.enumConstant {
			continue
		}
		out.Constants = append(out.Constants, f.name)
		if a, ok := findAnnotation(f.annotations, annJSONProperty); ok && a.str("value") != "" {
			if out.JSONProperty == nil {
				out.JSONProperty = map[string]string{}
			}
			out.JSONProperty[f.name] = a.str("value")
		}
	}
	for _, mt := range c.methods {
		if hasAnnotation(mt.annotations, annJSONValue) {
			jsonValue = true
		}
	}
	if jsonValue {
		for _, constant := range out.Constants {
			if v, ok := c.enumLiterals[constant]; ok {
				if out.JSONValue == nil {
					out.JSONValue = map[string]string{}
				}
				out.JSONValue[constant] = v
			}
		}
	}
	return out
}

// object maps a DTO class: its polymorphic subtypes, then its own
// properties and those of its superclasses and super-interfaces.
func (m *dtoMapper) object(name, path string, seen []string) (*v2Type, error) {
	out := &v2Type{kind: kindObject, fields: map[string]*v2Type{}}
	c, err := m.src.class(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	if st, ok := findAnnotation(c.annotations, annJSONSubTypes); ok {
		if err := m.subtypes(c, st, out, path, seen); err != nil {
			return nil, err
		}
	}

	visited := map[string]bool{}
	if err := m.properties(name, out, path, seen, visited); err != nil {
		return nil, err
	}
	if len(out.fields) == 0 {
		return nil, fmt.Errorf("%s: %s declares no properties", path, name)
	}
	return out, nil
}

// subtypes folds every @JsonSubTypes branch into out and records which
// properties each branch carries, keyed by the discriminator's path.
func (m *dtoMapper) subtypes(c *javaClass, st annotation, out *v2Type, path string, seen []string) error {
	ti, ok := findAnnotation(c.annotations, annJSONTypeInfo)
	if !ok {
		return fmt.Errorf("%s: %s lists subtypes without @JsonTypeInfo", path, c.name)
	}
	prop := ti.str("property")
	if prop == "" {
		return fmt.Errorf("%s: %s names no discriminator property", path, c.name)
	}
	if use := ti.str("use"); !strings.HasSuffix(use, ".NAME") {
		return fmt.Errorf("%s: %s identifies subtypes by %q; only names are understood", path, c.name, use)
	}
	values, _ := st.vals["value"].([]any)
	if len(values) == 0 {
		return fmt.Errorf("%s: %s lists no subtypes", path, c.name)
	}
	discriminator := joinPath(path, prop)
	byTag := map[string][]string{}
	var tags []string
	for _, v := range values {
		sub, ok := v.(annotation)
		if !ok {
			return fmt.Errorf("%s: malformed @JsonSubTypes on %s", path, c.name)
		}
		subClass := strings.TrimSuffix(strings.TrimPrefix(sub.str("value"), "L"), ";")
		subNames := sub.strs("names")
		if tag := sub.str("name"); tag != "" {
			subNames = append([]string{tag}, subNames...)
		}
		if len(subNames) == 0 {
			return fmt.Errorf("%s: subtype %s of %s has no name", path, subClass, c.name)
		}
		if slices.Contains(seen, subClass) {
			return fmt.Errorf("%s: %s contains itself", path, subClass)
		}
		branch, err := m.object(subClass, path, append(slices.Clone(seen), subClass))
		if err != nil {
			return err
		}
		var props []string
		for _, k := range slices.Sorted(maps.Keys(branch.fields)) {
			if path == "" && slices.Contains(envelopeJSONKeys, k) {
				continue
			}
			props = append(props, joinPath(path, k))
		}
		for _, tag := range subNames {
			tags = append(tags, tag)
			byTag[tag] = props
		}
		if err := out.merge(branch, path); err != nil {
			return err
		}
	}
	// Jackson writes the discriminator itself; a branch need not declare it.
	if _, ok := out.fields[prop]; !ok {
		out.fields[prop] = &v2Type{kind: kindString}
	} else if out.fields[prop].kind != kindString {
		return fmt.Errorf("%s: discriminator is %s", discriminator, out.fields[prop].kind)
	}
	m.addEnum(discriminator, enumCandidates{SubtypeNames: tags})
	if existing, ok := m.branches[discriminator]; ok {
		maps.Copy(existing, byTag)
	} else {
		m.branches[discriminator] = byTag
	}
	return nil
}

// properties adds name's own properties to out, then walks its superclass
// and super-interfaces. A property already present wins: a subclass's
// declaration shadows the one it inherits.
func (m *dtoMapper) properties(name string, out *v2Type, path string, seen []string, visited map[string]bool) error {
	if name == "" || name == "java/lang/Object" || name == "java/lang/Record" || name == "java/lang/Enum" || visited[name] {
		return nil
	}
	visited[name] = true
	c, err := m.src.class(name)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if typ, ok := unmodelled(c.annotations); ok {
		return fmt.Errorf("%s: %s carries %s, which this reader does not model", path, name, typ)
	}
	naming, err := namingStrategy(c)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var ignored []string
	if a, ok := findAnnotation(c.annotations, annJSONIgnoreAll); ok {
		ignored = a.strs("value")
	}

	add := func(wire, typ string, anns, elemAnns []annotation) error {
		if slices.Contains(ignored, wire) {
			return nil
		}
		if _, dup := out.fields[wire]; dup {
			return nil
		}
		if typ, ok := unmodelled(append(slices.Clone(anns), elemAnns...)); ok {
			return fmt.Errorf("%s: %s.%s carries %s, which this reader does not model", path, name, wire, typ)
		}
		if !jsonNameRe.MatchString(wire) {
			return fmt.Errorf("%s: %s has unsafe wire name %q", path, name, wire)
		}
		t, err := m.typeOf(typ, anns, elemAnns, joinPath(path, wire), seen)
		if err != nil {
			return err
		}
		out.fields[wire] = t
		if a, ok := findAnnotation(anns, annJSONProperty); ok && isReadOnlyAccess(a.str("access")) {
			m.readOnly[joinPath(path, wire)] = true
		}
		return nil
	}

	for _, f := range c.fields {
		if f.static || f.synthetic {
			continue
		}
		anns := slices.Clone(f.annotations)
		elemAnns := slices.Clone(f.elemAnnotations)
		// A getter's annotations describe the same property.
		for _, mt := range c.methods {
			if len(mt.params) == 0 && (mt.name == f.name || strings.EqualFold(mt.name, "get"+f.name) || strings.EqualFold(mt.name, "is"+f.name)) {
				anns = append(anns, mt.annotations...)
				elemAnns = append(elemAnns, mt.elemAnnotations...)
			}
		}
		if hasAnnotation(anns, annJSONIgnore) {
			continue
		}
		wire := ""
		if a, ok := findAnnotation(anns, annJSONProperty); ok {
			wire = a.str("value")
		}
		if wire == "" {
			wire = naming(f.name)
		}
		if err := add(wire, f.typ, anns, elemAnns); err != nil {
			return err
		}
	}

	// Accessor-only properties: an Immutables-style interface or abstract
	// class declares none as fields, only zero-argument accessors carrying
	// @JsonProperty.
	for _, mt := range c.methods {
		if mt.static || mt.synthetic || len(mt.params) > 0 || mt.typ == "V" {
			continue
		}
		if hasAnnotation(mt.annotations, annJSONIgnore) {
			continue
		}
		a, ok := findAnnotation(mt.annotations, annJSONProperty)
		if !ok {
			continue
		}
		wire := a.str("value")
		if wire == "" {
			wire = naming(beanProperty(mt.name, mt.typ))
		}
		if err := add(wire, mt.typ, mt.annotations, mt.elemAnnotations); err != nil {
			return err
		}
	}

	if err := m.properties(c.super, out, path, seen, visited); err != nil {
		return err
	}
	for _, iface := range c.interfaces {
		if err := m.properties(iface, out, path, seen, visited); err != nil {
			return err
		}
	}
	return nil
}

// beanProperty is the property an accessor names: getFoo and, for a
// boolean, isFoo name foo; an Immutables-style accessor is named for its
// property already.
func beanProperty(method, typ string) string {
	for _, prefix := range []string{"get", "is"} {
		rest, ok := strings.CutPrefix(method, prefix)
		if !ok || rest == "" || rest[0] < 'A' || rest[0] > 'Z' || (prefix == "is" && typ != "Z") {
			continue
		}
		return strings.ToLower(rest[:1]) + rest[1:]
	}
	return method
}

// namingStrategy returns how a class turns a Java property name into a wire
// name when no @JsonProperty gives one.
func namingStrategy(c *javaClass) (func(string) string, error) {
	a, ok := findAnnotation(c.annotations, annJSONNaming)
	if !ok {
		return func(s string) string { return s }, nil
	}
	strategy := a.str("value")
	if strings.HasSuffix(strategy, "$SnakeCaseStrategy;") {
		return jacksonSnakeCase, nil
	}
	return nil, fmt.Errorf("%s uses naming strategy %s, which this reader does not implement", c.name, strategy)
}

// jacksonSnakeCase is Jackson's SnakeCaseStrategy: an underscore before an
// upper-case letter that does not follow another, so "ipV6Address" becomes
// "ip_v6_address" and "macURL" becomes "mac_url". One leading underscore is
// dropped.
func jacksonSnakeCase(in string) string {
	var b strings.Builder
	prevUpper := false
	for i, r := range in {
		if i == 0 && r == '_' {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			if !prevUpper && b.Len() > 0 && !strings.HasSuffix(b.String(), "_") {
				b.WriteByte('_')
			}
			b.WriteRune(r + ('a' - 'A'))
			prevUpper = true
			continue
		}
		prevUpper = false
		b.WriteRune(r)
	}
	return b.String()
}

// v2Definition is one resource read from the classes.
type v2Definition struct {
	fields   *v2Type
	enums    map[string]*enumCandidates
	branches map[string]map[string][]string
	readOnly []string
}

// declaredReadOnlySuffix names the side file listing the wire paths a v2
// object's classes declare read-only.
const declaredReadOnlySuffix = ".read-only.json"

// isReadOnlyAccess reports whether a @JsonProperty access element is
// JsonProperty.Access.READ_ONLY, which the class file stores as the enum's
// type descriptor and constant name.
func isReadOnlyAccess(access string) bool {
	return strings.HasSuffix(access, "$Access;.READ_ONLY")
}

// readV2Definition maps the DTOs a route's controller methods name. The
// write DTOs go first, so a property both declare keeps the write side's
// constraint. The generator adds the envelope keys itself, so they are
// dropped here.
func readV2Definition(src classSource, routes []route, res v2Resource) (*v2Definition, error) {
	write, read, err := routeDTOs(res.Route, routes)
	if err != nil {
		return nil, err
	}
	m := newDTOMapper(src)
	def := &v2Type{kind: kindObject, fields: map[string]*v2Type{}}
	for _, dto := range append(write, read...) {
		t, err := m.object(dto, "", []string{dto})
		if err != nil {
			return nil, fmt.Errorf("DTO %s: %w", dto, err)
		}
		if err := def.merge(t, ""); err != nil {
			return nil, fmt.Errorf("DTO %s: %w", dto, err)
		}
	}
	for _, k := range envelopeJSONKeys {
		delete(def.fields, k)
		delete(m.enums, k)
		delete(m.readOnly, k)
	}
	if len(def.fields) == 0 {
		return nil, errors.New("the DTOs carry nothing beyond the envelope")
	}
	return &v2Definition{fields: def, enums: m.enums, branches: m.branches, readOnly: slices.Sorted(maps.Keys(m.readOnly))}, nil
}

// extractV2Definitions writes the definitions of the routed resources into
// fieldsDir, with their facts under v2FactsDir.
func extractV2Definitions(zr *zip.Reader, fieldsDir string, resources []v2Resource) error {
	if len(resources) == 0 {
		return nil
	}
	jar := newJarClasses(zr)
	classes, err := jar.routeClasses()
	if err != nil {
		return err
	}
	var routes []route
	for _, c := range classes {
		rs, err := classRoutes(c)
		if err != nil {
			return err
		}
		routes = append(routes, rs...)
	}
	if len(routes) == 0 {
		return errors.New("the definitions jar declares no controller routes")
	}

	factsDir := filepath.Join(fieldsDir, v2FactsDir)
	if err := os.MkdirAll(factsDir, 0o755); err != nil {
		return err
	}
	for _, res := range resources {
		docPath := filepath.Join(fieldsDir, res.Document+".json")
		if _, err := os.Stat(docPath); err == nil {
			return fmt.Errorf("v2 resource %s: the controller already ships %s.json", res.Document, res.Document)
		}
		def, err := readV2Definition(jar, routes, res)
		if err != nil {
			return fmt.Errorf("v2 resource %s (%s): %w", res.Document, res.Route, err)
		}
		if err := writeJSONFile(docPath, def.fields.render()); err != nil {
			return err
		}
		if len(def.enums) > 0 {
			if err := writeJSONFile(filepath.Join(factsDir, res.Document+enumCandidatesSuffix), def.enums); err != nil {
				return err
			}
		}
		if len(def.branches) > 0 {
			if err := writeJSONFile(filepath.Join(factsDir, res.Document+".branches.json"), def.branches); err != nil {
				return err
			}
		}
		if len(def.readOnly) > 0 {
			if err := writeJSONFile(filepath.Join(factsDir, res.Document+declaredReadOnlySuffix), def.readOnly); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeJSONFile(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}
