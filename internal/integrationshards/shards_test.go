// Package integrationshards checks the integration workflow's shard split.
package integrationshards

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestShardsCoverEveryIntegrationTestOnce fails when a unifi integration test
// matches no shard of a harness, or more than one. The UniFi OS lanes split
// the package by -run pattern, so without this a new or renamed test could
// fall out of every lane in silence, or run twice.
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
							Harness  string `yaml:"harness"`
							UnifiRun string `yaml:"unifi_run"`
						} `yaml:"include"`
					} `yaml:"matrix"`
				} `yaml:"strategy"`
			} `yaml:"suite"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	shards := map[string][]*regexp.Regexp{}
	for _, leg := range wf.Jobs.Suite.Strategy.Matrix.Include {
		if leg.UnifiRun == "" {
			t.Fatalf("matrix leg for harness %q has no unifi_run", leg.Harness)
		}
		shards[leg.Harness] = append(shards[leg.Harness], regexp.MustCompile(leg.UnifiRun))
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

	for harness, patterns := range shards {
		for _, name := range tests {
			n := 0
			for _, p := range patterns {
				if p.MatchString(name) {
					n++
				}
			}
			if n != 1 {
				t.Errorf("%s matches %d of harness %s's %d shard patterns, want exactly 1", name, n, harness, len(patterns))
			}
		}
	}
	t.Logf("%d unifi integration tests, each in exactly one shard of %d harnesses", len(tests), len(shards))
}
