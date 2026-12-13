package main

// The controller's web UI is a webpack bundle shipped beside the jar. Its
// network form builds the networkconf body it sends, and for many fields
// spells out when it sends them: x_wireguard_private_key only when
// vpn_type is the WireGuard client and the setup mode is manual. That is
// the controller's own statement of which network type a field belongs to,
// and nothing else says it. It is read here as a positive fact only: a
// field the UI sends for a type belongs to it, and one it never sends
// proves nothing, since the API takes fields the UI does not use.
//
// The bundle is minified, so nothing is matched by name. Each webpack
// module is indexed on its own: the modules it requires by id, the names it
// exports, and the string enums it defines. An enum reference resolves
// through that chain to its string, and a reference the chain cannot
// settle, or a name bound twice in one module, resolves to nothing. A
// condition compares the form's state, whose names are the UI's own, so a
// form name is mapped to the wire key the same object writes it to. A
// condition with any part that does not resolve is left out, never
// guessed.

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/js"
)

// uiModule is one webpack module: what it imports, exports and defines.
type uiModule struct {
	// imports maps a local name to the module id it was required from.
	imports map[string]string
	// exports maps an export name to the local name it returns.
	exports map[string]string
	// enums maps a local name to the string constants it defines.
	enums map[string]map[string]string
	// ambiguous holds local names bound more than once, which nothing may
	// resolve through.
	ambiguous map[string]bool
	// objects are the object literals the module builds, for the
	// serialiser scan.
	objects []*js.ObjectExpr
}

// uiBundle is every module of a bundle by id. A module id defined twice is
// ambiguous and dropped.
type uiBundle struct {
	modules map[string]*uiModule
	// signature holds each module's name-independent shape. Webpack copies a
	// module into every chunk that needs it, minifying each copy's local
	// names afresh, so an id seen again with the same exports, enum values
	// and imports is the same module, and one that differs is ambiguous.
	signature map[string]string
	dupes     map[string]bool
}

func newUIBundle() *uiBundle {
	return &uiBundle{modules: map[string]*uiModule{}, signature: map[string]string{}, dupes: map[string]bool{}}
}

// addFile parses one bundle file and indexes the webpack modules in it: the
// properties of an object literal whose key is a number and whose value is a
// function of (module, exports, require).
func (b *uiBundle) addFile(src []byte) error {
	ast, err := js.Parse(parse.NewInputBytes(src), js.Options{})
	if err != nil {
		return err
	}
	js.Walk(moduleFinder{b}, ast)
	return nil
}

type moduleFinder struct{ b *uiBundle }

func (f moduleFinder) Enter(n js.INode) js.IVisitor {
	o, ok := n.(*js.ObjectExpr)
	if !ok {
		return f
	}
	for i := range o.List {
		p := &o.List[i]
		m, ok := p.Value.(*js.MethodDecl)
		if !ok || p.Name != nil {
			continue
		}
		id := string(m.Name.Literal.Data)
		if _, err := strconv.Atoi(id); err != nil || len(m.Params.List) < 3 {
			continue
		}
		mod := indexModule(m)
		sig := mod.signature()
		if prev, dup := f.b.signature[id]; dup {
			if prev != sig {
				f.b.dupes[id] = true
			}
			continue
		}
		f.b.signature[id] = sig
		f.b.modules[id] = mod
	}
	return f
}
func (moduleFinder) Exit(js.INode) {}

// signature is the module's shape with its local names left out: each
// export's enum constants, and the module ids it imports.
func (m *uiModule) signature() string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(m.exports)) {
		fmt.Fprintf(&b, "export %s %v\n", name, m.enums[m.exports[name]])
	}
	imports := slices.Sorted(maps.Values(m.imports))
	fmt.Fprintf(&b, "imports %v\n", slices.Compact(imports))
	return b.String()
}

func paramName(b js.BindingElement) string {
	if v, ok := b.Binding.(*js.Var); ok {
		return string(v.Data)
	}
	return ""
}

func indexModule(m *js.MethodDecl) *uiModule {
	mod := &uiModule{
		imports: map[string]string{}, exports: map[string]string{},
		enums: map[string]map[string]string{}, ambiguous: map[string]bool{},
	}
	require := paramName(m.Params.List[2])
	bind := func(name string) bool {
		if _, ok := mod.imports[name]; ok {
			mod.ambiguous[name] = true
			return false
		}
		if _, ok := mod.enums[name]; ok {
			mod.ambiguous[name] = true
			return false
		}
		return true
	}
	js.Walk(&moduleIndexer{mod: mod, require: require, bind: bind}, &m.Body)
	return mod
}

type moduleIndexer struct {
	mod     *uiModule
	require string
	bind    func(string) bool
}

func (x *moduleIndexer) Enter(n js.INode) js.IVisitor {
	switch v := n.(type) {
	case *js.ObjectExpr:
		x.mod.objects = append(x.mod.objects, v)
	case *js.BindingElement:
		// name = require(<id>) or name = {CONST: "value", ...}
		name, ok := v.Binding.(*js.Var)
		if !ok || v.Default == nil {
			break
		}
		x.bindValue(string(name.Data), v.Default)
	case *js.BinaryExpr:
		if v.Op == js.EqToken {
			if name, ok := v.X.(*js.Var); ok {
				x.bindValue(string(name.Data), v.Y)
			}
		}
	case *js.CallExpr:
		x.call(v)
	}
	return x
}
func (*moduleIndexer) Exit(js.INode) {}

func (x *moduleIndexer) bindValue(name string, e js.IExpr) {
	switch val := e.(type) {
	case *js.CallExpr:
		if callee, ok := val.X.(*js.Var); ok && string(callee.Data) == x.require && len(val.Args.List) == 1 {
			if lit, ok := val.Args.List[0].Value.(*js.LiteralExpr); ok && lit.TokenType == js.IntegerToken {
				if x.bind(name) {
					x.mod.imports[name] = string(lit.Data)
				}
			}
		}
	case *js.ObjectExpr:
		consts := map[string]string{}
		for i := range val.List {
			p := &val.List[i]
			k := propKey(p)
			lit, ok := p.Value.(*js.LiteralExpr)
			if k == "" || !isConstName(k) || !ok || lit.TokenType != js.StringToken {
				return
			}
			consts[k] = unquote(lit.Data)
		}
		if len(consts) > 0 && x.bind(name) {
			x.mod.enums[name] = consts
		}
	}
}

// call recognises the two module-level calls that matter:
// require.d(exports, {Name: () => local}) and the TypeScript enum IIFE
// function(e){e.A="a",...}(local || (local = {})).
func (x *moduleIndexer) call(c *js.CallExpr) {
	if d, ok := c.X.(*js.DotExpr); ok {
		if req, ok := d.X.(*js.Var); ok && string(req.Data) == x.require && dotName(d.Y) == "d" && len(c.Args.List) == 2 {
			if o, ok := c.Args.List[1].Value.(*js.ObjectExpr); ok {
				for i := range o.List {
					p := &o.List[i]
					if local := arrowReturnsVar(p.Value); propKey(p) != "" && local != "" {
						x.mod.exports[propKey(p)] = local
					}
				}
			}
		}
		return
	}
	fn := funcOf(c.X)
	if fn == nil || len(fn.Params.List) != 1 || len(c.Args.List) != 1 {
		return
	}
	local := enumTarget(c.Args.List[0].Value)
	param := paramName(fn.Params.List[0])
	if local == "" || param == "" {
		return
	}
	consts := map[string]string{}
	js.Walk(&enumAssigns{param: param, out: consts}, &fn.Body)
	if len(consts) > 0 && x.bind(local) {
		x.mod.enums[local] = consts
	}
}

func funcOf(e js.IExpr) *js.FuncDecl {
	switch v := e.(type) {
	case *js.FuncDecl:
		return v
	case *js.GroupExpr:
		return funcOf(v.X)
	}
	return nil
}

// enumTarget reads `local || (local = {})`.
func enumTarget(e js.IExpr) string {
	if g, ok := e.(*js.GroupExpr); ok {
		return enumTarget(g.X)
	}
	b, ok := e.(*js.BinaryExpr)
	if !ok || b.Op != js.OrToken {
		return ""
	}
	if v, ok := b.X.(*js.Var); ok {
		return string(v.Data)
	}
	return ""
}

type enumAssigns struct {
	param string
	out   map[string]string
}

func (a *enumAssigns) Enter(n js.INode) js.IVisitor {
	b, ok := n.(*js.BinaryExpr)
	if !ok || b.Op != js.EqToken {
		return a
	}
	target := b.X
	if idx, ok := target.(*js.IndexExpr); ok {
		target = idx.Y // e[e.NAME = "value"] = "NAME"
	}
	d, ok := target.(*js.DotExpr)
	if !ok {
		return a
	}
	if obj, ok := d.X.(*js.Var); !ok || string(obj.Data) != a.param {
		return a
	}
	if lit, ok := b.Y.(*js.LiteralExpr); ok && lit.TokenType == js.StringToken && isConstName(dotName(d.Y)) {
		a.out[dotName(d.Y)] = unquote(lit.Data)
	}
	return a
}
func (*enumAssigns) Exit(js.INode) {}

func arrowReturnsVar(e js.IExpr) string {
	a, ok := e.(*js.ArrowFunc)
	if !ok || len(a.Body.List) != 1 {
		return ""
	}
	var v js.IExpr
	switch s := a.Body.List[0].(type) {
	case *js.ReturnStmt:
		v = s.Value
	case *js.ExprStmt:
		v = s.Value
	}
	if name, ok := v.(*js.Var); ok {
		return string(name.Data)
	}
	return ""
}

func propKey(p *js.Property) string {
	if p.Name == nil || p.Name.IsComputed() {
		return ""
	}
	return unquote(p.Name.Literal.Data)
}

func dotName(e js.IExpr) string {
	switch v := e.(type) {
	case js.LiteralExpr:
		return string(v.Data)
	case *js.LiteralExpr:
		return string(v.Data)
	case *js.Var:
		return string(v.Data)
	}
	return ""
}

func unquote(b []byte) string {
	s := string(b)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') {
		if u, err := strconv.Unquote(`"` + strings.ReplaceAll(s[1:len(s)-1], `"`, `\"`) + `"`); err == nil {
			return u
		}
		return s[1 : len(s)-1]
	}
	return s
}

func isConstName(s string) bool {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return false
	}
	for _, r := range s {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// resolve returns the string an expression denotes inside module mod: a
// string literal, local.CONST for an enum the module defines, or
// imp.Export.CONST for one it imports. ok is false whenever any link is
// missing or ambiguous.
func (b *uiBundle) resolve(mod *uiModule, e js.IExpr) (string, bool) {
	switch v := e.(type) {
	case *js.LiteralExpr:
		if v.TokenType == js.StringToken {
			return unquote(v.Data), true
		}
	case *js.DotExpr:
		constant := dotName(v.Y)
		if !isConstName(constant) {
			return "", false
		}
		switch inner := v.X.(type) {
		case *js.Var:
			if mod.ambiguous[string(inner.Data)] {
				return "", false
			}
			if consts, ok := mod.enums[string(inner.Data)]; ok {
				s, ok := consts[constant]
				return s, ok
			}
		case *js.DotExpr:
			imp, ok := inner.X.(*js.Var)
			if !ok || mod.ambiguous[string(imp.Data)] {
				return "", false
			}
			id, ok := mod.imports[string(imp.Data)]
			if !ok || b.dupes[id] {
				return "", false
			}
			target, ok := b.modules[id]
			if !ok {
				return "", false
			}
			local, ok := target.exports[dotName(inner.Y)]
			if !ok || target.ambiguous[local] {
				return "", false
			}
			consts, ok := target.enums[local]
			if !ok {
				return "", false
			}
			s, ok := consts[constant]
			return s, ok
		}
	}
	return "", false
}

// sendsWhen scans every serialiser for the wire fields in wire: an object
// literal that writes at least minKeys of them, discriminator among them.
// A property whose value is sent only under a condition contributes the
// condition, as wire key = wire value pairs. A condition whose form fields
// do not map to wire keys of the same literal, or whose values do not
// resolve, is dropped.
func (b *uiBundle) sendsWhen(wire map[string]bool, discriminators []string, minKeys int) map[string][]map[string]string {
	out := map[string][]map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(b.modules)) {
		if b.dupes[id] {
			continue
		}
		mod := b.modules[id]
		for _, o := range mod.objects {
			keys := 0
			hasDisc := false
			for i := range o.List {
				k := propKey(&o.List[i])
				if wire[k] {
					keys++
				}
				if slices.Contains(discriminators, k) {
					hasDisc = true
				}
			}
			if keys < minKeys || !hasDisc {
				continue
			}
			formToWire := formFieldMap(o)
			for i := range o.List {
				p := &o.List[i]
				k := propKey(p)
				if !wire[k] {
					continue
				}
				cond := sentOnlyWhen(p.Value)
				if cond == nil {
					continue
				}
				for _, conj := range disjuncts(cond) {
					pairs, ok := b.pairs(mod, conj, formToWire, wire)
					if !ok || len(pairs) == 0 {
						continue
					}
					if !slices.ContainsFunc(out[k], func(m map[string]string) bool { return maps.Equal(m, pairs) }) {
						out[k] = append(out[k], pairs)
					}
				}
			}
		}
	}
	return out
}

// formFieldMap maps form-state names to the wire key the literal writes them
// to: a property whose value, or a conditional branch of it, is X.name.
// A form name written to two wire keys is left out.
func formFieldMap(o *js.ObjectExpr) map[string]string {
	m := map[string]string{}
	bad := map[string]bool{}
	for i := range o.List {
		p := &o.List[i]
		k := propKey(p)
		if k == "" {
			continue
		}
		for _, v := range valueBranches(p.Value) {
			d, ok := v.(*js.DotExpr)
			if !ok {
				continue
			}
			if _, ok := d.X.(*js.Var); !ok {
				continue
			}
			name := dotName(d.Y)
			if prev, seen := m[name]; seen && prev != k {
				bad[name] = true
			}
			m[name] = k
		}
	}
	for n := range bad {
		delete(m, n)
	}
	return m
}

func valueBranches(e js.IExpr) []js.IExpr {
	switch v := e.(type) {
	case *js.CondExpr:
		return append(valueBranches(v.X), valueBranches(v.Y)...)
	case *js.BinaryExpr:
		if v.Op == js.AndToken {
			return valueBranches(v.Y)
		}
		if v.Op == js.NullishToken || v.Op == js.OrToken {
			return append(valueBranches(v.X), valueBranches(v.Y)...)
		}
	case *js.GroupExpr:
		return valueBranches(v.X)
	}
	return []js.IExpr{e}
}

// sentOnlyWhen returns the condition under which a property's value is sent:
// `c ? v : undefined` or `c && v`. Anything else, including a conditional
// whose other branch sends a value, is unconditional for this purpose.
func sentOnlyWhen(e js.IExpr) js.IExpr {
	switch v := e.(type) {
	case *js.CondExpr:
		if isUndefined(v.Y) {
			return v.Cond
		}
	case *js.BinaryExpr:
		if v.Op == js.AndToken {
			return v.X
		}
	case *js.GroupExpr:
		return sentOnlyWhen(v.X)
	}
	return nil
}

func isUndefined(e js.IExpr) bool {
	switch v := e.(type) {
	case *js.UnaryExpr:
		return v.Op == js.VoidToken
	case *js.Var:
		return string(v.Data) == "undefined"
	case *js.GroupExpr:
		return isUndefined(v.X)
	}
	return false
}

// disjuncts splits a condition on its top-level ||.
func disjuncts(e js.IExpr) []js.IExpr {
	if g, ok := e.(*js.GroupExpr); ok {
		return disjuncts(g.X)
	}
	if b, ok := e.(*js.BinaryExpr); ok && b.Op == js.OrToken {
		return append(disjuncts(b.X), disjuncts(b.Y)...)
	}
	return []js.IExpr{e}
}

// pairs reads a conjunction of X.form === value comparisons. ok is false for
// anything else in it.
func (b *uiBundle) pairs(mod *uiModule, e js.IExpr, formToWire map[string]string, wire map[string]bool) (map[string]string, bool) {
	out := map[string]string{}
	var walk func(js.IExpr) bool
	walk = func(e js.IExpr) bool {
		switch v := e.(type) {
		case *js.GroupExpr:
			return walk(v.X)
		case *js.BinaryExpr:
			switch v.Op {
			case js.AndToken:
				return walk(v.X) && walk(v.Y)
			case js.EqEqEqToken, js.EqEqToken:
				form, val := v.X, v.Y
				if _, ok := form.(*js.DotExpr); !ok || isMemberOfVar(val) && !isMemberOfVar(form) {
					form, val = v.Y, v.X
				}
				d, ok := form.(*js.DotExpr)
				if !ok {
					return false
				}
				if _, ok := d.X.(*js.Var); !ok {
					return false
				}
				key, ok := formToWire[dotName(d.Y)]
				if !ok || !wire[key] {
					return false
				}
				s, ok := b.resolve(mod, val)
				if !ok {
					return false
				}
				if prev, seen := out[key]; seen && prev != s {
					return false
				}
				out[key] = s
				return true
			}
		}
		return false
	}
	if !walk(e) {
		return nil, false
	}
	return out, true
}

func isMemberOfVar(e js.IExpr) bool {
	d, ok := e.(*js.DotExpr)
	if !ok {
		return false
	}
	_, ok = d.X.(*js.Var)
	return ok && !isConstName(dotName(d.Y))
}

// uiFactsDir is the extracted-fields subdirectory for facts read from the
// controller's UI bundle.
const uiFactsDir = "ui"

// uiSendsWhenSuffix names the side file of one document's UI conditions.
const uiSendsWhenSuffix = ".sends-when.json"

// uiSendsWhenDocuments are the documents whose serialisers are read, each
// with the wire keys whose presence marks a literal as one of its
// serialisers. Only networkconf is read: its purpose and vpn_type are what
// the provider has no other evidence for.
var uiSendsWhenDocuments = map[string][]string{
	"NetworkConf": {"purpose", "vpn_type"},
}

// extractUISendsWhen reads the UI bundle in uiDir and writes, for each
// document in uiSendsWhenDocuments, the conditions under which the UI sends
// each of its fields: fieldsDir/ui/<Document>.sends-when.json. The field set
// is the document's own definition in fieldsDir, so each release is read
// against its own fields.
func extractUISendsWhen(uiDir, fieldsDir string) error {
	files, err := filepath.Glob(filepath.Join(uiDir, "*.js"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no UI bundle files in %s", uiDir)
	}
	slices.Sort(files)
	b := newUIBundle()
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if err := b.addFile(src); err != nil {
			return fmt.Errorf("parse UI file %s: %w", filepath.Base(f), err)
		}
	}
	outDir := filepath.Join(fieldsDir, uiFactsDir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	for _, doc := range slices.Sorted(maps.Keys(uiSendsWhenDocuments)) {
		raw, err := os.ReadFile(filepath.Join(fieldsDir, doc+".json"))
		if err != nil {
			return err
		}
		var def map[string]any
		if err := json.Unmarshal(raw, &def); err != nil {
			return fmt.Errorf("parse %s.json: %w", doc, err)
		}
		wire := map[string]bool{}
		for k := range def {
			wire[k] = true
		}
		got := b.sendsWhen(wire, uiSendsWhenDocuments[doc], uiSerialiserMinKeys)
		for _, conds := range got {
			slices.SortFunc(conds, func(a, b map[string]string) int {
				return strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
			})
		}
		if err := writeJSONFile(filepath.Join(outDir, doc+uiSendsWhenSuffix), got); err != nil {
			return err
		}
	}
	return nil
}

// uiSerialiserMinKeys is how many of a document's wire fields an object
// literal must write, beside a discriminator, to count as one of its
// serialisers rather than an unrelated object that shares a key name.
const uiSerialiserMinKeys = 3

// loadUISendsWhen reads every UI side file under fieldsDir, keyed by the Go
// type the document generates. A release whose capture wrote none has
// none, which is not an error.
func loadUISendsWhen(fieldsDir string) (map[string]map[string][]map[string]string, error) {
	dir := filepath.Join(fieldsDir, uiFactsDir)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]map[string][]map[string]string{}
	for _, e := range entries {
		doc, ok := strings.CutSuffix(e.Name(), uiSendsWhenSuffix)
		if !ok || e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var byField map[string][]map[string]string
		if err := json.Unmarshal(raw, &byField); err != nil {
			return nil, fmt.Errorf("parse %s: %w", e.Name(), err)
		}
		out[cleanName(doc, fileReps)] = byField
	}
	return out, nil
}
