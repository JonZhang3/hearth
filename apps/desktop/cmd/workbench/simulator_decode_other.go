//go:build !darwin || !cgo

package main

import (
	"errors"
	n "github.com/egoist/mygo/ui"
)

type unavailableSimulatorDecoder struct{}

func newSimulatorDecoder(func(*n.YUVImage), func()) simulatorVideoDecoder {
	return unavailableSimulatorDecoder{}
}

func (unavailableSimulatorDecoder) Decode([]byte) error {
	return errors.New("Simulator video decoding is unavailable")
}

func (unavailableSimulatorDecoder) Close() {}
