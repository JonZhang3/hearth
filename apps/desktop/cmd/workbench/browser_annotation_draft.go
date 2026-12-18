package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
)

// Editable pixels and stroke samples stay on this machine, including for SSH
// chats. Each immutable attachment has its own editing data until delivery.
type annotationDrawingDraft struct {
	Photo   string          `json:"photo"`
	Drawing json.RawMessage `json:"drawing"`
}
type annotationEditRequest struct {
	view, thread, tab string
	item              c.ChatFileContext
	// drawing is the editing data of an annotation no Chat stores; empty
	// reads the Chat's own.
	drawing []byte
}

func annotationDraftPath(root, thread, id, image string) string {
	return filepath.Join(root, "annotation-drafts", fmt.Sprintf("%x", sha256.Sum256([]byte(thread+"\x00"+id+"\x00"+image))))
}

// packAnnotationDrawing is what restoreAnnotationDrawing edits from.
func (d *desktop) packAnnotationDrawing(ctx context.Context, s *browserAnnotationSession) ([]byte, error) {
	var length int
	if err := d.annotationEval(ctx, s, "hearthAnnotation.pack()", &length); err != nil {
		return nil, err
	}
	if length < 2 || length > 8<<20 {
		return nil, errAnnotationImageLimit
	}
	raw, err := d.annotationChunks(ctx, s, length)
	if err != nil {
		return nil, err
	}
	state, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(annotationDrawingDraft{Photo: s.photo, Drawing: json.RawMessage(state)})
}

func (d *desktop) saveAnnotationDrawing(ctx context.Context, s *browserAnnotationSession, thread, id, image string) error {
	payload, err := d.packAnnotationDrawing(ctx, s)
	if err != nil {
		return err
	}
	dest := annotationDraftPath(d.browser.root, thread, id, image)
	if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dest), ".draft-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, writeErr := f.Write(payload)
	if err = errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), dest)
}

func (d *desktop) editDraftAnnotation(view *chatView, item c.ChatFileContext) {
	if view.snapshot != nil {
		d.editAnnotation(annotationEditRequest{thread: view.snapshot.Thread.ID, item: item})
	}
}

// editAnnotation reopens req's annotation on its page in the presented view.
func (d *desktop) editAnnotation(req annotationEditRequest) {
	session := d.presentedChatView()
	a := req.item.BrowserAnnotation
	if session == nil || a == nil {
		return
	}
	tab := a.SourceTabID
	sourceAvailable := viewHasTab(session, tab)
	if sourceAvailable && a.ImageID == "" {
		if page := d.browser.pages[browserKey{session.WorktreeID, tab}]; page != nil {
			sourceAvailable = annotationPageURL(page.tab.URL) == a.PageURL
		}
	}
	if sourceAvailable {
		d.activateChatTab(tab)
	} else {
		// A saved snapshot can be edited without reopening the original URL.
		address := blankBrowserPage
		if a.ImageID == "" && validBrowserURL(a.PageURL) {
			address = a.PageURL
		}
		tab = d.createBrowserAt(address)
		if tab == "" {
			d.toasts.Show(u.ToastWarning, d.tr.ChatComposerDraftBusy(), u.ToastOptions{})
			return
		}
	}
	req.view, req.tab = session.ViewIdentity(), tab
	d.browser.edit = &req
	d.window.Invalidate()
}

func (d *desktop) openPendingAnnotation(p *browserPage) {
	req := d.browser.edit
	v := d.presentedChatView()
	if req == nil || v == nil {
		return
	}
	if req.view != v.ViewIdentity() {
		d.browser.edit = nil
		return
	}
	if req.tab != p.tab.ID {
		return
	}
	if p.page == nil && p.tab.URL == blankBrowserPage {
		d.openBrowserGuest(browserKey{p.tab.WorktreeID, p.tab.ID}, p, blankBrowserPage)
	}
	if p.page == nil || p.loading {
		return
	}
	d.browser.edit = nil
	mygo.RunOnMain(func() {
		if !d.browserActive(browserKey{p.tab.WorktreeID, p.tab.ID}) {
			return
		}
		d.closeAnnotation(p)
		d.openAnnotation(p, req)
	})
}

func (d *desktop) restoreAnnotationDrawing(ctx context.Context, s *browserAnnotationSession, req *annotationEditRequest) error {
	a := req.item.BrowserAnnotation
	raw := req.drawing
	if raw == nil {
		var err error
		if raw, err = os.ReadFile(annotationDraftPath(d.browser.root, req.thread, req.item.ID, a.ImageID)); err != nil {
			return err
		}
	}
	var draft annotationDrawingDraft
	if err := json.Unmarshal(raw, &draft); err != nil {
		return err
	}
	return d.createAnnotationCanvas(ctx, s, func(canvas *browserAnnotationSession) error {
		canvas.photo = draft.Photo
		if a.CaptureID != "" {
			canvas.captureID = a.CaptureID
		}
		if err := d.annotationUpload(ctx, canvas, "appendImage", draft.Photo); err != nil {
			return err
		}
		if err := d.annotationUpload(ctx, canvas, "appendDrawing", string(draft.Drawing)); err != nil {
			return err
		}
		meta, _ := json.Marshal(a)
		return d.annotationEval(ctx, canvas, "hearthAnnotation.restore("+string(meta)+")", nil)
	})
}

func (d *desktop) annotationUpload(ctx context.Context, s *browserAnnotationSession, method, value string) error {
	for len(value) > 0 {
		end := min(len(value), 65536)
		for end < len(value) && value[end]&0xc0 == 0x80 {
			end--
		}
		raw, _ := json.Marshal(value[:end])
		if err := d.annotationEval(ctx, s, "hearthAnnotation."+method+"("+string(raw)+")", nil); err != nil {
			return err
		}
		value = value[end:]
	}
	return nil
}

// Draft and queue edits transfer ownership in the same committed thread update.
// Collect removed references only after checking every remaining recovery path.
func (d *desktop) releaseUnusedAnnotationDrawings(before, after c.ChatThread) {
	var retired []json.RawMessage
	if before.DraftRevision != after.DraftRevision && !bytes.Equal(before.DraftDocument, after.DraftDocument) {
		retired = append(retired, before.DraftDocument)
	}
	for _, sub := range before.ComposerSubmissions {
		if !slices.ContainsFunc(after.ComposerSubmissions, func(current c.ChatComposerSubmission) bool { return current.CommandID == sub.CommandID }) {
			retired = append(retired, sub.Document)
		}
	}
	var files map[string]bool
	visit := func(raw json.RawMessage, retiring bool) {
		if !bytes.Contains(raw, []byte(`"browserAnnotation"`)) {
			return
		}
		for _, item := range core.ReadChatDocument("", raw).Contexts {
			a := item.BrowserAnnotation
			if a == nil || a.ImageID == "" {
				continue
			}
			path := annotationDraftPath(d.browser.root, after.ID, item.ID, a.ImageID)
			if retiring {
				if files == nil {
					files = make(map[string]bool)
				}
				files[path] = true
			} else {
				delete(files, path)
			}
		}
	}
	for _, raw := range retired {
		visit(raw, true)
	}
	if len(files) == 0 {
		return
	}
	visit(after.DraftDocument, false)
	for _, sub := range after.ComposerSubmissions {
		visit(sub.Document, false)
	}
	if queue := after.MessageQueue; queue != nil {
		for _, item := range queue.Items {
			visit(item.Document, false)
		}
	}
	if len(files) > 0 {
		d.runCloseWork(func() {
			for path := range files {
				_ = os.Remove(path)
			}
		})
	}
}
