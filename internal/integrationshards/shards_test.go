// Package integrationshards checks the integration workflow's shard split.
package integrationshards

import (
	"fmt"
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
	for _, id := range wf.waves() {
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

// maxLegsPerWave caps how many legs run at once. Each leg holds one of the
// CI runners' shared Docker builders for one to two and a half hours.
const maxLegsPerWave = 3

// workflow is the part of integration.yaml the guards read.
type workflow struct {
	Jobs map[string]struct {
		Needs    yaml.Node `yaml:"needs"`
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

// waves returns the IDs of the jobs that carry matrix legs, sorted.
func (wf workflow) waves() []string {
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

// TestIntegrationWaves keeps the waves the workflow runs its legs in whole:
// wave1, wave2, ... each of at most maxLegsPerWave legs, each after the one
// before it, and all of them needed by the Integration job, so a leg in a
// wave it does not wait for cannot pass the required check unseen.
func TestIntegrationWaves(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	wf := readWorkflow(t, root)
	waves := wf.waves()
	if len(waves) == 0 {
		t.Fatal("found no matrix legs in integration.yaml")
	}
	names := map[string]string{}
	for i, id := range waves {
		if want := fmt.Sprintf("wave%d", i+1); id != want {
			t.Errorf("matrix job %s, want %s: waves are wave1, wave2, ... in order", id, want)
			continue
		}
		legs := wf.Jobs[id].Strategy.Matrix.Include
		if len(legs) > maxLegsPerWave {
			t.Errorf("%s has %d legs, more than the %d that may run at once", id, len(legs), maxLegsPerWave)
		}
		for _, l := range legs {
			if other, ok := names[l.Name]; ok {
				t.Errorf("leg %q is in both %s and %s", l.Name, other, id)
			}
			names[l.Name] = id
		}
		var want []string
		if i > 0 {
			want = []string{waves[i-1]}
		}
		if got := wf.needs(t, id); !slices.Equal(got, want) {
			t.Errorf("%s needs %v, want %v", id, got, want)
		}
	}
	if _, ok := wf.Jobs["integration"]; !ok {
		t.Fatal("integration.yaml has no integration job")
	}
	got := wf.needs(t, "integration")
	slices.Sort(got)
	if !slices.Equal(got, waves) {
		t.Errorf("the integration job needs %v, want every wave %v", got, waves)
	}
}
