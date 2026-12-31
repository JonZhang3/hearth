//go:build !darwin

package processes

// BeginFootprintSweep reports that this platform uses its regular memory metric.
func BeginFootprintSweep() func(Sample) *float64 { return nil }
