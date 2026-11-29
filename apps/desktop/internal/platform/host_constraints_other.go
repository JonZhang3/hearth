//go:build (!darwin && !windows) || (darwin && !cgo)

package platform

// WatchHostConstraints reports unknown where no platform observer is available.
// It must never infer CPU throttling from the battery's charging state.
func WatchHostConstraints(changed func(HostConstraints)) func() {
	changed(HostConstraints{ThermalState: "unknown", SpeedLimit: 100})
	return func() {}
}
