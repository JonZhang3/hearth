package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// attachmentImportPoll is also how long an import runs before it shows.
const attachmentImportPoll = 500 * time.Millisecond

// attachmentImport is a selection of files being attached. The main thread owns
// its fields; canceling it fails the import, whose batch is then discarded.
type attachmentImport struct {
	ctx          context.Context
	cancel       context.CancelFunc
	name         string // set once the import has run long enough to show
	size, copied int64
}

func newAttachmentImport() *attachmentImport {
	ctx, cancel := context.WithCancel(context.Background())
	return &attachmentImport{ctx: ctx, cancel: cancel}
}

func (i *attachmentImport) stop() {
	if i != nil {
		i.cancel()
	}
}

// importAttachments stages the files, and the image when there is one, in
// batch. The caller finishes the batch whether or not this succeeds.
func (d *desktop) importAttachments(run *attachmentImport, batch c.ChatAttachmentBatch, document json.RawMessage, paths []string, image []byte) ([]c.ChatAttachment, error) {
	var current struct{ Images, Files []c.ChatAttachment }
	_ = json.Unmarshal(document, &current)
	images, files := len(current.Images), len(current.Files)
	var imported []c.ChatAttachment
	add := func(input c.ChatLocalAttachmentImport, header []byte, size int64) error {
		if c.ChatImageAttachment(http.DetectContentType(header)) {
			images++
			if images > c.ChatDraftImageLimit || size > c.ChatImageAttachmentLimit {
				return errors.New(d.tr.ChatComposerImageLimit())
			}
		} else {
			files++
			if files > 100 {
				return errors.New(d.tr.ChatComposerFileLimit())
			}
		}
		input.ThreadID, input.BatchID = batch.ThreadID, batch.BatchID
		item, err := d.importAttachment(run, input, size)
		if err == nil {
			imported = append(imported, item)
		}
		return err
	}
	if len(image) != 0 {
		if err := add(c.ChatLocalAttachmentImport{Name: "clipboard.png", Data: image}, image, int64(len(image))); err != nil {
			return nil, err
		}
	}
	for _, path := range paths {
		input, header, size, err := composerAttachment(path)
		if err == nil {
			err = add(input, header, size)
		}
		if err != nil {
			return nil, err
		}
	}
	return imported, nil
}

// importAttachment waits for the Runtime even when canceled, so discarding the
// batch cannot race a late write.
func (d *desktop) importAttachment(run *attachmentImport, input c.ChatLocalAttachmentImport, size int64) (item c.ChatAttachment, err error) {
	if err := run.ctx.Err(); err != nil {
		return item, err
	}
	finished := make(chan struct{})
	go func() {
		canceled := run.ctx.Done()
		timer := time.NewTicker(attachmentImportPoll)
		defer timer.Stop()
		for {
			select {
			case <-finished:
				return
			case <-canceled:
				// The ticker repeats a request that reaches the Runtime too early.
				canceled = nil
			case <-timer.C:
			}
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			var progress c.ChatAttachmentProgress
			err := d.client.Request(ctx, c.ChatAttachmentProgressMethod, c.ChatAttachmentProgressInput{BatchID: input.BatchID, Cancel: run.ctx.Err() != nil}, &progress)
			stop()
			if err != nil {
				continue
			}
			mygo.RunOnMain(func() {
				if run.name != input.Name || run.size != size || run.copied != progress.CopiedBytes {
					run.name, run.size, run.copied = input.Name, size, progress.CopiedBytes
					d.window.Invalidate()
				}
			})
		}
	}()
	err = d.client.Request(context.Background(), "chat.attachments.importLocal", input, &item)
	close(finished)
	if canceled := run.ctx.Err(); canceled != nil {
		err = canceled
	}
	return item, err
}

// attachmentImportCard follows a slow import and lets the person stop it.
func (d *desktop) attachmentImportCard(ctx *n.Context, run *attachmentImport) {
	if run == nil || run.name == "" {
		return
	}
	t := d.theme
	n.Row(ctx).Height(48).Width(256).MaxWidthPercent(100).Shrink(0).Padding(0, 8, 0, 12).Gap(8).AlignItems(n.Center).
		Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("well")).Children(func() {
		t.Spinner(ctx, "").AccessHidden(true)
		n.Column(ctx).Gap(4).Grow(1).MinWidth(0).FontSize(t.CaptionFontSize()).Children(func() {
			n.Text(ctx, run.name).SingleLine()
			if run.size > 0 {
				n.Text(ctx, fmt.Sprintf("%d%%", min(100, run.copied*100/run.size))).SingleLine().FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			}
		})
		if t.Button(ctx, u.ButtonOptions{Label: d.tr.CommonCancel() + " " + run.name, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: run.ctx.Err() != nil, Children: func() {
			n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(12, 12)
		}}).Clicked() {
			run.cancel()
		}
	})
}
