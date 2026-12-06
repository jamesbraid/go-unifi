// Command rederive-applicability redraws the fields of the behaviour
// artifacts that are derived from recorded outcomes (applies_when and
// validated_on, see behavior.Rederive), for both the captured release and
// the floor. Run it after the derivation changes, so the artifacts follow
// the new rule without a live sweep. The recorded outcomes are not touched.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
)

func main() {
	root := flag.String("root", ".", "Repository root")
	flag.Parse()

	for _, rel := range []string{behavior.Path, behavior.FloorPath} {
		a, ok, err := behavior.LoadAt(*root, rel)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if !ok {
			continue
		}
		for name, w := range a.Writes {
			a.Writes[name] = behavior.Rederive(w)
		}
		if err := behavior.WriteAt(*root, rel, a); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
