//go:build hearth_update_rehearsal

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// Only the disposable rehearsal executable has this headless entry. Use the
// desktop's real client and let MyGo's after-exit helper swap the running app.
func init() {
	if len(os.Args) != 2 {
		return
	}
	switch os.Args[1] {
	case "--rehearsal-version":
		fmt.Println(mygo.App.Version())
	case "--rehearsal-install":
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		client := new(platform.ApplicationUpdateClient)
		release, err := client.Check(ctx)
		if err != nil || release == nil {
			log.Fatalf("update check: release=%v err=%v", release, err)
		}
		next, err := client.Prepare(ctx, func(c.AppUpdateProgress) {}, func() {})
		if err != nil {
			log.Fatal(err)
		}
		if err := next.Install(ctx); err != nil {
			log.Fatal(err)
		}
	default:
		return
	}
	os.Exit(0)
}
