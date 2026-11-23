package main

import (
	"math"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// The routine status paths and timings follow @animateicons/react.
// See apps/desktop-native/third-party/animateicons-LICENSE.txt.
var sidebarLoadingIcon = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18.001 20C16.3295 21.2558 14.2516 22 12 22C6.47715 22 2 17.5228 2 12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12C22 12.8634 21.8906 13.7011 21.6849 14.5003C21.4617 15.3673 20.5145 15.77 19.6699 15.4728C18.9519 15.2201 18.6221 14.3997 18.802 13.66C18.9314 13.1279 19 12.572 19 12C19 8.13401 15.866 5 12 5C8.13401 5 5 8.13401 5 12C5 15.866 8.13401 19 12 19C13.3197 19 14.554 18.6348 15.6076 18"/></svg>`))

func (d *desktop) sidebarVisibleActivity(item c.WorkspaceAgentSummary) string {
	if item.Activity == "done" && (item.CompletionID == nil || d.sidebarChats.receipts[item.Key()] == *item.CompletionID) {
		return "idle"
	}
	return item.Activity
}

func (d *desktop) sidebarAgentActivity(ctx *n.Context, activity string, showLabel bool) {
	if activity == "idle" {
		return
	}
	label, color := d.agentActivityLabel(activity), d.agentActivityColor(activity)
	n.Row(ctx.Key(activity)).Shrink(0).Gap(4).AlignItems(n.Center).Role(n.RoleImage).Label(label).TextColor(color).
		FontSize(d.theme.CaptionFontSize()).Children(func() {
		switch activity {
		case "working", "connecting":
			sidebarRoutineActivity(ctx, activity, color)
		default:
			icon := "Activity01Icon"
			switch activity {
			case "waiting-input", "waiting-permission":
				icon = "BubbleChatQuestionIcon"
			case "plan-ready":
				icon = "NoteDoneIcon"
			case "done":
				icon = "CheckmarkCircle01Icon"
			case "failed":
				icon = "AlertCircleIcon"
			case "interrupted":
				icon = "PauseCircleIcon"
			}
			n.Icon(ctx, icons.Get(icon, true)).Size(14, 14).AccessHidden(true)
		}
		if showLabel {
			n.Text(ctx, label).NoWrap().AccessHidden(true)
		}
	})
}

func sidebarRoutineActivity(ctx *n.Context, activity string, color n.Color) {
	reduced := ctx.Preferences().ReduceMotion
	if activity == "connecting" {
		icon := n.Icon(ctx, sidebarLoadingIcon).Size(14, 14).AccessHidden(true)
		start := n.Local(icon, "status-motion", func() time.Time { return ctx.Now() })
		if !reduced {
			elapsed := ctx.Now().Sub(*start)
			spin := float32(elapsed%time.Second) / float32(time.Second)
			pulse := float32(elapsed%(600*time.Millisecond)) / float32(600*time.Millisecond)
			scale := 1 + .1*n.CubicBezier(.42, 0, .58, 1)(1-2*float32(math.Abs(float64(pulse-.5))))
			icon.Rotate(360*spin).Scale(scale, scale)
			ctx.AnimationFrame()
		}
		return
	}
	icon := n.Box(ctx).Size(14, 14).AccessHidden(true)
	start := n.Local(icon, "status-motion", func() time.Time { return ctx.Now() })
	icon.Draw(func(painter *n.Painter, box n.Rect) {
		scale := box.W / 24
		x := func(value float32) float32 { return box.X + value*scale }
		y := func(value float32) float32 { return box.Y + value*scale }
		path := new(n.Path).MoveTo(x(3.00012), y(12)).LineTo(x(7.34073), y(12)).
			CubeTo(x(7.74075), y(12), x(8.10229), y(12.2384), x(8.25987), y(12.6061)).
			LineTo(x(10.8436), y(18.6348)).CubeTo(x(10.9386), y(18.8563), x(11.1564), y(19), x(11.3975), y(19)).
			CubeTo(x(11.7303), y(19), x(12.0001), y(18.7302), x(12.0001), y(18.3974)).
			LineTo(x(12.0001), y(5.60262)).CubeTo(x(12.0001), y(5.2698), x(12.2699), y(5), x(12.6027), y(5)).
			CubeTo(x(12.8438), y(5), x(13.0617), y(5.14367), x(13.1566), y(5.36526)).
			LineTo(x(15.74), y(11.3939)).CubeTo(x(15.8976), y(11.7616), x(16.2591), y(12), x(16.6592), y(12)).
			LineTo(x(20.9998), y(12)).Cap(n.RoundCap)
		if !reduced {
			const cycle = 1400 * time.Millisecond
			phase := float32(painter.Now().Sub(*start)%cycle) / float32(cycle)
			path.Dash(-180*phase*scale, 60*scale, 120*scale)
			painter.AnimationFrame()
		}
		painter.StrokePath(path, 2*scale, color)
	})
}
