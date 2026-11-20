package main

import (
	"os"
	"path/filepath"
)

// Set by the development launcher, including bundles opened from Finder.
var nativeDevelopment string

func defaultNativePaths() (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	if nativeDevelopment != "1" {
		return filepath.Join(home, ".hearth-native"), filepath.Join(home, "hearth-native", "work"), nil
	}
	data := filepath.Join(home, ".hearth-native-dev")
	work := filepath.Join(home, "hearth-native-dev", "work")
	return data, work, nil
}
