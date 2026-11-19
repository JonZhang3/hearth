package contracts

import "slices"

// AvailableExternalApplication exposes presentation, never privileged launch paths.
type AvailableExternalApplication struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	Category    string  `json:"category"`
	IconDataURL *string `json:"iconDataUrl"`
}

// IsExternalApplicationID preserves the original allowlist for persisted choices.
func IsExternalApplicationID(id string) bool {
	return slices.Contains([]string{"cursor", "trae", "kiro", "vscode", "vscode-insiders", "vscodium", "zed", "android-studio", "xcode", "warp", "terminal", "antigravity", "idea", "aqua", "clion", "datagrip", "dataspell", "goland", "phpstorm", "pycharm", "rider", "rubymine", "rustrover", "webstorm", "file-manager"}, id)
}
