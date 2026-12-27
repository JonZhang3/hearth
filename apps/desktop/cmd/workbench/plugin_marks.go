package main

import (
	"context"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/plugincatalog"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// pluginMark is the name and the icon of a plugin, for every place that names
// one.
type pluginMark struct {
	c.ServicePluginMark
	icon  *n.SVG // Nil if it cannot be drawn.
	color n.Color
}

// readPluginMarks are those that Runtime told last. They are only read on the
// main thread, or by functions that need no more than the names.
var readPluginMarks atomic.Pointer[[]pluginMark]

var builtinPluginMarks = sync.OnceValue(func() []pluginMark {
	var marks []c.ServicePluginMark
	for _, service := range plugins.Builtin(plugincatalog.DefaultLanguage) {
		marks = append(marks, c.ServicePluginMark{ID: service.ID, Name: service.Name, Icon: service.Icon.SVG, Color: service.Icon.Color})
	}
	return parsePluginMarks(marks, nil)
})

// pluginMarks returns the marks of all plugins. Until Runtime answered they are
// those of the plugins that are part of the app.
func pluginMarks() []pluginMark {
	if marks := readPluginMarks.Load(); marks != nil {
		return *marks
	}
	return builtinPluginMarks()
}

// parsePluginMarks keeps the icons of known that are still the same.
func parsePluginMarks(marks []c.ServicePluginMark, known []pluginMark) []pluginMark {
	var parsed []pluginMark
next:
	for _, mark := range marks {
		for _, old := range known {
			if old.ServicePluginMark == mark {
				parsed = append(parsed, old)
				continue next
			}
		}
		icon, err := n.ParseSVG([]byte(mark.Icon))
		if err != nil {
			log.Printf("Read the icon of %s: %v", mark.Name, err)
		}
		entry := pluginMark{ServicePluginMark: mark, icon: icon}
		if rgb, err := strconv.ParseUint(strings.TrimPrefix(mark.Color, "#"), 16, 24); err == nil {
			entry.color = n.RGB(uint8(rgb>>16), uint8(rgb>>8), uint8(rgb))
		}
		parsed = append(parsed, entry)
	}
	return parsed
}

// loadPluginMarks reads the marks again, as the server can offer other plugins.
func (d *desktop) loadPluginMarks() {
	if d.client == nil {
		return
	}
	go func() {
		var marks []c.ServicePluginMark
		if err := d.client.Request(context.Background(), "plugins.marks", c.ServicePluginRequest{}, &marks); err != nil {
			return // Those known so far stay.
		}
		parsed := parsePluginMarks(marks, pluginMarks())
		mygo.RunOnMain(func() {
			readPluginMarks.Store(&parsed)
			if d.window != nil { // Opening can take longer than the answer.
				d.window.Invalidate()
			}
		})
	}()
}

// pluginGlyph is a plugin's mark and its color, or a general one. text is the
// color of a mark that has none of its own.
func (d *desktop) pluginGlyph(plugin string, text n.Color) (*n.SVG, n.Color) {
	for _, mark := range pluginMarks() {
		if mark.ID != plugin || mark.icon == nil {
			continue
		}
		if mark.Color == "" {
			return mark.icon, text
		}
		return mark.icon, mark.color
	}
	return icons.Get("PuzzleIcon", false), d.theme.Tokens.Color("icon")
}
