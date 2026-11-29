package main

import (
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"os"
)

// A visible, opt-in menu resizes the actual application for equal-viewport
// comparisons. It never changes the normal application menu or minimum size.
func (d *desktop) installSettingsValidationMenu() {
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") != "1" || os.Getenv("HEARTH_VALIDATE_SETTINGS") != "1" {
		return
	}
	items := []*mygo.MenuItem{}
	for _, size := range [][2]int{{840, 620}, {864, 1003}, {1100, 780}, {1440, 900}} {
		items = append(items, &mygo.MenuItem{Label: fmt.Sprintf("%d × %d", size[0], size[1]), Click: func(*mygo.MenuItem, *mygo.Window) { d.window.SetContentSize(size[0], size[1]) }})
	}
	mygo.App.Menu().Append(&mygo.MenuItem{Label: "Validate viewport", Submenu: items})
	mygo.App.Menu().Append(&mygo.MenuItem{Label: "Validate notifications", Submenu: []*mygo.MenuItem{{Label: "Fail next sound preview", Click: func(*mygo.MenuItem, *mygo.Window) {
		d.notificationAudio = func([]byte, int) error {
			d.notificationAudio = nil
			return errors.New("notification preview failure injected by opt-in validation")
		}
	}}}})
}
