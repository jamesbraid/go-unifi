package controllertest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHarnessBootHoldsTheStartupWait pins each harness's boot budget above
// the health-check wait its container is started with, so the budget a test
// context is built from is never shorter than the wait it contains.
func TestHarnessBootHoldsTheStartupWait(t *testing.T) {
	for harness, startup := range map[string]time.Duration{
		"":           standaloneStartup,
		"uos":        uosStartup,
		"uos-seeded": uosStartup,
		"UOS-Seeded": uosStartup,
	} {
		t.Setenv("UNIFI_TEST_HARNESS", harness)
		if got := HarnessBoot(); got < startup+imagePullAllowance {
			t.Errorf("UNIFI_TEST_HARNESS=%q: boot budget %v holds less than the %v startup wait and the %v pull", harness, got, startup, imagePullAllowance)
		}
	}
}

// bootBudgets names the budget each boot function must find in the context
// it is given.
var bootBudgets = map[string]string{
	"Start":           "StandaloneBoot",
	"StartUOS":        "UOSBoot",
	"StartUOSSeeded":  "UOSBoot",
	"StartForHarness": "HarnessBoot()",
}

// budgetExempt lists tests that call a boot function without booting.
var budgetExempt = map[string]string{
	"TestIntegrationStartDevicesNilForURLTarget": "UNIFI_TEST_URL points Start at a stub server, so nothing boots",
}

// TestHarnessContextsHoldTheirBoots reads every test in the module and fails
// on a context too short for the boots inside it. A test that boots a
// controller itself must build its context as that controller's boot budget
// plus its work; one that uses MutatingHarness or PrivateMutatingHarness
// passes only its work, and the harness adds the boot. Either way, a test
// that starts devices needs a work budget of at least the herder's startup
// wait, which runs after the controller is up.
func TestHarnessContextsHoldTheirBoots(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if _, ok := budgetExempt[fn.Name.Name]; ok {
				continue
			}
			for _, problem := range checkBudgets(fn) {
				t.Errorf("%s: %s: %s", rel, fn.Name.Name, problem)
			}
			checked++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("found no test functions to check")
	}
}

// checkBudgets returns what is wrong with one function's contexts.
func checkBudgets(fn *ast.FuncDecl) []string {
	locals := map[string]ast.Expr{}   // name := expr, for durations held in a variable
	timeouts := map[string]ast.Expr{} // ctx name -> its context.WithTimeout duration
	var problems []string
	startsDevices := false
	var work []time.Duration
	type boot struct{ fn, ctx string }
	var boots []boot

	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if len(n.Rhs) != 1 {
				return true
			}
			if call, ok := n.Rhs[0].(*ast.CallExpr); ok && calleeName(call) == "context.WithTimeout" && len(call.Args) == 2 {
				if id, ok := n.Lhs[0].(*ast.Ident); ok {
					timeouts[id.Name] = call.Args[1]
				}
				return true
			}
			if len(n.Lhs) == 1 && n.Tok == token.DEFINE {
				if id, ok := n.Lhs[0].(*ast.Ident); ok {
					locals[id.Name] = n.Rhs[0]
				}
			}
		case *ast.CallExpr:
			name := calleeName(n)
			if i := strings.LastIndex(name, "."); i >= 0 && strings.HasPrefix(name, "controllertest.") {
				name = name[i+1:]
			}
			switch name {
			case "MutatingHarness", "PrivateMutatingHarness":
				if len(n.Args) != 2 {
					return true
				}
				d, err := evalDuration(n.Args[1], locals)
				if err != "" {
					problems = append(problems, name+" work budget: "+err)
					return true
				}
				work = append(work, d)
			case "StartDevices", "AdoptGateway":
				startsDevices = true
			default:
				if _, ok := bootBudgets[name]; ok && len(n.Args) == 2 {
					id, ok := n.Args[0].(*ast.Ident)
					if !ok {
						problems = append(problems, name+" is given a context that is not a local variable")
						return true
					}
					boots = append(boots, boot{name, id.Name})
				}
			}
		}
		return true
	})

	for _, b := range boots {
		expr, ok := timeouts[b.ctx]
		if !ok {
			problems = append(problems, b.fn+" boots under "+b.ctx+", which no context.WithTimeout in this function sets")
			continue
		}
		terms := addends(expr)
		want := bootBudgets[b.fn]
		rest, found := []ast.Expr{}, false
		for _, term := range terms {
			if !found && strings.TrimPrefix(exprString(term), "controllertest.") == want {
				found = true
				continue
			}
			rest = append(rest, term)
		}
		if !found {
			problems = append(problems, b.fn+" boots under a context of "+exprString(expr)+", which does not add "+want)
			continue
		}
		var d time.Duration
		for _, term := range rest {
			v, err := evalDuration(term, locals)
			if err != "" {
				problems = append(problems, b.fn+" work budget: "+err)
				d = -1
				break
			}
			d += v
		}
		if d >= 0 {
			work = append(work, d)
		}
	}

	if startsDevices {
		for _, d := range work {
			if d < deviceBoot() {
				problems = append(problems, "starts devices with "+d.String()+" of work budget, under the herder's "+deviceBoot().String()+" startup wait")
			}
		}
	}
	return problems
}

// addends flattens a + b + c into its terms.
func addends(e ast.Expr) []ast.Expr {
	if p, ok := e.(*ast.ParenExpr); ok {
		return addends(p.X)
	}
	if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
		return append(addends(b.X), addends(b.Y)...)
	}
	return []ast.Expr{e}
}

// evalDuration evaluates the duration shapes the tests use: integer
// literals, time units, the exported boot budgets, products and sums of
// those, and locals assigned from them.
func evalDuration(e ast.Expr, locals map[string]ast.Expr) (time.Duration, string) {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return evalDuration(e.X, locals)
	case *ast.BasicLit:
		if e.Kind == token.INT {
			if v, err := strconv.ParseInt(e.Value, 0, 64); err == nil {
				return time.Duration(v), ""
			}
		}
	case *ast.BinaryExpr:
		x, err := evalDuration(e.X, locals)
		if err != "" {
			return 0, err
		}
		y, err := evalDuration(e.Y, locals)
		if err != "" {
			return 0, err
		}
		switch e.Op {
		case token.MUL:
			// One side is always a bare count (10*time.Minute), held as a
			// Duration of that many nanoseconds, so the product is right.
			return time.Duration(int64(x) * int64(y)), ""
		case token.ADD:
			return x + y, ""
		}
	case *ast.Ident:
		if v, ok := map[string]time.Duration{"StandaloneBoot": StandaloneBoot, "UOSBoot": UOSBoot}[e.Name]; ok {
			return v, ""
		}
		if rhs, ok := locals[e.Name]; ok {
			delete(locals, e.Name) // a self-referential local cannot loop
			return evalDuration(rhs, locals)
		}
	case *ast.SelectorExpr:
		if v, ok := map[string]time.Duration{
			"time.Millisecond": time.Millisecond, "time.Second": time.Second, "time.Minute": time.Minute, "time.Hour": time.Hour,
			"controllertest.StandaloneBoot": StandaloneBoot, "controllertest.UOSBoot": UOSBoot,
		}[exprString(e)]; ok {
			return v, ""
		}
	}
	return 0, "cannot evaluate " + exprString(e) + "; use a constant duration so this check can read it"
}

// calleeName is pkg.Func or Func for a call.
func calleeName(c *ast.CallExpr) string { return exprString(c.Fun) }

// exprString renders the identifier, selector and call shapes the checks
// compare by name.
func exprString(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return exprString(e.X) + "." + e.Sel.Name
	case *ast.CallExpr:
		return exprString(e.Fun) + "()"
	case *ast.BasicLit:
		return e.Value
	case *ast.ParenExpr:
		return "(" + exprString(e.X) + ")"
	case *ast.BinaryExpr:
		return exprString(e.X) + e.Op.String() + exprString(e.Y)
	}
	return "?"
}
