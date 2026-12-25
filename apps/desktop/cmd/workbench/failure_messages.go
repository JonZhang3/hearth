package main

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// toastError reports a one-off action that failed. Title names the action, and
// the description gives the reason. Fallback chooses the rules that explain it.
func (d *desktop) toastError(title string, reason error, fallback string) {
	d.toastFailure("", title, d.tr.ExplainError(reason, fallback))
}

// toastFailure shows a failure that is already explained. A toast with the same
// ID is replaced. What the host reported opens in a toast that stays.
func (d *desktop) toastFailure(id, title string, message i18n.UserMessage) {
	if d.toasts == nil {
		return
	}
	options := u.ToastOptions{ID: id, Description: message.Text}
	if message.Unexplained {
		// The title already names the operation, which is all the text says.
		options.Description = ""
		if message.Detail != "" {
			options.Description = d.tr.UserErrorsUnexpected()
		}
	}
	if message.Detail != "" {
		options.Action = &u.ToastAction{Label: d.tr.UserErrorsShowDetails(), OnClick: func() {
			stay := time.Duration(0)
			d.toasts.Show(u.ToastError, title, u.ToastOptions{
				Description: message.Detail,
				Duration:    &stay,
				Action:      &u.ToastAction{Label: d.tr.EditorCopy(), OnClick: func() { mygo.Clipboard.WriteText(message.Detail) }},
			})
		}}
	}
	d.toasts.Show(u.ToastError, title, options)
}

// failureNotice shows a failure inside the dialog, panel or page it belongs to.
// Title may be empty where the surroundings name the operation.
func (d *desktop) failureNotice(ctx *n.Context, title string, message i18n.UserMessage) n.Element {
	return d.theme.Notice(ctx, u.NoticeOptions{
		Title: title, Text: message.Text, Detail: message.Detail,
		DetailLabel: d.tr.UserErrorsShowDetails(), CopyLabel: d.tr.EditorCopy(),
		Copy: func() { mygo.Clipboard.WriteText(message.Detail) },
	})
}

// errorNotice explains an error inside the dialog, panel or page it belongs to.
func (d *desktop) errorNotice(ctx *n.Context, reason error, fallback string) n.Element {
	return d.failureNotice(ctx, "", d.tr.ExplainError(reason, fallback))
}
