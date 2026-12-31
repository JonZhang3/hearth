package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	c "github.com/JonZhang3/hearth/internal/contracts"
	native "github.com/egoist/mygo/ui"
)

// ProjectIcon renders stored presentation in all navigation surfaces.
func (t *Theme) ProjectIcon(ctx *native.Context, preference c.ProjectIconPreference, expanded bool) {
	if preference.Kind == "emoji" {
		// The emoji is centered in a box as large as the other icons, whatever line height
		// the surface sets. A glyph is wider than its font size, up to a third, so the text
		// is wider than the box and reaches over both sides alike.
		native.Box(ctx).Size(16, 16).Shrink(0).Center().Children(func() {
			native.Text(ctx, preference.Value).Size(24, 16).Shrink(0).MarginX(-4).TextAlign(native.Center).SingleLine().FontSize(12).FixedLineHeight(16)
		})
		return
	}
	name := "Folder01Icon"
	if expanded {
		name = "Folder02Icon"
	}
	if preference.Kind == "icon" {
		for _, option := range projectIconOptions {
			if option.name == preference.Name {
				name = option.icon
				break
			}
		}
	}
	element := native.Icon(ctx, icons.Get(name, false)).Size(16, 16)
	if preference.Kind == "icon" {
		element.TextColor(t.projectIconColor(preference.Color))
	}
}

// The source uses Tailwind's palette for explicit project icons, independently
// of theme accent overrides. Preserve its OKLCH values rather than older RGB swatches.
var projectPalette = design.New(false, map[string]string{
	"red-400":     "oklch(70.4% 0.191 22.216)",
	"red-500":     "oklch(63.7% 0.237 25.331)",
	"red-600":     "oklch(57.7% 0.245 27.325)",
	"orange-400":  "oklch(75% 0.183 55.934)",
	"orange-500":  "oklch(70.5% 0.213 47.604)",
	"orange-600":  "oklch(64.6% 0.222 41.116)",
	"amber-400":   "oklch(82.8% 0.189 84.429)",
	"amber-500":   "oklch(76.9% 0.188 70.08)",
	"amber-600":   "oklch(66.6% 0.179 58.318)",
	"emerald-400": "oklch(76.5% 0.177 163.223)",
	"emerald-500": "oklch(69.6% 0.17 162.48)",
	"emerald-600": "oklch(59.6% 0.145 163.225)",
	"blue-400":    "oklch(70.7% 0.165 254.624)",
	"blue-500":    "oklch(62.3% 0.214 259.815)",
	"blue-600":    "oklch(54.6% 0.245 262.881)",
	"violet-400":  "oklch(70.2% 0.183 293.541)",
	"violet-500":  "oklch(60.6% 0.25 292.717)",
	"violet-600":  "oklch(54.1% 0.281 293.009)",
	"pink-400":    "oklch(71.8% 0.202 349.761)",
	"pink-500":    "oklch(65.6% 0.241 354.308)",
	"pink-600":    "oklch(59.2% 0.249 0.584)",
})

func (t *Theme) projectIconColor(name string) native.Color {
	if name == "neutral" || name == "" {
		return t.Tokens.Color("foreground")
	}
	shade := "500"
	if t.Tokens.Dark {
		shade = "400"
	}
	if name == "green" {
		name = "emerald"
		if !t.Tokens.Dark {
			shade = "600"
		}
	}
	return projectPalette.Color(name + "-" + shade)
}
func (t *Theme) projectIconSwatch(name string) native.Color {
	if name == "neutral" {
		return t.Tokens.Color("foreground")
	}
	if name == "green" {
		name = "emerald"
	}
	return projectPalette.Color(name + "-500")
}

// Project icon choices retain the source catalog order.
var projectIconOptions = []struct{ name, icon string }{
	{"folder", "Folder01Icon"},
	{"money", "DollarCircleIcon"},
	{"book", "Book02Icon"},
	{"education", "Mortarboard01Icon"},
	{"edit", "PencilEdit02Icon"},
	{"design", "PenTool03Icon"},
	{"code", "SourceCodeIcon"},
	{"terminal", "ComputerTerminal01Icon"},
	{"music", "MusicNote01Icon"},
	{"entertainment", "PopcornIcon"},
	{"brush", "PaintBrush01Icon"},
	{"palette", "PaintBoardIcon"},
	{"health", "StethoscopeIcon"},
	{"settings", "Settings01Icon"},
	{"flower", "Flower01Icon"},
	{"briefcase", "Briefcase01Icon"},
	{"analytics", "ChartHistogramIcon"},
	{"award", "ChampionIcon"},
	{"fitness", "Dumbbell01Icon"},
	{"notebook", "Notebook01Icon"},
	{"legal", "Legal01Icon"},
	{"global", "GlobalIcon"},
	{"travel", "Airplane01Icon"},
	{"tools", "Wrench01Icon"},
	{"pet", "PawPrintIcon"},
	{"science", "TestTube01Icon"},
	{"brain", "Brain01Icon"},
	{"favorite", "FavouriteIcon"},
	{"plant", "Plant01Icon"},
	{"package", "PackageIcon"},
	{"rocket", "Rocket01Icon"},
	{"camera", "Camera01Icon"},
	{"coffee", "Coffee01Icon"},
	{"game", "GameController03Icon"},
	{"idea", "BulbIcon"},
	{"security", "Shield01Icon"},
	{"database", "Database01Icon"},
	{"cloud", "CloudIcon"},
	{"home", "Home01Icon"},
	{"shopping", "ShoppingBag01Icon"},
}
