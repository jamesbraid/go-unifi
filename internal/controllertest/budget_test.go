package controllertest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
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
	checked := 0
	eachTestFunc(t, func(rel string, fn *ast.FuncDecl) {
		problems, _ := checkBudgets(fn)
		for _, problem := range problems {
			t.Errorf("%s: %s: %s", rel, fn.Name.Name, problem)
		}
		checked++
	})
	if checked == 0 {
		t.Fatal("found no test functions to check")
	}
}

// binaryTimeouts names, per package directory, the integration workflow
// value that sets that package's go test -timeout.
var binaryTimeouts = map[string]*regexp.Regexp{
	"internal/controllertest": regexp.MustCompile(`OTHER_TIMEOUT: (\S+)`),
	"cmd/fields":              regexp.MustCompile(`OTHER_TIMEOUT: (\S+)`),
	"unifi":                   regexp.MustCompile(`unifi_timeout: (\S+)`),
}

// binaryMargin is how far a package's -timeout must clear the longest
// single test budget in it, so a test that uses its whole budget still
// reports its own failure instead of the binary's timeout panic.
const binaryMargin = 5 * time.Minute

// TestBinaryTimeoutsHoldTheirTests applies the same rule one level up: a
// package's go test -timeout in the integration workflow must hold the
// longest single test budget in that package, taken on UniFi OS where boots
// are longest, and 1.5x the total its tests measured on each leg. A
// -timeout too short for either kills a test with a panic that names no
// failure, and takes the rest of the package with it.
func TestBinaryTimeoutsHoldTheirTests(t *testing.T) {
	longest := map[string]time.Duration{}
	which := map[string]string{}
	eachTestFunc(t, func(rel string, fn *ast.FuncDecl) {
		_, d := checkBudgets(fn)
		dir := filepath.ToSlash(filepath.Dir(rel))
		if d > longest[dir] {
			longest[dir], which[dir] = d, fn.Name.Name
		}
	})
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "integration.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for dir, re := range binaryTimeouts {
		matches := re.FindAllStringSubmatch(string(raw), -1)
		if len(matches) == 0 {
			t.Errorf("integration.yaml sets no -timeout for %s (looked for %s)", dir, re)
			continue
		}
		for _, m := range matches {
			limit, err := time.ParseDuration(m[1])
			if err != nil {
				t.Errorf("%s -timeout %q: %v", dir, m[1], err)
				continue
			}
			if limit < longest[dir]+binaryMargin {
				t.Errorf("%s runs under -timeout %v, but %s alone may take %v; the -timeout must be at least %v",
					dir, limit, which[dir], longest[dir], longest[dir]+binaryMargin)
			}
		}
	}

	// A package's -timeout must also hold everything the leg runs in it,
	// not just its longest test: UniFi Network's unifi tests once took 169m
	// together under a 150m -timeout.
	otherTimeout, err := time.ParseDuration(binaryTimeouts["cmd/fields"].FindStringSubmatch(string(raw))[1])
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			Strategy struct {
				Matrix struct {
					Include []integrationLeg `yaml:"include"`
				} `yaml:"matrix"`
			} `yaml:"strategy"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	legs := 0
	for _, job := range wf.Jobs {
		for _, leg := range job.Strategy.Matrix.Include {
			legs++
			for _, problem := range leg.limitProblems(otherTimeout) {
				t.Errorf("leg %q: %s", leg.Name, problem)
			}
		}
	}
	if legs == 0 {
		t.Fatal("integration.yaml has no matrix legs")
	}
}

// jobLimit is the longest the self-hosted CI lets a job run.
const jobLimit = 180

// jobSetupMinutes is what a leg spends outside go test: checkout, Go and
// the herder.
const jobSetupMinutes = 15

// integrationLeg is one matrix leg's limits and the measurements they are
// derived from.
type integrationLeg struct {
	Name                 string `yaml:"name"`
	UnifiTimeout         string `yaml:"unifi_timeout"`
	MeasuredMinutes      int    `yaml:"measured_minutes"`
	WithOther            bool   `yaml:"with_other"`
	OtherMeasuredMinutes int    `yaml:"other_measured_minutes"`
	JobMinutes           int    `yaml:"job_minutes"`
}

// headroom is 1.5x a measured time in whole minutes, rounded up.
func headroom(minutes int) int { return (minutes*3 + 1) / 2 }

// limitProblems checks a leg's limits against its measured times: each
// -timeout at least 1.5x what its package measured on the leg, and the job
// long enough for both packages and setup but within what a job may run.
func (l integrationLeg) limitProblems(otherTimeout time.Duration) []string {
	var problems []string
	if l.MeasuredMinutes <= 0 {
		return []string{"has no measured_minutes, so its unifi_timeout is derived from nothing"}
	}
	timeout, err := time.ParseDuration(l.UnifiTimeout)
	if err != nil {
		return []string{fmt.Sprintf("unifi_timeout %q: %v", l.UnifiTimeout, err)}
	}
	if timeout < time.Duration(headroom(l.MeasuredMinutes))*time.Minute {
		problems = append(problems, fmt.Sprintf("unifi_timeout %v is under 1.5x the %dm its unifi tests measured (%dm)",
			timeout, l.MeasuredMinutes, headroom(l.MeasuredMinutes)))
	}
	need := int(timeout/time.Minute) + jobSetupMinutes
	if l.WithOther {
		if l.OtherMeasuredMinutes <= 0 {
			problems = append(problems, "runs internal/controllertest and cmd/fields but has no other_measured_minutes")
		} else if otherTimeout < time.Duration(headroom(l.OtherMeasuredMinutes))*time.Minute {
			problems = append(problems, fmt.Sprintf("OTHER_TIMEOUT %v is under 1.5x the %dm the other packages measured (%dm)",
				otherTimeout, l.OtherMeasuredMinutes, headroom(l.OtherMeasuredMinutes)))
		}
		need += headroom(l.OtherMeasuredMinutes)
	}
	if need > jobLimit {
		problems = append(problems, fmt.Sprintf("needs a %dm job but a job may run %dm; split the leg", need, jobLimit))
	} else if l.JobMinutes < need {
		problems = append(problems, fmt.Sprintf("job_minutes %d is under the %dm its timeouts and setup need", l.JobMinutes, need))
	}
	if l.JobMinutes > jobLimit {
		problems = append(problems, fmt.Sprintf("job_minutes %d is over the %dm a job may run", l.JobMinutes, jobLimit))
	}
	return problems
}

func TestLegLimitProblems(t *testing.T) {
	ok := integrationLeg{UnifiTimeout: "125m", MeasuredMinutes: 83, WithOther: true, OtherMeasuredMinutes: 16, JobMinutes: 164}
	if p := ok.limitProblems(90 * time.Minute); len(p) != 0 {
		t.Errorf("a leg sized by the rule: %v", p)
	}
	for name, tc := range map[string]struct {
		leg  integrationLeg
		want string
	}{
		"timeout under the measured total": {
			integrationLeg{UnifiTimeout: "150m", MeasuredMinutes: 169, JobMinutes: 180},
			"under 1.5x the 169m",
		},
		"too long for one job": {
			integrationLeg{UnifiTimeout: "255m", MeasuredMinutes: 169, JobMinutes: 180},
			"split the leg",
		},
		"job shorter than its timeouts": {
			integrationLeg{UnifiTimeout: "125m", MeasuredMinutes: 83, WithOther: true, OtherMeasuredMinutes: 16, JobMinutes: 140},
			"job_minutes 140 is under the 164m",
		},
		"nothing measured": {
			integrationLeg{UnifiTimeout: "105m", JobMinutes: 120},
			"no measured_minutes",
		},
		"other packages unmeasured": {
			integrationLeg{UnifiTimeout: "105m", MeasuredMinutes: 10, WithOther: true, JobMinutes: 120},
			"no other_measured_minutes",
		},
	} {
		got := strings.Join(tc.leg.limitProblems(90*time.Minute), "; ")
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: got %q, want it to mention %q", name, got, tc.want)
		}
	}
}

// eachTestFunc calls fn for every non-exempt function in the module's test
// files, with the file's module-relative path.
func eachTestFunc(t *testing.T, fn func(rel string, decl *ast.FuncDecl)) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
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
			d, ok := decl.(*ast.FuncDecl)
			if !ok || d.Body == nil {
				continue
			}
			if _, ok := budgetExempt[d.Name.Name]; ok {
				continue
			}
			fn(rel, d)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// checkBudgets returns what is wrong with one function's contexts, and the
// longest context it builds, taking HarnessBoot() as the UniFi OS boot.
func checkBudgets(fn *ast.FuncDecl) ([]string, time.Duration) {
	locals := map[string]ast.Expr{}   // name := expr, for durations held in a variable
	timeouts := map[string]ast.Expr{} // ctx name -> its context.WithTimeout duration
	var problems []string
	startsDevices := false
	var work []time.Duration
	var longest time.Duration
	total := func(d time.Duration) {
		if d > longest {
			longest = d
		}
	}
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
				total(UOSBoot + d)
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
			boot := StandaloneBoot
			if want != "StandaloneBoot" {
				boot = UOSBoot
			}
			total(boot + d)
		}
	}

	if startsDevices {
		for _, d := range work {
			if d < deviceBoot() {
				problems = append(problems, "starts devices with "+d.String()+" of work budget, under the herder's "+deviceBoot().String()+" startup wait")
			}
		}
	}
	return problems, longest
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
