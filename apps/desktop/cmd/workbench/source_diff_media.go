package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp3"
	_ "github.com/egoist/mygo/audio/mp4"
	_ "github.com/egoist/mygo/audio/vorbis"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"golang.org/x/image/tiff"
)

const (
	diffPreviewLimit = 50 << 20
	// diffMediaRetained bounds the files whose decoded content stays in memory
	// after they scroll out of view.
	diffMediaRetained = 6
	// diffAnimationPixels bounds the frames of a GIF, which are all decoded at
	// once to a byte each. A longer one shows its first frame.
	diffAnimationPixels = 64_000_000
	diffPictureHeight   = 420
	diffPDFSplitWidth   = 640
)

// diffMedia presents the two versions of a file that has no text to compare.
type diffMedia struct {
	sides [2]diffMediaSide
	// picture shows an SVG drawn rather than as source.
	picture bool
	pdf     diffPDFState
}

// diffMediaSide holds one version. Its size outlives its content, so a file
// takes the same room when it scrolls back into view.
type diffMediaSide struct {
	source        *c.SourceControlDiffSide
	cancel        context.CancelFunc
	failed        bool
	unread        bool // failed before its content arrived
	width, height float32

	picture  n.ImageSource
	player   *n.VideoPlayer // a video, or an animated picture
	sound    *diffSound
	controls u.VideoControlsState
	pdf      filePDFState
	// played is whether it played in the last build, to see it start.
	played  bool
	ticking bool
	menu    u.ContextMenuState // of a picture
}

// diffSound adapts a decoded sound to the shared controls.
type diffSound struct{ *audio.Player }

func (diffSound) Ready() bool     { return true }
func (diffSound) Buffering() bool { return false }

func (s diffSound) ChangeVolume(volume float64) { s.SetVolume(volume) }
func (s diffSound) Rate() float64               { return s.Speed() }

func (s diffSound) ChangeRate(rate float64) {
	// Speech keeps its voice at any speed.
	s.SetPreservesPitch(rate != 1).SetSpeed(rate)
}

type diffPDFState struct {
	apart    bool
	leader   int
	row      int
	inset    float64
	x        float32
	narrow   int
	measured bool
}

// diffMediaStore stops what is no longer shown and bounds what stays decoded.
type diffMediaStore struct {
	visible, previous []*diffMedia
	recent            []*diffMedia // least recent first
	slots             chan struct{}
}

func (s *diffMediaStore) beginBuild() {
	s.previous, s.visible = s.visible, nil
}

// playOne pauses the other media when one starts, and reports whether it did.
// It needs every visible file, as the one playing may be anywhere among them.
func (s *diffMediaStore) playOne() bool {
	var started *diffMediaSide
	for _, m := range s.visible {
		for i := range m.sides {
			side := &m.sides[i]
			media := side.media()
			playing := media != nil && media.Playing()
			if playing && !side.played {
				started = side
			}
			side.played = playing
		}
	}
	paused := false
	if started != nil {
		for _, m := range s.visible {
			for i := range m.sides {
				if side := &m.sides[i]; side != started && side.played {
					side.pause()
					paused = true
				}
			}
		}
	}
	return paused
}

// endBuild reports whether it changed what the build showed.
func (s *diffMediaStore) endBuild() bool {
	for _, m := range s.previous {
		if !slices.Contains(s.visible, m) {
			m.hide()
		}
	}
	s.previous = nil
	for len(s.recent) > max(diffMediaRetained, len(s.visible)) {
		m := s.recent[0]
		s.recent = s.recent[1:]
		m.close()
	}
	return s.playOne()
}

func (s *diffMediaStore) show(m *diffMedia) {
	if slices.Contains(s.visible, m) {
		return
	}
	s.visible = append(s.visible, m)
	if i := slices.Index(s.recent, m); i >= 0 {
		s.recent = slices.Delete(s.recent, i, i+1)
	}
	s.recent = append(s.recent, m)
}

// update takes new versions, keeping a side whose content is the same unless
// reading it failed, which a streamed video only does while it plays.
func (m *diffMedia) update(result *c.SourceControlDiff) {
	for i, next := range []*c.SourceControlDiffSide{result.Old, result.New} {
		side := &m.sides[i]
		lost := side.unread || side.streams() && side.player != nil && side.player.Err() != nil
		if !lost && !side.pdf.unread && side.source != nil && next != nil && side.source.Version == next.Version && side.source.MimeType == next.MimeType {
			side.source = next
			continue
		}
		side.close()
		side.width, side.height = 0, 0
		side.source = next
	}
}

func (m *diffMedia) hide() {
	for i := range m.sides {
		side := &m.sides[i]
		side.pause()
		side.pdf.hide()
	}
}

func (m *diffMedia) close() {
	for i := range m.sides {
		m.sides[i].close()
	}
}

func (s *diffMediaSide) close() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.player != nil {
		s.player.Close()
	}
	if s.sound != nil {
		s.sound.Close()
	}
	s.pdf.close()
	*s = diffMediaSide{source: s.source, width: s.width, height: s.height, ticking: s.ticking}
}

func (s *diffMediaSide) media() u.MediaPlayer {
	switch {
	case s.sound != nil:
		return s.sound
	case s.player != nil && s.kind() == "video":
		return u.VideoMedia{VideoPlayer: s.player}
	}
	return nil
}

func (s *diffMediaSide) pause() {
	if media := s.media(); media != nil && media.Playing() {
		media.Pause()
	}
	s.played = false
}

// kind is how the version is shown, or "" when it can only be described.
func (s *diffMediaSide) kind() string {
	if s.source == nil || s.source.LFSMissing {
		return ""
	}
	if s.source.MimeType == "application/pdf" {
		return "pdf"
	}
	kind, _, _ := strings.Cut(s.source.MimeType, "/")
	if kind == "image" || kind == "video" || kind == "audio" {
		return kind
	}
	return ""
}

// streams is whether the version plays as it is read. A repository version is
// unpacked whole first.
func (s *diffMediaSide) streams() bool { return s.kind() == "video" && s.source.Object == "" }

func (s *diffMediaSide) tooLarge() bool { return !s.streams() && s.source.Size > diffPreviewLimit }

func sourceDiffPicture(result *c.SourceControlDiff) bool {
	return slices.ContainsFunc([]*c.SourceControlDiffSide{result.Old, result.New}, func(side *c.SourceControlDiffSide) bool {
		return side != nil && strings.HasPrefix(side.MimeType, "image/")
	})
}

// loadDiffMedia reads and decodes one version, at most two at a time across
// every Diff.
func (d *desktop) loadDiffMedia(worktree, path string, s *diffMediaSide) {
	if s.cancel != nil || s.failed || s.kind() == "" || s.tooLarge() {
		return
	}
	if d.diffMedia.slots == nil {
		d.diffMedia.slots = make(chan struct{}, 2)
	}
	slots := d.diffMedia.slots
	kind, source := s.kind(), *s.source
	read := func(ctx context.Context) ([]byte, error) {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		defer func() { <-slots }()
		// Waiting for the other files takes none of this one's time.
		ctx, stop := context.WithTimeout(ctx, 90*time.Second)
		defer stop()
		prefix := kind + "/"
		if kind == "pdf" {
			prefix = source.MimeType
		}
		return d.readPreview(ctx, c.FileRequest{WorktreeID: worktree, RelativePath: path, Object: source.Object}, prefix, diffPreviewLimit)
	}
	if kind == "pdf" {
		if s.pdf.ctx == nil {
			d.openPDF(&s.pdf, read)
		}
		return
	}
	life, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	if s.streams() {
		d.streamDiffVideo(life, worktree, path, s)
		return
	}
	go func() {
		data, err := read(life)
		unread := err != nil
		var picture n.ImageSource
		var player *n.VideoPlayer
		var sound *audio.Player
		if err == nil {
			switch kind {
			case "image":
				picture, player, err = decodeDiffPicture(source.MimeType, data)
			case "audio":
				sound, err = audio.OpenStream(bytes.NewReader(data))
			}
		}
		mygo.RunOnMain(func() {
			if err == nil && kind == "video" && life.Err() == nil {
				player, err = video.OpenData(data)
			}
			if life.Err() != nil {
				if player != nil {
					player.Close()
				}
				if sound != nil {
					sound.Close()
				}
				return
			}
			s.failed, s.unread = err != nil, unread
			s.picture, s.player = picture, player
			if sound != nil {
				s.sound = &diffSound{sound}
			}
			switch {
			case picture != nil:
				s.width, s.height = n.ImageSize(picture)
			case player != nil && kind == "image":
				player.SetLoop(true)
			case player != nil:
				player.Pause()
			}
			d.window.Invalidate()
		})
	}()
}

// streamDiffVideo plays the Worktree's file as it is read, until life ends.
func (d *desktop) streamDiffVideo(life context.Context, worktree, path string, s *diffMediaSide) {
	go func() {
		ctx, stop := context.WithTimeout(life, 45*time.Second)
		defer stop()
		stream, err := d.openWorktreeVideo(ctx, worktree, path)
		context.AfterFunc(life, func() { d.videoStreams.close(stream) })
		mygo.RunOnMain(func() {
			if life.Err() != nil {
				return
			}
			s.unread = err != nil
			if err == nil {
				s.player, err = video.OpenURL(stream.url)
			}
			if s.failed = err != nil; !s.failed {
				s.player.Pause()
			}
			d.window.Invalidate()
		})
	}()
}

// decodeDiffPicture returns a still picture, or a player for an animated one.
func decodeDiffPicture(mimeType string, data []byte) (n.ImageSource, *n.VideoPlayer, error) {
	still := func(source n.ImageSource) (n.ImageSource, *n.VideoPlayer, error) {
		if source == nil {
			return nil, nil, errors.New("unsupported image")
		}
		return source, nil, nil
	}
	animated := func(open func([]byte) (n.VideoDecoder, error)) (n.ImageSource, *n.VideoPlayer, error) {
		// The frames are composed at full size, so the picture limit applies.
		if size, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || size.Width <= 0 || size.Height <= 0 || size.Width > 24_000_000/size.Height {
			return nil, nil, errors.New("unsupported image")
		}
		if mimeType == "image/gif" && gifPixels(data) > diffAnimationPixels {
			return still(decodePreviewBitmap(data))
		}
		decoder, err := open(data)
		if err != nil {
			return still(decodePreviewBitmap(data))
		}
		player, err := n.NewVideoPlayer(decoder)
		return nil, player, err
	}
	switch mimeType {
	case "image/svg+xml":
		svg, err := n.ParseSVG(data)
		if err != nil {
			return nil, nil, err
		}
		return svg, nil, nil
	case "image/gif":
		return animated(n.NewGIFDecoder)
	case "image/png", "image/apng":
		if bytes.Contains(data, []byte("acTL")) {
			return animated(n.NewAPNGDecoder)
		}
	case "image/x-icon", "image/vnd.microsoft.icon":
		var largest n.ImageSource
		var width int
		for _, entry := range iconImages(data) {
			if icon := decodeIcon(entry); icon != nil && icon.Bounds().Dx() > width {
				largest, width = n.NewBitmap(icon), icon.Bounds().Dx()
			}
		}
		return still(largest)
	case "image/tiff":
		size, err := tiff.DecodeConfig(bytes.NewReader(data))
		if err != nil || size.Width <= 0 || size.Height <= 0 || size.Width > 24_000_000/size.Height {
			return nil, nil, errors.New("unsupported image")
		}
		picture, err := tiff.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, nil, err
		}
		return n.NewBitmap(picture), nil, nil
	}
	return still(decodePreviewBitmap(data))
}

// gifPixels counts the pixels of every frame without decoding them.
func gifPixels(data []byte) int {
	const header, descriptor = 13, 10
	if len(data) < header {
		return 0
	}
	table := func(flags byte) int {
		if flags&0x80 == 0 {
			return 0
		}
		return 3 << (flags&7 + 1)
	}
	pixels, at := 0, header+table(data[10])
	for at < len(data) {
		switch data[at] {
		case 0x21: // an extension
			at += 2
		case 0x2c: // a frame
			if at+descriptor > len(data) {
				return pixels
			}
			pixels += int(binary.LittleEndian.Uint16(data[at+5:])) * int(binary.LittleEndian.Uint16(data[at+7:]))
			at += descriptor + table(data[at+9]) + 1
		default:
			return pixels
		}
		for at < len(data) && data[at] != 0 {
			at += 1 + int(data[at])
		}
		at++
	}
	return pixels
}

// decodeIcon decodes one picture of an ICO file: a PNG, or a BMP without
// its file header, whose height counts a mask below the picture.
func decodeIcon(data []byte) image.Image {
	const infoHeader = 40
	decode := func(data []byte) image.Image {
		size, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || size.Height <= 0 || size.Width <= 0 || size.Width > 24_000_000/size.Height {
			return nil
		}
		picture, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil
		}
		return picture
	}
	if len(data) < infoHeader || binary.LittleEndian.Uint32(data) != infoHeader {
		return decode(data)
	}
	width, height := int(binary.LittleEndian.Uint32(data[4:])), int(binary.LittleEndian.Uint32(data[8:]))/2
	if width <= 0 || height <= 0 || width > 256 || height > 256 {
		return nil
	}
	bits := binary.LittleEndian.Uint16(data[14:])
	if bits == 32 {
		pixels := data[infoHeader:]
		if len(pixels) < width*height*4 {
			return nil
		}
		picture := image.NewNRGBA(image.Rect(0, 0, width, height))
		for y := range height {
			for x := range width {
				from, to := pixels[((height-1-y)*width+x)*4:], picture.Pix[picture.PixOffset(x, y):]
				to[0], to[1], to[2], to[3] = from[2], from[1], from[0], from[3]
			}
		}
		return picture
	}
	colors := int(binary.LittleEndian.Uint32(data[32:]))
	if colors == 0 && bits <= 8 {
		colors = 1 << bits
	}
	if colors > 256 {
		return nil
	}
	const fileHeader = 14
	file := make([]byte, fileHeader, fileHeader+len(data))
	copy(file, "BM")
	binary.LittleEndian.PutUint32(file[2:], uint32(fileHeader+len(data)))
	binary.LittleEndian.PutUint32(file[10:], uint32(fileHeader+infoHeader+4*colors))
	file = append(file, data...)
	binary.LittleEndian.PutUint32(file[fileHeader+8:], uint32(height))
	return decode(file)
}

// sourceDiffContent shows a change that is not shown as text.
func (d *desktop) sourceDiffContent(ctx *n.Context, v *sourceDiffView, src c.GitDiffSource, f *sourceDiffFile) {
	t, tr, result, m := d.theme, d.tr, f.result, &f.media
	if result.Old == nil && result.New == nil {
		label := map[string]string{"binary": tr.SourceControlDiffBinaryDescription(), "too-large": tr.SourceControlDiffTooLargeDescription(), "missing": tr.SourceControlDiffMissingDescription(), c.SourceControlDiffExpired: tr.SourceControlDiffExpiredDescription()}[result.State]
		n.Text(ctx, label).Padding(8)
		return
	}
	shown := m.shownSides(result)
	if result.State == "submodule" {
		d.sourceDiffSubmodule(ctx, m, shown)
		return
	}
	media := result.State == "binary" || m.picture
	if media {
		for _, i := range shown {
			d.loadDiffMedia(cmp.Or(src.Checkout, v.tab.In()), sourceDiffSidePath(src, result, i), &m.sides[i])
		}
		d.diffMedia.show(m)
	}
	if media && !slices.ContainsFunc(shown, func(i int) bool { return m.sides[i].kind() != "pdf" }) {
		d.sourceDiffPDF(ctx, m, shown)
		return
	}
	body := n.Column(ctx).FillWidth().MinWidth(0).Padding(12).Gap(16).AlignItems(n.Center)
	width := max(1, body.Bounds().W-24)
	scale := m.pictureScale(shown, width)
	body.Children(func() {
		if result.State == "too-large" {
			n.Text(ctx, tr.SourceControlDiffTooLargeDescription()).TextColor(t.Tokens.Color("muted-foreground"))
		}
		for _, i := range shown {
			side := &m.sides[i]
			column := n.Column(ctx.Key(i)).FillWidth().MinWidth(0).Gap(8).AlignItems(n.Center)
			column.Children(func() {
				d.sourceDiffSideHeading(ctx, side, i, len(shown) > 1)
				if media {
					d.sourceDiffMediaSide(ctx, column, m, i, scale, cmp.Or(src.Checkout, v.tab.In()), sourceDiffSidePath(src, result, i))
				}
			})
		}
	})
}

// sourceDiffSidePath is the path a version of the file has or had.
func sourceDiffSidePath(src c.GitDiffSource, result *c.SourceControlDiff, i int) string {
	switch {
	case i == 1:
	case result.PreviousPath != "":
		return result.PreviousPath
	case src.PreviousPath != nil && *src.PreviousPath != "":
		return *src.PreviousPath
	}
	return src.Path
}

// sourceDiffPictureSource is one version of a picture. Only the Worktree's has a
// file of its own.
func (d *desktop) sourceDiffPictureSource(worktree, file, object string) pictureSource {
	source := pictureSource{name: path.Base(file), chat: d.captureChat, load: func() ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		return d.readPreview(ctx, c.FileRequest{WorktreeID: worktree, RelativePath: file, Object: object}, "image/", diffPreviewLimit)
	}}
	if object == "" {
		source.locate = d.worktreePicture(worktree, file)
	}
	return source
}

// shownSides lists the versions to show: one when the other does not exist or
// holds the same content.
func (m *diffMedia) shownSides(result *c.SourceControlDiff) []int {
	switch {
	case result.New == nil:
		return []int{0}
	case result.Old == nil || result.Unchanged:
		return []int{1}
	}
	return []int{0, 1}
}

// pictureScale is shared by both versions, so that a change of size shows.
func (m *diffMedia) pictureScale(shown []int, width float32) float32 {
	var w, h float32
	for _, i := range shown {
		w, h = max(w, m.sides[i].width), max(h, m.sides[i].height)
	}
	if w <= 0 || h <= 0 {
		return 1
	}
	return min(1, width/w, diffPictureHeight/h)
}

func (d *desktop) sourceDiffSideLabel(i int) string {
	if i == 0 {
		return d.tr.SourceControlDiffOld()
	}
	return d.tr.SourceControlDiffNew()
}

func (d *desktop) sourceDiffSideHeading(ctx *n.Context, side *diffMediaSide, i int, named bool) {
	t := d.theme
	details := []string{}
	if side.width > 0 {
		details = append(details, fmt.Sprintf("%.0f × %.0f", side.width, side.height))
	}
	if count := side.pages(); count > 0 {
		details = append(details, d.tr.SourceControlDiffPages(count))
	}
	details = append(details, formatTransferBytes(float64(side.source.Size)))
	n.Row(ctx).MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
		if named {
			n.Text(ctx, d.sourceDiffSideLabel(i)).Shrink(0).FontWeight(500)
		}
		n.Text(ctx, strings.Join(details, " · ")).SingleLine().MinWidth(0).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
	})
}

func (s *diffMediaSide) pages() int {
	if s.pdf.doc == nil {
		return 0
	}
	return len(s.pdf.doc.Pages)
}

// problem says why this version cannot be shown, or "".
func (d *desktop) sourceDiffSideProblem(s *diffMediaSide) string {
	switch {
	case s.source.LFSMissing:
		return d.tr.SourceControlDiffLfsMissing()
	case s.kind() == "":
		return ""
	case s.tooLarge():
		return d.tr.SourceControlDiffPreviewTooLarge()
	case s.failed || s.pdf.failed || s.player != nil && s.player.Err() != nil:
		return d.tr.SourceControlDiffPreviewUnavailable()
	}
	return ""
}

func (d *desktop) sourceDiffMediaSide(ctx *n.Context, column n.Element, m *diffMedia, i int, scale float32, worktree, path string) {
	t, s := d.theme, &m.sides[i]
	if problem := d.sourceDiffSideProblem(s); problem != "" {
		n.Text(ctx, problem).TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
		return
	}
	label := d.sourceDiffSideLabel(i)
	frame := func(children func()) {
		box := n.Box(ctx).Radius(u.RadiusLG).BorderWidth(1).BorderColor(t.Tokens.Color("edge")).Shrink(0)
		box.Children(children)
		if s.kind() == "image" {
			d.pictureMenu(ctx, &s.menu, box, func() pictureSource { return d.sourceDiffPictureSource(worktree, path, s.source.Object) })
		}
	}
	switch s.kind() {
	case "image", "video":
		if s.player != nil {
			// A player learns its size once its first picture is built.
			if w, h := s.player.Size(); w > 0 && h > 0 && (s.width != float32(w) || s.height != float32(h)) {
				s.width, s.height = float32(w), float32(h)
				ctx.AnimationFrame()
			}
		}
		w, h := max(1, s.width*scale), max(1, s.height*scale)
		if s.width <= 0 {
			w, h = 160, 96
		}
		if s.picture == nil && s.player == nil {
			t.Skeleton(ctx).Size(w, h)
			return
		}
		player := s.player
		screen := func() {
			d.openVideoScreen(player, &s.controls, label, func() bool {
				if s.player != player {
					return false
				}
				// Its row may leave the list as the window grows.
				d.diffMedia.show(m)
				return true
			})
		}
		frame(func() {
			if s.picture != nil {
				n.Image(ctx, s.picture).Size(w, h).Shrink(0).Radius(u.RadiusLG).Label(label)
				return
			}
			if s.kind() == "video" {
				d.videoPicture(ctx, player, w, h, label, screen)
				return
			}
			n.Video(ctx, player).Size(w, h).Shrink(0).Fit(n.Contain).Radius(u.RadiusLG).Label(label)
		})
		if s.kind() == "video" {
			d.mediaBar(ctx, column, &s.controls, s.media(), screen, false)
		}
	case "pdf":
		// Only a rename between formats pairs a document with a picture.
		n.Text(ctx, d.tr.SourceControlDiffPreviewUnavailable()).TextColor(t.Tokens.Color("muted-foreground"))
	case "audio":
		if s.sound == nil {
			t.Skeleton(ctx).Height(40).FillWidth().MaxWidth(u.VideoControlsWidth)
			return
		}
		d.mediaBar(ctx, column, &s.controls, s.sound, nil, false)
		// Nothing else builds the window as a sound plays.
		if s.sound.Playing() && !s.ticking {
			s.ticking = true
			time.AfterFunc(250*time.Millisecond, func() {
				mygo.RunOnMain(func() {
					s.ticking = false
					d.window.Invalidate()
				})
			})
		}
	}
}

func (d *desktop) sourceDiffSubmodule(ctx *n.Context, m *diffMedia, shown []int) {
	t := d.theme
	n.Column(ctx).FillWidth().Padding(12).Gap(6).Children(func() {
		for _, i := range shown {
			source := m.sides[i].source
			n.Row(ctx.Key(i)).Gap(8).AlignItems(n.Center).Children(func() {
				if len(shown) > 1 {
					n.Text(ctx, d.sourceDiffSideLabel(i)).Shrink(0).FontWeight(500)
				}
				if source.Commit != "" {
					n.Text(ctx, source.Commit[:min(len(source.Commit), 12)]).Font(t.CodeFont).FontSize(t.CodeFontSize).Label(source.Commit)
				} else {
					n.Text(ctx, formatTransferBytes(float64(source.Size))).FontFeatures("tnum")
				}
				if source.Dirty {
					n.Text(ctx, d.tr.SourceControlDiffSubmoduleDirty()).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
		}
	})
}

// sourceDiffEncoding names the encodings a text was converted from.
func (d *desktop) sourceDiffEncoding(ctx *n.Context, result *c.SourceControlDiff) {
	var names []string
	converted := false
	for _, side := range []*c.SourceControlDiffSide{result.Old, result.New} {
		if side == nil {
			continue
		}
		name := side.Encoding
		converted = converted || name != ""
		if name == "" {
			name = "UTF-8"
		}
		names = append(names, name)
	}
	if converted {
		n.Text(ctx, strings.Join(slices.Compact(names), " → ")).Padding(6, 12).FontSize(d.theme.CaptionFontSize()).TextColor(d.theme.Tokens.Color("muted-foreground"))
	}
}

// sourceDiffPDF shows the old document beside the new one. A narrow Diff shows
// one at a time, at the same page.
func (d *desktop) sourceDiffPDF(ctx *n.Context, m *diffMedia, shown []int) {
	t, tr, state := d.theme, d.tr, &m.pdf
	_, windowH := ctx.Size()
	body := n.Column(ctx).FillWidth().MinWidth(0).Height(min(900, max(360, windowH*.7)))
	width := body.Bounds().W
	columns := shown
	if narrow := len(shown) > 1 && width > 0 && width < diffPDFSplitWidth; narrow {
		columns = []int{shown[state.narrow]}
	}
	for _, i := range shown {
		if slices.Contains(columns, i) {
			d.showPDF(&m.sides[i].pdf)
		} else if pdf := &m.sides[i].pdf; pdf.doc != nil && !pdf.hidden {
			pdf.hide()
		}
	}
	ready := slices.ContainsFunc(columns, func(i int) bool { return m.sides[i].pdf.doc != nil })
	zoom := func(change func(*filePDFState)) {
		for _, i := range shown {
			if m.sides[i].pdf.doc != nil {
				change(&m.sides[i].pdf)
			}
		}
	}
	lead := &m.sides[columns[0]].pdf
	if slices.Contains(columns, state.leader) {
		lead = &m.sides[state.leader].pdf
	}
	body.Children(func() {
		n.Row(ctx).FillWidth().Shrink(0).Padding(4, 8).Gap(2).AlignItems(n.Center).Children(func() {
			if len(shown) > 1 && len(columns) == 1 {
				before := state.narrow
				t.SegmentedChoice(ctx, &state.narrow, tr.SourceControlDiffVersion(), false, tr.SourceControlDiffOld(), tr.SourceControlDiffNew())
				if before != state.narrow {
					// The other document opens at the page being read.
					state.leader = shown[before]
					state.follow(&m.sides[shown[before]].pdf, &m.sides[shown[state.narrow]].pdf)
					state.leader = shown[state.narrow]
					ctx.AnimationFrame()
				}
			}
			n.Box(ctx).Grow(1)
			if len(columns) > 1 {
				label, icon := tr.SourceControlDiffUnsyncScroll(), "Link01Icon"
				if state.apart {
					label, icon = tr.SourceControlDiffSyncScroll(), "LinkOffIcon"
				}
				if d.sourceIcon(ctx, label, icon, !ready).Clicked() {
					state.apart = !state.apart
				}
			}
			if d.sourceIcon(ctx, tr.BrowserZoomOut(), "MinusSignIcon", !ready).Clicked() {
				scale := min(5, max(.25, lead.scale*.8))
				zoom(func(s *filePDFState) { s.zoom = scale })
			}
			if d.sourceIcon(ctx, tr.BrowserZoomIn(), "Add01Icon", !ready).Clicked() {
				scale := min(5, max(.25, lead.scale*1.25))
				zoom(func(s *filePDFState) { s.zoom = scale })
			}
			if d.sourceIcon(ctx, d.pdfFitWidthLabel(), "ArrowLeftRightIcon", !ready).Clicked() {
				zoom(func(s *filePDFState) { s.fitCurrentPage(0) })
			}
		})
		n.Row(ctx).FillWidth().Grow(1).MinHeight(0).Children(func() {
			for position, i := range columns {
				if position > 0 {
					n.Box(ctx).Width(1).FillHeight().Shrink(0).Background(t.Tokens.Color("edge"))
				}
				side := &m.sides[i]
				column := n.Column(ctx.Key(i)).Grow(1).Basis(0).MinWidth(0).FillHeight()
				if column.Hovered() || column.FocusWithin() {
					state.lead(i)
				}
				column.Children(func() {
					n.Box(ctx).Padding(4, 12).Shrink(0).Children(func() {
						d.sourceDiffSideHeading(ctx, side, i, len(shown) > 1)
					})
					if problem := d.sourceDiffSideProblem(side); problem != "" {
						n.Text(ctx, problem).Padding(8, 12).TextColor(t.Tokens.Color("muted-foreground"))
						return
					}
					if side.pdf.doc == nil {
						n.Box(ctx).Padding(8, 12).FillWidth().Children(func() { t.Skeleton(ctx).Height(96).FillWidth() })
						return
					}
					d.pdfPages(ctx.Key("pages"), &side.pdf)
				})
			}
		})
	})
	if len(columns) > 1 && !state.apart {
		leader := &m.sides[columns[0]].pdf
		follower := &m.sides[columns[1]].pdf
		if state.leader == columns[1] {
			leader, follower = follower, leader
		}
		if state.moved(leader) && state.follow(leader, follower) {
			ctx.AnimationFrame()
		}
	}
}

// lead names the document being scrolled, which the other one follows. Only
// the one under the pointer leads, so a shorter document at its end does not
// pull the longer one back.
func (s *diffPDFState) lead(side int) {
	if s.leader != side {
		s.leader, s.measured = side, false
	}
}

// moved is whether the leading document scrolled since the last call.
func (s *diffPDFState) moved(leader *filePDFState) bool {
	if leader.doc == nil {
		return false
	}
	row, inset, ready := leader.list.ScrollAnchor()
	if !ready || leader.scale <= 0 {
		return false
	}
	inset /= leader.scale
	same := s.row == row && math.Abs(s.inset-inset) < .01 && s.x == leader.scroll.X
	// A document that just took the lead has not moved yet.
	started := !s.measured
	s.row, s.inset, s.x, s.measured = row, inset, leader.scroll.X, true
	return !same && !started
}

// follow puts follower at the place leader shows: the same page, as far down
// it as a share of its height.
func (s *diffPDFState) follow(leader, follower *filePDFState) bool {
	if leader.doc == nil || follower.doc == nil || leader.scale <= 0 || follower.scale <= 0 {
		return false
	}
	row, inset, ready := leader.list.ScrollAnchor()
	if !ready || row >= len(leader.doc.Pages) {
		return false
	}
	share := inset / (leader.doc.Pages[row].Height * leader.scale)
	if last := len(follower.doc.Pages) - 1; row > last {
		row, share = last, 1
	}
	follower.list.RestoreScrollAnchor(row, share*follower.doc.Pages[row].Height*follower.scale)
	follower.scroll.X = leader.scroll.X
	return true
}
