package providers

import "os"

func providerExecutableAccess(path string) error { _, err := os.Stat(path); return err }
