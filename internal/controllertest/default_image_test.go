package controllertest

import (
	"os"
	"strings"
	"testing"
)

// TestDefaultImageMatchesTheCapturedVersion ties the local-run default to the
// controller the schemas were captured from.
//
// The two drifted: the constant sat at 10.4.57-sim while schemas/VERSION moved
// to 10.6.101, so a bare local run started a controller two releases behind
// the SDK under test. CI derives its tag from the marker and was unaffected,
// which is why nothing caught it -- and why the existing check could not: it
// compares imageFromEnv() to defaultImage, so it holds whatever the constant
// says.
//
// This matters most for the field probe. A verdict of STRIPPED or PERSISTED is
// a statement about one controller generation, and measuring it against the
// wrong one attributes the answer to a release that never produced it.
func TestDefaultImageMatchesTheCapturedVersion(t *testing.T) {
	version := classicVersion(t)

	want := "ghcr.io/jamesbraid/unifi-network:" + version + "-sim@sha256:"
	if !strings.HasPrefix(defaultImage, want) {
		t.Errorf("defaultImage = %q, want %q\n\n"+
			"schemas/VERSION is %s, so a bare local run must start that controller. "+
			"CI derives its tag from the marker and will not notice the difference; "+
			"a local measurement attributed to the wrong generation is the failure "+
			"this guards.", defaultImage, want, version)
	}
}

// classicVersion is the release the simulation harnesses boot: the floor when
// there is one, since Network 11 ships no standalone or simulation build and
// the floor is the newest release they can run, and the captured version
// otherwise.
func classicVersion(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../schemas/FLOOR_VERSION")
	if err == nil {
		return strings.TrimSpace(string(raw))
	}
	if !os.IsNotExist(err) {
		t.Fatalf("read the floor version: %v", err)
	}
	return capturedVersion(t)
}

// capturedVersion reads schemas/VERSION, the controller build the schemas were
// captured from. Both harness defaults have to boot it, so both the pin check
// here and the UOS boot assertion read it from the marker rather than from a
// constant that can be forgotten.
func capturedVersion(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../schemas/VERSION")
	if err != nil {
		t.Fatalf("read the captured version: %v", err)
	}
	version := strings.TrimSpace(string(raw))
	if version == "" {
		t.Fatal("schemas/VERSION is empty; this check would pass against anything")
	}
	return version
}
