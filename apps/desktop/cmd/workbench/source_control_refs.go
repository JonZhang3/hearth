package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sourceRefs struct {
	comparisonOpen                         bool
	comparisonQuery                        string
	comparisonPopup                        u.MorphPopoverState
	comparisonCommand                      u.CommandState
	historyFiltersOpen, historyScopeOpen   bool
	historyFiltersPopup, historyScopePopup u.MorphPopoverState
	historyAuthorQuery, historyDatePreset  string
	historySearchTimer                     *time.Timer
	historySearchRevision                  uint64
	historyAuthorCommand                   u.CommandState

	resizingSection                      string
	resizeHeight                         float32
	loaded                               map[string]bool
	history                              c.SourceControlHistory
	historyQuery, historyFrom, historyTo string
	historyAuthors                       []string
	historySelection                     *c.ViewSourceControlState
	historyContext                       c.SourceControlHistoryContext
	historyLoading                       bool
	historyGeneration                    int
	historyAutoCursor                    string
	historyPageFilter                    c.SourceControlHistoryFilter
	commits                              map[string][]c.SourceControlChange
	expandedCommits, loadingCommitFiles  map[string]bool
	historyFolders                       map[string]bool
	historyWorktreeExpanded              bool
	branches                             []c.SourceControlBranch
	branchQuery                          string
	remotes                              []c.SourceControlRemote
	remotesLoading, remotesReady         bool
	comparison                           *c.SourceControlComparison
	comparisonTarget                     string
	comparisonFailure                    i18n.UserMessage
	comparisonRequestTarget              string
	comparisonRequest                    uint64
	comparisonPending                    bool
	dialog                               sourceRefDialog
	switcher                             sourceBranchSwitch
	commitList, branchList, remoteList   n.ListState
}

type sourceRefDialog struct {
	clearPushURL, track                   bool
	pending                               bool
	failure                               i18n.UserMessage
	choices, remoteChoices                []u.SelectOption
	state                                 u.DialogState
	open                                  bool
	method, descriptionArg, value, second string
	request                               c.SourceControlRequest
	destructive                           bool
}

func sourceRead[T any](d *desktop, s *sourceWorktree, method string, in c.SourceControlRequest, done func(T, error)) {
	in.WorktreeID = s.id
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		var result T
		err := d.client.Request(ctx, method, in, &result)
		mygo.RunOnMain(func() { done(result, err); d.window.Invalidate() })
	}()
}

// keepRepositoryPrefs sets the panel's preferences that only make sense for one repository
// to those of from. The others are about the panel itself.
func keepRepositoryPrefs(p *c.ViewSourceControlState, from c.ViewSourceControlState) {
	p.TargetBranch, p.HistoryRefFilter, p.HistoryFollowComparison = from.TargetBranch, from.HistoryRefFilter, from.HistoryFollowComparison
	p.CollapsedBranchPaths, p.CollapsedChangeAreas = from.CollapsedBranchPaths, from.CollapsedChangeAreas
}

// sourcePanelPrefs are the presented view's preferences for the panel. The view keeps those
// about a repository for its own only; those of another one last until Hearth quits.
func (d *desktop) sourcePanelPrefs(s *sourceWorktree) c.ViewSourceControlState {
	prefs := d.data.Session.Sidebar.SourceControl
	if d.data.Session.WorktreeID != s.id {
		if s.beside == nil {
			s.beside = &c.ViewSourceControlState{HistoryRefFilter: c.SourceControlHistoryRefFilter{Mode: "auto"}, HistoryFollowComparison: true}
		}
		keepRepositoryPrefs(&prefs, *s.beside)
	}
	return prefs
}

func (d *desktop) sourcePrefs(s *sourceWorktree, edit func(*c.ViewSourceControlState)) {
	if d.data.Session == nil || !d.viewShows(s.id) {
		return
	}
	beside := d.data.Session.WorktreeID != s.id
	if beside {
		prefs := d.sourcePanelPrefs(s)
		edit(&prefs)
		s.beside = &prefs
	}
	d.changeChatView(d.data.Session.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
		next := *current
		edit(&next.Sidebar.SourceControl)
		if beside {
			keepRepositoryPrefs(&next.Sidebar.SourceControl, current.Sidebar.SourceControl)
		}
		return &next, nil
	})
}

func (d *desktop) sourceSection(ctx *n.Context, s *sourceWorktree, id, label string, count int, contents func()) {
	prefs := d.data.Session.Sidebar.SourceControl
	collapsed := slices.Contains(prefs.CollapsedSections, id)
	t := d.theme
	var saved *int
	minimum := 160
	switch id {
	case "commits":
		saved = prefs.SectionHeights.Commits
	case "branches":
		saved = prefs.SectionHeights.Branches
	case "remotes":
		saved = prefs.SectionHeights.Remotes
		minimum = 144
	}
	r := &s.refs
	headerHeight := float32(32)
	if id != "changes" {
		headerHeight++
	}
	section := n.Column(ctx).Key("source-section-" + id).MinHeight(headerHeight).FillWidth().Clip()
	if collapsed {
		section.Height(headerHeight).MaxHeight(headerHeight).Shrink(0)
	} else {
		switch {
		case r.resizingSection == id:
			section.Height(r.resizeHeight).Shrink(1)
		case saved != nil:
			section.Height(float32(*saved)).Shrink(1)
		case id == "changes":
			section.Grow(2)
		default:
			section.Grow(1)
		}
	}
	section.Children(func() {
		if id != "changes" {
			n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
		}
		header := n.Row(ctx).AlignItems(n.Center).FillWidth().Height(32).Shrink(0).PaddingX(4).Radius(u.RadiusLG)
		fill := n.Transparent
		if header.Hovered() {
			fill = t.Tokens.Color("state-hover")
		}
		header.Background(header.AnimateColor("hover", fill, t.Tokens.Animation("motion-fast", "easing-standard")))
		header.Children(func() {
			countText := fmt.Sprint(count)
			if count < 0 {
				countText = "…"
			}
			trigger := t.ButtonBase(ctx, false).Grow(1).MinWidth(0).FillHeight().Justify(n.Start).AlignItems(n.Center).
				Gap(4).PaddingX(6).Radius(u.RadiusLG).Label(label + " " + countText).Expanded(!collapsed).
				TextColor(t.Tokens.Color("foreground")).FocusRingOffset(-2)
			trigger.Children(func() {
				chevron := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Shrink(0)
				angle := float32(0)
				if collapsed {
					angle = -90
				}
				chevron.Rotate(chevron.AnimateTo("fold", angle, t.Tokens.Animation("motion-base", "easing-standard")))
				n.Text(ctx, label).SingleLine().MinWidth(0).FontWeight(500)
				n.Text(ctx, countText).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			})
			if trigger.Clicked() {
				d.sourcePrefs(s, func(p *c.ViewSourceControlState) {
					p.CollapsedSections = slices.DeleteFunc(slices.Clone(p.CollapsedSections), func(value string) bool { return value == id })
					if !collapsed {
						p.CollapsedSections = append(p.CollapsedSections, id)
					}
				})
			}
			switch id {
			case "changes":
				if stats := s.status.WorktreeLineStats; stats != nil && (stats.Additions > 0 || stats.Deletions > 0) {
					summary := n.Row(ctx).Gap(6).Shrink(0).AlignItems(n.Center)
					summary.Children(func() {
						if stats.Additions > 0 {
							n.Text(ctx, "+"+d.formatCount(stats.Additions)).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("git-added"))
						}
						if stats.Deletions > 0 {
							n.Text(ctx, "−"+d.formatCount(stats.Deletions)).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("git-deleted"))
						}
					})
					t.Tooltip(ctx, summary, d.tr.SourceControlHistoryWorktreeChanges())
				}
				d.sourceChangeMenu(ctx, s)
			case "branches":
				if d.sourceIcon(ctx, d.tr.SourceControlCreateBranch(), "GitBranchPlusIcon", s.branchCreationBlocked()).Clicked() {
					d.openSourceCreateBranch(s, "HEAD", "HEAD")
				}
			case "remotes":
				if d.sourceIcon(ctx, d.tr.SourceControlAddRemote(), "Add01Icon", s.busy || s.statusFailure.Text != "" || s.status.Operation != "none").Clicked() {
					d.openSourceAddRemote(s)
				}
				if d.sourceIcon(ctx, d.tr.SourceControlFetchAll(), "Download04Icon", s.busy || len(r.remotes) == 0).Clicked() {
					d.sourceAction(s, "git.remote", c.SourceControlRequest{Action: "fetch-all"})
				}
			case "commits":
				d.sourceHistoryControls(ctx, s)
			}
		})
		body := n.Column(ctx).Key("section-body").FillWidth().MinHeight(0).Grow(1).Clip()
		target := float32(1)
		if collapsed {
			target = 0
			body.Height(0).MaxHeight(0).Grow(0)
		}
		alpha := body.AnimateTo("presence", target, n.Animation{Duration: 180 * time.Millisecond, Ease: n.CubicBezier(.2, 0, 0, 1)})
		body.Opacity(alpha).IgnoreInput(collapsed).AccessHidden(collapsed)
		if !collapsed {
			body.Children(contents)
		}
		if !collapsed && id != "changes" {
			tr := d.tr
			handle := n.Box(ctx).Key("resize-" + id).Absolute().Top(0).Left(0).Right(0).Height(6).ZIndex(10).Cursor(n.CursorResizeRow).Role(n.RoleSeparator).Label(tr.SourceControlResizeSection(label)).Orientation(n.Horizontal).Focusable()
			commit := func(height float32) {
				value := int(max(float32(minimum), min(4096, height)))
				d.sourcePrefs(s, func(p *c.ViewSourceControlState) {
					switch id {
					case "commits":
						p.SectionHeights.Commits = &value
					case "branches":
						p.SectionHeights.Branches = &value
					case "remotes":
						p.SectionHeights.Remotes = &value
					}
				})
			}
			if _, dy, down := handle.Dragged(); down {
				if r.resizingSection != id {
					r.resizingSection = id
					r.resizeHeight = max(float32(minimum), section.LayoutBounds().H)
				}
				_, h := ctx.Size()
				r.resizeHeight = max(float32(minimum), min(h-180, r.resizeHeight-dy))
				ctx.Invalidate()
			} else if r.resizingSection == id {
				r.resizingSection = ""
				commit(r.resizeHeight)
			}
			if handle.Shortcut(0, n.KeyUp) {
				commit(section.LayoutBounds().H + 8)
			}
			if handle.Shortcut(0, n.KeyDown) {
				commit(section.LayoutBounds().H - 8)
			}
		}
	})
}

func (d *desktop) sourceHistoryPreferences(s *sourceWorktree) *c.ViewSourceControlState {
	r := &s.refs
	if r.historySelection == nil {
		value := d.sourcePanelPrefs(s)
		value.HistoryRefFilter.Refs = slices.Clone(value.HistoryRefFilter.Refs)
		r.historySelection = &value
	}
	return r.historySelection
}

func (d *desktop) refreshSourceHistory(s *sourceWorktree, appendPage bool) {
	r := &s.refs
	if appendPage && (r.historyLoading || r.historySearchTimer != nil || r.history.NextCursor == nil) {
		return
	}
	r.historyGeneration++
	generation := r.historyGeneration
	r.historyLoading = true
	after, before := sourceHistoryDates(r, time.Now())
	input := c.SourceControlRequest{Filter: c.SourceControlHistoryFilter{Query: strings.TrimSpace(r.historyQuery), AuthorEmails: slices.Clone(r.historyAuthors), After: after, Before: before}}
	handle := func(value c.SourceControlHistory, err error) {
		if generation != r.historyGeneration {
			return
		}
		r.historyLoading = false
		if err != nil {
			s.failure = d.tr.ExplainError(err, "userErrors.git")
			return
		}
		if appendPage {
			r.history.Items = append(r.history.Items, value.Items...)
			r.history.NextCursor = value.NextCursor
		} else {
			r.history = value
			r.historyAutoCursor = ""
			r.historyPageFilter = input.Filter
		}
	}
	if appendPage {
		input.Cursor, input.Scope = *r.history.NextCursor, r.history.Scope
		input.Filter = r.historyPageFilter
		sourceRead(d, s, "git.history", input, handle)
		return
	}
	p := d.sourceHistoryPreferences(s)
	selection := c.SourceControlHistorySelection{Mode: p.HistoryRefFilter.Mode, Refs: slices.Clone(p.HistoryRefFilter.Refs)}
	if selection.Mode == "auto" && p.HistoryFollowComparison && r.comparisonTarget != "" {
		selection.Mode = "comparison"
		target := r.comparisonTarget
		selection.Target = &target
	}
	sourceRead(d, s, "git.historyContext", c.SourceControlRequest{Selection: &selection}, func(value c.SourceControlHistoryContext, err error) {
		if generation != r.historyGeneration {
			return
		}
		if err != nil {
			handle(c.SourceControlHistory{}, err)
			return
		}
		r.historyContext = value
		input.Scope = &value.Scope
		sourceRead(d, s, "git.history", input, handle)
	})
}

func (d *desktop) setSourceHistoryFilter(s *sourceWorktree, filter c.SourceControlHistoryRefFilter) {
	p := d.sourceHistoryPreferences(s)
	p.HistoryRefFilter = filter
	d.sourcePrefs(s, func(next *c.ViewSourceControlState) { next.HistoryRefFilter = filter })
	d.refreshSourceHistory(s, false)
}

func (d *desktop) setSourceRefDialog(r *sourceRefs, dialog sourceRefDialog) {
	dialog.state = r.dialog.state
	dialog.open = true
	r.dialog = dialog
}

func (d *desktop) openSourcePushTo(s *sourceWorktree) {
	if s.status.Branch == nil || s.status.Head == nil || len(s.refs.remotes) == 0 {
		return
	}
	branch := *s.status.Branch
	choices := make([]u.SelectOption, 0, len(s.refs.remotes))
	for _, remote := range s.refs.remotes {
		choices = append(choices, u.SelectOption{Value: remote.Name, Label: remote.Name})
	}
	var remoteName string
	if len(choices) == 1 {
		remoteName = choices[0].Value
	}
	d.setSourceRefDialog(&s.refs, sourceRefDialog{
		value:         branch,
		remoteChoices: choices, method: "git.remote", track: s.status.Upstream == nil,
		request: c.SourceControlRequest{Action: "push-to", Remote: remoteName,
			ExpectedSource: &c.SourceControlPushSource{Branch: branch, Head: *s.status.Head}},
	})
}

// sourceRefDialogText resolves action labels without changing the open form's draft.
func (d *desktop) sourceRefDialogText(dialog *sourceRefDialog) (title, description, label, secondLabel string) {
	tr := d.tr
	arg := dialog.descriptionArg
	switch dialog.method {
	case "git.createTag":
		commit := dialog.request.Commit
		return tr.SourceControlCreateTag(), tr.SourceControlCreateTagDescription(commit[:min(len(commit), 8)]), tr.SourceControlTagName(), tr.SourceControlCommitMessageOptional()
	case "git.branch":
		switch dialog.request.Action {
		case "create":
			return tr.SourceControlCreateBranch(), tr.SourceControlCreateBranchDescription(arg), tr.SourceControlLocalBranchName(), ""
		case "rename":
			return tr.SourceControlRenameBranch(), "", tr.SourceControlLocalBranchName(), ""
		case "delete":
			return tr.SourceControlDeleteBranchTitle(), arg, "", ""
		case "set-upstream":
			return tr.SourceControlSetUpstream(), "", tr.SourceControlRemoteBranch(), ""
		case "checkout-tracking":
			return tr.SourceControlCheckoutTracking(), tr.SourceControlCheckoutTrackingDescription(arg), tr.SourceControlLocalBranchName(), ""
		}
	case "git.remote":
		switch dialog.request.Action {
		case "add":
			return tr.SourceControlAddRemote(), tr.SourceControlRemoteFormDescription(), tr.SourceControlRemoteName(), tr.SourceControlRemoteUrl()
		case "rename":
			return tr.SourceControlRenameRemote(), "", tr.SourceControlRemoteName(), ""
		case "edit":
			return tr.SourceControlEditRemote(), "", tr.SourceControlRemoteUrl(), tr.SourceControlRemotePushUrl()
		case "remove":
			return tr.SourceControlRemoveRemote(), tr.SourceControlRemoveRemoteDescription(dialog.request.Remote), "", ""
		case "delete-branch":
			return tr.SourceControlDeleteRemoteBranch(), tr.SourceControlDeleteRemoteBranchDescription(arg), "", ""
		case "force-push":
			return tr.SourceControlForcePush(), dialog.request.Remote, "", ""
		case "push-to":
			if len(dialog.remoteChoices) > 0 {
				description = tr.SourceControlPushToDescription()
			}
			return tr.SourceControlPushTo(), description, tr.SourceControlRemoteBranch(), ""
		case "publish":
			return tr.SourceControlPublishRemote(), tr.SourceControlPublishRemoteDescription(), tr.SourceControlSelectPublishRemote(), ""
		}
	}
	return "", "", "", ""
}

func (d *desktop) sourceRefDialog(ctx *n.Context, s *sourceWorktree) {
	dialog, t, tr := &s.refs.dialog, d.theme, d.tr
	title, description, label, secondLabel := d.sourceRefDialogText(dialog)
	creatingBranch := dialog.method == "git.branch" && dialog.request.Action == "create"
	settingUpstream := dialog.method == "git.branch" && dialog.request.Action == "set-upstream"
	createBlocked := creatingBranch && s.branchCreationBlocked()
	addingRemote := dialog.method == "git.remote" && dialog.request.Action == "add"
	addBlocked := addingRemote && (s.status == nil || s.statusFailure.Text != "" || s.status.Operation != "none")
	t.DialogContent(ctx, &dialog.state, &dialog.open, u.DialogOptions{Title: title, Description: description, CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !dialog.pending }}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, title)
			if description != "" {
				t.DialogDescription(ctx, description)
			}
		})
		if len(dialog.remoteChoices) > 0 {
			n.Text(ctx, tr.SourceControlPublishRemote()).FontWeight(500)
			t.SelectChoiceWithOptions(ctx, &dialog.request.Remote, dialog.remoteChoices, u.SelectChoiceOptions{
				Label: tr.SourceControlPublishRemote(), Placeholder: tr.SourceControlSelectPublishRemote(), Disabled: dialog.pending,
				OnValueChange: func([]string) {
					if settingUpstream {
						dialog.value = ""
					}
				},
			}).FillWidth()
		}
		submitted := false
		upstreamValid := !settingUpstream
		if addingRemote {
			disabled := dialog.pending || s.busy
			t.FieldGroup(ctx).Children(func() {
				for _, field := range []struct {
					label string
					value *string
				}{{label, &dialog.value}, {secondLabel, &dialog.second}} {
					t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
						label := t.FieldLabel(ctx, field.label, u.LabelOptions{Disabled: disabled})
						input := t.Input(ctx, field.value, u.FieldOptions{Label: field.label, Disabled: disabled}).LabelledBy(label)
						submitted = input.Submitted() || submitted
					})
				}
				t.Field(ctx, u.FieldLayoutOptions{Horizontal: true}).Children(func() {
					label := tr.SourceControlFetchAfterAdd()
					state := n.CheckOff
					if dialog.request.Fetch {
						state = n.CheckOn
					}
					checkbox := t.Checkbox(ctx, &state, u.CheckboxOptions{Label: label, Disabled: disabled})
					checkbox.LabelledBy(t.FieldLabel(ctx, label, u.LabelOptions{Disabled: disabled}))
					dialog.request.Fetch = state == n.CheckOn
				})
			})
		} else if settingUpstream {
			var branches []u.SelectOption
			for _, remote := range s.refs.remotes {
				if remote.Name == dialog.request.Remote {
					for _, branch := range remote.Branches {
						if branch != "HEAD" {
							branches = append(branches, u.SelectOption{Value: branch, Label: branch})
							upstreamValid = upstreamValid || branch == dialog.value
						}
					}
					break
				}
			}
			n.Text(ctx, label).FontWeight(500)
			t.SelectChoiceWithOptions(ctx, &dialog.value, branches, u.SelectChoiceOptions{
				Label: label, Placeholder: tr.SourceControlSelectRemoteBranch(), Disabled: dialog.pending || len(branches) == 0,
			}).FillWidth()
		} else if label != "" {
			if dialog.request.Action == "checkout-tracking" || dialog.request.Action == "push-to" {
				n.Text(ctx, label).FontWeight(500)
			}
			if len(dialog.choices) > 0 {
				t.SelectChoiceWithOptions(ctx, &dialog.value, dialog.choices, u.SelectChoiceOptions{Label: label, Disabled: dialog.pending}).FillWidth()
			} else {
				placeholder := label
				if creatingBranch {
					placeholder = ""
				}
				input := t.Input(ctx, &dialog.value, u.FieldOptions{Label: label, Placeholder: placeholder, Disabled: dialog.pending || createBlocked}).FillWidth()
				submitted = input.Submitted() || submitted
			}
		}
		if secondLabel != "" && !addingRemote {
			input := t.Input(ctx, &dialog.second, u.FieldOptions{Label: secondLabel, Placeholder: secondLabel, Disabled: dialog.pending}).FillWidth()
			submitted = input.Submitted() || submitted
		}
		if dialog.request.Action == "edit" {
			label := tr.SourceControlRemotePushUrl() + " · " + tr.CommonDelete()
			if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonToggle, Size: "sm", Selected: dialog.clearPushURL, Disabled: dialog.pending}).Clicked() {
				dialog.clearPushURL = !dialog.clearPushURL
			}
		}
		if dialog.request.Action == "push-to" {
			t.MotionCheckbox(ctx, &dialog.track, u.MotionCheckboxOptions{Label: tr.SourceControlSetUpstream(), Disabled: dialog.pending})
		}
		if dialog.failure.Text != "" {
			d.failureNotice(ctx, "", dialog.failure)
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: dialog.pending}).Clicked() {
				dialog.open = false
			}
			variant := u.ButtonDefault
			if dialog.destructive {
				variant = u.ButtonDestructive
			}
			missingRemote := len(dialog.remoteChoices) > 0 && dialog.request.Remote == ""
			confirmLabel := title
			if creatingBranch {
				confirmLabel = tr.CommonConfirm()
			}
			missingPrimary := label != "" && strings.TrimSpace(dialog.value) == "" &&
				(dialog.request.Action != "edit" || !dialog.clearPushURL && strings.TrimSpace(dialog.second) == "")
			missingURL := addingRemote && strings.TrimSpace(dialog.second) == ""
			disabled := s.busy || d.resourceRestartActive() || dialog.pending || createBlocked || addBlocked || missingRemote || missingPrimary || missingURL || !upstreamValid
			confirm := t.Button(ctx, u.ButtonOptions{Label: confirmLabel, Variant: variant, Disabled: disabled})
			if !disabled && (confirm.Clicked() || submitted) {
				in := dialog.request
				value, second := strings.TrimSpace(dialog.value), strings.TrimSpace(dialog.second)
				switch dialog.method {
				case "git.branch":
					switch in.Action {
					case "checkout-tracking", "create":
						in.Branch = value
					case "rename":
						in.NewName = value
					case "set-upstream":
						in.Upstream = "refs/remotes/" + in.Remote + "/" + value
					}
				case "git.createTag":
					in.Name, in.Message = value, second
				case "git.remote":
					switch in.Action {
					case "add":
						in.Remote, in.URL = value, second
					case "edit":
						in.URL = value
						if dialog.clearPushURL {
							in.PushURL = new("")
						} else if second != "" {
							in.PushURL = &second
						}
					case "rename":
						in.NewName = value
					case "push-to":
						in.Branch, in.SetUpstream = value, dialog.track
					case "publish":
						if in.Remote == "" {
							in.Remote = value
						}
					}
				}
				if d.runSourceAction(s, dialog.method, in, false, func(err error) {
					dialog.pending = false
					if err == nil {
						dialog.open = false
					}
				}) {
					dialog.pending, dialog.failure = true, i18n.UserMessage{}
				}
			}
		})
	})
}

func (d *desktop) loadSourceBranches(s *sourceWorktree) {
	r := &s.refs
	if !r.loaded["branches"] {
		r.loaded["branches"] = true
		sourceRead(d, s, "git.branches", c.SourceControlRequest{}, func(rows []c.SourceControlBranch, err error) {
			if err != nil {
				s.failure = d.tr.ExplainError(err, "userErrors.git")
			} else {
				r.branches = rows
			}
		})
	}
}

func (d *desktop) sourceBranchesPanel(ctx *n.Context, s *sourceWorktree) {
	r, t, tr := &s.refs, d.theme, d.tr
	d.loadSourceBranches(s)
	n.Column(ctx).MinHeight(0).Grow(1).FillWidth().Children(func() {
		n.Box(ctx).FillWidth().Shrink(0).Padding(6, 8).Children(func() {
			t.InputGroup(ctx, u.InputGroupOptions{Label: tr.SourceControlBranches()}, func(group *u.InputGroupContent) {
				group.Addon(u.InlineStart, func() {
					n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16)
				})
				group.Input(&r.branchQuery, u.FieldOptions{Label: tr.SourceControlBranches(), Placeholder: tr.SourceControlBranches()})
			})
		})
		query := strings.ToLower(strings.TrimSpace(r.branchQuery))
		rows := make([]c.SourceControlBranch, 0, len(r.branches))
		for _, branch := range r.branches {
			if strings.Contains(strings.ToLower(branch.Name), query) {
				rows = append(rows, branch)
			}
		}
		n.List(ctx, &r.branchList, len(rows)).Grow(1).MinHeight(0).ItemKey(func(i int) any { return rows[i].FullName }).Rows(func(row n.ListRow) {
			ctx, b := row.Context, rows[row.Index]
			button := t.Button(ctx, u.ButtonOptions{Label: b.Name, Variant: u.ButtonGhost, Size: "sm", Popup: n.PopupMenu, Children: func() {
				n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14).Shrink(0)
				name := n.Text(ctx, b.Name).SingleLine().MinWidth(0).Grow(1).FontWeight(400)
				if b.Current {
					name.FontWeight(500).TextColor(t.Tokens.Color("primary-text"))
				}
				d.sourceBranchStatus(ctx, b)
			}}).FillWidth().MinWidth(0).Height(32).Radius(u.RadiusLG).Gap(8).PaddingX(8).Justify(n.Start).FocusRingOffset(-2)
			menu := n.Local(button, "source-branch-menu", func() u.ContextMenuState { return u.ContextMenuState{} })
			button.Expanded(menu.Open)
			if menu.Open {
				button.Background(t.Tokens.Color("state-hover"))
			}
			blocked := s.busy || s.statusFailure.Text != "" || s.status.Operation != "none"
			switchLabel := tr.SourceControlSwitch()
			if b.Kind == "remote" {
				switchLabel = tr.SourceControlCheckoutTracking()
			}
			actions := []u.ContextMenuAction{
				{ID: "switch", Label: switchLabel, Icon: "ArrowLeftRightIcon", Disabled: blocked || b.Current || b.Occupied},
				{ID: "create-from", Label: tr.SourceControlCreateFrom(), Icon: "GitBranchPlusIcon", Disabled: blocked},
				{},
				{ID: "merge", Label: tr.SourceControlMerge(), Icon: "GitMergeIcon", Disabled: blocked || b.Current},
				{ID: "rebase", Label: tr.SourceControlRebase(), Icon: "GitRebaseIcon", Disabled: blocked || b.Current || sourceHasArea(s, "staged") || sourceHasArea(s, "unstaged") || sourceHasArea(s, "conflict")},
			}
			if b.Kind == "local" {
				actions = append(actions,
					u.ContextMenuAction{ID: "set-upstream", Label: tr.SourceControlSetUpstream(), Disabled: blocked || len(r.remotes) == 0},
					u.ContextMenuAction{ID: "unset-upstream", Label: tr.SourceControlUnsetUpstream(), Disabled: blocked || b.Upstream == nil},
					u.ContextMenuAction{},
					u.ContextMenuAction{ID: "rename", Label: tr.SourceControlRename(), Icon: "PencilEdit01Icon", Disabled: blocked},
					u.ContextMenuAction{ID: "delete", Label: tr.CommonDelete(), Icon: "Delete02Icon", Destructive: true, Disabled: blocked || b.Current || b.Occupied},
				)
			}
			action := t.SecondaryContextMenu(ctx, menu, button, actions)
			in := c.SourceControlRequest{Action: action, Branch: b.Name}
			if b.Kind == "remote" {
				in.Branch = b.FullName
			}
			switch action {
			case "switch":
				if b.Kind == "remote" {
					var remoteName string
					for _, remote := range r.remotes {
						if len(remote.Name) > len(remoteName) && strings.HasPrefix(b.FullName, "refs/remotes/"+remote.Name+"/") {
							remoteName = remote.Name
						}
					}
					if remoteName != "" {
						d.openSourceTrackingCheckout(s, remoteName, strings.TrimPrefix(b.FullName, "refs/remotes/"+remoteName+"/"))
					}
					return
				}
				d.sourceAction(s, "git.branch", in)
			case "create-from":
				d.openSourceCreateBranch(s, b.Name, b.FullName)
			case "merge", "rebase":
				d.sourceAction(s, "git.branch", in)
			case "unset-upstream":
				d.sourceAction(s, "git.branch", in)
			case "rename":
				d.setSourceRefDialog(r, sourceRefDialog{value: b.Name, method: "git.branch", request: in})
			case "delete":
				d.setSourceRefDialog(r, sourceRefDialog{descriptionArg: b.Name, method: "git.branch", request: in, destructive: true})
			case "set-upstream":
				choices := make([]u.SelectOption, 0, len(r.remotes))
				for _, remote := range r.remotes {
					choices = append(choices, u.SelectOption{Value: remote.Name, Label: remote.Name})
				}
				if len(choices) == 1 {
					in.Remote = choices[0].Value
				}
				d.setSourceRefDialog(r, sourceRefDialog{remoteChoices: choices, method: "git.branch", request: in})
			}
		})
	})
}

func (d *desktop) sourceBranchStatus(ctx *n.Context, branch c.SourceControlBranch) {
	t, tr := d.theme, d.tr
	if branch.Upstream != nil {
		if branch.Ahead == nil {
			n.Text(ctx, "—").FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).Label(tr.SourceControlUnavailable())
		}
		for _, item := range []struct {
			count       *int
			icon, color string
			label       func(int, string, string) string
		}{
			{branch.Ahead, "ArrowUp02Icon", "git-added", tr.SourceControlBranchAhead},
			{branch.Behind, "ArrowDown02Icon", "git-modified", tr.SourceControlBranchBehind},
		} {
			if item.count == nil || *item.count == 0 {
				continue
			}
			count := fmt.Sprint(*item.count)
			label := item.label(*item.count, count, *branch.Upstream)
			badge := n.Row(ctx).Shrink(0).Gap(4).AlignItems(n.Center).Padding(2, 6).Radius(u.RadiusSM).Background(t.Tokens.Color("well")).TextColor(t.Tokens.Color(item.color)).Role(n.RoleImage).Label(label).Focusable()
			badge.Children(func() {
				n.Icon(ctx, icons.Get(item.icon, false)).Size(14, 14)
				n.Text(ctx, count).FontSize(t.CaptionFontSize()).FontFeatures("tnum")
			})
			t.Tooltip(ctx, badge, label)
		}
	}
	if branch.Occupied && !branch.Current {
		label := tr.SourceControlBranchInUseDescription()
		badge := n.Box(ctx).Size(24, 24).Shrink(0).Center().Radius(24 / 2.0).Background(t.Tokens.Color("well")).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleImage).Label(label).Focusable()
		badge.Children(func() { n.Icon(ctx, icons.Get("FolderLockIcon", false)).Size(14, 14) })
		t.Tooltip(ctx, badge, label)
	}
}

func (d *desktop) loadSourceComparison(s *sourceWorktree, target string) {
	r := &s.refs
	if r.comparisonRequestTarget == target {
		r.comparisonPending = true
		return
	}
	r.comparisonRequest++
	request := r.comparisonRequest
	r.comparisonRequestTarget, r.comparisonPending = target, false
	input := c.SourceControlRequest{Target: target}
	if r.comparison != nil && r.comparison.Target == target {
		input.KnownComparison = &r.comparison.SourceControlComparisonRevision
	}
	sourceRead(d, s, "git.compare", input, func(value c.SourceControlComparison, err error) {
		if r.comparisonRequest != request {
			return
		}
		r.comparisonRequestTarget = ""
		if r.comparisonTarget != target {
			return
		}
		if r.comparisonPending {
			d.loadSourceComparison(s, target)
			return
		}
		if err != nil {
			r.comparison = nil
			r.comparisonFailure = d.tr.ExplainError(err, "userErrors.git")
			return
		}
		r.comparisonFailure = i18n.UserMessage{}
		if !value.Unchanged {
			r.comparison = &value
			if r.loaded["commits"] && d.viewShows(s.id) && d.sourcePanelPrefs(s).HistoryFollowComparison {
				d.refreshSourceHistory(s, false)
			}
		}
	})
}

func (d *desktop) loadSourceRemotes(s *sourceWorktree) {
	r := &s.refs
	if r.loaded["remotes"] || r.remotesLoading {
		return
	}
	r.loaded["remotes"], r.remotesLoading = true, true
	sourceRead(d, s, "git.remotes", c.SourceControlRequest{}, func(rows []c.SourceControlRemote, err error) {
		r.remotesLoading, r.remotesReady = false, true
		if err != nil {
			r.remotes = nil
			s.failure = d.tr.ExplainError(err, "userErrors.git")
		} else {
			r.remotes = rows
		}
	})
}

func (d *desktop) sourceRemotesPanel(ctx *n.Context, s *sourceWorktree) {
	r, t, tr := &s.refs, d.theme, d.tr
	d.loadSourceRemotes(s)
	d.loadSourceBranches(s)
	type remoteRow struct {
		remote c.SourceControlRemote
		branch string
	}
	var rows []remoteRow
	for _, remote := range r.remotes {
		rows = append(rows, remoteRow{remote: remote})
		for _, branch := range remote.Branches {
			rows = append(rows, remoteRow{remote: remote, branch: branch})
		}
	}
	n.List(ctx, &r.remoteList, len(rows)).Grow(1).MinHeight(0).ItemKey(func(i int) any {
		return rows[i].remote.Name + "\x00" + rows[i].branch
	}).Rows(func(row n.ListRow) {
		ctx := row.Context
		remote, branch := rows[row.Index].remote, rows[row.Index].branch
		label := remote.Name
		if branch != "" {
			label += "/" + branch
		}
		blocked := s.busy || s.statusFailure.Text != "" || s.status.Operation != "none"
		button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Popup: n.PopupMenu, Children: func() {
			if branch != "" {
				n.Box(ctx).Width(12).Shrink(0)
				n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("icon"))
				n.Text(ctx, branch).SingleLine().MinWidth(0).FontWeight(400)
				return
			}
			n.Icon(ctx, icons.Get("CloudIcon", false)).Size(14, 14).Shrink(0)
			n.Text(ctx, remote.Name).SingleLine().Grow(1).MinWidth(0).FontWeight(500)
			if remote.HeadBranch != nil {
				n.Text(ctx, *remote.HeadBranch).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			}
		}}).FillWidth().MinWidth(0).Height(30).Radius(u.RadiusLG).PaddingX(8).Gap(8).Justify(n.Start).FocusRingOffset(-2)
		menu := n.Local(button, "source-remote-menu", func() u.ContextMenuState { return u.ContextMenuState{} })
		button.Expanded(menu.Open)
		if menu.Open {
			button.Background(t.Tokens.Color("state-hover"))
		}
		if branch != "" {
			switch t.SecondaryContextMenu(ctx, menu, button, []u.ContextMenuAction{
				{ID: "checkout", Label: tr.SourceControlCheckoutTracking(), Icon: "ArrowLeftRightIcon", Disabled: blocked || branch == "HEAD"},
				{ID: "delete", Label: tr.SourceControlDeleteRemoteBranch(), Icon: "Delete02Icon", Disabled: blocked || branch == "HEAD", Destructive: true},
			}) {
			case "checkout":
				d.openSourceTrackingCheckout(s, remote.Name, branch)
			case "delete":
				d.setSourceRefDialog(r, sourceRefDialog{descriptionArg: label, method: "git.remote", request: c.SourceControlRequest{Action: "delete-branch", Remote: remote.Name, Branch: branch}, destructive: true})
			}
			return
		}
		actions := []u.ContextMenuAction{
			{ID: "fetch", Label: tr.SourceControlFetch(), Icon: "Download04Icon"},
			{ID: "pull", Label: tr.SourceControlPull(), Icon: "CloudDownloadIcon"},
			{ID: "fast-forward", Label: tr.SourceControlFastForward(), Icon: "GitFastForwardIcon"},
			{ID: "push", Label: tr.SourceControlPush(), Icon: "CloudUploadIcon"},
			{ID: "force-push", Label: tr.SourceControlForcePush(), Icon: "ArrowUpDoubleIcon"},
			{ID: "sync", Label: tr.SourceControlSync(), Icon: "CloudSyncIcon"},
			{ID: "publish", Label: tr.SourceControlPublishBranch(), Icon: "CloudPublishIcon"},
			{ID: "push-to", Label: tr.SourceControlPushTo(), Icon: "CloudUploadIcon"},
			{ID: "edit", Label: tr.SourceControlEditRemote(), Icon: "PencilEdit01Icon"},
			{ID: "rename", Label: tr.SourceControlRenameRemote(), Icon: "Edit02Icon"},
			{ID: "remove", Label: tr.SourceControlRemoveRemote(), Icon: "Unlink02Icon"},
		}
		for i := range actions {
			actions[i].Disabled = blocked
		}
		action := t.SecondaryContextMenu(ctx, menu, button, actions)
		if action == "" {
			return
		}
		in := c.SourceControlRequest{Action: action, Remote: remote.Name}
		dialog := sourceRefDialog{method: "git.remote", request: in}
		switch action {
		case "rename":
			dialog.value = remote.Name
		case "edit":
			// URLs displayed by the list can omit credentials; do not
			// write a sanitized value back merely by confirming.
		case "remove":
			dialog.destructive = true
		case "force-push":
			dialog.destructive = true
		case "push-to":
			if s.status.Branch == nil || s.status.Head == nil {
				return
			}
			dialog.value = *s.status.Branch
			dialog.request.ExpectedSource = &c.SourceControlPushSource{Branch: *s.status.Branch, Head: *s.status.Head}
		default:
			d.sourceAction(s, "git.remote", in)
			return
		}
		d.setSourceRefDialog(r, dialog)
	})
}

func (d *desktop) openSourceTrackingCheckout(s *sourceWorktree, remote, branch string) {
	tr := d.tr
	for _, local := range s.refs.branches {
		if local.Kind == "local" && local.Name == branch && local.Occupied {
			if d.toasts != nil {
				d.toasts.Show(u.ToastError, tr.SourceControlCheckedOut(), u.ToastOptions{})
			}
			return
		}
	}
	ref := remote + "/" + branch
	d.setSourceRefDialog(&s.refs, sourceRefDialog{
		descriptionArg: ref, value: branch, method: "git.branch",
		request: c.SourceControlRequest{Action: "checkout-tracking", Upstream: "refs/remotes/" + ref},
	})
}

func (s *sourceWorktree) branchCreationBlocked() bool {
	return s.busy || s.statusFailure.Text != "" || s.status == nil || s.status.Head == nil || s.status.Operation != "none"
}

func (d *desktop) openSourceCreateBranch(s *sourceWorktree, baseName, startPoint string) {
	d.setSourceRefDialog(&s.refs, sourceRefDialog{
		descriptionArg: baseName, method: "git.branch",
		request: c.SourceControlRequest{Action: "create", StartPoint: startPoint},
	})
}

func (d *desktop) openSourceAddRemote(s *sourceWorktree) {
	d.setSourceRefDialog(&s.refs, sourceRefDialog{method: "git.remote", request: c.SourceControlRequest{Action: "add", Fetch: true}})
}

func (d *desktop) sourceHistoryControls(ctx *n.Context, s *sourceWorktree) {
	p, t, tr := d.sourceHistoryPreferences(s), d.theme, d.tr
	d.sourceHistoryScope(ctx, s)
	label := tr.SourceControlHistoryFollowComparison()
	button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonToggle, Selected: p.HistoryFollowComparison, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("GitCompareArrowsIcon", false)).Size(14, 14) }}).Size(24, 24)
	if t.Tooltip(ctx, button, label).Clicked() {
		follow := !p.HistoryFollowComparison
		p.HistoryFollowComparison = follow
		d.sourcePrefs(s, func(p *c.ViewSourceControlState) { p.HistoryFollowComparison = follow })
		if s.refs.loaded["commits"] {
			d.refreshSourceHistory(s, false)
		}
	}
	trigger := d.sourceIcon(ctx, tr.SourceControlMoreActions(), "MoreHorizontalIcon", false)
	menu := n.Local(trigger, "source-history-menu", func() u.ContextMenuState { return u.ContextMenuState{} })
	action := t.ContextMenu(ctx, menu, trigger, []u.ContextMenuAction{
		{ID: "tree", Label: tr.SourceControlTreeView(), Icon: "FolderTreeIcon", Checked: new(p.HistoryViewMode == "tree")},
		{ID: "list", Label: tr.SourceControlListView(), Icon: "ListIcon", Checked: new(p.HistoryViewMode == "list")},
		{ID: "refresh", Label: tr.CommonRefresh(), Icon: "Refresh01Icon"},
	})
	switch action {
	case "tree", "list":
		p.HistoryViewMode = action
		d.sourcePrefs(s, func(p *c.ViewSourceControlState) { p.HistoryViewMode = action })
	case "refresh":
		d.refreshSourceHistory(s, false)
	}
}
