package main

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// The icon grid's unit is 1/24 of the icon. The can stands on compactionGround,
// and SodaCanCrushedIcon is raised to sit centered when used on its own.
const (
	compactionGround      = 22.75
	compactionCrushedRise = 4.8
)

// compactionFrame is one moment of a can being stomped flat. Height squashes the
// drawing toward the ground; lift raises it.
type compactionFrame struct {
	at                    time.Duration
	icon                  string
	height, lift, opacity float32
}

// compactionStomps flattens the can in two stomps. Each presses one drawing down
// to the height of the next, which takes over at the impact and rattles. Metal
// does not spring back, so a new can then drops in place of the flat one.
var compactionStomps = []compactionFrame{
	{0, "SodaCanIcon", 1, 0, 1},
	{500 * time.Millisecond, "SodaCanIcon", 1, 0, 1},
	{570 * time.Millisecond, "SodaCanIcon", .86, 0, 1},
	{570 * time.Millisecond, "SodaCanBuckledIcon", .95, 0, 1},
	{630 * time.Millisecond, "SodaCanBuckledIcon", 1.04, 0, 1},
	{690 * time.Millisecond, "SodaCanBuckledIcon", 1, 0, 1},
	{1050 * time.Millisecond, "SodaCanBuckledIcon", 1, 0, 1},
	{1130 * time.Millisecond, "SodaCanBuckledIcon", .62, 0, 1},
	{1130 * time.Millisecond, "SodaCanCrushedIcon", .92, 0, 1},
	{1190 * time.Millisecond, "SodaCanCrushedIcon", 1.06, 0, 1},
	{1250 * time.Millisecond, "SodaCanCrushedIcon", 1, 0, 1},
	{1900 * time.Millisecond, "SodaCanCrushedIcon", 1, 0, 1},
	{2060 * time.Millisecond, "SodaCanCrushedIcon", 1, 0, 0},
	{2060 * time.Millisecond, "SodaCanIcon", 1, 4, 0},
	{2250 * time.Millisecond, "SodaCanIcon", 1, 0, 1},
	{2400 * time.Millisecond, "SodaCanIcon", 1, 0, 1},
}

func compactionFrameAt(elapsed time.Duration) compactionFrame {
	elapsed %= compactionStomps[len(compactionStomps)-1].at
	for i, next := range compactionStomps[1:] {
		if elapsed < next.at {
			frame := compactionStomps[i]
			// Gather speed and stop dead, as a foot or a dropped can does.
			t := float32(elapsed-frame.at) / float32(next.at-frame.at)
			t *= t
			frame.height += (next.height - frame.height) * t
			frame.lift += (next.lift - frame.lift) * t
			frame.opacity += (next.opacity - frame.opacity) * t
			return frame
		}
	}
	return compactionStomps[0]
}

func (f compactionFrame) draw(p *n.Painter, box n.Rect, color n.Color) {
	unit := box.H / 24
	ground := box.Y + compactionGround*unit
	art := box
	if f.icon == "SodaCanCrushedIcon" {
		art.Y += compactionCrushedRise * unit
	}
	art.Y -= f.lift * unit
	p.Transform(n.Scaling(1, f.height), box.X+box.W/2, ground, func() {
		p.Icon(icons.Get(f.icon, false), art, color.Alpha(f.opacity))
	})
}

// compactionStomp keeps flattening soda cans while a compaction runs. With
// reduced motion one buckled can stands still.
func compactionStomp(ctx *n.Context, color n.Color) {
	if ctx.Preferences().ReduceMotion {
		n.Icon(ctx, icons.Get("SodaCanBuckledIcon", false)).Size(16, 16).TextColor(color).AccessHidden(true)
		return
	}
	icon := n.Box(ctx).Size(16, 16).AccessHidden(true)
	start := n.Local(icon, "stomp", func() time.Time { return ctx.Now() })
	icon.Draw(func(p *n.Painter, box n.Rect) {
		compactionFrameAt(max(0, p.Now().Sub(*start))).draw(p, box, color)
		p.AnimationFrameRate(60)
	})
}
