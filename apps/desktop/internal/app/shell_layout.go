package app

import "math"

// ShellLayout keeps the user's preferred width separate from the width available
// in this window. A temporary window resize must not overwrite that preference.
type ShellLayout struct {
	Open   bool
	Width  float32
	commit func(open bool, width float32)
}

func NewShellLayout(open bool, width float32, commit func(bool, float32)) *ShellLayout {
	if commit == nil {
		panic("shell layout requires a preference owner")
	}
	return &ShellLayout{Open: open, Width: ClampShellWidth(width, 420), commit: commit}
}

func ClampShellWidth(width, maximum float32) float32 {
	if math.IsNaN(float64(width)) || math.IsInf(float64(width), 0) {
		return 256
	}
	return min(max(width, 208), max(208, min(420, maximum)))
}

func (s *ShellLayout) Toggle() {
	s.Open = !s.Open
	s.commit(s.Open, s.Width)
}

// CommitWidth is called only after an explicit pointer or keyboard resize.
func (s *ShellLayout) CommitWidth(width, maximum float32) {
	s.Width = ClampShellWidth(width, maximum)
	s.commit(s.Open, s.Width)
}

type ShellWidths struct {
	Sidebar, Tools, MaxSidebar, MinTools, MaxTools float32
}

// ToolsWidth is the width asked of the right Sidebar. A zero Width takes half
// of the main area, and a zero Max leaves only the main area's minimum.
type ToolsWidth struct {
	Width, Min, Max float32
}

// Resolve applies the minimum content width and both resize limits.
func (s *ShellLayout) Resolve(container float32, toolsVisible bool, tools ToolsWidth) ShellWidths {
	padding := float32(8)
	if !s.Open {
		padding += 8
	}
	available := max(0, container-padding)
	minimumTools := float32(0)
	if toolsVisible {
		minimumTools = 240
	}
	var w ShellWidths
	if s.Open {
		w.MaxSidebar = max(208, min(420, available-360-minimumTools))
		w.Sidebar = ClampShellWidth(s.Width, w.MaxSidebar)
	}
	if toolsVisible {
		w.MaxTools = max(240, available-360-w.Sidebar)
		if tools.Max > 0 {
			w.MaxTools = min(w.MaxTools, tools.Max)
		}
		// The main area's minimum comes before the one asked for.
		w.MinTools = min(max(240, tools.Min), w.MaxTools)
		width := tools.Width
		if width == 0 {
			width = float32(math.Round(float64(available-w.Sidebar) / 2))
		}
		w.Tools = min(max(w.MinTools, width), w.MaxTools)
	}
	if s.Open {
		w.MaxSidebar = max(208, min(420, available-360-w.Tools))
		w.Sidebar = ClampShellWidth(s.Width, w.MaxSidebar)
	}
	return w
}
