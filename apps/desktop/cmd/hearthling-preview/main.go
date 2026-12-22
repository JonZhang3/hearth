// Command hearthling-preview shows the same idle loop on both desktop themes
// without opening a workspace or starting the Hearth Runtime.
package main

import (
	"log"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title: "Hearthling", Width: 640, Height: 360,
			Content: ui.View(preview()),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func preview() func(*ui.Context) {
	light := design.New(false, nil).Color("canvas")
	dark := design.New(true, nil).Color("canvas")
	return func(c *ui.Context) {
		w, h := c.Size()
		height := min(w/2, h) * .8
		row := ui.Row(c).Fill()
		row.Children(func() {
			for _, color := range []ui.Color{light, dark} {
				side := c.Key(color)
				half := ui.Column(side).Width(w / 2).FillHeight().Background(color).Center()
				state := ui.Local(half, "hearthling", func() assets.HearthlingState { return assets.HearthlingState{} })
				half.Children(func() {
					state.Render(side, assets.HearthlingView{Height: height, Playing: true})
				})
			}
		})
	}
}
