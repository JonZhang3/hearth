package main

import (
	"context"
	"io"
	"log"
	"os"
	"time"

	"github.com/JonZhang3/hearth/internal/runtimesocket"
)

// limitLog keeps the log of a Runtime that runs for days from filling the disk.
// The program that starts the Runtime opened the file as its error output, so
// the file is emptied and not replaced.
func limitLog(ctx context.Context, root string) {
	go func() {
		tick := time.NewTicker(10 * time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := truncateLog(runtimesocket.LogPath(root), runtimesocket.LogLimit); err != nil {
					log.Printf("Limit the log: %v", err)
				}
			}
		}
	}()
}

// truncateLog moves the content of a log over limit to a second file.
func truncateLog(path string, limit int64) error {
	info, err := os.Stat(path)
	if os.IsNotExist(err) || err == nil && info.Size() <= limit {
		return nil
	}
	if err != nil {
		return err
	}
	source, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	target, err := os.OpenFile(path+".1", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(target, source)
	if closeErr := target.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = source.Truncate(0)
	}
	return err
}
