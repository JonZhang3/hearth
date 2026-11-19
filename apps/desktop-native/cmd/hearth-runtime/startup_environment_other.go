//go:build !darwin && !linux

package main

import "context"

func resolveStartupPath(context.Context, string) {}
