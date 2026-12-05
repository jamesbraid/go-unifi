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
	raw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "integration.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs struct {
			Suite struct {
				Strategy struct {
					Matrix struct {
						Include []struct {
							Harness   string `yaml:"harness"`
							UnifiRun  string `yaml:"unifi_run"`
							UnifiSkip string `yaml:"unifi_skip"`
						} `yaml:"include"`
					} `yaml:"matrix"`
				} `yaml:"strategy"`
			} `yaml:"suite"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	type leg struct{ run, skip *regexp.Regexp }
	shards := map[string][]leg{}
	for _, l := range wf.Jobs.Suite.Strategy.Matrix.Include {
		if l.UnifiRun == "" {
			t.Fatalf("matrix leg for harness %q has no unifi_run", l.Harness)
		}
		sel := leg{run: regexp.MustCompile(l.UnifiRun)}
		if l.UnifiSkip != "" {
			sel.skip = regexp.MustCompile(l.UnifiSkip)
		}
		shards[l.Harness] = append(shards[l.Harness], sel)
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
