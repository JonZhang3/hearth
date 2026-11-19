//go:build !darwin || !arm64

package browser

func available() bool { return false }

func start(string) (Engine, error) { return nil, ErrUnavailable }
