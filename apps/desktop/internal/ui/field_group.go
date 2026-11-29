package ui

import native "github.com/egoist/mygo/ui"

// FieldLayoutOptions preserves the original group's orientation and validation.
// Disabled belongs to the associated controls and labels, not to a layout group.
type FieldLayoutOptions struct {
	Horizontal bool
	Invalid    bool
}

// FieldGroup spaces related fields without introducing an extra accessibility group.
func (t *Theme) FieldGroup(c *native.Context) native.Element {
	return native.Column(c).WidthPercent(100).Gap(16).Role(native.RoleNone)
}

// Field groups controls and their descriptions. Horizontal fields align centrally;
// callers can override AlignItems for the source's top-aligned compound fields.
func (t *Theme) Field(c *native.Context, o FieldLayoutOptions) native.Element {
	var e native.Element
	if o.Horizontal {
		e = native.Row(c).AlignItems(native.Center)
	} else {
		e = native.Column(c).AlignItems(native.Stretch)
	}
	e.WidthPercent(100).Gap(8).Role(native.RoleGroup)
	if o.Invalid {
		e.TextColor(t.Tokens.Color("destructive"))
	}
	return e
}

// LabelOptions carries source disabled context and supports compound label content.
// Associate the result through control.LabelledBy(label), retaining native focus,
// activation and disabled ownership rather than invoking business actions here.
type LabelOptions struct {
	Disabled bool
	Children func()
}

// Label renders the shared label style without a separate keyboard stop.
func (t *Theme) Label(c *native.Context, text string, o LabelOptions) native.Element {
	e := native.Row(c).AlignItems(native.Center).Gap(8).FontSize(t.UIFontSize).LineHeight(1).FontWeight(500).Unselectable().Role(native.RoleNone).Label(text)
	if o.Disabled {
		e.Disabled(true).DimDisabled(false).Opacity(.5)
	}
	e.Children(func() {
		if text != "" {
			native.Text(c, text)
		}
		if o.Children != nil {
			o.Children()
		}
	})
	return e
}

// FieldLabel retains the standalone label semantics with the field's snug leading.
func (t *Theme) FieldLabel(c *native.Context, text string, o LabelOptions) native.Element {
	return t.Label(c, text, o).LineHeight(1.375)
}

// FieldDescription uses the original relative text-xs scale and normal leading.
// Associate it with a control using DescribedBy when the original caller does so.
func (t *Theme) FieldDescription(c *native.Context, text string) native.Element {
	return native.Text(c, text).FontSize(t.CaptionFontSize()).LineHeight(1.5).TextColor(t.Tokens.Color("muted-foreground"))
}

// FieldError announces errors through the native alert role. Its presence does not
// implicitly disable a field or change the caller's validation/submit policy.
func (t *Theme) FieldError(c *native.Context, text string) native.Element {
	return native.Text(c, text).FontSize(t.CaptionFontSize()).LineHeight(1.5).TextColor(t.Tokens.Color("destructive")).Role(native.RoleAlert)
}
