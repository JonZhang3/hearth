package platform

// HostConstraints describes OS throttling, independently of battery power.
// SpeedLimit is the advertised CPU percentage, with 100 meaning unconstrained.
type HostConstraints struct {
	ThermalState string
	SpeedLimit   int
}
