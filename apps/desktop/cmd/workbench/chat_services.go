package main

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

const chatServicesInterval = 3 * time.Second

// chatServicesWatch follows the services of the Chat whose details card is on
// screen, and the plugins it used.
type chatServicesWatch struct {
	// target owns services and plugins.
	target   c.ChatResourcesRequest
	services []c.ChatService
	plugins  []c.ChatPlugin
	// pluginsRead is set once plugins were read for target. pluginsAppear is
	// set when the first plugin was used after that, so that its group opens
	// with an animation, unlike the one that is there as the card opens.
	pluginsRead, pluginsAppear bool
	readAt                     time.Time
	// stopping holds the services being stopped and those that have stopped.
	stopping map[string]bool
	fetching bool
	timer    *time.Timer
}

// show follows another Chat, of which nothing is known yet.
func (w *chatServicesWatch) show(target c.ChatResourcesRequest) {
	w.target, w.services, w.plugins = target, nil, nil
	w.pluginsRead, w.pluginsAppear = false, false
}

func sameChat(a, b c.ChatResourcesRequest) bool {
	return a.WorktreeID == b.WorktreeID && a.ThreadID == b.ThreadID && a.TabID == b.TabID
}

// chatServicesDemand names the Chat whose details card shows its services.
func (d *desktop) chatServicesDemand() (c.ChatResourcesRequest, bool) {
	var none c.ChatResourcesRequest
	if d.client == nil || d.data == nil || d.window == nil || !d.window.IsVisible() || d.window.IsMinimized() {
		return none, false
	}
	var target c.ChatResourcesRequest
	if tab, view := d.mainChatDetails(); tab != nil && view != nil {
		if !view.detailsLayoutReady || !view.detailsVisible() {
			return none, false
		}
		target = c.ChatResourcesRequest{WorktreeID: tab.WorktreeID, ThreadID: tab.ThreadID}
	} else if terminal := d.presentedTerminalDetails(); terminal != nil && terminal.detailsOpen && terminal.tab != nil {
		target = c.ChatResourcesRequest{WorktreeID: terminal.worktreeID, TabID: terminal.tab.ID}
	} else {
		return none, false
	}
	return target, d.chatWorktreeIsLocal(target.WorktreeID)
}

func (d *desktop) followChatServices() {
	w := &d.chatServices
	target, ok := d.chatServicesDemand()
	if !ok {
		return
	}
	if !sameChat(w.target, target) {
		w.show(target)
		if w.timer != nil {
			w.timer.Stop()
			w.timer = nil
		}
	}
	if w.fetching || w.timer != nil {
		return
	}
	w.fetching = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		services, err := d.client.ChatServices(ctx, target)
		var used []c.ChatPlugin
		var usedErr error
		if target.ThreadID != "" {
			used, usedErr = d.client.ChatPlugins(ctx, target.ThreadID)
		}
		mygo.RunOnMain(func() {
			w.fetching = false
			if !sameChat(w.target, target) {
				d.followChatServices()
				return
			}
			now := time.Now()
			if err == nil {
				changed := !reflect.DeepEqual(w.services, services) || slices.ContainsFunc(services, func(s c.ChatService) bool {
					return s.StartedAt != 0 && d.chatTaskElapsed(s, now) != d.chatTaskElapsed(s, w.readAt)
				})
				w.services, w.readAt = services, now
				if changed {
					d.window.Invalidate()
				}
			}
			if usedErr == nil {
				if !slices.Equal(w.plugins, used) {
					w.pluginsAppear = w.pluginsRead && len(w.plugins) == 0
					w.plugins = used
					d.window.Invalidate()
				}
				w.pluginsRead = true
			}
			var timer *time.Timer
			timer = time.AfterFunc(chatServicesInterval, func() {
				mygo.RunOnMain(func() {
					if w.timer != timer {
						return
					}
					w.timer = nil
					if _, ok := d.chatServicesDemand(); !ok {
						// Shown again later, the card waits for a fresh list.
						w.show(c.ChatResourcesRequest{})
						return
					}
					d.followChatServices()
				})
			})
			w.timer = timer
		})
	}()
}

func (d *desktop) stopChatService(service c.ChatService) {
	w := &d.chatServices
	if w.stopping[service.ID] {
		return
	}
	if w.stopping == nil {
		w.stopping = map[string]bool{}
	}
	w.stopping[service.ID] = true
	input := w.target
	input.ServiceIDs = []string{service.ID}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := d.client.StopChatServices(ctx, input)
		mygo.RunOnMain(func() {
			if err == nil {
				// The ID never names another process, so a list read before the
				// stop cannot bring the button back.
				w.services = slices.DeleteFunc(slices.Clone(w.services), func(s c.ChatService) bool { return s.ID == service.ID })
			} else {
				delete(w.stopping, service.ID)
				d.toastError(d.tr.ErrorTitlesStopService(), err, "userErrors.chat")
			}
			if w.timer != nil {
				w.timer.Stop()
				w.timer = nil
			}
			d.followChatServices()
			d.window.Invalidate()
		})
	}()
}

// backgroundTaskIcon tells a page, another server and a plain command apart.
func backgroundTaskIcon(listens, web bool) string {
	switch {
	case web:
		return "Globe02Icon"
	case listens:
		return "ServerStack01Icon"
	}
	return "ComputerTerminal01Icon"
}

func chatServiceIcon(service c.ChatService) string {
	return backgroundTaskIcon(len(service.Ports) > 0, slices.ContainsFunc(service.Ports, func(port c.ListeningPort) bool { return port.URL != "" }))
}

// chatTaskElapsed is how long a command has run, by the minute once it has run
// for one.
func (d *desktop) chatTaskElapsed(service c.ChatService, now time.Time) string {
	elapsed := now.Sub(time.UnixMilli(service.StartedAt))
	if elapsed >= time.Minute {
		elapsed = elapsed.Truncate(time.Minute)
	}
	return d.tr.Elapsed(elapsed)
}

// fitChatService decides what a listening task's row shows beside its whole name
// and its stop button: how long it has run gives way first when even the
// shortest form of its ports leaves no room, then the ports past limit.
func (d *desktop) fitChatService(ctx *n.Context, service c.ChatService, elapsed string) (shown string, limit int) {
	if len(service.Ports) == 0 {
		return elapsed, 0
	}
	const icon, stop, gap, padding, card = 16, 28, 6, 4 + 14, 2 * (4 + 1)
	width := func(text string) float32 {
		w, _ := ctx.MeasureText(0, n.Span{Text: text, Font: d.theme.UIFont, Size: d.theme.UIFontSize, Features: "tnum"})
		return w
	}
	room := chatDetailsCardWidth - card - padding - icon - stop - 3*gap - width(service.Name)
	least := 0
	if len(service.Ports) == 1 {
		least = 1 // A count would say less than the only port.
	}
	if elapsed != "" {
		if left := room - width(elapsed) - gap; d.portChipsWidth(ctx, service.Ports, least) <= left {
			shown, room = elapsed, left
		}
	}
	for limit = min(maxPortChips, len(service.Ports)); limit > least && d.portChipsWidth(ctx, service.Ports, limit) > room; {
		limit--
	}
	return shown, limit
}

// chatServiceDetails lists the background tasks of the Chat in its details
// card.
func (d *desktop) chatServiceDetails(ctx *n.Context) {
	w, t, tr := &d.chatServices, d.theme, d.tr
	target, ok := d.chatServicesDemand()
	if !ok || !sameChat(target, w.target) || len(w.services) == 0 {
		return
	}
	muted := t.Tokens.Color("muted-foreground")
	d.chatDetailsSeparator(ctx)
	n.Row(ctx).FillWidth().Height(chatDetailsRowHeight).PaddingX(14).AlignItems(n.Center).Children(func() {
		n.Text(ctx, tr.ChatDetailsBackgroundTasks()).SingleLine().Grow(1).MinWidth(0).TextColor(muted).Role(n.RoleHeading)
	})
	n.Scroll(ctx).Column().FillWidth().MaxHeight(6 * chatDetailsRowHeight).Children(func() {
		for _, service := range w.services {
			row := n.Row(ctx.Key(service.ID)).FillWidth().Shrink(0).Height(chatDetailsRowHeight).Padding(0, 4, 0, 14).Gap(6).AlignItems(n.Center)
			// One that serves a page opens it in the Browser.
			page := slices.IndexFunc(service.Ports, d.portOpens)
			if page >= 0 && d.chatPressableRow(row, service.Name) {
				d.usePort(service.Ports[page], func() {})
			}
			// A control that does something else than the row speaks for itself.
			ownTip := false
			elapsed := ""
			if service.StartedAt != 0 {
				elapsed = d.chatTaskElapsed(service, time.Now())
			}
			elapsed, limit := d.fitChatService(ctx, service, elapsed)
			row.Children(func() {
				n.Icon(ctx, icons.Get(chatServiceIcon(service), false)).Size(16, 16).Shrink(0).AccessHidden(true)
				name := n.Text(ctx, service.Name).SingleLine().Grow(1).MinWidth(0)
				if page < 0 {
					t.TooltipIfTruncated(ctx, name, name, service.Name)
				}
				if elapsed != "" {
					n.Text(ctx, elapsed).SingleLine().Shrink(0).TextColor(t.Tokens.Color("faint-foreground")).FontFeatures("tnum")
				}
				if page >= 0 && len(service.Ports) == 1 {
					port := service.Ports[0]
					if d.portChip(ctx.Key("port"), ":"+strconv.Itoa(port.Port), tr.ScriptsOpenPort(portAddress(port)), false).Clicked() {
						d.usePort(port, func() {})
					}
				} else {
					ports := n.Row(ctx.Key("ports")).Shrink(0).Gap(portChipGap).AlignItems(n.Center)
					ports.Children(func() { d.portChips(ctx, service.Ports, limit, func() {}) })
					ownTip = ports.Hovered()
				}
				if w.stopping[service.ID] {
					n.Row(ctx.Key("stopping")).Size(28, 28).Shrink(0).AlignItems(n.Center).Justify(n.Center).Children(func() {
						t.Spinner(ctx, tr.ScriptsStop(service.Name)).Size(14, 14)
					})
					return
				}
				button := t.Button(ctx.Key("stop"), u.ButtonOptions{Label: tr.ScriptsStop(service.Name), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
					n.Icon(ctx, icons.Filled("StopIcon")).Size(16, 16).AccessHidden(true)
				}})
				if button.Hovered() {
					ownTip = true
					button.TextColor(t.Tokens.Color("destructive"))
				}
				if button.Clicked() {
					d.stopChatService(service)
				}
			})
			if page >= 0 {
				t.TooltipWithOptions(ctx.Key("tip-"+service.ID), row, tr.ScriptsOpenPort(portAddress(service.Ports[page])), u.TooltipOptions{Hidden: ownTip})
			}
		}
	})
}
