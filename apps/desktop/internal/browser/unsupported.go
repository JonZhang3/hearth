//go:build !darwin && !(windows && (amd64 || arm64)) && !(linux && (amd64 || arm64))

package browser

func available() bool { return false }

func preload() (bool, error) { return false, nil }

func start(string, Language) (Engine, error) { return nil, ErrUnavailable }
