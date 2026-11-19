package contracts

// AppUpdateSnapshot is host-owned; Sequence orders hydration and push updates.
type AppUpdateSnapshot struct {
	Sequence       uint64             `json:"sequence"`
	CurrentVersion string             `json:"currentVersion"`
	Mode           string             `json:"mode"`
	Phase          string             `json:"phase"`
	Version        *string            `json:"version"`
	ReleaseURL     *string            `json:"releaseUrl"`
	Progress       *AppUpdateProgress `json:"progress"`
	Error          *AppUpdateError    `json:"error"`
	LastCheckedAt  *int64             `json:"lastCheckedAt"`
}
type AppUpdateProgress struct {
	Percent        float64 `json:"percent"`
	Transferred    float64 `json:"transferred"`
	Total          float64 `json:"total"`
	BytesPerSecond float64 `json:"bytesPerSecond"`
}
type AppUpdateError struct {
	Code        string  `json:"code"`
	Message     string  `json:"message"`
	RetryAction *string `json:"retryAction"`
}

// Action preserves the source's retry ownership and manual-download behavior.
func (snapshot AppUpdateSnapshot) Action() string {
	switch snapshot.Phase {
	case "available":
		return "download"
	case "ready":
		return "install"
	case "error":
		if snapshot.Error != nil && snapshot.Error.RetryAction != nil && *snapshot.Error.RetryAction != "check" {
			return *snapshot.Error.RetryAction
		}
	}
	return ""
}
