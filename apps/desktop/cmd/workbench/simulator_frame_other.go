//go:build !darwin || !cgo

package main

import "context"

func loadSimulatorScreenMasks(context.Context, string, bool) []*simulatorScreenMask { return nil }
