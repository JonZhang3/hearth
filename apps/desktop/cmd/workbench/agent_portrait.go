package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"strconv"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

// agentAvatarOwners is the picture that each role has now or had last.
type agentAvatarOwners struct {
	list    []c.AgentAvatarOwner
	loading bool
	// stale asks for another read after the one that is loading.
	stale bool
}

// loadAgentAvatarOwners reads which picture belongs to which role.
func (d *desktop) loadAgentAvatarOwners() {
	s := &d.agentAvatarOwners
	if d.client == nil {
		return
	}
	if s.loading {
		s.stale = true
		return
	}
	s.loading, s.stale = true, false
	go func() {
		var owners []c.AgentAvatarOwner
		err := d.client.Request(context.Background(), c.AgentAvatarListMethod, map[string]any{}, &owners)
		mygo.RunOnMain(func() {
			s.loading = false
			if err == nil {
				s.list = owners
			}
			if s.stale {
				d.loadAgentAvatarOwners()
			}
			d.invalidateWindows()
		})
	}()
}

// profileAvatar is the ID of the picture to show for the role of an Agent.
func (d *desktop) profileAvatar(profile *c.AgentProfile) string {
	return c.CurrentAgentAvatar(d.agentAvatarOwners.list, profile.ID, profile.Name, profile.Avatar)
}

// referenceAvatar is the ID of the picture to show for a role that a message names,
// or empty if it names a plain agent.
func (d *desktop) referenceAvatar(reference *c.ChatFileContext) string {
	return c.CurrentAgentAvatar(d.agentAvatarOwners.list, reference.ProfileID, reference.Profile, reference.Avatar)
}

// agentPicture is the picture of a role, or nil while an uploaded one loads and
// when it is gone.
func (d *desktop) agentPicture(id string) n.ImageSource {
	if picture := assets.AgentAvatar(id); picture != nil {
		return picture
	}
	if !c.UploadedAgentAvatar(id) {
		return nil
	}
	if picture, requested := d.agentAvatarImages[id]; requested {
		return picture
	}
	if d.agentAvatarImages == nil {
		d.agentAvatarImages = map[string]n.ImageSource{}
	}
	d.agentAvatarImages[id] = nil
	go func() {
		var stored c.AgentAvatar
		if d.client.Request(context.Background(), c.AgentAvatarReadMethod, c.AgentAvatar{ID: id}, &stored) != nil {
			return
		}
		picture, err := n.DecodeBitmap(stored.Data)
		if err != nil {
			return
		}
		mygo.RunOnMain(func() {
			d.agentAvatarImages[id] = picture
			d.invalidateWindows()
		})
	}()
	return nil
}

// agentPortrait shows a role's picture in a circle. Without one it shows the
// Provider the role works with.
func (d *desktop) agentPortrait(ctx *n.Context, id, kind string, size float32) n.Element {
	t := d.theme
	portrait := n.Box(ctx).Size(size, size).Shrink(0).Radius(size / 2).Clip().Center().Background(t.Tokens.Color("sunken")).TextColor(t.Tokens.Color("foreground")).AccessHidden(true)
	return portrait.Children(func() {
		if picture := d.agentPicture(id); picture != nil {
			n.Image(ctx, picture).Size(size, size).Fit(n.Cover)
			return
		}
		d.agentMark(ctx, kind, size*.55)
	})
}

// What an uploaded picture may be, and how large the part of it is that the
// dialog shows.
const (
	avatarFileLimit          = 10 << 20
	avatarPixelLimit         = 50_000_000
	avatarSourceSide         = 1024
	avatarCropSide   float32 = 240
	avatarZoomLimit          = 4
)

// errAvatarPicture marks a file that can't become an avatar.
var errAvatarPicture = errors.New("unsupported avatar picture")

// avatarCrop is the picture the user is fitting into the circle.
type avatarCrop struct {
	dialog  u.DialogState
	open    bool
	saving  bool
	row     string // The key of the role's row.
	picture image.Image
	bitmap  *n.Bitmap
	zoom    []float64
	// x and y are the point of the picture at the circle's middle, from 0 to 1.
	x, y float64
}

// span is how much of the picture's width and height the circle covers.
func (crop *avatarCrop) span() (w, h float64) {
	size := crop.picture.Bounds()
	side := float64(min(size.Dx(), size.Dy())) / crop.zoom[0]
	return side / float64(size.Dx()), side / float64(size.Dy())
}

// settle keeps the circle inside the picture.
func (crop *avatarCrop) settle() {
	w, h := crop.span()
	crop.x = max(w/2, min(1-w/2, crop.x))
	crop.y = max(h/2, min(1-h/2, crop.y))
}

// render draws what is in the circle's square at the size an avatar has.
func (crop *avatarCrop) render() ([]byte, error) {
	w, h := crop.span()
	b := crop.picture.Bounds()
	at := func(x, y float64) image.Point {
		return b.Min.Add(image.Pt(int(x*float64(b.Dx())+.5), int(y*float64(b.Dy())+.5)))
	}
	from := image.Rectangle{Min: at(crop.x-w/2, crop.y-h/2), Max: at(crop.x+w/2, crop.y+h/2)}
	avatar := image.NewRGBA(image.Rect(0, 0, c.AgentAvatarSize, c.AgentAvatarSize))
	draw.CatmullRom.Scale(avatar, avatar.Bounds(), crop.picture, from, draw.Src, nil)
	var out bytes.Buffer
	err := png.Encode(&out, avatar)
	return out.Bytes(), err
}

// readAvatarPicture reads a picture the user chose, upright and no larger than an
// avatar can make use of.
func readAvatarPicture(path string) (image.Image, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > avatarFileLimit {
		return nil, errAvatarPicture
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	size, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" && format != "jpeg" && format != "webp" || size.Width <= 0 || size.Height <= 0 || size.Width > avatarPixelLimit/size.Height {
		return nil, errAvatarPicture
	}
	picture, err := decodePicture(data)
	if err != nil {
		return nil, errAvatarPicture
	}
	b := picture.Bounds()
	longest := max(b.Dx(), b.Dy())
	scale := min(1, float64(avatarSourceSide)/float64(longest))
	small := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), picture, b, draw.Src, nil)
	return small, nil
}

// uploadAvatar lets the user choose a picture for a role and opens the dialog
// that fits it into the circle.
func (d *desktop) uploadAvatar(row *agentModelSetting) {
	mygo.App.Focus()
	tr := d.tr
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: tr.SettingsProvidersAgentModelsAvatarUpload(),
			Filters: []mygo.FileFilter{{Name: "PNG, JPEG, WebP", Extensions: []string{"png", "jpg", "jpeg", "webp"}}}})
		if err == nil && len(paths) == 0 {
			return
		}
		var picture image.Image
		if err == nil {
			picture, err = readAvatarPicture(paths[0])
		}
		mygo.RunOnMain(func() {
			if err != nil {
				d.avatarFailed(err)
				return
			}
			d.settings.providers.agentModels.crop = avatarCrop{open: true, row: row.key, picture: picture, bitmap: n.NewBitmap(picture), zoom: []float64{1}, x: .5, y: .5}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) avatarFailed(err error) {
	if errors.Is(err, errAvatarPicture) {
		d.toastFailure("", d.tr.ErrorTitlesAgentAvatar(), i18n.UserMessage{Text: d.tr.SettingsProvidersAgentModelsAvatarInvalid()})
		return
	}
	d.toastError(d.tr.ErrorTitlesAgentAvatar(), err, "userErrors.files")
}

// saveAvatarCrop stores what the circle shows and gives it to the role.
func (d *desktop) saveAvatarCrop() {
	crop := &d.settings.providers.agentModels.crop
	crop.saving = true
	row, fitted := crop.row, *crop
	go func() {
		var stored c.AgentAvatar
		data, err := fitted.render()
		if err == nil {
			err = d.client.Request(context.Background(), c.AgentAvatarSaveMethod, c.AgentAvatar{Data: data}, &stored)
		}
		mygo.RunOnMain(func() {
			crop.saving = false
			if err != nil {
				d.avatarFailed(err)
			} else {
				crop.open = false
				for _, other := range d.settings.providers.agentModels.rows {
					if other.key == row {
						other.Avatar = stored.ID
						d.commitAgentModels()
					}
				}
			}
			d.window.Invalidate()
		})
	}()
}

// avatarCropDialog fits an uploaded picture into the circle: drag it, or zoom.
func (d *desktop) avatarCropDialog(ctx *n.Context) {
	crop := &d.settings.providers.agentModels.crop
	if crop.picture == nil {
		return
	}
	t, tr := d.theme, d.tr
	title := tr.SettingsProvidersAgentModelsAvatarAdjust()
	t.DialogContent(ctx.Key("avatar-crop"), &crop.dialog, &crop.open, u.DialogOptions{Title: title, Width: 340, CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !crop.saving }}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title) })
		n.Column(ctx).FillWidth().Gap(16).AlignItems(n.Center).Children(func() {
			frame := n.Box(ctx.Key("frame")).Size(avatarCropSide, avatarCropSide).Cursor(n.CursorGrab).Label(title)
			w, h := crop.span()
			if dx, dy, down := frame.Dragged(); down && !crop.saving {
				crop.x -= float64(dx/avatarCropSide) * w
				crop.y -= float64(dy/avatarCropSide) * h
			}
			crop.settle()
			frame.Draw(func(p *n.Painter, r n.Rect) {
				p.Clip(r, u.RadiusXL, func() {
					p.Fill(r, t.Tokens.Color("sunken"), 0)
					size := n.Rect{W: r.W / float32(w), H: r.H / float32(h)}
					size.X, size.Y = r.X+r.W/2-size.W*float32(crop.x), r.Y+r.H/2-size.H*float32(crop.y)
					p.Image(crop.bitmap, size, n.Contain)
					// What stays outside the circle fades.
					veil := new(n.Path).MoveTo(r.X, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close().
						Circle(r.X+r.W/2, r.Y+r.H/2, r.W/2).FillRule(n.EvenOdd)
					p.FillPath(veil, t.Tokens.Color("popover").Alpha(.62))
				})
			})
			n.Box(ctx).Width(avatarCropSide).Children(func() {
				t.Slider(ctx.Key("zoom"), &crop.zoom, u.SliderOptions{Label: tr.SettingsProvidersAgentModelsAvatarZoom(), Min: 1, Max: avatarZoomLimit, Step: .01, Disabled: crop.saving})
			})
		})
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: crop.saving}).Clicked() {
				crop.open = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsAvatarUse(), Disabled: crop.saving}).Clicked() {
				d.saveAvatarCrop()
			}
		})
	})
}

// agentAvatarPicker is a role's picture on its page. It opens the pictures that
// come with Hearth and the way to upload one.
func (d *desktop) agentAvatarPicker(ctx *n.Context, row *agentModelSetting, kind string) {
	s, t, tr := &d.settings.providers.agentModels, d.theme, d.tr
	const size, badge, choice = 80, 26, 48
	label := tr.SettingsProvidersAgentModelsAvatar()
	button := t.ButtonBase(ctx.Key("avatar"), false).Label(label).HasPopup(n.PopupDialog).Expanded(s.avatarOpen).Size(size, size).Shrink(0).Radius(size / 2)
	button.Children(func() {
		d.agentPortrait(ctx, row.Avatar, kind, size)
		pencil := n.Box(ctx).Absolute().Right(-2).Bottom(-2).Size(badge, badge).Radius(badge/2).Center().Background(t.Tokens.Color("popover")).
			Border(1, t.Tokens.Color("edge")).TextColor(t.Tokens.Color("muted-foreground"))
		pencil.Children(func() {
			n.Icon(ctx, icons.Get("PencilEdit02Icon", false)).Size(14, 14).AccessHidden(true)
		})
	})
	if t.Tooltip(ctx, button, label).Clicked() {
		s.avatarOpen = !s.avatarOpen
	}
	// The popover's own border is part of its width.
	const columns, gap, padding, border = 7, 10, 16, 1
	t.MorphPopover(ctx, &s.avatarPopover, button, &s.avatarOpen, columns*choice+(columns-1)*gap+2*(padding+border), label, func() {
		n.Row(ctx).FillWidth().Wrap().Gap(gap).Padding(padding).Children(func() {
			for i, id := range assets.AgentAvatars {
				option := t.ButtonBase(ctx.Key(id), false).Role(n.RoleRadio).Label(tr.SettingsProvidersAgentModelsAvatarPreset(strconv.Itoa(i+1))).AccessSelected(id == row.Avatar).
					Size(choice, choice).Shrink(0).Radius(choice / 2)
				if id == row.Avatar {
					option.Draw(func(p *n.Painter, r n.Rect) {
						ring := n.Rect{X: r.X - 3, Y: r.Y - 3, W: r.W + 6, H: r.H + 6}
						p.Stroke(ring, t.Tokens.Color("primary"), ring.W/2, 2)
					})
				}
				option.Children(func() { d.agentPortrait(ctx, id, "", choice) })
				if option.Clicked() {
					row.Avatar, s.avatarOpen = id, false
					d.commitAgentModels()
				}
			}
		})
		t.Separator(ctx, false, true)
		n.Box(ctx).FillWidth().Padding(6).Children(func() {
			upload := t.Button(ctx.Key("upload"), u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsAvatarUpload(), Variant: u.ButtonGhost, Children: func() {
				n.Icon(ctx, icons.Get("CloudUploadIcon", false)).Size(16, 16).AccessHidden(true)
				n.Text(ctx, tr.SettingsProvidersAgentModelsAvatarUpload())
			}}).FillWidth()
			if upload.Clicked() {
				s.avatarOpen = false
				d.uploadAvatar(row)
			}
		})
	}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 8, TrapFocus: true, Unpadded: true})
}
