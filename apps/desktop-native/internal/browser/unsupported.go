//go:build !darwin || !arm64

package browser

func start(string) (Engine, error) { return nil, ErrUnavailable }
