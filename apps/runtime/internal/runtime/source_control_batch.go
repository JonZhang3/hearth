package runtime

import (
	"errors"
	"runtime"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// runSourcePathBatches leaves headroom for the Windows command line limit and
// the Unix argv and environment limits. Keep the full mutation under one lock.
func runSourcePathBatches(dir string, args, paths []string, run func([]string) error) error {
	const budget = 30_000
	argSize := func(arg string) int {
		if runtime.GOOS == "windows" {
			// UTF-8 bytes bound UTF-16 code units. Allow for quotes, a separator,
			// and the maximum expansion of quotes and backslashes.
			return 2*len(arg) + 3
		}
		return len(arg) + 1 + 8 // NUL terminator and argv pointer.
	}
	// Reserve space for the executable path resolved by os/exec.
	fixed := 1024 + argSize("-C") + argSize(dir) + argSize("--literal-pathspecs")
	for _, arg := range args {
		fixed += argSize(arg)
	}
	for len(paths) > 0 {
		size, count := fixed, 0
		for count < len(paths) {
			size += argSize(paths[count])
			if size > budget {
				break
			}
			count++
		}
		if count == 0 {
			return errors.New("A Git change path exceeds the command argument budget")
		}
		if err := run(slices.Concat(args, paths[:count])); err != nil {
			return err
		}
		paths = paths[count:]
	}
	return nil
}

type sourceChangeProgress struct {
	completed bool
}

func (p *sourceChangeProgress) record(err error) error {
	if err == nil {
		p.completed = true
	} else if p.completed {
		return &c.RuntimeError{Code: "GIT_CHANGE_PARTIAL", Message: "Some changes were applied before Git stopped. Review the remaining changes before retrying."}
	}
	return err
}
