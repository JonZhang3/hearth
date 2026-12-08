//go:build !darwin || !cgo

package main

import "errors"

type unavailableSimulatorDecoder struct{}

func newSimulatorDecoder(func(*simulatorFrame), func()) simulatorVideoDecoder {
	return unavailableSimulatorDecoder{}
}

func (unavailableSimulatorDecoder) Decode([]byte, simulatorVideoSource) error {
	return errors.New("Simulator video decoding is unavailable")
}

func (unavailableSimulatorDecoder) Close() {}
