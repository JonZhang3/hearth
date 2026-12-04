package ui

import n "github.com/egoist/mygo/ui"

// AlertDialogOptions controls alert size and dismissal.
// Outside presses never dismiss an alert, and pending destructive work may veto Escape.
type AlertDialogOptions struct {
	Title, Description string
	Small              bool
	AnimateHeight      bool
	AllowDismiss       func(DialogDismissReason) bool
	// Footer builds the action controls in a footer anchored to the panel edge.
	Footer func()
}

// AlertDialogContent shares modal presence with Dialog without exposing its close button.
func (t *Theme) AlertDialogContent(ctx *n.Context, state *DialogState, open *bool, o AlertDialogOptions, content func(n.Element)) {
	width, _ := ctx.Size()
	maximum := float32(320)
	if !o.Small && width >= 640 {
		maximum = 384
	}
	dialog := DialogOptions{Title: o.Title, Description: o.Description, Width: maximum, HideCloseButton: true, AnimateHeight: o.AnimateHeight, AllowDismiss: func(reason DialogDismissReason) bool {
		return reason != DialogOutside && (o.AllowDismiss == nil || o.AllowDismiss(reason))
	}}
	if o.Footer != nil {
		dialog.footer = func() n.Element {
			footer := t.AlertDialogFooter(ctx.Key("dialog-footer"), o)
			footer.Children(o.Footer)
			return footer
		}
	}
	t.DialogContent(ctx, state, open, dialog, func(panel n.Element) {
		panel.Role(n.RoleAlertDialog).MaxWidth(maximum)
		content(panel)
	})
}

// AlertDialogTrigger records the explicit focus-return owner before opening.
func (t *Theme) AlertDialogTrigger(ctx *n.Context, open *bool, o ButtonOptions) n.Element {
	return t.DialogTrigger(ctx, open, o)
}

// AlertDialogPortal and Overlay remain in the presenting native window.
func (t *Theme) AlertDialogPortal(ctx *n.Context, content func()) { t.DialogPortal(ctx, content) }
func (t *Theme) AlertDialogOverlay(ctx *n.Context, opacity float32) n.Element {
	return t.DialogOverlay(ctx, opacity)
}

// AlertDialogHeader supports the source media column on desktop default alerts.
func (t *Theme) AlertDialogHeader(ctx *n.Context, o AlertDialogOptions, media func(), content func()) n.Element {
	width, _ := ctx.Size()
	start := width >= 640 && !o.Small
	root := n.Column(ctx).MinWidth(0).FillWidth().Gap(6)
	if start && media != nil {
		root.Row().Gap(16).AlignItems(n.Start)
	} else if !start {
		root.AlignItems(n.Center)
	}
	root.Children(func() {
		if media != nil {
			t.AlertDialogMedia(ctx).Children(media)
		}
		body := n.Column(ctx).MinWidth(0).Gap(6)
		if !start || media == nil {
			body.FillWidth()
		}
		if start && media != nil {
			body.Grow(1)
		}
		if !start {
			body.AlignItems(n.Center).TextAlign(n.Center)
		}
		body.Children(content)
	})
	return root
}
func (t *Theme) AlertDialogMedia(ctx *n.Context) n.Element {
	return n.Box(ctx).Size(40, 40).Shrink(0).Radius(RadiusLG).Margin(0, 0, 8, 0).Background(t.Tokens.Color("sunken")).Center()
}
func (t *Theme) AlertDialogTitle(ctx *n.Context, text string) n.Element {
	return t.DialogTitle(ctx, text).FillWidth().FixedLineHeight(t.UIFontSize + 10)
}
func (t *Theme) AlertDialogDescription(ctx *n.Context, text string) n.Element {
	e := t.DialogDescription(ctx, text).FillWidth().FixedLineHeight(t.UIFontSize + 6)
	width, _ := ctx.Size()
	if width < 768 {
		e.Balance()
	}
	return e
}
func (t *Theme) AlertDialogFooter(ctx *n.Context, o AlertDialogOptions) n.Element {
	return t.dialogFooter(ctx, o.Small)
}

// AlertDialogCancel receives the initial focus so Enter never defaults to deletion.
func (t *Theme) AlertDialogCancel(ctx *n.Context, open *bool, o AlertDialogOptions, button ButtonOptions) n.Element {
	if button.Variant == "" {
		button.Variant = ButtonOutline
	}
	e := t.Button(ctx, button).AutoFocus()
	if o.Small {
		e.Grow(1).Basis(0)
	}
	if e.Clicked() {
		dismissDialog(ctx, open, DialogOptions{AllowDismiss: o.AllowDismiss}, DialogCloseButton)
	}
	return e
}

// AlertDialogAction retains preventDefault semantics for asynchronous operations.
// keepOpen lets the owning action close only after a successful Runtime mutation.
func (t *Theme) AlertDialogAction(ctx *n.Context, open *bool, o AlertDialogOptions, button ButtonOptions, keepOpen bool) n.Element {
	e := t.Button(ctx, button)
	if o.Small {
		e.Grow(1).Basis(0)
	}
	if e.Clicked() && !keepOpen {
		dismissDialog(ctx, open, DialogOptions{AllowDismiss: o.AllowDismiss}, DialogCloseButton)
	}
	return e
}
