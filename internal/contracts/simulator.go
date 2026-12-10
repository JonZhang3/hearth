package contracts

// SimulatorDevice identifies an available local iOS Simulator instance.
type SimulatorDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	OSVersion string `json:"osVersion"`
	State     string `json:"state"`
	TypeID    string `json:"deviceTypeId,omitempty"`
	Profile   string `json:"profile,omitempty"`
	// LastUsedAt is when the device last ran, from any app, as RFC 3339.
	LastUsedAt string `json:"lastUsedAt,omitempty"`
}

// SimulatorEnvironmentStatus describes the availability of the local Simulator toolchain.
type SimulatorEnvironmentStatus string

const (
	SimulatorEnvironmentReady       SimulatorEnvironmentStatus = "ready"
	SimulatorEnvironmentNoRuntime   SimulatorEnvironmentStatus = "no-runtime"
	SimulatorEnvironmentNoDevices   SimulatorEnvironmentStatus = "no-devices"
	SimulatorEnvironmentUnavailable SimulatorEnvironmentStatus = "unavailable"
	SimulatorEnvironmentCheckFailed SimulatorEnvironmentStatus = "check-failed"
)

// SimulatorEnvironment reports the status and recovery apps for the active Xcode.
type SimulatorEnvironment struct {
	Status        SimulatorEnvironmentStatus `json:"status"`
	XcodePath     string                     `json:"xcodePath,omitempty"`
	SimulatorPath string                     `json:"simulatorPath,omitempty"`
}

// SimulatorInput describes a local device operation. Paths are chosen by
// the desktop, but for a screenshot or recording it saves where Simulator
// does.
type SimulatorInput struct {
	FPS         int     `json:"fps,omitempty"`
	StreamScale float64 `json:"streamScale,omitempty"`
	Device      string  `json:"device"`
	Action      string  `json:"action"`
	// Value is the operation's text: for simulator.screenshot and a
	// simulator.record start, the device name its file is named after. A
	// screenshot goes to Path, which the desktop chooses, or with Action
	// "default" where Simulator saves its own screenshots; a recording
	// started without a Path goes there too. Their results' Value is the
	// file saved, for a recording as it stops.
	Value string `json:"value,omitempty"`
	// Display is the screen a screenshot or recording captures, by its
	// unique ID, for a device of more than one display; empty for one. A
	// simulator.record of Action "display" turns the owner's recording to
	// it, as a foldable opens or closes: the video joins both screens.
	Display  string             `json:"display,omitempty"`
	Path     string             `json:"path,omitempty"`
	Owner    string             `json:"owner,omitempty"`
	Width    float64            `json:"width,omitempty"`
	Height   float64            `json:"height,omitempty"`
	Gesture  string             `json:"gesture,omitempty"`
	Contacts []SimulatorContact `json:"contacts,omitempty"`
}

// SimulatorContact identifies one finger for the duration of a gesture.
type SimulatorContact struct {
	ID int     `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
}

// SimulatorTouchResult reports native HID progress at gesture boundaries.
type SimulatorTouchResult struct {
	Gesture     string `json:"gesture,omitempty"`
	Status      string `json:"status"`
	Phase       string `json:"phase,omitempty"`
	Code        string `json:"code,omitempty"`
	Message     string `json:"message,omitempty"`
	MaxContacts int    `json:"maxContacts,omitempty"`
}

// SimulatorResult carries control-plane results. Preview bytes use a separate socket.
type SimulatorResult struct {
	Environment       *SimulatorEnvironment `json:"environment,omitempty"`
	Devices           []SimulatorDevice     `json:"devices,omitempty"`
	Value             string                `json:"value,omitempty"`
	Helper            bool                  `json:"helper,omitempty"`
	Width             float64               `json:"width,omitempty"`
	Height            float64               `json:"height,omitempty"`
	Scale             float64               `json:"scale,omitempty"`
	Transitioning     bool                  `json:"transitioning,omitempty"`
	DisplayID         string                `json:"displayId,omitempty"`
	DisplayGeneration uint64                `json:"displayGeneration,omitempty"`
	// DisplayObservedAt is the helper's monotonic uptime in microseconds.
	DisplayObservedAt  uint64 `json:"displayObservedAt,omitempty"`
	TextPasteNeedsMenu bool   `json:"textPasteNeedsMenu,omitempty"`
	QuarterTurns       *int   `json:"quarterTurns,omitempty"`
	// DeviceQuarterTurns is the physical device's clockwise rotation, which an
	// application that does not support it leaves behind QuarterTurns.
	DeviceQuarterTurns *int `json:"deviceQuarterTurns,omitempty"`
}
