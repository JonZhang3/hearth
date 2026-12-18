package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"slices"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	"golang.org/x/image/draw"
)

// terminalAnnotation is Browser feedback waiting to be pasted into an agent
// Terminal session, which has no Chat draft to hold it.
type terminalAnnotation struct {
	context c.ChatFileContext
	image   []byte
	drawing []byte // What editing the image again starts from.
}

// terminalAnnotationList lasts until it is pasted or its Terminal closes,
// whatever happens to the pages it describes.
type terminalAnnotationList struct {
	items      []terminalAnnotation
	generation uint64
	sending    bool
}

func (l *terminalAnnotationList) index(id string) int {
	if l == nil {
		return -1
	}
	return slices.IndexFunc(l.items, func(v terminalAnnotation) bool { return v.context.ID == id })
}

func (l *terminalAnnotationList) includesDetails() bool {
	return l != nil && slices.ContainsFunc(l.items, func(v terminalAnnotation) bool { return v.context.BrowserAnnotation.IncludeDetails })
}

// includeDetails replaces the annotations, which a paste or an edit in
// progress may still be reading.
func (l *terminalAnnotationList) includeDetails(include bool) {
	l.items = slices.Clone(l.items)
	for i, v := range l.items {
		annotation := *v.context.BrowserAnnotation
		annotation.IncludeDetails = include
		l.items[i].context.BrowserAnnotation = &annotation
	}
}

func (l *terminalAnnotationList) remove(ids ...string) {
	l.items = slices.DeleteFunc(slices.Clone(l.items), func(v terminalAnnotation) bool { return slices.Contains(ids, v.context.ID) })
	l.generation++
}

func (d *desktop) terminalAnnotationsSending(tab string) bool {
	list := d.terminalAnnotations[tab]
	return list != nil && list.sending
}

// terminalAnnotationChip lists the annotations waiting for tab's agent, as
// the Composer lists a Chat draft's.
func (d *desktop) terminalAnnotationChip(ctx *n.Context, tab string, above bool) {
	list := d.terminalAnnotations[tab]
	thread := c.TerminalChatKey(tab)
	contexts := make([]c.ChatFileContext, len(list.items))
	for i, item := range list.items {
		contexts[i] = item.context
	}
	o := annotationChipOptions{side: u.SheetBottom, image: func(rc *n.Context, a *c.ChatBrowserAnnotation) {
		i := slices.IndexFunc(list.items, func(v terminalAnnotation) bool { return v.context.BrowserAnnotation == a })
		if i < 0 || list.items[i].image == nil {
			return
		}
		data, item := list.items[i].image, c.ChatAttachment{ID: a.ImageID}
		d.chatPreviewImage(rc.Key(a.ImageID), nil, item, false, func() ([]byte, error) { return data, nil }, nil, true, chatAttachmentCacheKey("", thread, item))
	}}
	if above {
		o.side = u.SheetTop
	}
	if !list.sending {
		o.clear = func() {
			list.items = nil
			list.generation++
			d.window.Invalidate()
		}
		o.remove = func(id string) {
			list.remove(id)
			d.window.Invalidate()
		}
		o.includeDetails = func(include bool) {
			list.includeDetails(include)
			d.window.Invalidate()
		}
		o.edit = func(item c.ChatFileContext) {
			if i := list.index(item.ID); i >= 0 {
				d.editAnnotation(annotationEditRequest{thread: thread, item: item, drawing: list.items[i].drawing})
			}
		}
	}
	d.annotationListChip(ctx, n.Row(ctx), contexts, o)
}

// submitTerminalAnnotation adds the annotation being edited to its Terminal's
// list, replacing the one it edits, or with direct pastes it into the agent alone.
func (d *desktop) submitTerminalAnnotation(p *browserPage, direct bool) {
	s := p.annotation
	if s.busy || d.terminalAnnotationsSending(s.terminal) {
		return
	}
	terminal, id, edit := s.terminal, s.id, s.edit
	// admit refuses an edit whose annotation was sent, removed or changed.
	admit := func(image bool) error {
		list := d.terminalAnnotations[terminal]
		if edit != nil {
			i := list.index(id)
			if i < 0 || list.sending || !sameAnnotation(list.items[i].context.BrowserAnnotation, edit.item.BrowserAnnotation) {
				return errAnnotationTarget
			}
		}
		return list.admits(id, image)
	}
	capture := d.newAnnotationCapture(p, s)
	keepDrawing := s.keepDrawing
	s.keepDrawing = false
	d.runAnnotation(p, func(ctx context.Context) error {
		r, item, err := d.readAnnotation(ctx, p, s, &capture, func(r annotationRead) error {
			if direct {
				return nil
			}
			_, err := browserOnMain(ctx, func() (bool, error) {
				return true, admit(r.HasImage || r.NeedsImage)
			})
			return err
		})
		if err != nil {
			return err
		}
		added := terminalAnnotation{context: item}
		if r.HasImage {
			if added.image, err = d.annotationImage(ctx, capture.editor); err != nil {
				return err
			}
			if added.image, err = fitTerminalAnnotationImage(added.image); err != nil {
				return err
			}
			if !direct {
				if added.drawing, err = d.packAnnotationDrawing(ctx, capture.editor); err != nil {
					return err
				}
			}
			item.BrowserAnnotation.ImageID = uuid.NewString()
			item.BrowserAnnotation.CaptureID = capture.editor.captureID
		}
		if direct {
			stream, err := browserOnMain(ctx, func() (*terminalStream, error) {
				item.BrowserAnnotation.IncludeDetails = d.terminalAnnotations[terminal].includesDetails()
				return d.annotationTerminal(terminal)
			})
			if err == nil {
				err = pasteTerminalAnnotations(ctx, stream, []terminalAnnotation{added})
			}
			if err != nil {
				return err
			}
			mygo.RunOnMain(func() {
				if list := d.terminalAnnotations[terminal]; edit != nil && list != nil {
					list.remove(id)
				}
				d.closeAnnotationIfCurrent(p, s)
				d.presentAnnotatedTerminal(p, terminal)
			})
			return nil
		}
		_, err = browserOnMain(ctx, func() (bool, error) {
			if !d.annotationAttached(p, s) || d.retiredTerminalTabs[viewTabTarget{s.key.worktree, terminal}] {
				return false, context.Canceled
			}
			list := d.terminalAnnotations[terminal]
			if err := admit(added.image != nil); err != nil {
				return false, err
			}
			if list == nil {
				if d.terminalAnnotations == nil {
					d.terminalAnnotations = map[string]*terminalAnnotationList{}
				}
				list = &terminalAnnotationList{}
				d.terminalAnnotations[terminal] = list
			}
			item.BrowserAnnotation.IncludeDetails = list.includesDetails()
			items := slices.Clone(list.items)
			if i := list.index(id); i >= 0 {
				items[i] = added
			} else {
				items = append(items, added)
			}
			list.items = items
			list.generation++
			return true, nil
		})
		if err != nil {
			return err
		}
		return d.completeAnnotation(ctx, p, s, capture.editor, id, keepDrawing, len(r.Targets) > 0, func() int {
			return 1 + d.terminalAnnotations[terminal].index(id)
		})
	})
}

// admits reports whether the list has room for the annotation with id.
func (l *terminalAnnotationList) admits(id string, image bool) error {
	if l == nil {
		return nil
	}
	others, images := 0, 0
	for _, v := range l.items {
		if v.context.ID == id {
			continue
		}
		others++
		if v.image != nil {
			images++
		}
	}
	if others >= 100 {
		return errAnnotationTarget
	}
	if image && images >= c.ChatDraftImageLimit {
		return errAnnotationImageLimit
	}
	return nil
}

// sendTerminalAnnotations pastes the list into the agent's prompt for the
// person to finish and submit. The list stays when the agent cannot take it.
func (d *desktop) sendTerminalAnnotations(p *browserPage, tab string) {
	list := d.terminalAnnotations[tab]
	if list == nil || list.sending || len(list.items) == 0 {
		return
	}
	fail := func(err error) {
		d.toasts.Show(u.ToastError, d.tr.UserError(err, "browser.annotationSendFailed"), u.ToastOptions{})
	}
	// Sending now would paste the version being replaced.
	for _, page := range d.browser.pages {
		if s := page.annotation; s != nil && s.terminal == tab && s.edit != nil && list.index(s.id) >= 0 {
			d.toasts.Show(u.ToastWarning, d.tr.AnnotationEditOpen(), u.ToastOptions{})
			return
		}
	}
	stream, err := d.annotationTerminal(tab)
	if err != nil {
		fail(err)
		return
	}
	list.sending = true
	items := list.items
	d.window.Invalidate()
	go func() {
		ctx, cancel := context.WithTimeout(stream.ctx, 15*time.Second)
		defer cancel()
		err := pasteTerminalAnnotations(ctx, stream, items)
		mygo.RunOnMain(func() {
			list.sending = false
			d.window.Invalidate()
			if d.terminalAnnotations[tab] != list {
				return
			}
			if err != nil {
				fail(err)
				return
			}
			ids := make([]string, len(items))
			for i, v := range items {
				ids[i] = v.context.ID
			}
			list.remove(ids...)
			d.presentAnnotatedTerminal(p, tab)
		})
	}()
}

// fitTerminalAnnotationImage shrinks an image the Runtime would refuse, or
// that would crowd out the others sent with it. Agents read screenshots at
// a lower resolution than a large display captures.
func fitTerminalAnnotationImage(data []byte) ([]byte, error) {
	const side, pixels, size = 2560, 16_000_000, 4 << 20
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if len(data) <= size && config.Width*config.Height <= pixels {
		return data, nil
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := source.Bounds()
	scale := min(1, float64(side)/float64(max(b.Dx(), b.Dy())))
	small := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))))
	draw.CatmullRom.Scale(small, small.Bounds(), source, b, draw.Src, nil)
	for _, quality := range []int{88, 70, 45} {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, small, &jpeg.Options{Quality: quality}); err != nil {
			return nil, err
		}
		if out.Len() <= size {
			return out.Bytes(), nil
		}
	}
	return nil, errAnnotationImageLimit
}

// annotationDiscard asks before something ends Terminals whose annotations
// were not sent.
type annotationDiscard struct {
	open   bool
	dialog u.DialogState
	count  int
	finish func(discard bool)
}

func (d *desktop) unsentTerminalAnnotations(tabs ...string) int {
	count := 0
	for tab, list := range d.terminalAnnotations {
		if len(tabs) == 0 || slices.Contains(tabs, tab) {
			count += len(list.items)
		}
	}
	return count
}

// withUnsentAnnotations adds to a dialog that ends tabs, or every Terminal
// without any, what it loses besides their processes.
func (d *desktop) withUnsentAnnotations(description string, tabs ...string) string {
	if count := d.unsentTerminalAnnotations(tabs...); count > 0 {
		description += "\n" + d.tr.AnnotationDiscardDescription(count)
	}
	return description
}

func (d *desktop) confirmAnnotationDiscard(count int, finish func(bool)) {
	d.annotationDiscard.count, d.annotationDiscard.finish, d.annotationDiscard.open = count, finish, true
	d.window.Invalidate()
}

// inspectAnnotationsBeforeClose reports whether a quit waits for the person
// to decide about annotations no Terminal received.
func (d *desktop) inspectAnnotationsBeforeClose() bool {
	request := d.quitRequest
	if d.annotationDiscard.open {
		return true
	}
	count := d.unsentTerminalAnnotations()
	if request.annotationsDiscarded || count == 0 {
		return false
	}
	d.confirmAnnotationDiscard(count, func(discard bool) {
		if d.quitRequest != request {
			return
		}
		if !discard {
			d.cancelApplicationClose(nil)
			return
		}
		request.annotationsDiscarded = true
	})
	return true
}

func (d *desktop) annotationDiscardDialog(ctx *n.Context) {
	s, t, tr := &d.annotationDiscard, d.theme, d.tr
	if s.finish == nil {
		return
	}
	settle := func(discard bool) {
		finish := s.finish
		s.finish = nil
		finish(discard)
		d.resumeApplicationClose()
	}
	description := tr.AnnotationDiscardDescription(s.count)
	options := u.AlertDialogOptions{Title: tr.AnnotationDiscardTitle(), Description: description}
	t.AlertDialogContent(ctx, &s.dialog, &s.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() { t.AlertDialogTitle(ctx, options.Title); t.AlertDialogDescription(ctx, description) })
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &s.open, options, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &s.open, options, u.ButtonOptions{Label: tr.ViewDiscard(), Variant: u.ButtonDestructive}, true).Clicked() {
				settle(true)
			}
		})
	})
	if !s.open && s.finish != nil {
		settle(false)
	}
}

// annotationTerminal is the live stream of an agent Terminal session.
func (d *desktop) annotationTerminal(tab string) (*terminalStream, error) {
	view := d.terminals[tab]
	if view == nil || view.stream == nil || view.term == nil || view.failure != nil || view.exited {
		return nil, &c.RuntimeError{Code: "TERMINAL_AGENT_NOT_READY", Message: "The terminal agent is not attached."}
	}
	return view.stream, nil
}

func pasteTerminalAnnotations(ctx context.Context, stream *terminalStream, items []terminalAnnotation) error {
	in := stream.input
	in.Annotation = &c.TerminalAnnotation{}
	for _, v := range items {
		in.Annotation.Contexts = append(in.Annotation.Contexts, v.context)
		if v.image != nil {
			in.Annotation.Images = append(in.Annotation.Images, c.TerminalAnnotationImage{ID: v.context.BrowserAnnotation.ImageID, Data: v.image})
		}
	}
	var accepted bool
	if err := stream.client.Request(ctx, "terminal.stageAnnotation", in, &accepted); err != nil {
		return err
	}
	if !accepted {
		return errors.New("terminal annotation was not accepted")
	}
	return nil
}

// presentAnnotatedTerminal moves the keyboard to the pasted feedback, unless
// the person has gone to another view meanwhile.
func (d *desktop) presentAnnotatedTerminal(p *browserPage, tab string) {
	session, view := d.presentedChatView(), d.terminals[tab]
	if session == nil || view == nil {
		return
	}
	if own, _ := session.TerminalViewTab(); own != tab {
		return
	}
	if p.page != nil {
		p.page.RestoreHostFocus()
	}
	view.refocus = true
	d.activateSidebarTerminal(tab)
	d.window.Invalidate()
}
