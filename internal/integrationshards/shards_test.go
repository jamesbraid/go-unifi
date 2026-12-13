// Package integrationshards checks the integration workflow's shard split.
package integrationshards

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// laneRestricted lists the integration tests that run on only some harnesses,
// by name pattern, with the harnesses they run on. On every other harness the
// guard wants no leg to select them. Every test not listed here must be
// selected by exactly one leg of every harness.
var laneRestricted = []struct {
	pattern   *regexp.Regexp
	harnesses []string
	reason    string
}{
	{
		pattern:   regexp.MustCompile(`^TestIntegrationApplicability`),
		harnesses: []string{"network", "uos-seeded"},
		reason: "the uos harness records into the same floor artifact as network, " +
			"so a sweep there would only repeat network's measurement",
	},
}

// TestShardsCoverEveryIntegrationTestOnce fails when a unifi integration test
// is selected by no leg of a harness, or by more than one. A leg selects a
// test when its unifi_run matches the name and its unifi_skip, if any, does
// not. The UniFi OS lanes split the package by pattern, so without this a new
// or renamed test could fall out of every lane in silence, or run twice. A
// test in laneRestricted is wanted once on its own harnesses and never on the
// others.
func TestShardsCoverEveryIntegrationTestOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("lists the integration tests by building them")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	wf := readWorkflow(t, root)
	type leg struct{ run, skip *regexp.Regexp }
	shards := map[string][]leg{}
	for _, id := range wf.legJobs() {
		for _, l := range wf.Jobs[id].Strategy.Matrix.Include {
			if l.UnifiRun == "" {
				t.Fatalf("%s leg %q has no unifi_run", id, l.Name)
			}
			sel := leg{run: regexp.MustCompile(l.UnifiRun)}
			if l.UnifiSkip != "" {
				sel.skip = regexp.MustCompile(l.UnifiSkip)
			}
			shards[l.Harness] = append(shards[l.Harness], sel)
		}
	}
	if len(shards) == 0 {
		t.Fatal("found no matrix legs in integration.yaml")
	}

	cmd := exec.Command("go", "test", "-tags", "integration", "-list", "^TestIntegration", "./unifi/")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test -list: %v\n%s", err, out)
	}
	var tests []string
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "TestIntegration") {
			tests = append(tests, line)
		}
	}
	if len(tests) == 0 {
		t.Fatalf("go test -list found no integration tests:\n%s", out)
	}

	// A restriction that names an unknown harness, or matches no test, is
	// stale, and would quietly widen what the guard lets through.
	for _, r := range laneRestricted {
		for _, h := range r.harnesses {
			if _, ok := shards[h]; !ok {
				t.Errorf("laneRestricted %s names harness %q, which has no matrix leg", r.pattern, h)
			}
		}
		if !slices.ContainsFunc(tests, r.pattern.MatchString) {
			t.Errorf("laneRestricted %s matches no integration test", r.pattern)
		}
	}

	for harness, legs := range shards {
		for _, name := range tests {
			n := 0
			for _, l := range legs {
				if l.run.MatchString(name) && (l.skip == nil || !l.skip.MatchString(name)) {
					n++
				}
			}
			want, why := 1, ""
			for _, r := range laneRestricted {
				if r.pattern.MatchString(name) && !slices.Contains(r.harnesses, harness) {
					want, why = 0, " (runs only on "+strings.Join(r.harnesses, ", ")+": "+r.reason+")"
				}
			}
			if n != want {
				t.Errorf("%s is selected by %d of harness %s's %d legs, want %d%s", name, n, harness, len(legs), want, why)
			}
		}
	}
	t.Logf("%d unifi integration tests, each in exactly one leg of each of the %d harnesses it runs on", len(tests), len(shards))
}

// maxLanes caps how many legs run at once. Each leg holds one of the CI
// runners' shared Docker builders for one to two and a half hours.
const maxLanes = 3

// workflow is the part of integration.yaml the guards read.
type workflow struct {
	Jobs map[string]struct {
		Needs    yaml.Node `yaml:"needs"`
		If       string    `yaml:"if"`
		RunsOn   string    `yaml:"runs-on"`
		Strategy struct {
			Matrix struct {
				Include []struct {
					Name      string `yaml:"name"`
					Harness   string `yaml:"harness"`
					UnifiRun  string `yaml:"unifi_run"`
					UnifiSkip string `yaml:"unifi_skip"`
				} `yaml:"include"`
			} `yaml:"matrix"`
		} `yaml:"strategy"`
	} `yaml:"jobs"`
}

func readWorkflow(t *testing.T, root string) workflow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "integration.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf workflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	return wf
}

// legJobs returns the IDs of the jobs that carry matrix legs, sorted.
func (wf workflow) legJobs() []string {
	var ids []string
	for id, j := range wf.Jobs {
		if len(j.Strategy.Matrix.Include) > 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// needs returns a job's needs, which YAML allows as a string or a list.
func (wf workflow) needs(t *testing.T, id string) []string {
	t.Helper()
	n := wf.Jobs[id].Needs
	switch n.Kind {
	case 0:
		return nil
	case yaml.ScalarNode:
		return []string{n.Value}
	}
	var out []string
	if err := n.Decode(&out); err != nil {
		t.Fatalf("%s needs: %v", id, err)
	}
	return out
}

// TestIntegrationLanes keeps the lanes the workflow runs its legs in whole.
// A lane is a chain of jobs of one leg each, every job after the first
// needing the one before it, so at most maxLanes legs run at once. A job that
// needs nothing starts a lane, so a job that lost its needs shows up as one
// lane too many. A follower must run after a red leg too (!cancelled()), and
// the Integration job must need every leg and run whatever they did, so no
// leg can pass the required check unseen.
func TestIntegrationLanes(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	wf := readWorkflow(t, root)
	legs := wf.legJobs()
	if len(legs) == 0 {
		t.Fatal("found no matrix legs in integration.yaml")
	}
	var heads []string
	followers := map[string][]string{}
	for _, id := range legs {
		if n := len(wf.Jobs[id].Strategy.Matrix.Include); n != 1 {
			t.Errorf("%s has %d legs, want 1: a lane runs one leg at a time", id, n)
		}
		needs := wf.needs(t, id)
		if len(needs) == 0 {
			heads = append(heads, id)
			continue
		}
		if len(needs) > 1 {
			t.Errorf("%s needs %v, so it is in more than one lane", id, needs)
		}
		for _, n := range needs {
			if !slices.Contains(legs, n) {
				t.Errorf("%s needs %s, which carries no leg", id, n)
			}
			followers[n] = append(followers[n], id)
		}
		if !runsAfterFailure(wf.Jobs[id].If, "!cancelled()") {
			t.Errorf("%s has if %q, want ${{ !cancelled() && ... }}, so a red %s does not skip the rest of its lane",
				id, wf.Jobs[id].If, strings.Join(needs, ", "))
		}
	}
	if len(heads) > maxLanes {
		t.Errorf("%d lanes start at %v, more than the %d legs that may run at once: "+
			"a job that needs nothing starts a lane, so check each needs the one before it", len(heads), heads, maxLanes)
	}
	lane := map[string]string{}
	for _, head := range heads {
		for todo := []string{head}; len(todo) > 0; {
			id := todo[0]
			todo = todo[1:]
			if _, seen := lane[id]; seen {
				// Already reported: a job with several needs, or a cycle.
				continue
			}
			lane[id] = head
			if next := followers[id]; len(next) > 1 {
				t.Errorf("%v all need %s, so the lane from %s splits and runs them side by side", next, id, head)
			}
			todo = append(todo, followers[id]...)
		}
	}
	for _, id := range legs {
		if _, ok := lane[id]; !ok {
			t.Errorf("%s is in no lane: following its needs back reaches no job that needs nothing", id)
		}
	}
	if _, ok := wf.Jobs["integration"]; !ok {
		t.Fatal("integration.yaml has no integration job")
	}
	got := wf.needs(t, "integration")
	slices.Sort(got)
	if !slices.Equal(got, legs) {
		t.Errorf("the integration job needs %v, want every leg %v", got, legs)
	}
	if !runsAfterFailure(wf.Jobs["integration"].If, "always()") {
		t.Errorf("the integration job has if %q, want ${{ always() && ... }}, so it reports when a leg fails",
			wf.Jobs["integration"].If)
	}
}

// runsAfterFailure reports whether a job's if lets it run after a job it
// needs failed: the expression must open with the status function given,
// alone or ANDed with the rest. GitHub and the self-hosted CI both start
// such a job when a job it needs failed; on the self-hosted CI that was
// measured for ${{ !cancelled() && ... }}. Without a status function both add an implicit
// success(), which skips the job instead, and a success() or failure() call
// in the rest would do the same. The ${{ }} wrapper is required because YAML
// reads a plain scalar that starts with ! as a tag.
func runsAfterFailure(cond, status string) bool {
	cond = strings.TrimSpace(cond)
	inner, ok := strings.CutPrefix(cond, "${{")
	if !ok {
		return false
	}
	inner, ok = strings.CutSuffix(inner, "}}")
	if !ok {
		return false
	}
	inner = strings.TrimSpace(inner)
	rest, ok := strings.CutPrefix(inner, status)
	if !ok {
		return false
	}
	rest = strings.TrimSpace(rest)
	if rest != "" && !strings.HasPrefix(rest, "&&") {
		return false
	}
	return !strings.Contains(rest, "success()") && !strings.Contains(rest, "failure()")
}

// dockerRunner is the runs-on every leg uses. The self-hosted CI serves its
// ubuntu-* labels from runners without Docker, and sets the repository
// variable CI_DOCKER_RUNNER to a label its Docker builders carry. GitHub has
// no such variable, so there the leg runs on ubuntu-24.04.
const dockerRunner = "${{ vars.CI_DOCKER_RUNNER || 'ubuntu-24.04' }}"

// TestIntegrationLegsRunOnDockerRunners fails when a leg's runs-on is not
// dockerRunner. A leg on a plain ubuntu-* label lands on a runner without
// Docker on the self-hosted CI, where every test dies at harness setup with
// "rootless Docker not found".
func TestIntegrationLegsRunOnDockerRunners(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	wf := readWorkflow(t, root)
	legs := wf.legJobs()
	if len(legs) == 0 {
		t.Fatal("found no matrix legs in integration.yaml")
	}
	for _, id := range legs {
		if got := wf.Jobs[id].RunsOn; got != dockerRunner {
			t.Errorf("%s runs on %q, want %q", id, got, dockerRunner)
		}
	}
}
