package contracts

// SimulatorH264AUD closes a complete Annex B picture in the preview stream.
const SimulatorH264AUD = "\x00\x00\x00\x01\x09\xf0"

// SimulatorDevice identifies an available local iOS Simulator instance.
type SimulatorDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	OSVersion string `json:"osVersion"`
	State     string `json:"state"`
	TypeID    string `json:"deviceTypeId,omitempty"`
	Profile   string `json:"profile,omitempty"`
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

// SimulatorInput describes a local device operation. Paths are chosen by the desktop.
type SimulatorInput struct {
	FPS         int                    `json:"fps,omitempty"`
	StreamScale float64                `json:"streamScale,omitempty"`
	Device      string                 `json:"device"`
	Action      string                 `json:"action"`
	Value       string                 `json:"value,omitempty"`
	Path        string                 `json:"path,omitempty"`
	Owner       string                 `json:"owner,omitempty"`
	X           float64                `json:"x,omitempty"`
	Y           float64                `json:"y,omitempty"`
	Width       float64                `json:"width,omitempty"`
	Height      float64                `json:"height,omitempty"`
	Gesture     string                 `json:"gesture,omitempty"`
	Contacts    []SimulatorContact     `json:"contacts,omitempty"`
	Samples     []SimulatorTouchSample `json:"samples,omitempty"`
}

// SimulatorContact identifies one finger for the duration of a gesture.
type SimulatorContact struct {
	ID int     `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
}

// SimulatorTouchSample is a full contact snapshot at an offset from the beginning of a path.
type SimulatorTouchSample struct {
	AtMS     int                `json:"atMs"`
	Contacts []SimulatorContact `json:"contacts"`
}

// SimulatorTouchResult reports native HID progress at gesture boundaries.
// Written counts contact samples the transport accepted before the final drain.
type SimulatorTouchResult struct {
	Gesture     string `json:"gesture,omitempty"`
	Status      string `json:"status"`
	Phase       string `json:"phase,omitempty"`
	Code        string `json:"code,omitempty"`
	Message     string `json:"message,omitempty"`
	Written     int    `json:"written,omitempty"`
	MaxContacts int    `json:"maxContacts,omitempty"`
}

// SimulatorResult carries control-plane results. Preview bytes use a separate socket.
type SimulatorResult struct {
	Environment        *SimulatorEnvironment `json:"environment,omitempty"`
	Devices            []SimulatorDevice     `json:"devices,omitempty"`
	Value              string                `json:"value,omitempty"`
	Helper             bool                  `json:"helper,omitempty"`
	Width              float64               `json:"width,omitempty"`
	Height             float64               `json:"height,omitempty"`
	Scale              float64               `json:"scale,omitempty"`
	Transitioning      bool                  `json:"transitioning,omitempty"`
	TextPasteNeedsMenu bool                  `json:"textPasteNeedsMenu,omitempty"`
	QuarterTurns       *int                  `json:"quarterTurns,omitempty"`
	Touch              *SimulatorTouchResult `json:"touch,omitempty"`
}
