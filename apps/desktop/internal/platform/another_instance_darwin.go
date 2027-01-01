package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// RunAnotherInstance starts this program once more, beside this process, and
// returns when the new one has ended. Launch Services starts the app bundle:
// a child of this process would end with it.
func RunAnotherInstance(arguments []string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if !strings.HasSuffix(bundle, ".app") {
		return exec.Command(executable, arguments...).Run()
	}
	return exec.Command("/usr/bin/open", append([]string{"-n", "-W", bundle, "--args"}, arguments...)...).Run()
}
