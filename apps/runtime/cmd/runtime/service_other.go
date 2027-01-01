//go:build !linux

package main

import "errors"

func serviceCommand([]string) error {
	return errors.New("Hearth can be installed as a service on Linux only. Here, use the setting of the desktop app or: hearth serve")
}

func serviceInstalled() bool { return false }
func serviceActive() bool    { return false }
func serviceStop() error     { return nil }
func serviceState() string   { return "not available on this system" }
func serviceLogs(bool) error { return nil }
