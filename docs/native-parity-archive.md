# Native parity inventory

> Reference archive for Native migration and parity acceptance. Consult the relevant section when prior evidence is needed. [native-todo.md](native-todo.md) tracks acceptance status for migration work.

## Acceptance rules

Source of truth: the current worktree's `apps/desktop` and `packages/ui`.
Native paths below are relative to `apps/desktop-native/internal`.
A source file may export multiple components or only an internal helper. File count is not component completion.
Product status and acceptance checkboxes are owned by native-todo.md. Historical
labels such as 实现中 or 待验证 describe evidence at that time; they do not promote
an item to 完全对齐. Current execution scope and resume position exist only in
native-todo.md section 3.

Trace the original implementation and callers, then implement and verify the corresponding behavior in the Native production entry point. Consult the running Electron app only when its behavior cannot be established from source. This rule supersedes earlier dual-app acceptance requirements, including those in open criteria. Historical observations retain their original scope.
Screenshots prove static appearance only; keyboard/pointer, IME and animation/interruption require separate observations. Do not replace these with source spelling or copied-constant tests.

## Acceptance evidence protocol

This protocol applies to new acceptance decisions and supersedes inconsistent
historical completion language. It does not retroactively rerun tests or accept
old implementations. Do not create another task list in this document.

- Link each record to a stable criterion ID from native-todo.md. Define source
  behavior, the production entry point and its UI/state/contracts/runtime/storage
  chain before claiming parity. Component demos and unit tests have narrower
  scopes than production flows.
- Separate results: PARITY-PASS, NATIVE-ONLY, TEST-ONLY, NOT-RUN, FAIL or DEFERRED.
  PARITY-PASS requires a confirmed original behavior and Native evidence for the full
  criterion. NATIVE-ONLY denotes historical or partial Native evidence. Passing
  tests do not fill missing visual or live-flow evidence.
- For each record include source/native paths, the tested commit or identified
  working build, platform, viewport/DPI/theme/locale/fonts, isolated data, actual
  actions, expected/observed results, evidence location or a reviewable written
  observation, remaining differences and the next action. State the limits of
  unchanged older evidence reused after a later build.
- Record automatic checks by actual command and result. Mark checks not run;
  TypeScript typecheck cannot validate Go. Follow AGENTS.md's retained-test rules;
  do not add source/config/style/focus/animation assertions to manufacture proof.
- Static images prove only static criteria. Observe pointer/keyboard/IME and
  continuous animation, exit, interruption and reduced-motion behavior where
  applicable. Do not invent a screenshot/video path when none was saved.
- A blocked record names the affected criteria, observed failure or unavailable
  external prerequisite, reasonable alternatives attempted, recovery action and
  remaining independent work. Missing implementation or an unfixed product bug
  is unfinished work, not an external blocker. Avoid repeating a tool failure
  without new evidence; continue eligible work within the user's requested scope.
- DEFERRED requires an explicit user instruction and keeps the original criterion
  unchecked. Record its exact scope; do not weaken other criteria or treat silence
  as authorization. Do not proceed with work that needs missing permission.
- Before ending execution, reconcile every remaining criterion in the requested
  scope. Continue any non-deferred actionable work. Only stop under native-todo.md
  section 2's conditions; a checkpoint, commit or honest partial-progress report
  alone does not justify stopping. Save the cursor before a forced interruption.
- Preserve historical observations, including failures and superseded evidence;
  append corrections instead of converting history into current acceptance.
  Revoke affected checkboxes if a regression or changed behavior invalidates them.

Record format for future work (not an accepted result): criterion ID; source and
native entries; build; environment/data; actions; expected/observed results;
evidence; result label; differences/dependencies; recovery and next action.

## A-03 acceptance record (2026-11-10)

Documentation reconciliation after implementation commit `195319ec`. No application
was launched and no product tests were rerun for this protocol-only update.
The following decisions reference the existing dated evidence near the end of
this document: "A-03 continuation after the user deferred screen authorization"
and "A-03 authorized sampler verification and standalone permission ownership".
Those records describe the actual worktree builds, temporary app/data locations,
actions, observations and proof limits; this table adds criterion ownership.

| Criterion | Evidence result | Verified scope / remaining work |
| --- | --- | --- |
| A-03-AC-01 | PARITY-PASS | Both applications switched all twelve families in light/dark modes and matched the three displayed colors; uppercase catalog HEX was checked separately. This is not acceptance of every themed surface. |
| A-03-AC-02 | PARITY-PASS | All six accent presets, outer short HEX expansion and invalid-value restoration matched in both applications. |
| A-03-AC-03 | PARITY-PASS | Three custom colors, individual reset and current-mode full reset matched; the white/black case reached equivalent terminal appearance. |
| A-03-AC-04 | PARITY-PASS | Light #123456 survived GitHub/Hearth switching; dark Hearth stayed #d97757. Both apps were restored to defaults. |
| A-03-AC-05 | PARITY-PASS | Four documented production viewport comparisons covered the named static theme region and control widths. Covered-window stale frames were excluded; this is not a full workbench or motion acceptance. |
| A-03-AC-06 | NATIVE-ONLY / TEST-ONLY | HSL 120/100%/50%, inner HEX #ff, arrow-key edits, Escape restore/close and Enter close were checked in native. Original browser-picker interaction and the remaining full matrix still require live comparison. The expired-Element fix is implementation evidence, not an accepted flow by itself. |
| A-03-AC-07 | NOT-RUN | Full continuous timing, interruption and reduced-motion comparison is incomplete; stable screenshots cannot pass it. |
| A-03-AC-08 | NOT-RUN | Selecting System was checked, but changing the actual system mode and verifying both apps has not been accepted. |
| A-03-AC-09 | NATIVE-ONLY / TEST-ONLY | Native restart and preference/late-result ownership tests exist; the full two-application recovery/failure criterion remains open. |
| A-03-AC-10 | DEFERRED | User explicitly requested skipping independent macOS screen-sampling authorization on 2026-11-10. Stop requesting it; keep this criterion open and continue independent work. Development-host capture success is not standalone authorization. |
| A-03-AC-11 | NOT-RUN; implementation missing | Windows/Linux screen sampling has no implementation. This is not covered by the macOS permission deferral or an accepted framework impossibility. |

Legacy nested checked statements in native-todo.md were converted to ordinary
historical evidence without deleting their text. Some combine two-application,
native-only and domain-test claims; they are not retroactively declared passed
acceptance criteria. The 282 parent IDs and their completion states are preserved.
When another item becomes active, derive its complete stable criteria first and
map its existing observations to this same protocol; do not restart valid checks
or treat the historical file tables below as a current priority queue.

## Historical live workbench evidence, 2026-11-07

| Source | Native counterpart | Status | Actual evidence and remaining work |
| --- | --- | --- | --- |
| `workspace-shell.tsx`, `shell-state.ts`, `sidebar-resize-handle.tsx` | `ui/workbench.go`, `app/shell_layout.go`, `app/shell_preferences.go` | 实现中 | Original and native component windows inspected at 1100×780, dark, zh-CN. Native visibility restored after restart; keyboard width change persisted. Full feature slots, pointer/animation/fullscreen parity and application lifecycle remain pending. |
| `workspace-sidebar.tsx`, shared `sidebar.tsx` | `ui/workspace_sidebar.go`, `ui/sidebar.go` | 实现中 | Empty navigation hierarchy compared live; project rows, pins/history, update notice, Settings actions and related services still require composition. |
| `WorkspaceEmptyActions`, `assets/logo-animated.svg` | `ui/workspace_empty.go`, `assets/logo.go` | 实现中 | Native paths/gradients now render in color; source keyframes, durations and transform order are retained. Continuous animation/reduced-motion acceptance and actual project/resource actions remain pending. |
| Add Project → folder decision → Workspace activation | No completed native flow yet | 未迁移 | Original flow executed with isolated `/tmp/hearth-native-ui-fixtures/plain-project`. Native inspector forwarding a callback is explicitly **not** business verification. |

Retained ownership tests and full Go race/build/workspace typecheck passed. No item above is marked 已对齐. The component inspector is not an application deliverable.

## Shared UI source inventory

| Original under packages/ui/src/components | Exported surface | Native counterpart | Status | Evidence / remaining work |
| --- | --- | --- | --- | --- |
| `agents/agent-activity/activity-row.tsx` | ActivityRow | — | 未迁移 | — |
| `agents/agent-activity/index.tsx` | AgentActivity | — | 未迁移 | — |
| `agents/agent-activity/types.ts` | AgentActivityStatus, AgentStepStatus, AgentActivityStep, AgentActivityText, AgentSearchResult, AgentActivitySearch, AgentActivityTool, AgentTraceKind, AgentActivityTrace, AgentActivityItem, AgentActivityContentType, AgentActivityProps | — | 未迁移 | — |
| `agents/agent-code-resource.ts` | agentCodeKey, cachedAgentCode, requestAgentCode | — | 未迁移 | — |
| `agents/agent-code.tsx` | AgentCodeLanguage, AgentCodeToken, AgentCodeTokenLines, AgentCodeActivityContext, AgentCodeThemeContext, AgentCodeProps, AgentCodeLineProps, useAgentCodeTokens, AgentCodeLine, AgentCode | — | 未迁移 | — |
| `agents/agent-code.worker.ts` | Internal helper / worker (trace importing component) | — | 未迁移 | — |
| `agents/agent-disclosure.tsx` | AgentDisclosureProps, AgentDisclosure | — | 未迁移 | — |
| `agents/approval-card/index.tsx` | ApprovalCard | — | 未迁移 | — |
| `agents/approval-card/types.ts` | ApprovalCardStatus, ApprovalCardOption, ApprovalCardQuestion, ApprovalCardAnswer, ApprovalCardAnswers, ApprovalCardProps | — | 未迁移 | — |
| `agents/code-block.tsx` | CodeBlockStatus, CodeBlockProps, CodeBlock | — | 未迁移 | — |
| `agents/collapsible-height-panel.tsx` | CollapsibleHeightPanelProps, CollapsibleHeightPanel | — | 未迁移 | — |
| `agents/hugeicons.tsx` | ArrowLeft, ArrowRight, ArrowUp, Ban, Braces, Check, ChevronDown, Circle, CircleAlert, CircleCheck, CircleHelp, CircleX, Copy, FileCode2, FileText, Globe2, ImageIcon, ListTodo, Loader2, LoaderCircle, MessageSquare, MessageSquareText, PencilLine, Plus, RotateCcw, Search, ShieldCheck, SourceCode, Sparkles, Square, SquareTerminal, Wrench, X | — | 未迁移 | — |
| `agents/loading-states/thinking-shimmer.tsx` | ThinkingShimmerProps, ThinkingShimmer | — | 未迁移 | — |
| `agents/message-bubble.tsx` | MessageBubbleVariant, MessageBubbleAlign, MessageBubbleProps, MessageBubbleContentProps, MessageBubbleGroupProps, MessageBubbleCollapsibleProps, MessageBubble, MessageBubbleContent, MessageBubbleGroup, MessageBubbleCollapsible | — | 未迁移 | — |
| `agents/message-context.tsx` | MessageSide, MessageSideContext | — | 未迁移 | — |
| `agents/message.tsx` | MessageBubble, MessageBubbleCollapsible, MessageBubbleContent, MessageBubbleGroup, MessageFrom, MessageProps, MessageGroupProps, MessageAvatarProps, MessageContentProps, MessageHeaderProps, MessageFooterProps, MessageMarkerProps, MessageTypingProps, Message, MessageGroup, MessageAvatar, MessageContent, MessageHeader, MessageFooter, MessageMarker, MessageTyping | — | 未迁移 | — |
| `agents/prompt-input.tsx` | PromptModel, PromptAction, PromptInputProps, PromptInput | — | 未迁移 | — |
| `agents/todo-list.tsx` | TodoItemStatus, TodoItem, TodoListProps, TodoList | — | 未迁移 | — |
| `agents/tool-approval.tsx` | ToolApprovalStatus, ToolApprovalParameter, ToolApprovalCodeProps, ToolApprovalProps, ToolApprovalCode, ToolApproval | — | 未迁移 | — |
| `agents/tool-result.tsx` | ToolResultStatus, ToolResultKind, ToolResultProps, ToolResultOutputProps, ToolResultOutput, ToolResult | — | 未迁移 | — |
| `alert-dialog.tsx` | AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogMedia, AlertDialogOverlay, AlertDialogPortal, AlertDialogTitle, AlertDialogTrigger | — | 未迁移 | — |
| `alert.tsx` | Alert, AlertTitle, AlertDescription, AlertAction | — | 未迁移 | — |
| `avatar.tsx` | Avatar, AvatarImage, AvatarFallback, AvatarGroup, AvatarGroupCount, AvatarBadge | — | 未迁移 | — |
| `badge.tsx` | Badge, badgeVariants | `ui/badge.go` | 实现中 | 原始图标/状态与绘制已接入；组合与完整动画验收待完成 |
| `breadcrumb.tsx` | Breadcrumb, BreadcrumbList, BreadcrumbItem, BreadcrumbLink, BreadcrumbPage, BreadcrumbSeparator, BreadcrumbEllipsis | — | 未迁移 | — |
| `button-group.tsx` | ButtonGroup, ButtonGroupSeparator, ButtonGroupText, buttonGroupVariants | — | 未迁移 | — |
| `button.tsx` | Button, buttonVariants | `ui/button.go` | 实现中 | 基础绘制已实现；完整状态、组合语义、动画逐项验收待完成 |
| `checkbox.tsx` | Checkbox | `ui/checkbox.go` | 实现中 | 原始图标/状态与绘制已接入；组合与完整动画验收待完成 |
| `collapsible.tsx` | Collapsible, CollapsibleTrigger, CollapsibleContent | — | 未迁移 | — |
| `command.tsx` | Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList, CommandSeparator, CommandShortcut | — | 未迁移 | — |
| `context-menu.tsx` | ContextMenu, ContextMenuTrigger, ContextMenuContent, ContextMenuItem, ContextMenuCheckboxItem, ContextMenuRadioItem, ContextMenuLabel, ContextMenuSeparator, ContextMenuShortcut, ContextMenuGroup, ContextMenuPortal, ContextMenuSub, ContextMenuSubContent, ContextMenuSubTrigger, ContextMenuRadioGroup | — | 未迁移 | — |
| `dialog.tsx` | Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogOverlay, DialogPortal, DialogSurface, DialogTitle, DialogTrigger | `ui/dialog.go` | 实现中 | 模态隔离、关闭拦截、遮罩、焦点及基础布局已实现；完整状态和动画验收待完成 |
| `dropdown-menu.tsx` | DropdownMenu, DropdownMenuPortal, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuGroup, DropdownMenuLabel, DropdownMenuItem, DropdownMenuCheckboxItem, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuShortcut, DropdownMenuSub, DropdownMenuSubTrigger, DropdownMenuSubContent | — | 未迁移 | — |
| `empty.tsx` | Empty, EmptyHeader, EmptyTitle, EmptyDescription, EmptyContent, EmptyMedia | — | 未迁移 | — |
| `field.tsx` | Field, FieldDescription, FieldError, FieldGroup, FieldLabel | `ui/field_group.go` | 实现中 | 标签激活、描述及错误关联已实机验证；完整布局状态验收待完成 |
| `hover-card.tsx` | HoverCard, HoverCardContent, HoverCardTrigger | — | 未迁移 | — |
| `input-group.tsx` | InputGroup, InputGroupAddon, InputGroupButton, InputGroupText, InputGroupInput, InputGroupTextarea | — | 未迁移 | — |
| `input.tsx` | Input | `ui/fields.go` | 实现中 | 基础绘制已实现；完整状态、组合语义、动画逐项验收待完成 |
| `kbd.tsx` | Kbd, KbdGroup | `ui/kbd.go` | 实现中 | 原始图标/状态与绘制已接入；组合与完整动画验收待完成 |
| `label.tsx` | Label | `ui/field_group.go` | 实现中 | 与控件绑定、禁用行为已验证；组合内容与可访问性完整验收待完成 |
| `motion/action-swap-roll.tsx` | ActionSwapRollButtonProps, ActionSwapRollTextProps, ActionSwapRollIconProps, ActionSwapRollButton, ActionSwapRollText, ActionSwapRollIcon | — | 未迁移 | — |
| `motion/action-swap.tsx` | ActionSwapItem, ActionSwapButtonVariant, ActionSwapButtonSize, ActionSwapAnimation, ActionSwapButtonProps, ActionSwapTextProps, ActionSwapIconProps, ActionSwapText, ActionSwapIcon, ActionSwapButton | — | 未迁移 | — |
| `motion/bubble-burst.tsx` | BubbleBurstRenderState, BubbleBurstProps, BubbleBurst | — | 未迁移 | — |
| `motion/button/base.tsx` | ButtonVariant, ButtonSize, ButtonProps, ButtonLinkProps, Button, ButtonLink | — | 未迁移 | — |
| `motion/button/index.tsx` | Button, ButtonLink, MagneticButton, StatefulButton | — | 未迁移 | — |
| `motion/button/magnetic.tsx` | MagneticButtonProps, MagneticButton | — | 未迁移 | — |
| `motion/button/stateful.tsx` | ButtonState, StatefulButtonProps, StatefulButton | — | 未迁移 | — |
| `motion/checkbox.tsx` | CheckboxProps, Checkbox | — | 未迁移 | — |
| `motion/input.tsx` | InputClassNames, InputProps, Input | — | 未迁移 | — |
| `motion/magnetic.tsx` | MagneticProps, Magnetic | — | 未迁移 | — |
| `motion/morphing-tabs.tsx` | useMorphingTabsToolbarWidth, MorphingTabsItem, MorphingTabsClassNames, MorphingTabsPanelProps, MorphingTabsProps, MorphingTabDragEvent, MorphingTabsExternalInsertion, MorphingTabsExternalInsertionRect, MorphingTabs | `ui/morphing_tabs.go`, `ui/morphing_tabs_state.go`, `ui/morphing_tabs_geometry.go` | 实现中 | Native rail/panels and input integrated; equal-scene motion, cross-window and workbench acceptance pending |
| `motion/number-ticker.tsx` | NumberTickerProps, NumberTicker | — | 未迁移 | — |
| `motion/popover-morph.tsx` | MorphPopoverProps, MorphPopover, MorphPopoverTriggerProps, MorphPopoverTrigger, MorphPopoverHighlightProps, MorphPopoverHighlight, MorphPopoverHighlightItemProps, MorphPopoverHighlightItem, MorphPopoverContentProps, MorphPopoverContent | — | 未迁移 | — |
| `motion/popover-position.ts` | PortalLayout, PopoverSide, PopoverAlign, PopoverPositionOptions, ResolvedPopoverPosition, resolvePopoverPosition, usePopoverPortalPosition | — | 未迁移 | — |
| `motion/radio.tsx` | RadioGroupProps, RadioGroup, RadioGroupItemProps, RadioGroupItem | — | 未迁移 | — |
| `motion/select.tsx` | SelectProps, Select, SelectValueProps, SelectValue, SelectTriggerProps, SelectTrigger, SelectContentProps, SelectContent, SelectGroupProps, SelectGroup, SelectLabelProps, SelectLabel, SelectItemProps, SelectItem, nextSelectIndex, resolveSelectPlacement, resolveSelectLayout | — | 未迁移 | — |
| `motion/text-shimmer.tsx` | TextShimmerProps, TextShimmer | — | 未迁移 | — |
| `popover.tsx` | Popover, PopoverAnchor, PopoverContent, PopoverDescription, PopoverHeader, PopoverTitle, PopoverTrigger | — | 未迁移 | — |
| `progress.tsx` | Progress | `ui/fields.go` | 实现中 | 基础绘制已实现；完整状态、组合语义、动画逐项验收待完成 |
| `segmented-slider.tsx` | SegmentedSlider, SegmentedSliderStep, SegmentedSliderProps | — | 未迁移 | — |
| `separator.tsx` | Separator | `ui/fields.go` | 实现中 | 基础绘制已实现；完整状态、组合语义、动画逐项验收待完成 |
| `sheet.tsx` | Sheet, SheetTrigger, SheetClose, SheetContent, SheetHeader, SheetFooter, SheetTitle, SheetDescription | — | 未迁移 | — |
| `sidebar.tsx` | Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupAction, SidebarGroupContent, SidebarGroupLabel, SidebarHeader, SidebarInput, SidebarInset, SidebarMenu, SidebarMenuAction, SidebarMenuBadge, SidebarMenuButton, SidebarMenuItem, SidebarMenuSkeleton, SidebarMenuSub, SidebarMenuSubButton, SidebarMenuSubItem, SidebarProvider, SidebarRail, SidebarSeparator, SidebarTrigger, useSidebar | — | 未迁移 | — |
| `skeleton.tsx` | Skeleton | — | 未迁移 | — |
| `slider.tsx` | Slider | — | 未迁移 | — |
| `spinner.tsx` | Spinner | — | 未迁移 | — |
| `split-button.tsx` | SplitButtonGroup, SplitButton | — | 未迁移 | — |
| `switch.tsx` | Switch | `ui/switch.go` | 实现中 | 基础绘制已实现；完整状态、组合语义、动画逐项验收待完成 |
| `textarea.tsx` | Textarea, textareaBareClassName | `ui/fields.go` | 实现中 | 基础绘制已实现；完整状态、组合语义、动画逐项验收待完成 |
| `toast.tsx` | toast, ToasterProps, Toaster | — | 未迁移 | — |
| `toggle-group.tsx` | ToggleGroup, ToggleGroupItem | — | 未迁移 | — |
| `toggle.tsx` | Toggle, toggleVariants | `ui/toggle.go` | 实现中 | 原始图标/状态与绘制已接入；组合与完整动画验收待完成 |
| `tooltip.tsx` | Tooltip, TooltipContent, TooltipProvider, TooltipTrigger | — | 未迁移 | — |

## Product feature inventory

Each row requires tracing UI → Store → contracts → runtime → persistence/provider, including failure, cancellation, restoration and ownership. A folder is a work index, not an accepted feature.

| Original renderer feature | Native counterpart | Status | Required trace and evidence |
| --- | --- | --- | --- |
| `apps/desktop/src/renderer/features/app-updates` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/browser` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/chat` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/detached-tabs` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/external-applications` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/files` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/github` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/projects` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/providers` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/resources` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/scripts` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/search` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/settings` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/shell` | Repository-root `internal/contracts/sidebar.go`, `internal/runtime/sqlite_sidebar.go`; `app/sidebar_preferences.go`, `app/sidebar_controller.go` | 实现中 | Sidebar persistence, async state and controller implemented; production transport/event/UI binding, native layout/drag/menu/animation and live parity remain pending |
| `apps/desktop/src/renderer/features/shortcuts` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/simulator` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/source-control` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/terminal` | — | 未迁移 | Original source, live scene and complete call-chain verification pending |
| `apps/desktop/src/renderer/features/workspace` | Repository-root `internal/core/workspace*.go`, `internal/contracts/workspace*.go`, `internal/contracts/resource_schema.go`, `internal/runtime/session_store.go`, `internal/runtime/sqlite_storage.go` | 实现中 | Placement, schema/recovery, Session Store and current-schema SQLite snapshots implemented; historical upgrades, UI store, guarded close and workbench remain pending |

## Foundation evidence, 2026-11-07

### Short CLI probe output and cancellation

- Native short-probe runner preserves nonzero exit evidence for auth fallback, rejects unsuccessful version checks and maps startup/cancel failures to original Runtime categories. Real child-process regression covers both streams, exit status, UTF-8, cancel and missing executable.
- Windows shim and descendant-held-pipe/exit-event timing equivalence are unverified. Full Codex probe composition and UI remain pending; status 实现中.
- Targeted subprocess race scenario, full Go race suite, Go build and workspace typecheck passed.


### Codex parallel discovery budgets

- Actual native Client now reads models/accounts concurrently with original independent budgets. Slow optional reads retain the other result; model RPC failure and caller cancellation remain failures.
- Real JSONL child-process scenario proves paired concurrent admission, independent expiry, failure propagation and cancellation. Short budgets exercise expiry; no actual Provider credentials or network used.
- Full probe startup/fallback/snapshot and production adapter/Host composition remain pending, status 实现中.
- Targeted subprocess race scenario, full Go race suite, Go build and workspace typecheck passed.


### Codex authentication protocol fidelity

- Actual native account/read decoding now rejects malformed optional scalar types like the original loose Zod schema, rather than treating null type metadata as a valid authenticated account. Original email whitespace handling is retained.
- Real JSONL child-process regression proves failure isolation, later valid-account recovery, required-login reporting and credential-field exclusion. Original TypeScript schema comparison under Bun matched the accepted/rejected response shapes.
- Targeted/full race checks, Go build and workspace typecheck passed. Complete Codex adapter/Host and UI composition remain pending; status 实现中.


### Installer/cache/probe composition

- Native installer now combines prepared-generation installation, cache hydration, subscription and probe. Cache reads cannot overwrite a concurrent admitted probe; a cache error retains installed authority without marking readiness.
- Real SQLite/Registry scenario verifies cached presentation is not execution proof, subscribed fresh probe establishes availability, and failed hydration can recover through the retained adapter. Actual Provider factory/events, production Host and UI remain pending; status 实现中.
- Targeted race scenario, full Go race suite, Go build and workspace typecheck passed. Fresh CUA check confirmed locked Mac; no new visible UI evidence.


### Configuration adapter installation generation

- Prepared installation now retains the already advanced configuration generation and rejects stale/reused admission. The lifecycle installer receives that generation explicitly.
- Extended Registry delete/recreate race coverage proves obsolete factory work and old probes cannot restore deleted authority; fresh live probe establishes availability. Real adapter factory/session composition and UI remain pending, status 实现中.
- Targeted race scenarios, full Go race suite, Go build and workspace typecheck passed.


### Registry/account deletion composition

- Configuration service now forgets native Registry configuration only after persistent deletion. Native lifecycle binding connects probe revocation, state removal, account cleanup and operational fallback; process/MCP owners remain mandatory dependencies.
- `TestProviderConfigurationRegistryDeletionOwnsAccountsAndState` uses real SQLite, Registry and account files, proving failed MCP cleanup retains durable ownership and successful deletion removes Registry identity/accounts while preserving title-model preference. MCP/adapter callbacks are controlled, not live processes.
- Production adapter installation/Host composition and UI are pending; status 实现中.
- Targeted deletion race scenarios, full Go race suite, Go build and workspace typecheck passed.


### Instance-owned account cleanup

- Native account Runtime now supplies original `removeAll` semantics for Registry deletion. The retained real storage/filesystem scenario proves only the selected Provider's records/selection and trusted owned paths are cleaned; another Provider and unsafe foreign credentials remain intact.
- Full Registry deletion composition and UI are still pending. This does not establish complete Provider deletion parity; status 实现中.
- Targeted race scenario, full Go race suite, Go build and workspace typecheck passed.


### Remote account login/control protocol

- Relay request/result schemas, explicit-host router and typed Client/Connection now cover login, reauthentication, progress/input and cancellation, preserving original host/receipt and login timeout policy.
- Retained framed-routing scenario covers all five operations. Real-child host-client scenario checks both remote-a and remote-b through every typed method. Controlled protocol peers only; live SSH/Provider authentication and UI have not been accepted.
- Production shared connection/lifecycle integration remains pending; status 实现中.
- Targeted routing/client race scenarios, full Go race suite, Go build and workspace typecheck passed. Long-timeout behavior was not tested by waiting 620 seconds.


### Typed login RPC and completion ownership

- Native contracts, account Runtime dispatch and typed Client/Connection now cover local add/reauthenticate/progress/input/cancel. Login success refreshes all accounts through a dedicated required effect; cancellation/timeout remain result statuses.
- The durable RPC child scenario exercises native account login and reauthentication through a real isolated executable and SQLite. Completion-boundary coverage checks cancellation/failure and success-only refresh ownership. These are controlled CLI/lifecycle fixtures, not live Provider acceptance.
- SSH login forwarding, production RuntimeHost/quota binding, Windows and UI remain pending; status 实现中.
- Targeted race scenarios, full Go race suite, Go build and workspace typecheck passed.


### Provider login sequence and process-to-storage integration

- Runtime account authentication now binds to native login commands, scoped environment, credential observation and identity extraction. Progress/input are owned by the current login and cleared at command completion.
- The retained login-command scenario covers both Provider kinds with controlled command checks and real executable CLI fixtures writing only isolated managed homes. Both fixture identities reach real SQLite/account snapshots. This proves native process composition, not actual remote authentication or Keychain behavior.
- Targeted race checks, full Go race suite, Go build and workspace typecheck passed; the real-process test extension passed separately after the full run. RPC/RuntimeHost completion and UI still pending; status 实现中.


### Interactive account command lifecycle

- `providers/account_command*.go` implements the POSIX subprocess lifecycle underlying original login commands. `TestAccountCommandOwnsLoginCompletionAndCancellation` uses the actual test executable as an isolated CLI and proves stdin delivery, changed-credential observation, grace completion, cancel/timeout distinction, input teardown and nonzero-exit handling.
- Actual Provider login/status composition, progress/input UI and Windows visible-console/relay behavior remain pending. UTF-16 truncation at an isolated-surrogate boundary remains a documented parity edge. Status 实现中; this is subprocess evidence, not real authentication or UI acceptance.
- Targeted subprocess race scenario, full Go race suite, Go build and workspace typecheck passed.


### Account add and reauthentication persistence

- `provider_account_authentication.go` ports account-service add/reauthentication ownership, duplicate rules, persistence order and cleanup/rollback using the shared login queue. Execution-home preparation is reused for fresh account provisioning.
- `TestAccountReauthenticationPreservesIdentityAndRollback` exercises real SQLite and isolated account files with controlled login callbacks. It covers duplicate/cancel rollback, successful identity replacement, post-save snapshot failure, add cleanup and durable selection preservation. No actual CLI authentication or Keychain invocation.
- Production command runner, input/progress, RPC and RuntimeHost composition remain pending; status 实现中. No UI acceptance added.
- Targeted race scenarios, full Go race suite, Go build and workspace typecheck passed. Fresh CUA check reported locked Mac/failed automatic unlock, so visible reference comparison remains unavailable.


### Login concurrency ownership

- `provider_account_login_tasks.go` mirrors original `runLogin` task/controller lifetime using the same Runtime queue as account selection/removal. Synchronous queue admission prevents goroutine scheduling from changing operation order.
- `TestAccountLoginTasksShareAndSerializeCredentialWriters` verifies duplicate requests do not create competing credential writers, cancellation is scoped to the active instance/login, queued work continues and retry remains available. Controlled operations only; no CLI, credentials or UI exercised.
- Full login/add/reauthentication composition is pending. Status remains 实现中.
- Targeted race scenario, full Go race suite, Go build and workspace typecheck passed.


### Reauthentication rollback data preservation

- `provider_account_auth_snapshot.go` follows original account-service snapshot/restore behavior for Codex auth.json and Claude credential/state files plus scoped Keychain. Private snapshot data is not an RPC DTO.
- `TestManagedAuthSnapshotRestoresFailedReauthentication` verifies rollback preserves prior credentials/history, removes newly introduced authentication material and stops Keychain work on file failure. Temporary files and a controlled Keychain runner only; not an end-to-end login acceptance.
- Login/reauthentication integration and visual states remain incomplete. This item stays 实现中.
- Targeted race test, full Go race suite, Go build and workspace typecheck passed.


### Account Runtime composition and durable client integration

- `internal/runtime/provider_account_runtime.go` shares account ownership and serialization across local list/select/remove and execution resolution. Explicit SSH requests must first pass through the host router; this owner rejects them locally.
- `TestDurableAccountRPCSelectionAndRemoval` uses a real child executable, typed runtime client, production account mutation/snapshot services and temporary SQLite/filesystem data. It proves persisted selection across child restart, teardown failure preserving account files, rejection of unrouted remote deletion, and durable successful deletion.
- Teardown/discovery/quota callbacks are controlled fixtures. Production RuntimeHost composition, login/reauthentication, real process shutdown, real Keychain/Provider execution and all corresponding UI states still need implementation or verification. Status remains 实现中; this does not promote any UI item to 已对齐.
- Targeted race scenario, full Go race suite, Go build and workspace typecheck passed. No visible windows or daily user account data were used.


### Local and host-scoped account removal RPC

- Ported strict `ProviderAccountTargetInput` (required UUID, never null), local removal dispatch, typed Client/Connection removal and explicit-host removal methods. Extended Relay codec and Provider router to validate/forward removal and parse the resulting account state; existing outer/Relay timeouts, operation identity and no-retry behavior are preserved.
- Extended the real SQLite/filesystem lifecycle scenario to call the removal RPC handler and reject null/missing account IDs and unknown fields before any Terminal teardown. Framed Relay and subprocess protocol fixtures now cover removal target/host/receipt preservation and cleared-selection response decoding.
- Targeted race scenarios passed. Full `go test -race ./...`, `go build ./...` and workspace typecheck passed. These fixtures do not replace production RuntimeHost/shared SSH lifecycle binding; local typed client-to-durable-service subprocess coverage remains pending. Real Terminal/Adapter/Keychain effects and UI actions are not accepted as complete.


### Managed account removal lifecycle

- Added `ProviderAccountRemoval` with injected shared queue/execution owner and required Terminal/Adapter teardown. New executions are excluded before teardown; failures release exclusion without deleting account/selection. On success, clear the matching selection, delete account/reset receipts, release exclusion, then validate and clean the managed path before returning a fresh snapshot. Quiet discovery and detached whole-instance usage refresh match RuntimeHost.
- Cleanup validates original owned path/marker, uses scoped Claude Keychain deletion, and removes the account tree without following child links. Untrusted paths are refused with warnings; cleanup errors are warnings as in the original, not invented successful credential deletion claims.
- Extended real SQLite/filesystem execution scenario covers teardown failure recovery, rejection of new executions during teardown, account existence until Adapter disposal, successful record/directory removal, shared symlink-target preservation and refusal to delete a corrupt stored foreign path. Full Go race/build and workspace typecheck passed; targeted race scenario rerun passed after the additional foreign-path check.
- Terminal/Adapter/usage effects remain controlled callbacks in tests; the production lifecycle must supply actual owners and the same queue used by selection/login. Removal RPC, UI and real Claude Keychain deletion are not yet integrated/accepted. No visible UI evidence added.


### Host-scoped account selection transport

- Extended native Relay request/result validation to `provider.accounts.select`. Renamed the former read-only `RemoteProviderReadRouter` to `RemoteProviderRouter` and added selection routing with strict nullable account input, original compatibility gate, 120-second Relay timeout, preserved receipt/plugin policy, and no local fallback on remote errors.
- Added Client/Connection `SelectHostProviderAccount`; shared host transport now accepts validated operation parameters and retains Main's 740-second outer timeout. Explicit null selects the remote system default. Mutations are not retried after transport uncertainty.
- Extended real framed Relay scenario to verify selected-account forwarding/result and failed-remote ownership; extended subprocess host fixture to verify typed remote managed and system-default selection. Targeted race scenarios passed. These are protocol fixtures, not an actual SSH host or the durable account-service subprocess; SQLite selection effects have their separate retained domain scenario.
- Full `go test -race ./...`, `go build ./...` and workspace typecheck passed. Production RuntimeHost/shared Relay lifecycle wiring and UI actions remain pending. Current CUA inspection still reports locked Mac; no new visual/interaction/animation acceptance.


### Provider account selection operation

- Ported strict nullable `ProviderAccountSelectionInput`, queued local account selection and RuntimeHost's post-selection behavior. Selection validates Provider kind and managed-account ownership/removal before persisting, then returns the live snapshot. Snapshot failure does not roll back the accepted durable choice. Discovery refresh failure is suppressed, and quota refresh is detached and cannot fail the switch.
- Queue is injected for sharing with the upcoming login/removal lifecycle; execution selection/removal ownership is reused. Added typed Client/Connection `SelectProviderAccount` with request/result validation and no automatic retry after uncertain transport outcome.
- Extended real SQLite/account execution scenario proves system/managed switches, missing-account rejection without mutation, strict request rejection, correct quota target, successful switch despite discovery failure, and durable selection preservation after snapshot failure. Targeted race test, workspace typecheck, full `go test -race ./...` and `go build ./...` passed.
- Not yet wired to the production RuntimeHost/Provider refresh and quota owners; host-scoped select forwarding and end-to-end RPC fixture coverage remain pending. The retained test uses controlled discovery/quota callbacks and real storage/snapshots. No UI or live-provider acceptance claimed.


### Native system-default account discovery

- Implemented `ProviderAccountExecutions.ReadSystemAccount` and production snapshot composition via `NewNativeProviderAccountSnapshots`. Instance environment/home selection now supplies real system-file discovery instead of requiring a placeholder callback.
- Codex identity reads auth-file and ID/access-token metadata using the original email/organization/workspace precedence; auth-file existence still yields authenticated with empty identity when parsing fails. Claude checks the correct ordinary/relocated state path, then credential-file existence or status-only legacy/scoped Keychain service lookup; unauthenticated OAuth metadata is not exposed as a signed-in account.
- Retained isolated-filesystem tests cover Codex direct-email/JWT-label precedence, missing/malformed auth, native snapshot binding, and Claude ordinary/relocated Keychain identity with no credential-content read. Controlled Keychain runner only; no daily account homes or real Keychain accessed. Targeted race tests, full `go test -race ./...`, `go build ./...` and workspace typecheck passed.
- Identity parsing is not token verification and is used only for local account display, as in the original. Exotic malformed base64/JSON edge equivalence is not yet fully verified. Complete account login/removal, Provider/session dispatch and UI composition remain required; no live CLI/UI acceptance claimed.


### Managed account snapshot projection

- Added `ProviderAccountSnapshots` composing SQLite account summaries, owned-path validation, live Codex file/Claude credential existence, and the shared execution selection owner. Checks run concurrently while retaining stored order; status distinguishes authenticated, reauthentication_required and unavailable without rewriting durable identity. Public results pass the original account-state contract and contain no auth path/credential content.
- Added local `provider.accounts.list` handling and original filtering: all Codex/Claude instances, including disabled ones; unsupported kinds excluded. A real system-account discovery function is mandatory; no default fake system identity is supplied. Production system discovery and host dispatch composition remain pending.
- Retained SQLite/filesystem scenario proves live status changes, corrupt ownership classification, selection/removal reconciliation, disabled-instance inclusion, credential/path redaction and nonmutation of stored auth state. Original TypeScript account list under Bun yielded matching three status categories, disabled inclusion and path stripping on isolated data (`/tmp/hearth-account-snapshot-reference.ts`); temporary directories removed.
- Targeted race test, workspace typecheck, full `go test -race ./...` and `go build ./...` passed. Claude Keychain behavior has its separate controlled-runner tests, not a real Keychain acceptance. No UI/real Provider acceptance claimed.


### Claude account Keychain boundary

- Ported Claude service naming (SHA-256 of exact NFC-normalized config path), raw/canonical service lookup without legacy-system fallback, username fallback, status-only existence checks, scoped reads/deletes and interactive-stdin writes. Managed credential status checks prefer the credential file, otherwise query all scoped services concurrently.
- Native runner targets `/usr/bin/security`, discards stderr, and applies the original five-second kill deadline. Restore rejects CR/LF before command submission and quotes backslash/quote characters; credentials never enter argv or returned failure diagnostics. Non-macOS Keychain operations remain no-ops as in the original.
- Controlled-runner scenario verifies separate account service identities, NFC equivalence, canonical-path fallback, stdin-only restore, injection rejection, failed restore and file-first status. Initial fixture incorrectly expected the noncanonical macOS temporary root; fixed it to use the real `/private/var` path. Targeted race test and workspace typecheck passed; full `go test -race ./...` and `go build ./...` passed after correcting the fixture.
- No actual Keychain was read, written or deleted, and the native security executable/deadline have not been exercised against real credentials. Account-list/service/lifecycle composition is still required. This is not complete Provider or UI acceptance.


### Claude execution selection integration evidence

- Added retained account-ownership integration scenarios for both original shared-config directory selection paths: ordinary HOME/.claude plus HOME/.claude.json, and explicit instance-bound CLAUDE_CONFIG_DIR with its colocated state file.
- Real SQLite selection flows through `ProviderAccountExecutions.Resolve`, managed-path checks, shared-state synchronization and `BuildProviderEnvironment`. Scenarios prove configured HOME remains unchanged, both Claude configuration/secure-storage paths target the selected account, all four original API-key/token overrides are deleted, managed identity/credentials remain intact and the correct shared MCP source is used.
- Executed original TypeScript `resolveExecution` for both paths with isolated fixtures under Bun; home preservation, scoped paths, key deletion, identity and MCP outcomes match native. Harness `/tmp/hearth-claude-execution-reference.ts`; isolated directories removed. Both new scenarios passed under Go race detection; `go build ./...` and workspace typecheck also passed.
- This closes the previously noted untested Claude Resolve branch for these scenarios only. It does not prove Keychain lookup, real CLI login/execution, full account lifecycle, Windows or UI behavior; those remain required.


### Managed account execution selection and environment boundary

- Added `ProviderAccountExecutions` following original `activeAccountId`, `hasAccount`/`requireAccount` and `resolveExecution`: distinguish unspecified selection, explicit system default and explicit managed ID; reject foreign/removing identities; clear stale durable selections only when not in removal. The removal lifecycle can bracket exclusion through `SetRemoving`.
- Composed real account storage, owned-path validation, existing Provider environment construction and Codex/Claude home preparation. Codex managed execution rewrites home and removes shadow home; Claude retains config and sets scoped configuration/secure-storage overrides. Both delete the original provider-specific API-key/token overrides. Shared directory and state-file fallback preserve the original truthy versus nullish distinction.
- Retained SQLite/filesystem/environment scenario covers Codex managed/default selection, credential-override deletion, foreign/removing account rejection, removal-time durable choice retention and stale-selection cleanup. Original TypeScript `resolveExecution` under Bun produced matching managed home, explicit default, key deletion and removal outcomes in an isolated fixture (`/tmp/hearth-account-execution-reference.ts`), then removed its directories.
- Targeted race test, workspace typecheck, full `go test -race ./...` and `go build ./...` passed. The Claude Resolve branch is implemented but not yet exercised as a full account-execution integration; its underlying config merger has separate retained checks.
- Still pending: full ProviderAccountService login/removal owner, real credential/Keychain status, Provider/session factory binding and UI. Running sessions are not rebound by this new selector. Windows and previously documented Claude serialization edge cases remain incomplete; no live provider or UI acceptance claimed.


### Claude managed-account shared configuration

- Added `ClaudeAccountConfig.Prepare` following original `prepareClaudeConfig` and `syncClaudeSharedState`: remove dangling links, link shared entries except identity/credential files and owner marker, merge only global MCP plus the original project MCP/trust keys, retain managed identity and account-specific project content, and atomically replace changed state with a private temporary file. Repeated preparation caches file size/mtime signatures.
- Retained filesystem scenario covers managed identity/credential protection, project trust updates, omitted project-key retention, global MCP removal, unique projects and independent login changes between preparations. The original TypeScript service under Bun produced matching identity/project/credential outcomes using isolated fixtures (`/tmp/hearth-claude-config-reference.ts`); temporary directories removed.
- Targeted race tests, full `go test -race ./...`, `go build ./...`, and workspace typecheck passed.
- Limits: no real credentials or Keychain used; account-service lifecycle/environment integration and Windows junction/copy behavior remain pending. Go JSON output preserves the tested semantic fields, but key ordering/byte-for-byte stringify and exotic JSON property cases are not accepted as exact parity. Signature precision uses Go nanoseconds rather than JS floating-point milliseconds. Current CUA check still reports locked Mac; no new UI acceptance.


### Codex managed-home preparation

- Ported original `prepareCodexHome` and POSIX `linkSharedEntry` behavior. Shared config links remain live; account-owned sessions/archive/SQLite/shell/worktree/cache/log directories stay independent. Shared-entry reconciliation retains directories with unique immediate entry names, removes stale links, and mirrors original replacement rules for files and fully shadowed directories. Conflicting non-directory history entries fail without deleting their contents.
- Isolated native filesystem scenario verifies live shared-config edits, conversion of shared-history links into private directories without copying shared sessions, retention of unique config and existing account history across repeated preparation, stale-link removal and conflict preservation.
- Ran the original TypeScript service's `prepareCodexHome` under Bun against equivalent isolated fixtures: private history, live config, unique config and repeated-preparation preservation all matched. Harness `/tmp/hearth-codex-home-reference.ts`; its temporary directories were removed. No daily account homes or credentials touched.
- Targeted race test, full `go test -race ./...`, `go build ./...`, and workspace typecheck passed.
- Integration pending: resolving shared home through the actual account service, account creation/login/execution, Claude configuration synchronization, and Windows junction/copy fallback. Windows currently returns an explicit unimplemented error instead of pretending POSIX links match junction behavior. This is incomplete migration, not a framework impossibility or a recommendation to drop Windows. No UI acceptance claimed.


### Managed account path ownership validation

- Ported `ProviderAccountService.assertOwnedPath` and expected-path resolution: lexical absolute path comparison, original Windows case-insensitive branch, marker presence and Provider/account ownership checks, ECMAScript trim and CRLF parsing. Original guard does not resolve symlink targets; shared-configuration realpath checks remain a separate, unported operation. No stronger symlink-containment claim is made.
- Shared the same ECMAScript trim with account auth-path persistence validation. Isolated filesystem scenario rejects missing/foreign markers and matching markers outside the expected account directory while accepting the original normalized path and BOM/CRLF marker format.
- Executed the original TypeScript service under Bun against four isolated marker scenarios; missing/wrong-provider/wrong-account failures and normalized-marker acceptance match native results. Temporary harness `/tmp/hearth-account-path-reference.ts`; its isolated account directory was removed. This is source-runtime comparison, not Electron UI or live account evidence.
- Targeted race tests, full Go race suite/build and workspace typecheck passed. Windows path semantics have not been exercised on Windows. Credential checks, account-home preparation, service composition and UI remain pending.


### Provider managed-account persistence

- Ported SQLite managed account list/get/upsert/delete and active-selection read/write from original `storage.ts`. Accounts retain validated summary JSON separately from the Runtime-owned auth path. List ordering is `updated_at DESC, account_id`; malformed list rows are skipped, while explicit corrupt-account reads fail. Upsert preserves SQL creation time. Deletion clears matching Codex reset-attempt receipts before removing the account, matching original non-transactional effects.
- Extracted shared `ParseProviderManagedAccountSummary` from the existing account-state schema, keeping transport and durable summary validation identical. Selection reads normalize absent/invalid UUID data to null; service-level selection/ownership checks remain separate.
- Retained real SQLite scenario covers restart recovery, instance isolation, auth-path ownership, creation-time preservation, corrupt list versus explicit reads, invalid persisted selection and deletion/reset-receipt cleanup. Initial test fixture omitted normalized Provider config defaults; corrected it to use the existing contract parser. Targeted race test and workspace typecheck passed; full `go test -race ./...` and `go build ./...` passed after fixture correction.
- Account service still needs owned-path checks, live Codex/Claude credential checks, system account discovery, account selection reconciliation and login/removal workflows before the RPC can expose the complete original behavior. No live credential, real Provider or UI acceptance claimed.


### Remote Provider discovery event forwarding

- Added `RemoteProviderEvents`, matching the `provider.changed` branch in original `RemoteWorkspaces`: use the connected host identity instead of remote-supplied host metadata and republish through the desktop EventBus, retaining the Provider event ID/payload while allocating a desktop sequence.
- Bindings reject callbacks from replaced subscriptions. The same connection retains its last published remote sequence across rebinding, including rebinding during event delivery. Publication reserves its desktop sequence under the binding lock and drains outside it; failed publication propagates through `OnEventChecked` before Relay ACK.
- Real framed Relay test verifies spoofed-host replacement, independent desktop ordering, Provider event identity, stale binding/disposal rejection and reentrant subscription replacement without duplicate publication. Full Go race suite/build and workspace typecheck passed; targeted race test and build rerun after sequence guard, then reentrant test rerun passed.
- Production shared Relay lifecycle must call Bind before event resume and release/replace subscriptions during ownership changes; this bridge is not yet wired into a complete RuntimeHost. No real SSH host or visible UI acceptance claimed.


### Remote Provider read routing through the Relay channel

- Added `RemoteProviderReadRouter` for original `RemoteWorkspaces.route` branches `provider.list` and `provider.accounts.list`. Explicit local/unscoped reads stay local; SSH reads resolve the shared host Relay, require build compatibility, preserve operation ID and desktop plugin policy, and use the original 120-second remote request timeout. Forwarded requests omit the desktop host selector to prevent recursive remote routing.
- Remote connection/build/request errors propagate without local fallback. Incompatible builds report `REMOTE_RELAY_UPGRADE_PENDING` when relay-lifecycle is available, otherwise `REMOTE_RELAY_UPGRADE_REQUIRED`, matching the original compatibility gate.
- A real framed pipe with `RemoteRPCClient` and native method codec validates host selection, receipt/policy preservation, host-selector removal, account response decoding, incompatible build rejection and explicit local bypass. Targeted race test, full `go test -race ./...`, `go build ./...`, and workspace typecheck passed.
- The route still needs the production shared host Relay lifecycle and Runtime dispatch composition; this test does not connect to a real SSH host or implement account storage. Current CUA inspection again reports a locked Mac and failed automatic unlock. No visual/interaction/animation acceptance added.


### Host-scoped Provider RPC client and Workspace loader integration

- Added typed `ListHostProviders`/`ListHostProviderAccounts` to Client and Connection, satisfying `WorkspaceProviderAPI`. Requests validate and retain the explicit ExecutionHost envelope; ordinary requests remain unscoped. Host reads use original Main's 740-second timeout (`REMOTE_PROVIDER_LOGIN_TIMEOUT_MS + 120_000`), subject to caller cancellation, with no retry or local fallback.
- Extended native Relay request/result validation to the two migrated read methods and added full account-list validation. Invalid account selection fails the whole read; unknown credential fields are stripped from the DTO.
- Real subprocess fixture verifies remote A/B and explicit local routing, missing SSH owner rejection, invalid account UUID rejection, empty Provider lists and credential-field stripping. The real Workspace loader now runs against Connection and that subprocess, preserving remote account ownership through its state commit.
- Full Go race suite, Go build and workspace typecheck passed. Extended loader-to-subprocess scenario also passed under race after the final test addition.
- Scope: this connects the desktop transport client, not the production Runtime's host dispatcher or real SSH Provider account runtime. Those owners and UI composition remain pending; the subprocess is an isolated protocol fixture. No new real SSH/provider or visible UI acceptance evidence.


### SSH Workspace Provider loading and account summaries

- Ported renderer-safe managed/system account summary contracts and `ProviderAccountState` from `packages/contracts/src/provider.ts`, preserving UUID/auth/email validation, nullable defaults, ECMAScript label trimming, timestamp checks and unknown-field stripping. No credentials are represented in these UI DTOs.
- Added `WorkspaceProviderState`, following `app-store.ts:loadWorkspaceProviders`: coalesce by SSH connection profile, read entries and accounts concurrently, retry the pair when discovery advances the host revision, and commit both to all current matching workspaces. The existing event reducer now triggers the required reload through this owner. Completion and removal of the shared operation are atomic; a later discovery cannot join a response that already committed. Individual waiter cancellation does not cancel shared owner work.
- Retained domain scenario exercises actual `ApplyChanged` during blocked reads, stale response rejection, sibling workspace commits, canceled waiter coalescing and account-failure preservation of settled state. Six temporary differential cases against the original Zod schema matched acceptance and normalized output, including unknown credential-field removal. Temporary differential test removed; fixture outputs are in `/tmp/hearth-account-contract-reference.json`.
- Validation: full `go test -race ./...`, `go build ./...`, workspace typecheck passed; after final synchronous load admission adjustment, app race tests and full build rerun passed.
- Still pending: concrete host RPC implementation of `WorkspaceProviderAPI`, real account Runtime/storage, global Store composition and native UI dispatch/rendering. Controlled API tests do not prove real SSH or account-provider behavior. No visible-window verification in this increment; not marked aligned.


### Provider event Store projection and host isolation

- Ported `app-store.ts:applyProviderChanged` into native `app.ApplyProviderChanged`: local events update existing matching entries and application settings; SSH events increment the host revision, update only already-loaded entries for matching project host bindings, and return the first matching workspace for the required account/config reload. Unknown instances do not create entries. Discovery before initial loading still increments the revision.
- Reducer results own their data; original input state and incoming events are not mutated. This is a Store projection, not a complete Provider controller: host load coalescing/revision retries, account contracts, event dispatch into the application Store and UI binding remain required. The reload return value must not be discarded by the eventual controller.
- Retained scenario verifies same-ID providers across hosts, local default-model protection, local application-settings updates, absent workspace caches and early discovery invalidation. Relevant app/runtimeclient race tests, whole Go build and workspace typecheck passed.
- Current CUA check again reports a locked Mac and failed automatic unlock. No new original-app visual, interaction or animation evidence; no UI alignment claim.


### Provider event subscription ownership

- Added typed `Client.OnProviderChanged` and persistent `Connection.OnProviderChanged`, attached and detached with the current Runtime binding. Replaced/disconnected Runtime events are rejected; listeners receive detached payloads and may dispose subscriptions or disconnect without holding the connection lock.
- Source reference: `renderer/index.tsx` forwards events to `applyProviderChanged` in `renderer/store/app-store.ts`. Local events replace matching snapshot/readiness/maintenance and application settings; SSH events update matching host workspaces, increment host revisions and reload host account/config state without changing local Providers. That complete Store integration remains pending; this change only provides its transport subscription.
- Added a retained Provider settings scenario proving stale Runtime events cannot replace model availability, consumer mutation cannot contaminate other consumers, and disconnect during delivery prevents subsequent callbacks. Targeted test, `go test -race ./...`, `go build ./...`, and `bun run typecheck` passed.
- No new visible-window comparison or animation acceptance. This is not an aligned Provider UI or a production application entry.


### Current host power replay on Runtime readiness

- Connection now retains the latest validated host power state even while disconnected. Ready writes that state to the new Runtime before waking connection waiters or notifying restart listeners, and waits for its response off the readiness path. Superseded disconnected reports are not replayed.
- Split the existing client request implementation internally into frame admission and a single-use response waiter. The normal Request API still sends/awaits exactly once with the existing cancellation, pending-request ownership and partial-write failure behavior. Internal power replay always consumes its waiter so responses/timeouts release ownership.
- Extended the real child-process background test: a cached lock reaches first readiness, then disconnected lock/unlock changes are collapsed to the current unlocked state for a replacement Runtime. Existing transport ownership/restart tests and background routing tests passed. The fixture checks eventual applied policy; it is not native OS power-event evidence.
- Original reference: Main `updateProviderHostPower` in the Runtime-ready handler. Actual native suspend/lock/thermal/speed-limit observers and initial host-state sampling remain unfinished, as do application/UI assembly. This supersedes earlier notes describing reconnect replay as entirely absent; host observation itself is still pending.


### Native aggregate-window Provider activity controller

- Added `apps/desktop-native/internal/app/provider_activity.go`, porting Renderer renewal/interaction timing plus Main's aggregate window visibility/focus override. The controller reads host-owned window state on the UI dispatcher, ignores destroyed windows, excludes minimized windows from visibility, retains independent aggregate focus, and sends validated activity asynchronously through the native API.
- Mount sends the initial report and owns the 25-second renewal timer. Pointerdown/keydown/detached-host interaction renew the 45-second recent-interaction window; focus/visibility use Report. Unmount stops the timer and invalidates already-dispatched renewal callbacks. No incidental pointer movement is treated as interaction.
- A retained controller-to-Runtime-policy scenario proves detached focus preserves demand behind a minimized main window, destroyed/hidden windows lose authority, expired interaction cannot keep an unfocused UI active, real interaction renews demand, and unmounted controllers send no new reports. It tests execution-demand boundaries, not visual focus choreography.
- A fresh native surface inventory again reported the Mac locked with automatic unlock unsuccessful. No actual MyGo window events, 25-second wall-clock renewal, UI rendering, or animations were verified. Native window-manager/event wiring and complete application assembly remain pending.


### Background activity/power Runtime transport

- Added validated background RPC dispatch, `ProviderBackgroundService`, and typed native Client/Connection methods. Activity first updates readiness policy, then forwards the same validated lease only to an already-started account-usage owner. Host power updates only readiness policy. Both responses retain the original null result.
- Native host power sends use only the currently connected Runtime and never wait across reconnect; the host must resend its current state on Runtime readiness. Activity reporting requires aggregate host window state, preserving Main's detached-window override boundary rather than trusting one view's visibility/focus.
- Retained service scenarios prove absent account usage is not initialized, usage errors preserve the already-applied policy, invalid leases never reach usage, and power is not forwarded to usage. A real child-process RPC scenario verifies activity eligibility, lock/unlock constraints, hidden-UI lease revocation and non-waiting disconnected power notification.
- Original references: RuntimeHost background request cases and Main provider background/power forwarding. Aggregate native window activity, actual power/lock observers, current-state replay on Runtime restart, and the concrete account-usage owner remain unfinished. Tests run controlled state reports, not actual host power changes or visible UI interactions.


### Provider startup and periodic scheduler

- Added `ProviderBackgroundScheduler` with one shared startup completion, serial initial probes, authority rechecks between adapters, five-minute periodic timer ownership, periodic OpenCode exclusion, and independent opted-in maintenance discovery. Startup context cancellation applies until the initial pass settles; explicit Stop owns subsequent host shutdown.
- Added synchronous `ProviderProbeTasks.Begin` returning a waiter, retaining the existing Probe wrapper. Scheduler admission and Stop share a lock: probes are admitted before asynchronous waiting, eliminating the race where Stop invalidates old work before a queued goroutine starts a new task. Shared waiter cancellation semantics remain unchanged.
- Retained scenarios use controlled adapters and actual probe admission to prove serial startup, no further admission/commit after Stop, periodic OpenCode exclusion, demand-gated readiness, and independent version checks. Periodic decisions are invoked directly in tests; no five-minute wall-clock timer run or real external CLI discovery was performed.
- Source references: original `ProviderRegistry.startBackground`, `stopBackground`, `refreshPeriodic`, and background policy. Native UI activity/Main power events, concrete adapter/account authority resolution and full RuntimeHost assembly remain unfinished. This is scheduler implementation evidence, not full application or UI parity.


### Provider background demand and shutdown admission

- Ported `ProviderBackgroundActivity` and `ProviderHostPowerState` contracts and `ProviderBackgroundPolicy`. Bounded leases use Runtime receipt wall-clock milliseconds, preserve original strict expiry, and require visible focused/recently-interacted Provider-status UI. Suspended/locked/low-power/serious-or-critical thermal states prevent periodic readiness probes. Client observedAt does not extend authority.
- Added Registry `StopBackground` / `BackgroundStopped`: revoke in-flight tasks for authoritative adapters atomically while preserving existing snapshots, catalog and operational proof. Like the original, this state operation does not redefine manual refresh authorization or version-check behavior.
- Retained domain scenarios verify lease expiry/host constraints and a real-SQLite delayed probe during shutdown: no late cache/default-selection mutation or event publication; previously verified selection remains intact. Invalid lease input cannot change eligibility.
- Original sources: `provider-background-policy.ts`, `ProviderRegistry.startBackground/stopBackground`, and Provider contracts. Periodic timer ownership, startup serialization, native UI activity reporting and host power-event integration still need assembly. No live window/power-state or UI parity validation was performed.


### Registry removal and same-ID recreation ownership

- Added state operations for newly persisted configuration registration, adapter-state revocation after disposal, configuration removal after persistent deletion, and detached first-operational fallback selection. Revocation keeps configuration available for remaining cleanup; forgetting refuses a still-authoritative adapter. Duplicate registration cannot replace a live instance.
- Removed IDs retain probe-generation tombstones. Re-registering the same ID starts with no snapshot or settled/verified proof, so old asynchronous work cannot regain authority through ID reuse.
- Added a real-SQLite concurrent deletion/recreation scenario: a blocked old probe is revoked, persistent configuration is removed, the same ID is recreated and freshly probed, then the old probe returns. The new catalog and selected model remain authoritative; removed/recreated-but-unverified instances cannot become fallback selections.
- These operations map the state portion of original `ProviderRegistry.deleteSettings` and adapter initialization. The configuration lifecycle must still bind actual disposal/MCP/account cleanup and invoke them in the original order; complete production composition and UI verification remain outstanding. No active user Provider or application state was modified by tests.


### Unified Registry settings-list read path

- Added `provider_registry_settings.go`: `ProviderRegistryState.ListSettings` and the original `provider.list` RPC handler now read the authoritative configuration, ordered selection view and checking snapshots together, detach the capture, then project maintenance and validate results outside the probe lock.
- Preserves all configured instances, disabled-instance snapshot hiding, generation-gated Terminal readiness, safe environment source-name bindings, and current custom/default ordering. Missing enabled adapter authority is an explicit error; serving a settings read does not create an adapter or launch a probe. Missing maintenance ownership is not replaced with placeholder metadata.
- Extended the existing Registry suite with real SQLite plus controlled adapter/maintenance owners. It proves settings reads launch no Provider or event, disabled/checking instances gain no execution readiness, secret values and hidden environment maps do not cross the response boundary, returned models/bindings do not alias state, and maintenance projection can reenter state capture without deadlock.
- Full RuntimeHost dispatch and concrete Registry lifecycle remain to be assembled; this handler is not yet the native application's entry point. No original UI interaction, rendering or animation verification occurred, and no full parity is claimed.


### Registry ordering follows renamed Provider configuration

- Corrected `ProviderRegistryState` construction and mutations to rebuild the ordered selection view with the original rules: SQLite-compatible instance-ID order as the stable base, built-in instances first, Provider kind, then Runtime-locale name collation. Renaming or replacing a configuration now updates order while preserving per-instance snapshot/generation proof.
- Constructors now require the Runtime collation locale explicitly instead of relying on a previously sorted input slice. They use the existing native ICU ordering implementation; non-macOS collation is still explicitly unsupported and has not been accepted as cross-platform parity.
- Added a real-SQLite regression proving a custom Provider renamed ahead of another unsettled Provider becomes the correct initial default Chat/commit selection, without replacing its adapter generation. This fixes stale construction-time ordering that could indefinitely defer or misdirect initial selection.
- Original references: `ProviderRegistry.orderedConfigs`, `firstSettledOperationalSelection`, and SQLite `listProviders` ordering. Live Runtime locale acquisition, full Registry/application assembly, and visual sorting/interaction verification remain unfinished. No UI parity claim is made.


### Registry presentation updates preserve active proof

- Added `ProviderRegistryState.UpdatePresentation` for the original `runtimeUnchanged` branch. After caller-owned persistence and updating the adapter's own presentation fields, it verifies unchanged enabled state/model-catalog fingerprint, updates internal configuration and snapshot display name, and queues the current settings/maintenance/Terminal-readiness event without invalidating probes or advancing adapter generation.
- Execution-affecting changes are rejected before internal mutation. Added detached `Config` reads so lifecycle consumers cannot alter stored Terminal arguments or environment bindings through returned objects. Publication still occurs outside the probe admission lock.
- Extended the existing SQLite/EventBus scenario to verify rename/new-Terminal edits retain operational proof and generation, publish the new name with Terminal readiness, do not attempt snapshot-cache writes, and reject a changed executable without modifying stored configuration or issuing an event.
- Original reference: `packages/runtime/src/provider-registry.ts` updateSettings runtimeUnchanged branch. Concrete adapter presentation mutation and full configuration-service/Registry assembly remain caller-owned and unfinished; this does not prove UI, animation, or live-session parity.


### Committed Provider probes publish ordered Runtime events

- Added `NewPublishingProviderRegistryState` to connect durable probe commits, current maintenance projection and validated `provider.changed` events. Successful admission queues one event after all persistence/settings steps; failed persistence and rejected old-generation probes queue none.
- Split Runtime event admission from listener delivery internally. Event order is reserved while holding the probe admission lock; listener dispatch occurs after releasing it. The existing public `Publish` API retains synchronous delivery and recursive event ordering. Probe waiters complete after the elected dispatch operation; merged waiters do not each publish an event.
- Extended the existing real-SQLite generation scenario with actual RuntimeEventBus listeners: old delayed probes do not publish, listeners can reenter state capture without deadlock, persistent cache exists before notification, a forced snapshot-write failure publishes nothing, and published snapshots remain detached from later mutations. Existing recursive/concurrent EventBus tests also passed.
- The default state constructor still permits non-publishing isolated use; production Registry assembly must choose the publishing constructor with the actual maintenance owner. Actual adapter/account lifecycle binding, settings UI and animation comparison remain unfinished. No new original-window verification occurred; this is native integration evidence, not complete migration acceptance.


### Unified Provider Registry probe/selection state

- Added `ProviderRegistryState` in `internal/runtime/provider_registry_state.go`. Configuration, ordered selection view, cached snapshots, and adapter generation proof share the existing `ProviderProbeTasks` admission lock. Adapter replacement invalidates old tasks and updates generation/selection state atomically; commit uses the existing full SQLite catalog/snapshot/settings reconciliation.
- Cached snapshots are detached and restored as checking state with no settled/verified proof. Probe inputs, committed return values, previous snapshots and captured selection views are detached to prevent callers mutating Runtime-owned nested models or generation pointers.
- A retained real-SQLite concurrency scenario in the existing probe-result suite proves delayed old-adapter results cannot replace the new durable catalog, hydration cannot authorize execution/Terminal launch, returned objects cannot mutate authoritative readiness, and adapter removal revokes proof. The configurations supplied to this owner must already be persisted and ordered by the Registry, and replacement must go through its atomic method.
- This establishes shared state for subsequent Registry integration, not the complete Registry. Configuration insertion/reordering/presentation updates, concrete adapter disposal/account ownership, event publication, application assembly, and visible settings UI remain unfinished. No original-window or animation verification was performed; do not mark this as full parity.


### Provider manual-refresh RPC sequence

- Added `ProviderRefreshService`, the `provider.refresh` request contract, and native Client/Connection `RefreshProviders`. Optional instance IDs preserve omitted versus invalid/null input; the client validates the full settings response and uses the original 30-second default request timeout without retry.
- Follows original `ProviderRegistry.refreshSettings`: await readiness refresh; read the current update-check preference after probes; force maintenance discovery only when enabled; return the complete settings list even for a targeted refresh. Any error stops the remaining sequence without rolling back already committed probe state.
- Retained domain scenario verifies a preference changed during readiness refresh governs subsequent version lookup, targeted refresh retains the whole list, readiness/release failures cannot masquerade as refreshed settings, and malformed targets cannot start work. Actual Provider probe publication remains owned by the required Registry callback, not simulated in production.
- A fresh computer-use inventory confirmed the Mac remains locked and automatic unlock failed. No original-window/UI/animation comparison occurred. Production Registry binding and live Provider refresh verification remain pending; this item is not marked aligned.


### Provider configuration RPC and native client

- Added validated `provider.update` (`patch`) and `provider.delete` (`instanceId`) contracts, plus the original delete response (`removed`, complete application settings). The configuration service now handles those envelopes. The native Client/Connection expose typed update/delete methods with the original default 30-second timeout and no mutation retries.
- Moved the delete response out of Runtime into transport-neutral contracts. Client response validation rejects malformed settings rather than treating a partial response as successful reconciliation.
- Existing configuration domain scenarios now pass through Runtime request validation. Added a real child-process/SQLite regression in the existing runtime-client suite: a disabled custom instance's edits survive process restart; built-in deletion returns `PROVIDER_DEFAULT_DELETE`; custom deletion returns validated settings; repeated deletion reports `removed: false`. The fixture explicitly has no live adapters/accounts/MCP sessions and refuses adapter enablement, so it does not establish real Provider teardown or readiness.
- Source references: `packages/contracts/src/rpc.ts`, `packages/runtime/src/host.ts`, `apps/desktop/src/main/index.ts`, and the previously migrated Registry mutation methods. This advances the actual native transport boundary; production Registry composition and UI wiring remain pending. No visible UI or animation verification occurred.


### Provider configuration mutation lifecycle

- Added `internal/runtime/provider_configuration_service.go`, porting `ProviderRegistry.updateSettings` and `deleteSettings` orchestration against the existing validated patch merge, model-catalog fingerprint, SQLite configuration/settings storage, and explicit Registry lifecycle interface.
- Display/new-Terminal-only changes retain the existing adapter and route through presentation/snapshot publication. Runtime changes persist first, invalidate probes and maintenance, dispose the base/account adapters, remove their state and advance generation before installing/hydrating/tracking/probing the replacement. Disabling uses the original commit-selection replacement branch. Failures preserve the original partial-effect ordering rather than inventing rollback.
- Deletion rejects built-in instances before side effects, cleans up sessions/account adapters/MCP/accounts before persistent removal, and replaces only affected default Chat and commit-message selections with the first operational selection. Title-model selection is preserved, matching the source.
- Retained tests use actual SQLite with a controlled lifecycle owner to prove presentation edits preserve sessions, runtime edits revoke probe authority, disposal failure retains the newly persisted edit, failed deletion retains configuration, successful cleanup removes configuration, and only the intended selections change. The lifecycle fixture does not prove real Provider disposal, MCP detachment, or account removal; concrete Registry binding remains required.
- Still awaiting full Registry/application assembly and settings UI/interaction/animation verification. This is source-based orchestration and native storage evidence, not an original runtime or UI differential. No real Provider session or user configuration was changed.


### Shared native maintenance composition

- Added `internal/runtime/provider_maintenance_native.go`: one `NativeProviderMaintenance` owns the shared discovery cache, confirmation service, native process/script runners, and Registry lifecycle bindings. Both preparation and execution use the same actual installation-source resolver; execution invalidates the cache read by settings. The optional HTTP client changes transport only, not command allowlisting or approval.
- Ported `ProviderRegistry.refreshMaintenance`: enabled-instance filtering, optional instance scope, concurrent per-instance discovery, snapshot capture before refresh, publication after refresh, and suppression after background shutdown. A failed refresh task does not cancel other admitted instances. Registry callbacks must be concurrency-safe and return detached snapshots.
- Retained integration scenario in the existing maintenance suite runs a controlled executable through real prepare/execute RPC handling and real native launch, with isolated HTTP release responses. It proves preview does not execute, replay cannot execute twice, success invalidates/requeries release metadata, failed CLI execution preserves stderr and still reconciles, disabled providers are excluded, and stopped background work cannot publish.
- Original-source reference: `packages/runtime/src/provider-registry.ts` `executeMaintenance` and `refreshMaintenance`, and `provider-maintenance.ts`. This turn's evidence is a native integration test and source comparison, not a new original-UI or original-runtime differential. No real installer, Provider request, or user settings modification ran.
- Remaining: the full Provider Registry and RuntimeHost application entry must instantiate this composition with their production state owners; settings UI, interactions, animations, and Windows runtime validation are not accepted as aligned. This composition does not create a replacement prototype or an application entry point.


### Native maintenance release-channel readers

- Added `internal/runtime/provider_maintenance_version.go` and `NativeProviderMaintenanceDiscoveryEffects`, binding the installation-source resolver to actual HTTP release readers and bounded system-package probes. OpenCode standalone now obtains a validated fixed installer target through this binding. Shared Claude channel reading retains the selected Provider home's settings.
- Preserved Pi's raw version, Homebrew cask/formula sources, npm release tags, OpenCode strict package-version validation, apt/dnf candidate extraction, and APK's unavailable version. HTTP status/network/body failures propagate; the existing discovery owner retains matching cached results on failure. JSON null remains a failure rather than erasing an existing release. Each fetch has a four-second deadline and follows at most twenty redirects; it does not inherit Go's ambient proxy settings.
- Original Electron runtime differential: 12 controlled-response cases matched request URL, returned version, and business error. Temporary `/tmp/hearth-version-source-reference.ts`, `.mjs`, `.json`; temporary Go comparison removed. Retained tests cover wrong-channel prevention, invalid installer versions, HTTP failure, fixed target reuse, and stalled response body cancellation. No live external version fetch or installer execution occurred.
- Still pending: full Registry/application composition, settings UI approval and animation, Windows live probes, broader HTTP encoding/error-text edge parity. This is implementation/runtime evidence, not full alignment. A fresh native UI inventory reported the Mac locked and automatic unlock unsuccessful; no visible app comparison was possible.


### Provider update source: implemented, awaiting application/UI integration

Original: `packages/runtime/src/provider-maintenance.ts` (`resolveUpdateCommand`, `codexStandaloneCommand`, `homebrewCommand`, package ownership helpers). Native: `internal/runtime/provider_maintenance_source.go`.

Actual original Electron runtime versus native: 15 isolated cases matched, covering unknown/local/mise Codex rejection, npm prefix, matching/mismatched Homebrew, standalone, Vite+, Bun, pnpm, Claude system package and stable channel, OpenCode npm/native, and Pi. Temporary harness: `/tmp/hearth-update-source-reference.ts`, `.mjs`, `.json`; comparison test removed after execution. Retained product regression is `TestNativeUpdateDiscoveryPreservesInstallationOwner` in the existing maintenance suite. Fixtures only run harmless ownership-query scripts; no real updater executes.

Not marked aligned: visible settings UI, approval interaction/animation, production composition, registry network lookup, and Windows runtime behavior remain unverified or unfinished. OpenCode standalone requires a validated package-version reader; absence is an explicit error, not a guessed version.


### Actual installer stdin, output tails and exit lifecycle

Added `RunInstallerCommand` and `RunNativeProviderInstaller`, joining full bounded download, owned environment, stdin delivery and actual process execution. Installer streams retain the final UTF-16 units with incremental UTF-8 decoding instead of killing noisy installers. A poll/wake-pipe collector drains available output at parent exit, publishes that result, then continues draining inherited descendant pipes without waiting for EOF or prematurely closing them. Failed installation retains stderr and the original exit-code/-1 diagnostics. Ordinary command execution keeps its separate byte-limit behavior.

Five cases matched the original private installer method under the actual Electron binary: plain input, long BMP/supplementary tails, failed diagnostics and a gated background descendant. Retained race-tested real-process cases prove stdin delivery, Unicode tail budgets, timeout failure, parent-exit completion and continued descendant pipe usability. A real local HTTP-to-process test proves complete bytes reach cat unchanged and a failed download cannot start an interpreter. The test child timeout was adjusted to accommodate the Go race binary's exit delay; no product timeout changed. No real installer was executed.

Windows adapter, broader content encoding, the previously recorded lone-surrogate wire-preservation edge, production Registry assembly and native confirmation UI remain pending. Desktop recheck still reports the Mac locked; no UI acceptance is claimed.


### Installer download boundary

Added full-before-execution installer download with the original 30-second budget, twenty-redirect ceiling, HTTP status/null-body checks, declared-size and decoded-byte 2 MiB limits, gzip negotiation/decoding, cancellation and body closure. A failed or partial download never returns executable bytes. Ordinary empty HTTP 200 remains distinct from Fetch's null-body 204/205 behavior. Error text for network, truncation and abort paths follows the observed Electron fetch behavior.

Ten response scenarios matched the original private installer method running under the actual Electron Node mode against a local server; `/bin/cat` only echoed safe fixture bytes, never interpreted scripts. Two additional Electron fetch abort observations verified before/after-header error messages. Retained local-server tests cover declared/streamed/decompressed limits, truncation, timeout, redirect loops, complete gzip payloads and empty/null responses. Temporary differential tests were removed. Installer stdin/tail-output execution, broader content-encoding behavior, production assembly and UI confirmation remain pending; no real installer was downloaded or run.


### Actual maintenance command launch integration

Added native `providers.RunCommand` with spawn-specific PATH semantics, distinct from install discovery: quoted entries remain literal, empty entries use cwd, missing PATH uses the platform default, access failures may continue search, and relative traversal preserves symlink/parent semantics. Original command names remain in exit diagnostics. On this Mac, executable text without a shebang rejects with ENOEXEC rather than acquiring a shell fallback. `RunNativeProviderMaintenanceCommand` now joins the owned Runtime environment/home preparation to this actual executor, preserving override precedence and failure stdout/stderr.

Ten launch cases matched the actual original `execProviderCommand` bundled unchanged and run via the existing Electron binary in Node mode; no application window was opened. Cases include default/empty/quoted PATH, directories, permissions, relative executable text, symlink-parent traversal, missing binaries and nonzero exit. Retained tests verify owned lookup, no implicit shell interpretation and actual environment-bound command execution. Windows launching and non-macOS runtime proof remain pending, as do installer download/validation, complete production assembly and native confirmation UI. No installer was run; headless Electron process evidence does not establish UI parity.


### Selected native Provider process execution

Added POSIX `providers.RunSelectedCommand` for an already resolved absolute executable: literal argv, complete owned environment (empty never inherits), selected cwd, ignored stdin, independent stdout/stderr byte limits, offending-chunk discard, SIGTERM on output overflow/timeout, captured partial output and exit/signal diagnostics. Invalid UTF-8 decoding follows Buffer-style replacement, including incomplete sequences. This is the concrete selected-process layer, not a substitute for spawn/PATH/shebang/Windows shim resolution.

Retained real Go-child tests prove environment/argument/cwd ownership, nonzero-exit diagnostics, independent stream budgets, overflow failure, timeout signal and incomplete UTF-8 preservation. Six actual original `execProviderCommand` cases run under Bun against the same isolated Go fixture matched complete outputs and errors. The temporary differential test was removed. Windows execution remains explicitly unsupported; production maintenance runners, installer scripts and command-launch resolution still need integration. No installation/provider authentication was performed, and this does not establish UI or Electron-runtime acceptance.


### Selected Provider executable resolution

Corrected the existing native resolver against `resolveProviderExecutable`: strip one outer quote at each PATH-directory edge, preserve explicit empty PATHEXT versus absence, retain extensionless Windows fallback and extension spelling, use actual X_OK/F_OK access semantics, and continue after realpath failure. Windows discovery uses the original case-insensitive first-entry lookup. A selected searchable directory remains selected (the original behavior) instead of silently falling through to a different Provider installation.

Eleven actual original-source cases on this Mac matched resolved and real paths, including quoted/relative PATH, explicit paths, empty PATH segments, symlink fallback, denied execution and directory selection. Temporary differential test removed; retained ownership coverage prevents quoted PATH or selected-entry type from changing installations. The providers package also cross-compiled successfully for Windows amd64. Native Windows shim execution, actual command runners and real Windows runtime validation remain pending.


### Provider process environment and account-home preparation

Migrated the original public-environment allowlist, explicit source-name bindings (including absent-source deletion), override deletion/precedence, Runtime-relative home expansion, Claude HOME, Codex shared/shadow-home preparation and Pi's Terminal-only agent directory. Codex preparation keeps account auth local, shares only the original resource directories, accepts existing correct links, and rejects conflicting entries without overwriting them. Windows shadow-home junction creation remains explicitly unimplemented; other Windows environment semantics are source-derived and not live-verified.

Eight cases calling the original shared.ts under Bun now match both ordinary and Terminal environments using the actual captured source; direct providerBaseEnvironment fixture comparisons also match. The initial harness passed its pre-assignment source despite reference-runtime environment key normalization; correcting the harness to capture the actual source resolved that mismatch without changing production filtering. The temporary differential test was removed. This is source-runtime evidence, not Electron UI or Windows runtime proof. Retained race-tested domain cases prove ambient-secret exclusion, binding/deletion ownership, independent source maps, Terminal/Chat distinction, shared session visibility and preservation of local auth/conflicting files. Real maintenance execution/installer runners and production assembly are still pending; all filesystem verification used isolated temporary homes.


### Maintenance Registry lifecycle and RPC boundary

Added `ProviderMaintenanceService` matching Registry execution wrapping: counted maintaining leases, invalidation of prior probes on start, lease release and reconciliation on success/failure, install failure only on confirmed unavailable/uninstalled status, and success-only optional maintenance refresh. Added original prepare/execute RPC envelopes and native Client/Connection methods; prepare remains separate from confirmation, execute retains Main's 610-second deadline and is never automatically retried.

Extended the real Go-child/SQLite suite with controlled execution and probe readers: preview cannot execute, replay cannot repeat execution, failed installation still reconciles, a timeout-like probe result does not misreport installation failure, and confirmed absence does. A retained race-tested lifecycle scenario verifies an in-flight pre-maintenance probe cannot commit old readiness and final reconciliation owns the next committed result. Production Registry assembly, real runners/discovery, native confirmation UI and visual acceptance remain pending; these tests do not run actual installers.


### Maintenance confirmation execution control

Added `ProviderMaintenanceOperations.Execute`: atomic one-time record consumption, expiry and config fingerprint checks, original onStart ordering, update-source command fingerprint revalidation, per-package-manager execution serialization, script-versus-command dispatch, original command timeout/output-limit options, failure code/provider/retryability and success-only cache invalidation. Command environment now retains ordered raw JSON so ownership comparison does not lose original property order. Execution callbacks remain required; no real installer is called by this work.

The retained race-checked test exercises concurrent replay rejection, successful invalidation, configuration replacement, changed installation ownership, expiry, failure stderr precedence and failure replay rejection. Actual process/script runners, production composition, maintenance RPC/UI and real-world installer verification are still pending. Output truncation uses UTF-16 units; exact wire preservation of a lone surrogate split at the limit remains unverified (Go strings currently decode that boundary as replacement). This is execution-control implementation, not complete maintenance-flow parity.


### Maintenance preview preparation

Added strict prepare-input and preview/result contracts plus `ProviderMaintenanceOperations.Prepare`. It resolves only the original npm/Bun install methods or `update-official`, rejects missing/disabled instances and non-direct methods, captures a detached command/config fingerprint behind a UUID, and expires the record after 60 seconds. Public command preview quoting is shared with maintenance info. Eight original-manager install previews across all four Provider kinds matched after excluding generated UUID/timestamp fields; the temporary differential test was removed. Retained domain coverage rejects caller-command injection and unauthorized methods, preserves manual/disabled boundaries, and ensures discovery mutation cannot change the recorded preview.

Execute is not implemented yet: token consumption, execution-time config/install-source revalidation, package-manager serialization, process/script execution and result handling remain required. No installation was run; preview records are not yet wired to production RPC/UI or treated as complete approval-flow parity.


### Provider maintenance refresh ownership

Added `ProviderMaintenanceDiscovery` with per-instance ordered refreshes, a one-hour discovery TTL, forced refresh, matching config/version lookup, checking state, and invalidation. Source-discovery failures retain the old record; release-query failures retain only the matching old latest version while accepting the newly resolved source. Expired records remain visible during refresh. The Runtime-only command type retains install-source, ownership, environment and script metadata for subsequent preparation work; public methods use the original preview quoting and never expose these execution details. Committed command data is detached from discovery callbacks.

A retained race-checked domain scenario covers expired visible data during an in-flight refresh, source/release failures, checking cleanup, replacement-binary isolation, invalidation and producer mutation. Concrete package-manager discovery/network readers, prepare/execute tokens, production Registry composition and UI verification remain pending. No installer or update command was executed.


### Provider maintenance information ownership

Migrated maintenance-version extraction/comparison, the separate install-discovery config fingerprint, and `ProviderMaintenanceInfoProjection` from `ProviderMaintenanceManager.info/currentDiscovery`. Matching discovery supplies update methods/version; changed execution configuration or normalized installed version invalidates that display; missing installation offers the original npm/Bun install choices. Checking remains owned by the discovery task, and cache expiry remains a refresh concern rather than hiding status. These choices describe available tools; no Node.js runtime was bundled or installer executed.

A temporary differential harness called the actual original manager for 42 current/latest-version pairs and compared complete info plus fingerprints (including ordered numeric environment keys); all matched and the temporary test was removed. The retained domain test prevents replacement executables/versions from inheriting maintenance actions and protects discovery data from consumer mutation. Actual install-source discovery, release fetches, refresh task ownership, one-time prepare/execute approval and UI integration remain pending. This is not a completed maintenance workflow.


### Provider list contracts and native client

Added the original `provider.list` empty-object request parser, all-or-error settings-array response parser, and typed Client/Connection `ListProviders` methods with the existing 30-second RPC deadline. Extended the existing real Runtime-child suite to read persisted SQLite configs through `ProviderSettingsList`, preserving default/custom ordering, disabled snapshot/Terminal state and source-name environment bindings across the process boundary; null request rejection is exercised. The fixture uses disabled instances and controlled maintenance metadata, not live adapter or maintenance discovery. Production Registry/host composition and settings UI remain pending; no full Provider-list or visual acceptance is claimed.


### Provider list order and captured-state projection

Added `OrderedProviderConfigs` and `ProviderSettingsList`, following original `orderedConfigs`/`listSettings`: default instances precede custom instances, then Provider kind and stable locale-aware display-name ordering; the captured state feeds the previously migrated settings-entry projection. A differential run calling the actual original registry method compared 22 names/instances including case, accents, canonical equivalents, CJK and emoji. Go x/text collation failed this comparison and was removed; macOS system ICU passed the same fixture. The retained domain test proves default account priority for initial model selection and stable ownership for equivalent names. ICU handles are per call, with the shared dynamic library loaded once, without Node.js.

This is still implementation in progress: runtime locale capture, complete registry/list RPC composition, other-platform ICU integration, exhaustive Unicode/version equivalence and UI acceptance remain pending. Non-macOS ordering explicitly reports unsupported rather than silently changing ordering. Vendor regeneration reapplies the existing MyGo font-family patch.


### Provider settings entry projection

`ProviderSettingsEntryProjection` follows `ProviderRegistry.listSettings` for each instance: disabled entries hide snapshots and cannot launch Terminal, but maintenance still receives the stored version; missing enabled snapshots use the owning adapter's checking callback without granting readiness. Safe config projection and validated detached outputs preserve the Runtime/UI boundary. A retained domain test covers disabled maintenance, authentication Terminal readiness, synthetic checking, foreign instance ownership and consumer mutation. Registry ordering, maintenance discovery, list RPC composition and Settings UI remain pending; this is not complete settings-list delivery. The Mac was checked again and remains locked, so no new visual or interaction acceptance is claimed.


### Provider settings entries and changed events

- Original: ProviderMaintenanceMethod/Info/SettingsEntry schemas, ProviderChangedEventSchema and ProviderRegistry.publishSnapshot. Native: `internal/contracts/provider_settings_entry.go`, `provider_changed_event.go`, RuntimeEvent union branch, and `internal/runtime/provider_snapshot_publication.go`.
- Preserves maintenance method/action/package-manager constraints, required nullable versions/snapshot, full optional Provider event metadata/host/refs, and typed changed payload. Publication supplies original event identity/time and config ownership, using committed Terminal readiness/settings and mandatory caller-provided maintenance metadata.
- Twelve actual original settings-entry/changed-event schema cases matched validity and normalized output. Temporary differential test removed. Event-bus regression verifies invalid payload rejection before watermark allocation, detached producer data, full envelope serialization/parsing and preservation of Provider ownership/readiness.
- Full maintenance discovery/execution, registry commit-to-publication scheduling, native event consumer/Settings UI and live Provider acceptance remain pending. Other unported Provider event families are still rejected rather than admitted with generic payloads.

### Provider application settings process boundary

- Original: provider.applicationSettings.get/update RPC envelopes and RuntimeHost handlers. Native: `internal/contracts/provider_settings_rpc.go`, ProviderSettingsService.Handle, and typed Client/Connection methods in `apps/desktop-native/internal/runtimeclient/provider_settings.go`.
- Preserves empty get params and nested strict patch semantics, validates before dispatch, uses the existing 30-second native client deadline and validates returned full settings. The Runtime service reuses the migrated update ordering and required side-effect owners.
- A real Go child Runtime process uses SQLite and the actual framed transport. Test covers get/defaults, model/prompt update, model rejection, plugin-policy field rejection, post-save hook error propagation, process restart with persisted choices and explicit model clearing without unrelated resets.
- Model catalog and hook behavior are controlled test dependencies; no live Provider/Agent side effects or visible window was exercised. Production RuntimeHost wiring, complete registry ownership and Settings UI remain pending.

### Provider settings UI configuration boundary

- Original: ProviderSettingsConfigSchema and ProviderRegistry.toSettingsConfig. Native: explicit DTO/parser in `internal/contracts/provider_settings_config.go`, `internal/runtime/provider_settings_projection.go`, shared ordered-binding extraction in `provider_environment_bindings.go`.
- Keeps all original public configuration fields, original new-Terminal defaults and ordered target/source binding names. The UI DTO has no environmentVariables field; its strict parser rejects hidden/unknown fields and applies original binding validation. Projection is detached from Runtime input and never reads resolved environment values. Fingerprint generation reuses the same ordered-binding extraction.
- Twelve original projection cases across four Providers and absent/empty/custom Terminal args matched normalized output; original fingerprints also matched after helper extraction. Temporary differential test removed. Retained boundary tests prove secret-value exclusion, strict hidden-field rejection, binding identity and non-mutation of Runtime config.
- Native-app inventory was rechecked: the Mac is still locked and automatic unlock failed. No visual evidence was generated. Settings transport, page implementation and full registry lifecycle remain pending.

### Provider configuration patch semantics

- Original: ProviderSettingsPatchSchema, ProviderEnvironmentBindingSchema, ProviderRegistry.validatePatch/optionalPatch/updateSettings merge and terminalLaunchArgs. Native: `internal/contracts/provider_settings_config.go`, `internal/runtime/provider_config_patch.go`.
- Preserves normalized editable strings, nullable path removal, unknown-field stripping, array limits and Terminal-only NUL restrictions. Runtime merge rejects fields from other Provider kinds, duplicate environment targets and non-flag Claude Chat launch arguments. Environment bindings replace the record in user order. Terminal defaults preserve original legacy behavior; explicit empty arguments remain empty and do not rewrite Chat launch arguments.
- Ran 40 cases through the original updateSettings method, capturing the config at its storage boundary before adapter side effects. Native merged configs or Runtime error codes matched across all four Provider kinds. Temporary differential test removed. Retained domain coverage verifies identity, field/launch ownership, path clearing, source non-mutation and duplicate-binding rejection.
- Safe Renderer/native UI config projection, actual update persistence/disposal/rebuild/cache invalidation orchestration, settings RPC and visible UI remain pending. No live adapter replacement was performed in this differential check.

### Provider config persistence

- Original: RuntimeStorage upsertProvider/insertProviderIfMissing/listProviders/deleteProvider. Native: `internal/runtime/sqlite_providers.go`.
- Uses original provider_instances columns, ID ordering, non-replacing default insertion and affected-row deletion result. Native typed writes validate before mutation. Authoritative config parse failures propagate, unlike disposable cache corruption. Editing preserves cache rows; fingerprint checks prevent their reuse after execution-config changes. Deletion uses existing foreign-key cascade ownership.
- SQLite tests verify user defaults survive seeding and database reopen, explicit empty Terminal arguments remain present, execution changes reject stale cached models without deleting them, invalid edits preserve saved config, missing deletes report false, and corrupted configs remain visible/unmodified. These exercise the real config parser, fingerprint and cache hydration path together.
- This is the storage boundary only. Full Registry update/delete session/account lifecycle, default config construction, provider ordering, settings RPC and visible UI remain pending.

### Provider config contract and cache fingerprint

- Original: ProviderInstanceConfigSchema and ProviderRegistry.modelCatalogFingerprint. Native: `internal/contracts/provider_config.go`, `internal/runtime/provider_catalog_fingerprint.go`.
- Preserves required config identity, launch defaults, optional empty Terminal argument lists, NUL rejection only where the original requires it, optional URLs/paths, and nonempty environment binding names. Fingerprint serialization uses the original fixed field order and JavaScript string escaping/object numeric-key ordering; no environment values or filesystem contents are read. Zod record parsing skips `__proto__`; config and model-options parsing now retain this behavior.
- Twelve actual original schema/fingerprint inputs matched normalized values and accepted hashes after correcting special record-key handling. Cases include Unicode/HTML/line separators, optional fields, numeric environment keys and invalid arguments/bindings. Temporary differential test removed. Retained domain coverage verifies execution-config invalidation, display/Terminal-only stability, secret-value independence and invalid-binding rejection.
- Full config SQLite persistence, settings patch handling, account adapter construction, config ordering and production probe integration remain pending. No live Provider/UI acceptance is claimed.

### Admitted probe commit pipeline

- Original: synchronous admitted-result section of ProviderRegistry.runProbe, through initial selection and publishSnapshot inputs. Native: `internal/runtime/provider_probe_commit.go`.
- Under the caller's admission lock, saves nonempty discovered catalogs first, updates snapshot/settled/verified state, persists the full snapshot, then initializes only missing Chat/commit selections using the settled ordered view. Returns snapshot/settings/Terminal readiness only after success. Maintenance metadata and Runtime event publication remain separate registry responsibilities.
- Integration uses ProviderProbeTasks with real SQLite storage: a later Provider finishes first without stealing the initial preference; the earlier Provider completes and fills only the missing default while preserving the explicit commit model. Both caches retain their instance/fingerprint ownership. A SQLite failure trigger verifies the original partial-failure boundary: catalog and in-memory state remain updated, no publishable result is returned, and preferences are not initialized after the failed snapshot write.
- Full config/account owner composition, fingerprint generation, maintenance/event payload/publication, shutdown and visible UI remain pending. This integration uses controlled adapters, not a live Provider request.

### Bounded Provider probe task ownership

- Original: ProviderRegistry.probeAdapter/runProbe deadline and admission checks, advanceAdapterGeneration/invalidateProbe. Native: `internal/runtime/provider_probe_tasks.go`.
- Coalesces by adapter handle identity, tracks probe/adapter generations, uses a ten-second default deadline, preserves previous snapshots during maintenance and converts probe failures through the migrated failure-snapshot rules. Caller cancellation detaches only that waiter. Explicit invalidation aborts the task and revokes admission; replacement selects the authoritative adapter handle and advances its generation. Commit admission and the required synchronous mutation callback share a lock, so a replacement cannot interleave after a successful admission check.
- Controlled asynchronous tests verify old-account/adapter rejection, non-cooperative late results, shared work surviving waiter cancellation, maintenance suppression and bounded timeout with installation facts preserved. Fixed a test scheduling race by explicitly observing second-waiter admission; focused race checks then passed three repetitions.
- Snapshot and commit callbacks are mandatory and may not reenter the task owner; external publication must occur outside its lock. Production account authority selection, complete registry commit/persistence/publication, shutdown ownership and visible Provider UI remain pending. This does not claim full probe integration.

### Probe result reconciliation

- Original: ProviderRegistry.runProbe failure snapshot and discovered/previous-model branches. Native: `internal/runtime/provider_probe_result.go`.
- New valid models replace the displayed catalog and clear stale status. Empty discovery retains previous models except for a ready OpenCode result. Only nonempty discovered models are candidates for durable catalog replacement. Failure snapshots retain prior confirmed installation/version while reporting error; they do not infer uninstall from a deadline.
- Executed the original asynchronous runProbe method for 24 kind/status/model/installation combinations with controlled adapter/storage dependencies; native reconciled snapshot and discovered output matched. Cases use normalized typed model metadata, including invalid-name entries. Temporary differential test removed. Domain tests preserve OpenCode empty-result semantics, failure fallback, new-discovery priority, deduplication and installation facts.
- This is result transformation only: caller must enforce current authoritative account/adapter and both generations, then save discovered models before snapshot publication. Probe deadlines/cancellation/coalescing, admission ownership, ordered persistence and Provider/UI composition remain pending.

### Provider cache persistence and hydration

- Original: ProviderModelCatalogSchema/ProviderSnapshotCacheSchema, RuntimeStorage cache getters/setters and ProviderRegistry.hydrateCachedSnapshot. Native: `internal/contracts/provider_cache.go`, `internal/runtime/sqlite_provider_cache.go`, `internal/runtime/provider_cache_hydration.go`.
- Preserves original table/column ownership and atomic upserts. Writes validate before replacing durable data; absent/malformed rows return no cache, database failures propagate. Hydration prefers a matching full snapshot, updates the display name from current config, forces checking/stale metadata, and otherwise accepts only a matching model catalog. No adapter-generation proof is restored.
- SQLite-backed tests cover reopen persistence, instance isolation, invalid-write preservation, foreign-key ownership, corrupt-row non-mutation, configuration-fingerprint mismatch, checking-state hydration, model-only fallback and deletion cascade.
- Full live-probe lifecycle, authoritative account/adapter admission, config fingerprint generation, registry event publication and UI remain pending. Cached display data is not current Provider readiness.

### Full Provider snapshot contract

- Original: ProviderAuthSchema, ProviderCapabilitiesSchema and ProviderSnapshotSchema. Native: `internal/contracts/provider_snapshot.go`; ProviderSelectionSnapshot now aliases the full contract.
- Preserves required nullable version, complete model metadata, optional false/empty values, native permission modes, checked-at validation and trimmed/bounded authentication metadata. Feature validation is specific to each Provider and resume remains literal true. No additional cross-field constraint is invented beyond the original schema.
- Thirty actual original Zod cases matched validity and normalized output across all four Providers and optional/null/empty cases. Temporary differential test removed. Retained boundary coverage rejects unsupported feature names, invalid resume, malformed model IDs and missing required version before readiness selection.
- Probe generation/account admission, timeout handling, durable snapshot cache, runtime event/Provider composition and UI remain pending. Contract acceptance alone does not establish execution readiness or complete Provider migration.

### Provider model discovery schema

- Original: ProviderModelSchema and ProviderRegistry.normalizeModels. Native: `internal/contracts/provider_model_schema.go`; optional field representation corrected in `provider.go`, with corresponding Codex model construction updates.
- Preserves optional description/provider/reasoning and absent versus empty variant options, catalog defaults, nonempty effort/tier values and positive finite context size. Discovery normalization discards invalid entries and keeps the first valid entry per ID in discovery order.
- Nineteen actual original Zod inputs matched acceptance and normalized JSON output, including omitted metadata, explicit null, false/empty values and fractional positive context sizes. Temporary differential test removed. Retained catalog-to-selection test proves malformed/duplicate model entries cannot replace valid execution metadata or authorize an invalid model.
- Full ProviderSnapshot/capability contract, probe lifecycle admission, persistent model/snapshot cache and production registry integration remain pending. This schema work is a prerequisite, not a completed probe owner or UI feature.

### Provider catalog and readiness selection

- Original: ProviderRegistry isKnownSelection/isOperationalSelection/resolveOperationalSelection/firstOperationalSelection/firstSettledOperationalSelection/isVerifiedSnapshot/isTerminalLaunchableSnapshot. Native: `internal/runtime/provider_selection.go`.
- Uses an explicitly read-only projection of configured Providers, snapshots and optional generation proof. Cached known-model membership does not authorize execution. Operational selection requires enabled config, ready snapshot and matching verified generation. Initial preference waits for earlier enabled Providers to settle, then preserves default-model priority. Installed unauthenticated settled Providers may launch authentication Terminals without becoming Chat-ready.
- Called the actual original ProviderRegistry prototype methods for 24 enabled/status/generation combinations; membership, effort validation, operational resolution, both first-selection modes and Terminal readiness matched. Temporary differential test removed. Domain tests cover stale generation rejection, owner isolation, effort normalization, authentication distinction and probe completion ordering. Settings service integration now uses the migrated known-selection predicate instead of a boolean fixture.
- Production registry projection capture/locking, generation advancement/probe admission, original orderedConfigs sorting, snapshot hydration/persistence, Provider launch and visible model picker remain pending. The view requires original config order and is not a replacement registry.

### Model option normalization

- Original: `packages/core/src/model.ts` option readers, capability predicates, effort/tier resolution, normalizeModelSelection and toggleFastModeSelection. Native: `internal/core/model_selection.go`.
- Preserves requested valid effort, valid default/first-effort fallback, unsupported-tier removal, legacy `fast` to `priority` mapping, strictly boolean auto flag, variant availability, unrelated options and original Provider/model identity. Input preferences remain unchanged.
- Executed 90 catalog/selection combinations against actual original normalization and toggle functions; both outputs matched for every case. Temporary differential test removed. Retained domain coverage verifies stale-capability removal, ownership preservation, non-mutation and fast-mode enable/disable semantics.
- Runtime known/operational catalog selection, adapter-generation readiness, production Provider option use and Composer picker/UI acceptance remain pending. Pure normalization does not establish that a model is executable.

### Provider settings partial updates and effects

- Original: ProviderApplicationSettingsPatchSchema, ProviderRegistry.updateApplicationSettings, RuntimeHost provider.applicationSettings.update. Native: `internal/contracts/provider_settings_patch.go`, `internal/runtime/provider_settings_service.go`.
- Patch parsing is strict and preserves presence/null; application merges without resetting omitted choices and trims only an explicitly supplied commit prompt. Public patch maps are revalidated before use. Plugin IDs cannot be changed through this application-settings patch.
- Service requires the existing storage, a shared serialization queue, model-selection validation, maintenance refresh, Agent bridge, managed-hook and Terminal owners. It checks only explicitly supplied non-null model choices, saves before changing hooks, starts maintenance refresh only on update-check enable, and suspends Terminal status updates only after successful hook disable. A hook failure after save propagates without rolling back the persisted preference.
- SQLite-backed domain tests cover unrelated-choice preservation, explicit clear, plugin-policy bypass rejection, invalid model non-mutation, post-save hook failure and hook-before-Terminal ordering.
- Concrete Provider model availability and Agent/Terminal owner composition, transport dispatch, maintenance execution and visible Settings acceptance remain pending; callbacks are required rather than silently replaced with no-ops.

### Provider application settings schema and storage

- Original: `provider.ts` ModelSelectionSchema/ProviderApplicationSettingsSchema and RuntimeStorage get/saveProviderApplicationSettings. Native: `internal/contracts/provider_application_settings.go`, `internal/runtime/sqlite_provider_settings.go`.
- Preserves defaults, explicit nullable model choices, scalar option records including present empty objects, optional plugin IDs, bounded nonempty skill IDs, and 4,000 UTF-16-unit prompt limit. SQLite validates before writing the original singleton table; malformed records fall back in memory without replacement. Recognized retired default prompts migrate to empty instructions; custom prompts remain intact. Database read errors propagate, while read-time migration write errors retain the migrated return value as in the original.
- Fourteen actual original Zod cases matched validity and normalized output; temporary differential test removed. Retained SQLite coverage verifies reopen persistence, model option preservation, invalid-write non-mutation, retired-default-only migration, unrelated preference preservation and corrupt-record read fallback without rewriting.
- Application-settings patch handling/RPC, plugin read/write composition, Provider refresh/event behavior and full Settings UI remain pending. No UI acceptance is claimed.

### Local plugin settings ownership

- Original: `plugin-registry.ts` snapshot/setEnabled, with ProviderRegistry preference and change callbacks. Native: `internal/runtime/plugin_settings.go`.
- Each desktop lifetime owns a UUID and monotonic revision; snapshots detach preference arrays. Enable/disable preserves ordered Set semantics and unknown stored IDs. Required save completes before revision/change publication; unknown IDs and save failures do not publish success. Writes are serialized; policy/resource reads are synchronized. Incoming remote policy never calls the local preference writer.
- Retained tests verify save failure, unknown IDs, callback snapshot visibility, metadata isolation, restarted desktop identity, remote/local separation, and concurrent choices without lost IDs or revision notification reorder.
- This is the local settings owner with required injected preference IO, not a replacement storage format. Full ProviderApplicationSettings schema/SQLite integration, actual Runtime change events, remote synchronization and visible Settings UI remain pending.
- Native-app inventory was rechecked during this turn: the Mac remained locked and automatic unlock failed. No UI acceptance evidence was produced.

### Chat resource contract and plugin discovery

- Original: `chat-content.ts` ChatResourceSchema and `plugin-registry.ts` resources. Native: `internal/contracts/chat_resource.go` and `internal/runtime/plugin_resources.go`.
- Preserves the skill/command/agent union, trimmed invocation/aliases, optional metadata and owner identities, unknown-field stripping by variant, and rejection of invalid/null typed fields. Discovery emits enabled builtin file skills in catalog order with canonical invocation, icon and quick-action metadata.
- Nineteen representative inputs were executed against original Zod and native parsing; validity and normalized outputs matched. Actual original bundled resource output also matched. Temporary differential test removed. Retained domain coverage verifies per-desktop filtering, fail-closed missing policy, current revision, detached metadata and discovery-to-invocation ownership.
- Complete Provider resource discovery, Composer state/menu integration and visible UI/interaction/animation acceptance remain pending; this is contract/runtime progress only.

### Embedded original plugin resources

- Source: `packages/runtime/src/bundled-plugins.ts` and its selected package exports. Native: `internal/runtime/bundled_plugins.go`, `resources/plugins.generated.json`, and `apps/desktop-native/scripts/generate-plugins.ts`.
- Generation imports the original explicit selection instead of maintaining a second plugin list. Ordered JSON retains the same path/content strings and snapshot identity. `go:embed` makes catalog access independent of source files and JavaScript runtime availability.
- `go generate ./internal/runtime` and the generator's `--check` pass. A retained packaging test loads the embedded default catalog, materializes resources, and verifies that advertised skills resolve to their actual packaged instructions and expand successfully.
- Built a standalone Go test executable and ran the embedded-resource scenario from `/tmp` with an empty environment and `PATH=/nonexistent`; it passed without Bun/Node or a repository working directory. Full Go race tests/build and workspace typecheck also passed.
- This completes resource embedding only. Production Provider composition, local settings integration, complete resource contracts and visible plugin workflows remain pending.

### Plugin resource snapshots

- Original: `plugin-registry.ts` materialize. Native: `internal/runtime/plugin_snapshots.go`.
- Preserves ordered JSON serialization for SHA-256 addressing, host-local default directory, UTF-8 text/base64 icon bytes, private directory/file creation modes, exclusive writes and existing-content verification. Existing resources are never overwritten or deleted on conflict.
- Executed the actual original PluginRegistry materializer with the current bundled plugin in an isolated temporary directory. Native snapshot digest and every emitted file matched. Temporary differential test removed. Retained domain tests prove stable paths, binary resource preservation, upgrade isolation for existing sessions, and rejection/preservation of externally modified files.
- Full native packaging, bundled-resource generation, Provider launch integration and cross-platform filesystem verification remain pending. This does not establish plugin subsystem or UI completion.

### Explicit plugin invocation and prompt expansion

- Original: `chat-resources.ts` invokedSkillNames/maskInlineCode and `plugin-registry.ts` selected/calls/assertAvailable/expand/expandCalls. Native: `internal/runtime/plugin_invocations.go`.
- Preserves quote/fence/inline-code exclusion, paragraph and NUL boundaries, JavaScript whitespace, canonical invocation identities and catalog ordering. Expands only selections from the original user prompt, never generated resource text. Revalidates current policy and component ownership before per-plugin deduplication.
- Compared 176 cases against the actual original TypeScript parser, including CRLF, Unicode terminators, malformed fences, code adjacency, embedded NUL and Unicode invocation names. All matched; temporary differential test removed. Retained domain tests prove explicit authorization, generated-text isolation, single expansion, stable ownership and disabled/unknown component rejection.
- Provider/Chat submission and queue wiring, packaged resources, materialization and visible plugin selection are still incomplete. These parser/runtime checks do not establish end-to-end Chat or UI parity.

### Bundled plugin catalog

- Original: `plugin-registry.ts` constructor/list/read plus `plugins.ts` metadata shapes and the actual bundled-plugin export. Native: `internal/contracts/plugins.go`, `internal/runtime/bundled_plugin_catalog.go`.
- Preserves ordered resources, manifest identity/component derivation, display/category defaults, icon/skill/license/upstream metadata, required resources, path checks and duplicate plugin/invocation rejection. Catalog reads use current PluginPolicyState and return detached metadata.
- Actual original PluginRegistry list/details were compared against native output using the current bundled files; both matched. Temporary differential test removed. Retained tests prove resource containment/identity rejection, missing-resource rejection, current-policy enforcement and caller-mutation isolation. Full adversarial manifest differential coverage remains unrun.
- Missing: native packaged resource embedding/generation, full resource/invocation/prompt expansion, content-addressed materialization, local setting persistence, Provider wiring and visible Settings verification. This catalog is not a completed plugin subsystem.

### Per-desktop plugin policy application

- Source: `plugin-registry.ts` sync/run/bindInvocation/runForInvocation/releaseInvocation/disabledIds and RuntimeHost request-policy dispatch. Native: `internal/runtime/plugin_policy_state.go`.
- Uses explicit Go context ownership, independent registry context keys, monotonic per-owner policy updates and durable-in-memory invocation-to-owner association. Queued work resolves the latest policy at execution time; unknown/restored/released work shadows a draining desktop context and fails closed on a relay. Incoming sync never writes the local/shared preference reader.
- Tests cover two desktops, stale/equal revisions, asynchronous isolation, source/result mutation isolation, invocation release, fresh relay policy admission and request-scope/sync dispatch including invalid-policy rejection.
- This is the policy ownership part of PluginRegistry only. Manifest validation, bundled resources, prompt expansion, immutable materialization, local Settings persistence/revision updates, complete Provider/Chat queue propagation, production host wiring and UI remain unfinished. No complete plugin parity claim is made.

### Migrated Relay method contracts and plugin policy

- Source: `packages/contracts/src/plugins.ts` PluginPolicySchema and `rpc.ts` request/result schemas. Native: `internal/contracts/plugin_policy.go`, `remote_requests.go`, `internal/runtime/remote_rpc_codec.go`.
- Enables validated Workspace update, plugin sync, Relay status/stop/stopIfIdle contracts. Preserves request identity, optional host/policy, normalized method params, lifecycle blockers, nullable results and stopped status. Other methods remain explicitly unported; no generic pass-through was added.
- Twenty actual original Zod policy inputs match native acceptance and normalized output, covering Unicode owner limits, safe-integer revision, disabled-list contents/count, null and unknown fields. Temporary comparison test removed.
- Remote rename integration now uses NativeRemoteRPCCodec and verifies desktop owner/revision/disabled policy survives forwarding. Framed-channel tests verify invalid policy and unported methods never reach the host, followed by a valid status request preserving lifecycle blockers.
- Pending: remaining method/event contracts, plugin policy application on the remote service, production Relay lookup/installation and real SSH/UI verification. Mac inventory was rechecked and remains locked; no reference/test window was opened.

### Remote Workspace rename routing

- Source: `remote-workspaces.ts` route/routeOwned/workspace.update mirror branch and requireCompatible. Native: `internal/runtime/remote_workspace_update.go`. Shared remote-status ownership preserves SSH/REMOTE error publication and later-success clearing, with ordered event delivery outside the state lock.
- Retains durable binding resolution, explicit host mismatch rejection, local fallthrough only for local owners, upgrade-pending/required gating, original request ID/plugin policy, 120-second host timeout, result validation, desktop ownership remapping and display-name persistence only after host confirmation.
- Controlled framed Relay plus real SQLite integration verifies no premature mirror write, forwarded operation identity, remote failure propagation/status, successful name persistence/remapping and error clearing, explicit-host mismatch and incompatible-build rejection. It uses a method-specific test codec and an injected Relay lookup; this is not a live SSH or production host integration.
- Pending: production method codec registry/plugin-policy validation, shared Relay lookup/installer, remaining routing branches, native client process-boundary rename verification and UI interactions. No full remote rename parity claim is made.

### Workspace rename call chain

- Source: WorkspaceUpdateInputSchema, Main workspace:update handler, RuntimeHost remote routing / enqueueProjectOperation, WorktreeManager.updateWorkspace and storage.updateWorkspaceDisplayName. Native: `workspace_update.go` contract/client, `workspace_update_service.go`, `keyed_operation_queue.go`, storage display-name update.
- Preserves trimmed 1–160-unit labels, 30-second native RPC deadline, remote routing before local mutation, per-Project operation order and label-only storage updates. No Sidebar event was invented. The remote router and shared Project queue are required dependencies; local mutation also rejects SSH-owned workspaces if an incomplete router erroneously falls through.
- Real SQLite service tests verify normalized labels, checkout/history ownership retention, blank-label rejection, unchanged mirror after remote failure and remote-to-local fallback rejection. Queue tests verify same-owner exclusion, independent-owner progress and recovery after a predecessor fails.
- Native client process-boundary rename verification, complete remote router/mirror composition, production dispatch and visual/interaction acceptance remain pending. These service tests do not establish complete rename parity.

### Transactional remote Project projection

- Source: `remote-workspaces.ts` mirrorProject/mirrorWorkspace and storage repository-metadata update. Native: `internal/runtime/sqlite_remote_projection.go`; binding writes and Workspace sync now expose locked internals for one atomic projection transaction.
- Preserves remote Workspace IDs while replacing desktop Project/binding ownership, filters durable hidden paths, updates changed binding root/VCS metadata, and updates Project repository facts only from the first binding when no local checkout exists. Local Project name/icon metadata is retained. Navigation/script refreshes remain the router responsibility and are not replaced with no-ops.
- SQLite tests cover first-remote, secondary-remote and local-plus-remote Projects, hidden-path exclusion, metadata ownership and nested rollback: a Workspace ID collision after an earlier insert restores Project root, binding root, Workspace availability and removes the partial insert.
- Full host attachment, event projections, Relay installation and UI execution are incomplete. This storage transaction does not establish full remote synchronization parity.

### Binding-scoped Workspace synchronization

- Original: `storage.ts` findWorkspaceByPath/syncWorkspaces, consumed by `remote-workspaces.ts` synchronization. Native: `internal/runtime/sqlite_workspace_sync.go`.
- Validates the Project/binding before mutation, marks only its Workspace records unavailable, updates existing binding/path identities without replacing IDs or user display names, and uses a savepoint to roll back partial sync failures. Paths are matched on the explicit host; omitted host means local.
- SQLite domain tests verify durable ID and Chat-history preservation under rediscovery with a different supplied ID, display-name preservation, branch/main-worktree metadata refresh, cross-host availability isolation, identical-path routing, full rollback after a cross-host primary-key collision, and explicit binding-mismatch rejection.
- The complete remote router still needs Project projection transactions, hidden-directory filtering, mirror identity, Relay installation and application integration. These successful storage checks are not proof of complete host synchronization or UI alignment.

### Project host identity and Workspace execution ownership

- Original: `storage.ts` save/get/list/getLocal/deleteProjectHostBinding and getWorkspace; `workspace-execution.ts` owner resolution/local guard. Native: `internal/runtime/sqlite_project_hosts.go`, `internal/runtime/workspace_execution.go`.
- Binding writes preserve Project and execution-host identity while allowing metadata/path changes. Unbind is blocked until its Workspace records are removed. Owner resolution holds one storage lock across Workspace/binding reads; explicit binding failures never fall back locally. SSH availability does not alter the execution owner.
- Real SQLite tests verify unavailable SSH ownership, local execution rejection, successful local routing, immutable-host protection, metadata updates, cross-Project corruption rejection, missing Workspace rejection and guarded/successful/idempotent unbind. The initial cross-Project fixture reused an already-owned local path and correctly hit the schema unique constraint; the fixture now uses its own path.
- These APIs are foundations; full remote routing and every filesystem/Git/process call-site guard remain to be migrated and integrated. No live host or visual acceptance is claimed.

### Durable remote replay and detached directories

- Source: `packages/runtime/src/storage.ts` get/saveRemoteEventCursor and detach/restore/isRemoteWorkspaceDetached; `remote-workspaces.ts` observe-before-save listener; `remote-rpc-client.ts` listener-before-ACK. Native: `internal/runtime/sqlite_remote_recovery.go` and `RemoteRPCClient.OnEventChecked`.
- Cursor updates replace incarnation and sequence together; no max-sequence rule can skip a restarted relay. Missing records remain distinct from database errors. Remote paths remain exact binding-scoped identifiers, not local filesystem paths.
- Real SQLite reopen tests verify cursor recovery with a lower new-incarnation sequence, unknown-profile rejection, cascade deletion, idempotent hiding, cross-binding isolation, explicit restore and binding cleanup. Framed-channel integration verifies persistence before ACK and resumption from the reopened database. Observer failure closes the channel without ACK or cursor advancement.
- These storage operations are not yet wired into the complete remote Workspace router. Actual host synchronization, navigation/resource/Terminal restoration and UI acceptance remain open. Native app inventory was rechecked; Mac lock still prevents visible reference verification, and no test windows were opened.

### Composed Relay client and event replay

- `internal/runtime/remote_rpc_client.go` composes the migrated channel/request owners with original `RemoteRpcClient` replay behavior: owner-installed listeners, matching-incarnation resume, old-incarnation invalidation, duplicate suppression, ACK, gap notification/cursor update, foreign-incarnation rejection and terminal listener/request cleanup.
- Framed duplex scenarios cover resume at sequence 3, duplicate/older events, advancement and ACK at 4, a journal gap at 9, restart with a new incarnation, removal of listeners, successful decoded responses and foreign events rejecting pending operations with their original operationId.
- A temporary real-time exercise observed the first heartbeat and confirmed terminal closure when no pong arrived (31.5-second race-enabled run including setup/test overhead). This supersedes the earlier unexercised heartbeat-expiration note. Temporary long-running test removed; routine checks remain non-window tests.
- The current Runtime event parser still supports only migrated Sidebar/SSH families. Other original event families are rejected, not silently dropped; complete event payloads and method codecs must be migrated before production enablement. Real SSH/Relay installation, Workspace restoration and UI comparison are still incomplete.

### Relay in-flight request ownership

- Source: `packages/runtime/src/remote-rpc-client.ts` request/response/fail behavior and `packages/contracts/src/rpc.ts` response/error schemas. Native: `internal/runtime/remote_rpc_requests.go`, `internal/contracts/runtime_response.go`. RuntimeError now carries provider/details; Request can carry pluginPolicy.
- Preserves ready-before-request admission, pre-send cancellation, 128 pending requests, duplicate-ID rejection, explicit invalid option rejection, default/max timeout, cancellation control frames, and non-retryable REMOTE_OUTCOME_UNKNOWN with operationId after send/timeout/disconnect. Expected-pending identity prevents a late cancellation from settling a replacement request.
- Framed duplex tests compose the new owner with RemoteRelayLink and verify matching operation receipts, canceled-request late-response rejection, no replay, remote failure details and timeout cancellation. Additional ownership tests cover all 128 outstanding receipts, admission limits and explicit empty-ID/zero-timeout rejection.
- Method-specific request/result validation remains a required codec dependency, not a permissive production fallback. Full method registry (including binary preview results), event replay, production client assembly, remote service/network verification and UI acceptance are incomplete.

### Relay handshake and channel liveness

- Source: `packages/runtime/src/remote-rpc-client.ts`. Native channel component: `internal/runtime/remote_relay_link.go`. This is a prerequisite of the complete RPC client, not a replacement for its unfinished request/event semantics.
- Implements ten-second handshake timeout, absent/unresponsive classification, five-second health checks with per-probe UUIDs, five-second heartbeat ticks with twenty-second reply deadlines, sixteen-MiB bounded write ownership, partial writes, EOF/truncated-frame handling and one-shot closure. Health timeout alone preserves the live channel.
- Controlled duplex tests verify independent probe identity, successful matching pong, timeout without destroying sessions, outstanding probe rejection on close, unavailable/truncated/timed-out handshakes, and blocked-peer backpressure. The heartbeat code is ported but its elapsed-time expiration path has not yet been exercised.
- Post-handshake RPC/event validation and pending-operation cleanup remain mandatory owner callbacks. No production no-op handlers were installed. Missing: complete request/response handling, outcome-unknown receipts, event replay, live SSH service checks, Workspace restoration and visible UI acceptance.

### Remote Relay framing and contracts

- Sources: `packages/runtime/src/remote-frame.ts`, `packages/contracts/src/remote-relay.ts`, and the `remote-workspaces.ts` relay/connectHost call chain. Native: `internal/runtime/remote_frame.go`, `internal/contracts/remote_relay.go`.
- Preserves 8-MiB length-prefixed UTF-8 JSON framing, incremental reads, truncated-frame failure, permanently poisoned decode state, and canonical binary-result validation. Binary-returning native methods must explicitly use `RemoteBytes`; ordinary JSON records are never implicitly converted on receive.
- Six actual original encoded frames decoded in native one-byte increments; seven original malformed/truncated cases matched permanent rejection; five binary-result cases matched original decoding/rejection. Temporary differential test removed. Retained domain tests cover message integrity across every split point and invalid-channel rejection.
- Handshake/control/status parsers retain protocol/platform/architecture limits, UUID identity, capability bounds and JavaScript safe-integer cursor limits (confirmed against actual Zod at 0, max-safe, max-safe+1 and 1e100). Complete contract differential coverage remains pending.
- Still missing: remote RPC request ownership, health checks/heartbeat, cursor replay, installer, host restoration, production composition and UI validation. No remote connection or restoration parity claim is made.

### SSH connection RPC composition

- Original source chain: `packages/contracts/src/rpc.ts` -> `apps/desktop/src/main/index.ts:2862` -> `packages/runtime/src/host.ts:546` -> connection manager / remote Workspace owner. Native: `internal/contracts/ssh_connection_rpc.go`, `internal/runtime/ssh_connection_service.go`, `apps/desktop-native/internal/runtimeclient/ssh_connections.go`.
- All five connection methods are dispatched, reusing existing prompt parsing/ownership. Connect uses the original 900,000-ms deadline; other methods retain 30 seconds. Successful authentication must await remote Workspace attachment. Attachment failure propagates while retaining the authenticated transport state, as in the original.
- A real Go child process exercises the typed client/service/manager boundary with controlled transport and Workspace fixtures: list, repeated-connect generation reuse, disconnect, new generation on reconnect, and attachment failure. This is IPC evidence, not real SSH network evidence. Runtime ownership tests also verify attachment completion ordering and that invalid disconnect input cannot mutate state.
- Manager state publication now precedes shared-attempt settlement through its effect queue. Production Runtime dispatch, remote Workspace implementation, transport selection, network and visual acceptance remain open.

### SSH connection generations and lifecycle

- Original: `packages/runtime/src/ssh-connection-manager.ts`. Native: `internal/runtime/ssh_connections.go`; OpenSSH implements its channel/transport interfaces.
- Implements shared connection attempts, stable generation ownership, current-attempt checks after resolution/connection, late transport disposal, connected-only access, disconnect/removal guards, managed-identity forwarding and explicit-operation authentication scopes. OpenSSH uses the original random echo sentinel, 180-second timeout and 64-Ki UTF-16 output bound.
- Controlled tests prove that canceling one RPC wait does not abort the shared attempt; detached connector results cannot revive a connection; a failed sentinel is not reported connected; shutdown cancels operation prompts and rejects late answers. Transport close transitions an established connection to disconnected.
- Dependencies are explicit: the real transport-selection factory (including ssh2-equivalent behavior), full Runtime composition, network authentication, host-specific lifecycle scenarios and UI remain unverified/incomplete. No permissive production connector was introduced.
- Rechecked native UI access: the Mac is still locked and automatic unlock failed. No reference/test window was opened, and no visual parity claim is made.

### OpenSSH process/channel composition

- `internal/runtime/ssh_openssh.go` ports OpenSshTransport child ownership, native askpass environment, exec/direct-tcpip launch, stdin half-close, bounded diagnostics, exit-aware stdout completion, authentication-error precedence, managed-identity updates and transport close listeners.
- Controlled EOF-before-failed-exit scenario prevents a consumer recording false success. Actual local OpenSSH `-G` and invalid-option subprocesses verify successful output, failure propagation, child retirement and rejection after transport close. No network or Provider request is made.
- Pending: real askpass authentication through OpenSSH, live forwarding, interrupted/backpressured channels, Windows process behavior, connection-manager integration, packaging and UI validation. These tests do not establish complete transport or SSH parity.

### OpenSSH channel policy and credential ownership

- Source: `packages/runtime/src/ssh-transport.ts`, OpenSshTransport constructor, launch, forward and close. Native: `internal/runtime/ssh_openssh_policy.go`.
- Preserves trust-file deduplication/quoting, strict yes versus ask policy, target/override argv boundaries, direct-tcpip validation, and password/passphrase-only caching. Host-key and challenge answers bypass the cache; failed child exits clear it; answers after transport close cannot repopulate it.
- Actual local OpenSSH `-G` verifies four exec/forwarding and strict-policy combinations without connecting. Ownership tests exercise successful reuse, failure invalidation and a pending answer racing close.
- An attempted spaced-path `-G` assertion exposed ambiguous unquoted paths in OpenSSH output; the existing resolver splits these as the original does. That assertion was replaced with an unambiguous path. Spaced-path runtime acceptance remains unverified; this is not evidence that spaced paths work.
- Still pending: composition with child process/channel lifetime, real SSH authentication/forwarding, packaging and visible UI acceptance. No item is marked fully aligned from these checks.

### Native askpass executable and loopback authentication bridge

- Added `apps/runtime/cmd/hearth-ssh-askpass` and `internal/runtime/ssh_askpass.go`: the original two-line token/hint plus NUL-terminated prompt protocol, status/credential response, five-second write and 180-second read deadlines. The native executable replaces the shell helper dependency without introducing Node or credential-bearing scripts.
- Added one-child loopback-only server ownership, random 32-byte tokens, 64-KiB request and 8192-UTF-16-unit prompt limits, original host-key/passphrase/password/challenge classification, fingerprint extraction from prompt/diagnostics and explicit authentication-error retention. Close releases the listener/sockets and cancels the supplied authentication context.
- Retained real loopback/process tests prove wrong tokens cannot prompt or obtain credentials, actual helper-process output preserves secret bytes, host confirmation requires a fingerprint, oversized prompts fail and shutdown closes pending sockets. Only isolated fixture values were used.
- Built the actual Go helper binary and ran it alongside the original `createSshAskpass` system-shell helper against the same temporary loopback protocol harness. Six executions matched complete request bytes, output and success/failure status, including Unicode/multiline prompts. Temporary scripts/helper binary were cleaned from their test directory. Windows helper execution is not yet verified.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed, including the new helper command. No visible UI or external SSH connection was opened.
- Pending: OpenSSH child launch/channel/exit integration, secret-cache lifecycle, transport manager, package resource location and visible authentication UI. No real SSH server or production credentials were used; this is helper/protocol compatibility, not complete connection acceptance.


### SSH wire-key trust verification and private confirmation storage

- Added `ssh_host_trust.go` from the actual `ssh-host-trust.ts` dependency of connection setup: bounded wire-key identity/fingerprint extraction, HostKeyAlias/port lookup, plain/wildcard/negated/hashed known-host matching, revoked/changed/strict-policy outcomes and OpenSSH certificate/marker fallback errors. Changed or revoked keys cannot become unknown-key prompts.
- Added bounded known_hosts reads, original 32-source deduplication, separate application confirmation storage, random salted HMAC-SHA1 host entries, private creation/chmod and durable sync. Confirmation never edits the user's OpenSSH trust files. Filesystem errors and oversized trust sources propagate rather than permitting first-use confirmation.
- Fifty-six actual original trust evaluations plus complete wire identity matched Go. The comparison included actual original-store hashed output and unpadded base64 variants. Temporary comparison was removed; original temporary trust files were cleaned up.
- Retained tests prove mismatched/revoked keys fail, valid trust is preserved across algorithm entries, explicit exclusions apply, confirmed private files are hashed and mode 0600, user files remain unchanged, HostKeyAlias owns lookup identity and invalid/oversized inputs cannot become approvals.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. Latest CUA inspection still reports the Mac locked; no visible UI acceptance was possible.
- Pending: connection-manager composition, actual SSH2-equivalent/OpenSSH transports and askpass, real server handshake and UI trust confirmation. This unit implements a required connection dependency; it does not claim the connection manager itself is complete. No real SSH server or credentials were used.


### SSH target RPC lifecycle guards and native client

- Added all seven original SSH target RPC parameter/result contracts, host service dispatch and typed Client/Connection methods. Optional query/alias selection and wrapped add/update/import/remove results retain the original schemas; malformed selection is rejected before side effects.
- `ssh_target_service.go` requires actual passwordless, connection and Browser lifecycle owners. Update/removal check passwordless idle before connection removability; import checks every existing target before discovery. Removal preserves the original sequence: require prior profile → binding-aware deletion → forget authorization → close Browser host. Failed authorization cleanup restores the exact saved profile and propagates failure.
- Retained real SQLite tests verify failed cleanup restores identity/config/timestamps, Browser ownership remains open on failure, successful removal closes the correct owner, guard rejection prevents mutations/imports and malformed requests never reach lifecycle effects.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No visible-window or network SSH test was run.
- Pending: concrete passwordless/connection/Browser managers, their common concurrency/lifecycle admission and production host composition; client process-boundary target RPC scenarios and visible Settings binding remain unverified. Required lifecycle interfaces have no permissive production fallback. Tests use explicit controlled lifecycle fixtures and do not prove actual SSH authorization cleanup.


### Native glob character classes and complete Include/import binding

- Added original ordinary/negated/range/POSIX character classes in `ssh_glob_class.go`, including invalid-class behavior, literal single-character optimization and mixed class alternatives. A Unicode class switches the whole segment to code-point matching; otherwise matching uses UTF-16 units. Case folding now follows Unicode/non-Unicode matcher distinctions instead of lowercasing the entire pattern and filename.
- Two hundred forty-seven new actual Node filesystem patterns matched results; reran 26 positive and 32 negative group patterns after the parser changes, all matched. Differential fixes covered Kelvin-sign folding, Unicode POSIX classes, explicit dot handling and bracket/group delimiters. Temporary comparisons and fixtures were removed.
- Added `NewSSHConfigDiscovery` as the native default matcher binding. A retained real filesystem/SQLite integration covers Include → grouped/character-class glob → inventory → explicit import → reimport, proving selected ASCII/Unicode targets and stable profile IDs without importing unrelated configs.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No visible window or network SSH connection was opened.
- Pending: additional brace/path optimization edge cases and Windows/Linux filesystem acceptance; finite comparisons do not prove exhaustive Node equivalence. SSH host RPC lifecycle guards, transport and actual Settings/native-window integration remain unfinished. No UI acceptance or real SSH connection is implied by config import tests.


### Native negative glob groups and suffix exclusions

- Added `!()` evaluation with original suffix-aware exclusions, empty negative groups, nested positive/negative alternatives and repeated group composition. Inspected the running Node minimatch AST's negation filling and flattening behavior; preserved its nonempty-star rules and double-negation suffix copying rather than replacing them with intuitive complement semantics.
- Two hundred forty-nine actual Node filesystem pattern results matched native results, covering prefix/suffix variants, nested groups, alternatives, stars/questions, hidden files and supplementary-character names. Differential failures exposed four special AST behaviors; corrected against the actual matcher. Removed the temporary comparison and filesystem fixture.
- Retained file-selection regression verifies an excluded config basename remains excluded with its suffix, while similarly prefixed live configs remain selectable and backup/hidden files are not accidentally imported.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No UI window or network SSH connection was opened.
- Pending: broader character classes, Unicode/brace/path-optimization edge cases, platform filesystem verification and default discovery binding. These finite matcher comparisons do not establish complete Node glob equivalence or UI acceptance.


### Positive native glob groups and UTF-16 matching

- Added a native reachable-position matcher for `@()`, `?()`, `+()` and `*()` groups in `ssh_glob_groups.go`, including nesting, alternatives, repetition and empty branches without repetition loops. Explicit hidden-name alternatives remain selectable; wildcard branches do not implicitly admit hidden files.
- Twenty-six actual Node `fs.globSync` fixture patterns matched native results. Differential testing identified UTF-16 single-unit wildcard semantics; fixed positive-group matching to use UTF-16 positions while preserving literal supplementary characters. Temporary comparison and fixture were removed.
- Retained file-selection regression verifies grouped Includes select only requested configs, explicit hidden alternatives work, empty repeated alternatives terminate and a one-unit selector does not match a supplementary character.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No UI window or SSH network connection was opened.
- Pending: negative extglobs, broader character-class/Unicode/brace/path-optimization cases, platform filesystem verification and default discovery binding. Positive groups are an implementation advance, not a claim that all Node matcher semantics or SSH importing are accepted.


### Native Include glob filesystem traversal foundation

- Inspected the running Node 26 `internal/fs/glob` source and its embedded minimatch options. Added `ssh_glob.go` with native filesystem traversal, magic-segment platform case handling, hidden-path rules, recursive globstar, literal symlink traversal, wildcard symlink exclusion and result deduplication. Added nested comma braces and numeric/alphabetic range expansion.
- Thirty-three actual Node `fs.globSync` filesystem results matched Go, including ordinary/class patterns, trailing separators, hidden paths, recursive traversal, broken/cyclic symlinks, explicit links, nested braces, zero-padded ranges and descending/stepped ranges. Initial differential failures exposed wildcard symlink traversal; fixed against the observed source behavior. Removed temporary comparison and filesystem fixture.
- Retained ownership regression proves wildcard-discovered directory links cannot duplicate imported graphs, explicit links remain usable and explicitly requested hidden files are discoverable.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No visible windows or SSH connections were opened.
- Pending: extended groups, complete character-class/brace/optimization edge cases, Windows filesystem semantics and broader differential coverage. Extended groups fail explicitly rather than silently returning incomplete discovery. This implementation is not yet installed as the default mandatory glob dependency, and no complete import acceptance is claimed.


### Bounded SSH Include graph and discovery/import entry points

- Added `ssh_config_files.go` with the original lexical visited-path ownership, 16-level depth, 128-file admission and aggregate one-MiB bounds; missing/unreadable files are ignored, oversized graphs fail explicitly. Includes retain original relative/home paths, quoted arguments, insertion order and UTF-16 sorting. Reads allocate only up to the aggregate limit plus one byte.
- `SSHConfigDiscovery` now supplies default home/config/user behavior, and manager `ListConfigHosts`/`ImportConfig` execute complete discovery before filtering or mutation. The filesystem glob implementation remains an explicit mandatory dependency, so incomplete wildcard handling cannot silently masquerade as complete discovery.
- Four actual original Include graphs matched complete Go output or the original size error: cyclic/duplicate paths, basic wildcard sorting, depth admission, file admission and oversized content. Temporary fixtures/comparison test were removed. These fixtures use a basic-pattern adapter solely for their known patterns, not a production Node-glob replacement.
- Retained filesystem/SQLite tests cover cycle ordering, missing files, depth/file admission and oversized graphs causing zero profile imports. They do not prove every Node glob pattern, Unicode decoding edge or target-OS filesystem behavior.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No visible window was opened.
- Pending: native Node-compatible glob dependency and production binding, host RPC guards, full SSH transport and actual Settings UI. The manager entry points are not yet usable as complete default config discovery without that dependency; no new UI acceptance is claimed.


### Named SSH host discovery, search and explicit import semantics

- Ported named-host parsing over expanded config in `internal/runtime/ssh_discovery.go`: excluded wildcard/negated aliases, original first-directive semantics, last duplicate declaration with first-position ordering, default user/host/port, home paths and imported markers. This inventory intentionally follows the source's discovery parser; effective connection matching remains OpenSSH-owned.
- Added full host-summary/list-result contracts and original search semantics, including case-insensitive alias/hostname/username matching, 100-row display bound, total/match counts and hasMore. Invalid displayed host data fails validation rather than being silently omitted.
- Added explicit import of discovered hosts to the target manager: alias selection is case-insensitive, repeated imports update existing config-backed profile IDs, manual profiles are not reused, and omitted key/agent settings survive partial updates. Import remains incremental as in the source.
- Twenty-four actual original discovery/search scenarios matched complete Go results or rejection. Temporary fixture files and copied-output test were removed. Retained tests prove import selection/identity/config preservation and discovery ownership/search-count behavior.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No visible-window or network connection test was run.
- Pending: bounded filesystem Include expansion and glob semantics, default user/config-path loading, the manager's complete discovery/import entry points, host RPC guards and actual Settings UI. The expanded-content helper is not substituted for the missing file reader; no complete config-import or UI acceptance is claimed.


### Effective OpenSSH configuration and Runtime-only identity overlay

- Added the full `SshResolvedConfig` contract and original `parseSshGOutput` behavior, including first directives, repeated/quoted/escaped path lists, home expansion, optional `none` handling, trust settings and authentication flags. Added exact manual/config-backed/managed-key argument construction with the original `--` boundary and `-F none` isolation.
- System resolver uses OpenSSH as authority, shell-free argv, five-second timeout and independent one-MiB output bounds. Runtime target resolution now re-resolves the destination before applying the managed identity callback; overlay paths remain outside persisted profiles and Renderer DTOs. Windows command creation hides the child window; only macOS execution was verified.
- Nineteen actual original parser/argv/system-resolution cases matched the Go outputs or rejection. The system-resolution case used a manual `.invalid` target with `-F none`: no SSH network connection, user config import or real credentials. Removed the temporary comparison.
- Retained tests verify real system resolution of isolated host/port/user, managed-key precedence, no managed-path persistence, and key/trust parsing boundaries. Go now preserves quoted identity paths as single argv/path elements.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No visible-window or SSH network test was run.
- Pending: bounded config-file Include discovery and host import, complete connection/transport manager, passwordless/forwarding and mounted UI. Effective config resolution alone is not proof of a successful remote connection or target-platform packaging.


### Durable SSH target contracts and profile ownership

- Added complete SSH target/create/update contracts in `internal/contracts/ssh_targets.go`: manual/imported source, config alias, host/port/user, identity file/agent, optional authentication flags, proxy command/jump and timestamps. Partial updates preserve omission, reject null, and validate the merged target before storage; an imported target cannot lack its alias.
- Ported original SQLite target list/get/save/delete and Project-binding existence queries in `internal/runtime/sqlite_ssh_targets.go`, preserving `updated_at DESC, id` order, full JSON validation and existing schema. `ssh_targets.go` provides original add/update/require/remove semantics, timestamps/UUID identity and binding-aware removal. Connection/passwordless removal guards remain the outer host's responsibility and are not bypassed through a new RPC.
- Executed 175 actual original Zod target/create/update cases and compared Go acceptance and normalized output; all matched. Included optional booleans, null/omission, unsafe line breaks/NUL, UTF-16 limits, port bounds and unknown-field stripping. Removed the temporary copied-output comparison.
- Retained SQLite tests prove failed edits preserve the existing destination/config, partial updates retain identity/creation/preferences, bound targets cannot be removed, unbound removal succeeds and malformed snapshots are rejected without rewriting recoverable stored data.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No visible window or network SSH test was run in this unit.
- Pending: OpenSSH config discovery/import/resolution, managed identity overlay, outer removal guards, actual transport and Settings UI/client wiring. The partial manager surface is not advertised as complete SSH support or a runnable replacement app.


### Runtime SSH prompt lifecycle and process-boundary verification

- Added `internal/runtime/ssh_prompts.go`, porting the original connection manager's memory-only authentication scopes, random prompt/generation identities, ordered pending list, 16-prompt limit, 180-second timeout, generation-checked answers and generation-scoped cancellation. Scope/manager closure rejects pending waiters; closed or replaced scopes cannot create prompts.
- Host-key approval resolves `yes`; rejected answers cancel authentication; missing secret values resolve the original empty string. Every accepted/expired/canceled prompt is removed and emits `ssh.prompt.closed` before its result is delivered. Ordered effect draining permits synchronous event listeners without holding the manager mutex.
- The formal prompt-list/answer RPC handlers now invoke this manager. A real Go child-process test verifies native typed-client event delivery, rejection of a wrong generation without consuming the prompt, valid secret response, authoritative closure and empty post-answer pending list. No network connection or real credentials were used.
- Executed the actual original TypeScript SshConnectionManager with two same-host operation scopes: wrong-generation rejection, isolated cancellation, host-key resolution, the 16-prompt bound and shutdown matched the Go scenarios; all 18 admitted prompts emitted closure. Retained Go tests additionally cover reentrant answers, timeout handling, stopped-timer reentry and concurrent answer/detach single settlement. Timeout validation invokes the timer's expiry path; it does not wait three real minutes.
- Verification for this unit: `go test -race ./...`, `go build ./...` and all six workspace typechecks passed.
- Pending: target/config storage, actual SSH/OpenSSH transport and connection-manager integration, passwordless/forwarding operations, actual native authentication UI and full application binding. Scope creation is the authentication owner used by those upcoming components, not a replacement network connection. Latest CUA check still reports a locked Mac; no visible alignment is claimed.


### SSH authentication presentation ownership and typed client

- Ported the persistent `SshAuthenticationDialog`/`SshAuthenticationPrompt` state and async flow from `renderer/features/settings/ssh-settings.tsx` into `app/ssh_authentication.go`. Initial pending reads merge with live events; closed IDs cannot be resurrected, and live same-ID prompts override stale query results. Explicit operation claims precede selected-Workspace background prompts.
- Window-aware host resolution follows detached presentation, pending selection, then active Workspace, with project binding ownership. A prompt ID change resets its secret/error/busy state. Host-key acceptance and cancellation omit secrets; successful responses clear secrets and remain busy until the authoritative closed event. Late answer completions cannot alter a replacement presentation.
- Added validated prompt-list and prompt-answer contracts plus the original `sshConnection.prompts`/`sshConnection.answer` client calls. Connection-owned subscriptions rebind with Runtime replacement and reject events from the old child. No response is replayed automatically.
- Retained tests cover closed/read races, live-vs-query precedence, explicit host priority, cancellation/host-key secret omission, retry input retention, late answer isolation and replaced Runtime event ownership.
- Verification: full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed.
- Pending: actual authentication Dialog layout/input/animation and native window mounting, full SSH Runtime transport/prompt manager, real credential exchange and live reference comparison. These controllers are dependencies of the original workflow, not a standalone replacement UI. No new visible-window validation was run.


### SSH workspace state, event contracts and retry classification

- Ported `renderer/store/ssh-workspace-state.ts` into `app/ssh_workspace_state.go`: host-owned connection errors, workspace checking/error transitions, the four localized relay diagnostics and reference-counted explicit authentication lifetimes. A reconnect clears only that host's workspace errors; overlapping operations retain authentication permission until their own completion.
- Added all five original SSH event variants from `packages/contracts/src/ssh.ts` in `internal/contracts/ssh_events.go`, with full nested payload validation and optional/null distinctions. Runtime framing accepts these payloads, and the event bus validates/detaches producer-owned data before queueing authentication identities.
- Ported `remote-operation-retry.ts` classification for native typed Runtime errors and legacy message codes. Uncertain outcomes retain operation receipts; authoritative rejections permit a new attempt. This classifier is not yet bound to the remote operation executor.
- Twenty-five actual original Zod schema executions matched Go acceptance and normalized output, including UUID variants, nullable workspace errors, unsafe host values, invalid ports, UTF-16 string limits and unknown-field stripping. The temporary comparison test was removed. Retained tests prove cross-host error isolation, overlapping/canceled authentication permission cleanup, queued prompt identity ownership and uncertain-side-effect receipt classification.
- Verification for this unit: `go test -race ./...`, `go build ./...` and all six workspace `bun run typecheck` tasks passed. No visible window test was run.
- Pending: SSH transport/service, prompt-answer RPC/controller/UI, passwordless actions, port forwarding, connection/retry orchestration and mounted workspace integration. No actual SSH connection was attempted and no new UI acceptance is claimed; the reference Mac remains locked at the latest observation.


### Workspace restore asynchronous controller

- Added `app/workspace_restorer.go` for the exact `initializeWorkspace` restore closure: captured-generation check, conditional Provider load, generation check, session read, generation check, Browser preparation, conditional persistence, current-generation commit and Chat hydration follow-up. Blocking operations run off the UI thread, with decisions/completions returned to one UI dispatcher. The typed Runtime connection satisfies its session API.
- Required Provider and Chat hydration callbacks preserve those dependencies; no no-op implementation or simplified discovery was substituted. The outer initializer still owns initial project/application/script loading, SSH paint deferral/checking state, retry scheduling, error presentation and refresh effects.
- Retained controlled-async tests cover switches during Provider loading, session read and reconstruction write; Provider/read/write failure; successful persistence-before-selection; and ready sessions avoiding an unnecessary rewrite. Stale/failed completions cannot select or hydrate the prior Workspace. These tests do not prove actual Provider/SSH discovery or a mounted UI.
- Rechecked CUA availability: macOS is still locked and automatic unlock failed. No visible reference/native instance was launched and no new layout/interaction/animation evidence was obtained. The full initializer, concrete Provider/Chat owners and visual verification remain pending.

### Session RPC, retired Terminal snapshots and window-open preparation

- Added original workspace/application session get/update and dirty-draft-list request/result parsing, `SessionService`, and typed native Client/Connection methods. Invalid nested snapshots and malformed dirty inventories fail validation instead of becoming empty recovery state. `runtime.flush` is not implemented as a session-only product handler because the original also flushes Terminal state.
- Preserved the original host update order: reconcile retired Terminal tabs before SessionSnapshotStore accepts a Workspace. Added the Terminal manager's lifetime tombstone set, keyed by Workspace plus tab, and a reconciliation/commit ownership gate for concurrent Go RPC dispatch. Terminal creation/termination orchestration must still call the set's admission/record operations at the original lifecycle points; this is not a complete Terminal manager.
- Added `PrepareWorkspaceForWindowOpen` for the original Browser placeholder upgrade. It constructs only about:blank/default-profile placeholders, retains existing resource/layout references and returns the same session when no upgrade is required, preserving the controller's conditional persistence behavior. It does not launch a Browser or create user content.
- Retained tests prove retired Terminal snapshots cannot resurrect tabs, retirement is Workspace-scoped, surviving File drafts stay dirty, invalid session requests preserve accepted navigation, and Browser preparation does not replace existing resources/layout. The real SQLite child restart test now uses the formal applicationSession get/update handlers and typed client rather than fixture-only navigation operations; flushed navigation survives replacement.
- Still pending: full initialization/restoration controller, Browser launch/CEF, actual Terminal admission/termination integration, agent-summary/history handlers, full Runtime flush/shutdown and visible workbench verification. No new UI acceptance is claimed.

### Atomic project-list navigation and session reconciliation

- Completed the state effects of original `applyProjectListMutation` in the shared project/selection projection: mark the mutated project version, reconcile application identity, compute live Workspace IDs, clear removed pending/active selection, prune only removed sessions and advance the shared workspace generation once when application or pending selection is invalidated. List and navigation commit under one mutex and have one atomic snapshot API.
- Added validated detached navigation/session ownership in `app/project_navigation.go`, plus original restore generation capture/check and guarded session acceptance. The controller can authorize Chat hydration only after successful current-generation acceptance. No Provider discovery, SSH scheduling or storage calls were moved into these state methods.
- Retained tests exercise removal of active, pending and unrelated Workspace entries plus offline status. Surviving File-tab drafts remain unchanged, detached snapshots cannot mutate stored recovery content, and late restoration cannot revive invalidated selection. These tests cover state ownership, not a mounted workbench or actual asynchronous Provider initialization.
- Pending: the asynchronous initialization/selection controller, original Provider/SSH dependencies and scheduling, hydration/persistence effects, refreshAll orchestration and all actual native Sidebar/workbench UI integration. The projection is an implementation dependency, not a replacement simplified app.

### Project list RPC and refresh mutation ownership

- Added strict complete-list parsing and a `project.list` Runtime handler plus typed Client/Connection methods. Empty-object input and the complete array response are validated; `project.refreshAll` is intentionally not aliased to list because it performs additional original worktree/Git orchestration.
- Added `app/project_list_state.go` for the original project refresh generation, per-project mutation versions, background-error suppression and merge behavior. It retains accepted rename/add/delete mutations across stale refresh completion and returns detached validated snapshots. The state owner exposes an in-flight ID so the future async Store controller can join existing work.
- Ported original application/project reconciliation: unavailable/offline Workspace entries remain valid; missing selected identities clear both selection IDs and switch to standalone Chat without mutating caller-owned navigation. The subsequent atomic-reconciliation section records list-mutation session pruning and workspace-generation invalidation. Async initialization/selection and side effects remain pending.
- Eight executions of the actual extracted TypeScript merge helper matched Go, including changed/deleted/added entries, ordering and duplicate-ID Map behavior. Removed the temporary comparison. Retained tests cover concurrent accepted mutations, stale completion, detached snapshots, failed refresh and offline navigation. The existing real SQLite child test now exercises typed `project.list` and rejects null request params.
- Pending: actual `refreshAll` orchestration, async project Store controller, full workspace initialization/selection/provider/SSH sequencing, asynchronous restore coordination, project mutations and native workbench UI. No visual or full startup acceptance is claimed.

### Project/Workspace list contracts, persistence and Sidebar scopes

- Added complete original Project, Workspace, execution-host and project-host-binding structures/parsers in `internal/contracts/projects.go`, including icon preferences, automatic icon metadata, optional/null display names, SSH identity, binding state and path flavor. Parsing strips unknown fields, preserves original defaults and validates nested snapshots before accepting a list entry.
- Added `SQLiteStorage.ListProjects` in `internal/runtime/sqlite_projects.go` using original project creation/rowid order, primary-worktree/path order and binding rowid order. Corrupt snapshots fail the read rather than silently presenting a partial/local-only project. Branch names do not determine main-worktree identity.
- Executed thirteen operations against the actual original RuntimeStorage and compared full list results or rejection against Go; all matched, including mixed local/SSH bindings, equal creation times, icon metadata, display-name trimming, unavailable workspaces and invalid binding/name data. Removed the temporary copied-output comparison. Retained real SQLite tests prove host/worktree ownership and non-destructive rejection.
- Added `app/sidebar_order.go` for original stable ID ordering, visible siblings and drag scope derivation. It excludes pinned rows from ordinary-tree anchors, retains mixed-kind pinned order and restricts workspace movement to its actual project. Retained ownership tests cover same-ID project/workspace shortcuts and cross-project scope isolation.
- Pending: project mutation/import/clone/worktree orchestration, project RPC/UI store integration, native Sidebar rows/menus/pointer drag and visual/animation comparison. This is list/query and movement-scope logic, not a completed workbench or project workflow. No windows were opened for this unit.

### Real supervised restart and reparented process cleanup

- Added `Client.CaptureRestartChild` to bind the existing restart algorithm to the exact supervised process and reaped-exit channel. macOS/Linux graceful stop sends SIGTERM without first closing the response pipe or rejecting pending requests. Unsupported platforms explicitly report the missing graceful-signal implementation; Windows native graceful shutdown remains pending rather than silently substituting force kill.
- On macOS, ran a real fixture Runtime with exclusive data-root lock, SQLite storage and SessionSnapshotStore. It remained available after SIGINT; `runtime.flush` persisted pending navigation; SIGTERM closed the store/database and released ownership; only after reaping did the restart algorithm launch a replacement, await its readiness response and read back the persisted navigation. This fixture has no Terminal or Provider; its flush verifies session persistence only, not the full original host flush.
- Ran a real three-process tree: captured root/middle/service, exited the middle process, verified the service's changed OS parent with unchanged creation identity, then used the captured/fresh system force path and observed both root and service disappear. Failure cleanup is limited to the created process identities. This supplies macOS reparented-descendant evidence previously missing.
- Remaining: production Runtime signal-handler/startup registration, original readiness protocol, Terminal/Provider flush and teardown, automatic restart/backoff, application shutdown confirmation, all UI/animation and Linux/Windows runtime verification. No production application entry or simplified application was introduced; no visible windows were opened.

### OS process sampling and verified system force path

- Added `internal/runtime/processes` against `packages/runtime/src/resource-process-sampler.ts`: Unix ps/Windows CIM/Linux proc stat parsing, exact creation-counter strings, unknown-vs-zero metrics, CPU/resource units, sanitized basename display names, fixed shell-free command arguments, five-second deadlines, output bounds and sampler-descendant exclusion. Linux reads machine tick/page units and uses at most sixteen proc readers; Windows sampler windows are hidden.
- Bound `ReadProcessIdentities` and `PrepareSystemRuntimeForceKill` to the actual sampler and OS kill operation. The original captured/fresh identity checks and caller ownership guard remain mandatory before signaling.
- Twenty one-off original TypeScript parser outcomes matched Go for CPU syntax, Unix/Windows rows, missing metrics, path sanitization and Linux parenthesized names/large creation counters. Removed the temporary comparison. Retained tests prove creation identity precision, parent-field ownership and resource unknown/zero distinction. This finite corpus does not prove every malformed input or Unicode truncation edge.
- On macOS, started a dedicated Go test child, verified its PID/parent/OS creation identity through real sampling, then terminated it through the verified system force path and observed exit. No unrelated process was targeted. This initially proved the single-child system path; the subsequent real-restart section records reparented-descendant and storage-backed fixture restart evidence. Full production Runtime restart remains pending.
- `processes` cross-compiles for Linux amd64 and Windows amd64. Linux proc/getconf and Windows CIM/signaling were not run on their target OS; cross-compilation is not runtime or packaging acceptance. No visible windows or Provider calls were used.

### Runtime process-tree creation identity

- Ported the ownership algorithm from `main/runtime-process-tree.ts` into `runtimeclient/process_tree.go`. It captures descendants before reparenting, requires a fresh verification sweep, rejects changed/ambiguous root identity, merges captured and newly discovered descendants in original order, skips replaced/missing descendants, and treats only ESRCH as benign during signaling.
- Numeric creation counters use arbitrary-precision comparison; Unix sampler creation times use chronological local-time parsing, with ISO timestamp support for explicit snapshots. The accepted formatted dates cover the original OS sampler's output; this is not a general JavaScript Date.parse implementation. Duplicate PID rows are excluded from ancestry and force targets.
- Extended the lifecycle suite with ownership assumptions: reparented descendants survive capture, reused and stale-parent PIDs are excluded, duplicate samples cannot authorize termination, verification failure and ownership loss prevent signals, and permission errors stop before killing the root. Re-ran the original three non-process Bun ownership tests successfully; the original real background-service test was explicitly filtered out.
- At this algorithm checkpoint the sampler and kill operations were injected. The subsequent system-path section records actual sampling and one owned macOS child termination. Full production restart and cross-platform teardown remain pending; these tests must not be cited as real force-shutdown acceptance.

### Managed Runtime restart and resource-operation ownership

- Ported `main/runtime-restart.ts` into `runtimeclient/restart.go` and `management.go`: capture force-kill ownership before flush; bound flush to three seconds; attempt owned graceful stop; wait eight seconds then force only the still-owned PID; require confirmed exit within the additional three seconds before launching; await readiness and recheck application shutdown before reporting success.
- The management queue shares an in-flight restart/terminate result with same-kind callers and rejects conflicting destructive actions. Canceling one Go caller's wait does not cancel shared lifecycle work. Failed actions release queue ownership for retry. Main supplies process identity, exit observation, force-kill preparation and readiness; no direct PID-killing shortcut or simplified production entry was added.
- Retained tests prove no overlapping Runtime owners, failed flush shutdown progression, force failure/unconfirmed exit blocking replacement, ownership loss, shutdown-vs-readiness, cancellation, bounded hung flush and deterministic concurrent management coalescing. Re-ran the original four Bun restart tests successfully. Go callbacks are controlled lifecycle fixtures here; these are not real process-tree termination or production restart acceptance.
- Remaining: original process-tree sampling and PID-reuse protection, concrete graceful/force operations, launch/readiness handshake, automatic backoff/stability handling, restored watches/access revocation/terminal loss, production resource UI binding and live verification. This unit opened no visible windows.

### Runtime connection replacement and Sidebar binding

- Added `runtimeclient/connection.go` against `main/index.ts` readiness, expected-child exit guards and `requireRuntimeClient`. The application-facing binding survives child replacement, waits up to ten seconds for an available client, rebinds Sidebar events, and emits restart only after a subsequent client has been explicitly declared ready. Each Sidebar RPC retains the original thirty-second request deadline after availability resolution.
- The binding implements the complete Sidebar controller API, including restart subscription. Accepted requests stay with their original client and are not automatically replayed. Canceled availability waits are independent; close releases bindings/waiters without terminating the child or bypassing Main's future unsaved-content confirmation.
- Real child-process tests verify replacement readiness, queued reads, restart callback ownership, stale child event/exit rejection, event reattachment and cleanup that preserves a running child. Readiness in these tests is established by a successful fixture request followed by the lifecycle notification; this does not prove the production readiness handshake or automatic restart policy.
- Rechecked CUA availability: macOS remains locked and automatic unlock failed. No original/native windows were started, no new visual evidence was obtained, and the CUA session was concluded. The earlier manual unlock request remains outstanding.
- Still pending: production launch/ready handshake, bounded manual restart and automatic backoff, process-tree shutdown, file/Git watch restoration, terminal lost events, permission revocation and actual application/view wiring. This connection binding is not the complete original supervisor or a production native entry.

### Runtime event transport and typed Sidebar client

- Added `ServeContextWithEvents` to serialize original event envelopes and request responses on the same JSONL transport. EOF waits for accepted requests and drains the transport subscription; cancellation interrupts the pump. Detaching one pump does not close the shared Runtime bus or other consumers.
- The native Runtime client now validates event envelopes before advancing its sequence watermark, ignores duplicate/stale/invalid events as the original client does, and dispatches listeners independently of response intake. A callback can request a fresh snapshot without blocking the reader. Listener order and removal/addition during delivery follow the original live listener collection.
- Added typed Sidebar get/pin/move and change-subscription methods. Complete Sidebar result parsing rejects null/malformed orders and targets before replacing a snapshot; failed unmarshalling leaves the prior value intact. Runtime restart subscription is owned by the subsequent connection binding, not emitted by a single child client; the process supervisor must still confirm replacement readiness.
- Retained real child-process tests cover interleaved response/event frames, event-triggered refresh, sequence filtering, malformed-result isolation and the actual SQLite Sidebar service's idempotent unpin/invalidation/read path. A server lifecycle test drains 50 accepted invalidations on EOF and confirms another subscriber remains usable.
- The subsequent connection section records replacement/restart binding. Pending: production application startup and supervisor integration, remaining event schemas, real Sidebar view, project/locale binding and live layout/interaction/animation acceptance. This backend verification opened no windows and made no Provider requests.

### Runtime event ordering and Sidebar dispatch

- Ported the original `packages/runtime/src/event-bus.ts` and `async-queue.ts` ordering/lifecycle into `internal/runtime/event_bus.go`: instance/sequence watermark, nested publication queue, ordered live listeners, independent subscriber queues, canceled waits and close-then-drain semantics. Go concurrent publication is serialized without holding the bus lock across listeners. Disposed listener tombstones are removed when publication is idle.
- Added the original event envelope shape in `internal/contracts/events.go`. Only `sidebar.changed` is currently migrated; other event families are explicitly rejected until their complete payload schemas are ported. This is not full Runtime event-contract coverage.
- Added `internal/runtime/sidebar_service.go` for the original host's get/pin/move cases, with original input validation and a committed state read before mutation invalidation. Its storage write/read pair is serialized, and listeners execute outside the service lock so they can reread without deadlock.
- Ran the actual TypeScript bus through recursive publish, listener removal/addition during delivery, two queued envelopes, close/drain and watermark inspection; the corresponding temporary Go trace matched and was removed. Retained tests prove consumer ordering, concurrent publication without lost invalidations, cancellation, listener disposal, and real SQLite commit visibility/no event on rejected mutations.
- The subsequent transport section records server/client event multiplexing and typed Sidebar calls. Still pending: supervisor/controller and application startup binding; other original Runtime event unions; actual Sidebar UI and live comparison. No windows or Provider calls were used for this backend unit, and no visual acceptance is claimed.

### Sidebar preference controller

- Added `app/sidebar_controller.go` over the original narrow get/pin/move/change/restart API surface. It runs blocking operations outside the UI dispatcher and returns completions to that owner, including both original initial effects, project refresh, mutation exclusion, post-commit refresh and translated error-key delivery.
- Mount cleanup disposes both event listeners and invalidates queued callbacks from the prior attachment. It does not cancel accepted writes; their authoritative follow-up still runs without rendering into an unmounted view. Pin intent is derived from the accepted preference snapshot, and move anchors are detached before asynchronous execution.
- Extended the existing ownership suite to exercise accepted writes across unmount, discarded queued events, remount, pin toggling from committed state, failed-write retry availability and restart refresh. The test uses a controlled API and UI dispatcher; it proves controller ownership, not process transport or a mounted native Sidebar.
- At this controller checkpoint the generic client accepted responses only; the transport section above records subsequent event multiplexing and typed Sidebar methods. Production supervisor/controller binding remains pending. No new transport format or simplified application entry was introduced. Actual project/locale binding, translated toast rendering, Sidebar controls, drag and live animation acceptance remain pending. No visible window was launched for this controller unit.

### Sidebar asynchronous preference ownership

- Added `apps/desktop-native/internal/app/sidebar_preferences.go`, porting the original provider's mounted/loaded/busy/pending/request state. Refresh tickets suppress stale successes and errors; a mutation invalidates earlier reads, excludes concurrent writes, publishes its committed snapshot, then remains pending until its follow-up refresh settles. A failed refresh retains committed preferences. The original unguarded mutation-error toast ownership is preserved separately from guarded refresh errors.
- Mount/unmount and completion IDs distinguish lifetimes and newer operations. Snapshots copy nested orders so consumers cannot mutate provider-owned state. Methods return changed/error-key/refresh effects for eventual UI-thread dispatch; they do not perform transport calls, translate text, draw controls or invent a Sidebar workflow.
- One-off verification extracted and executed the actual original refresh/mutate function bodies, with controlled promises and minimal hook/effect stubs. Compared 24 interleaved response transitions against Go, including overlapping writes, event/restart-style superseding refreshes, stale errors, retry and unmounted completion. State, busy/loaded state, error effects and requested-operation counts matched. This does not exercise React mounting, actual event subscriptions or runtime transport. Removed the temporary comparison test.
- Retained ownership tests prove that stale reads cannot undo committed navigation, refresh failure preserves a committed write and permits retry, old completions cannot release a newer mutation, and unmounted/reattached owners reject late results. Full `go test -race ./...`, `go build ./...` and all six workspace typechecks passed.
- Still pending: Runtime event and RPC subscriptions, project/language lifecycle wiring, actual native Sidebar rendering and drag/menu interactions/animations. No windows were launched and no visual acceptance was claimed in this state-only unit; the previous manual-unlock request remains relevant before the next live inspection.

### Sidebar ordering and pinned resource ownership

- Traced shared Sidebar contracts, original SidebarStorage, Runtime host dispatch/event publication and `features/shell/sidebar-preferences.tsx`. The Renderer owns request generations, mutation exclusion, hidden pinned rows, drag scopes and viewport collision behavior; none of those has been replaced with a simplified native flow.
- Added typed Sidebar target/state/pin/move contracts and strict input parsers. Added `ReadSidebar`, `PinSidebar` and `MoveSidebar` on the existing SQLite owner using the original SQL ordering, nullable append anchors and complete reorder transactions. New pins enter first; repeated pins retain position; kind remains part of shortcut identity; unpin after resource removal is idempotent.
- Tree reorders stay within the target's current sibling list and do not change Project/Workspace ownership, branch or main-worktree identity. Pin order is independent of tree order. Existing original-schema foreign keys remove stale shortcuts with their resource.
- Executed 31 operations against the original SidebarStorage and compared acceptance/rejection plus the full returned state after each operation. All matched, including mixed-kind pins with overlapping IDs, repeated pin/unpin, cross-project rejection, transactional reorder failure and cascade cleanup. Removed the temporary copied-output test.
- Retained real SQLite scenarios prove ownership-preserving tree moves, rollback of a failed sibling update, separate pin/tree order, same-ID/different-kind identity, reopen persistence and removal cleanup. `go test -race ./...`, `go build ./...` and all six workspace typechecks passed.
- Started the isolated original Electron reference, but CUA twice reported macOS locked and automatic unlock unavailable. Requested manual unlock; no Sidebar UI interaction or visual/animation evidence was obtained. Stopped this turn's exact development process after verifying its worktree/child identities; the CLI exited and Main/Renderer PIDs were absent afterward. This process cleanup is not evidence of the product's unsaved-confirmation shutdown flow.
- At this persistence checkpoint the SidebarPreferences async owner was pending; the section above records its state-core implementation. Runtime event/RPC wiring, actual native Sidebar/context menus, pointer/keyboard drag, animation and same-scene live comparison remain pending. No Sidebar UI acceptance is claimed from persistence tests.

### SQLite snapshot durability and original database compatibility

- Added `internal/runtime/sqlite_storage.go` with the original snapshot SQL, WAL/foreign-key/busy-timeout settings and a single owned connection. Workspace batch writes and closed-empty-Chat pruning share `BEGIN IMMEDIATE`/commit/rollback. Explicit invalid Workspace reads report failure; bounded listing skips invalid rows; malformed optional application navigation falls back to absent, matching the original policies.
- The new database schema is exported from an actual isolated original RuntimeStorage instance, including all 96 persisted schema objects and original schema/navigation version rows. `sqlite_schema_v25.sql` is used only for fresh databases. The development-only `node apps/desktop-native/scripts/export-sqlite-schema.ts` regenerates it from current source; no alternate native tables or native-only schema were introduced.
- Added pinned, vendored `modernc.org/sqlite` v1.61.1 with its matching libc dependency for SQLite in Go without a bundled Node runtime. Reapplied and verified the existing MyGo font patch after vendoring. The development schema exporter and original-runtime comparison scripts use the locally installed Node executable only.
- Compared 33 operations executed by the actual original RuntimeStorage against Go, including batch/FK/trigger failures, pruning guards, navigation fallback and cascade deletion. Return outcomes and complete relevant durable state matched after every operation; all 96 schema objects also matched. Removed the one-off comparison tests after recording evidence.
- Performed bidirectional database interoperability on isolated files: Go read/edited a copied original database; the original RuntimeStorage read that edit and a Go-created database, then wrote new draft content to both; Go reopened both and read the edits. This exercised the original runtime implementation, not an imitation SQL model. No daily application database was touched.
- Retained real-file domain tests cover durable draft/navigation reopen (including escaped Unicode filename identity), batch rollback, pruning failure rollback, preservation of message/child-Agent/archive/active/open-Chat/Simulator ownership, foreign-key cascade isolation, corrupt recovery handling, and rejecting future schemas without rewriting draft data.
- Verification passed: `go test -race ./...`, `go build ./...`, all six workspace typechecks, and the vendored literal-font compatibility check. All default tests were headless. Current-platform database proof does not establish release packaging or cross-platform filesystem behavior.
- Remaining: version 1–24 data transformations and older navigation projection upgrades, additive repair of older current-version schemas, the separate turn-diff database, other RuntimeStorage business/transaction methods, UI integration and Main-owned shutdown. `OpenSQLiteStorage` currently initializes fresh databases or accepts fully current schema/navigation versions; it explicitly fails on unapplied historical migrations rather than marking transformations done. No end-to-end startup/close or UI acceptance is claimed.

### Runtime Session Snapshot Store

- Ported every method of `packages/runtime/src/session-store.ts` into `internal/runtime/session_store.go`: restore/cache, list with memory precedence, lazy open-Chat index, immutable Chat binding, update/adopt, removal cleanup, writable dirty-draft inventory, application navigation, Git remote preference remapping, flush and close. Added original ApplicationSession parsing and default navigation, dirty-draft reference types and Git ref remapping rules.
- Preserved one-second trailing / five-second maximum writes, migration-only persistence on reads, immediate durable navigation clearing on selected removal, and already-committed adoption superseding older pending writes. Workspace writes and application writes retain their original ordering; failed writes remain dirty, including when the workspace batch succeeded but the application write failed.
- Go callers/storage commits serialize under a mutex. Returned snapshots and listener payloads are detached to avoid shared mutable draft ownership across goroutines. Notifications drain in accepted order outside the lock, supporting listener reentry. Timer generations reject callbacks already queued before cancellation. Timed persistence failures go to a required supervisor error sink; explicit Flush/Close return errors rather than reporting successful durability/shutdown.
- Executed the original TypeScript SessionSnapshotStore through 57 sequential operations with controlled timers and compared Go return values, durable snapshots and emitted notifications after every operation, excluding `updatedAt`. All matched. Removed the one-off copied-output test. Retained domain tests cover immutable Chat binding/indexes, sustained-edit durability, listener/caller isolation, adoption/removal against stale writes, failed flush/close retry, local-vs-external dirty owners, Git ref changes retaining drafts, and concurrent/reentrant notifications.
- Verification passed: `go test -race ./...`, `go build ./...`, and all six workspace typechecks. The final migration-on-read scenario passed with the focused Session Store race suite afterward.
- At this Session Store checkpoint tests used an in-memory persistence double; the subsequent SQLite section above adds real snapshot transactions and pruning proof. Archive/delete business transactions, old-database upgrades and application shutdown integration remain pending. No live crash recovery, Provider request or native UI parity was established by this unit. No visible windows were opened for it.

### Complete Workspace parsing and normalization

- Added the full persisted tab union, Workspace session schema/defaults, Browser history conversion, sidebar/source-control preferences and placement refinement. Parsing preserves original union precedence: valid Terminal payloads win over a placeholder status; explicit fallback placeholders retain unknown future fields. `WorkspaceSession.UnmarshalJSON` now uses the validated parser and leaves its receiver unchanged on failure. The former decode-only tab dispatch was removed.
- Joined original parse → resource recovery → parse order in `core.NormalizeWorkspaceSession`. Placement operations now also use the complete schema at their publication boundary, as the original TypeScript functions do. Moved placement refinement and sidebar transformation into contracts to share one implementation without a core/contracts dependency cycle.
- Source comparison caught that the original structural Terminal predicate also inspects placeholder payloads with a panes array. The Go normalization now retains their opaque fields, validates pane/layout ownership and repairs stale active references without silently converting them into launchable typed resources. Unknown non-Terminal placeholders stay opaque.
- Added pure-Go `github.com/nlnwa/whatwg-url` v0.6.2 for the original JavaScript URL acceptance semantics rather than Go's RFC-oriented `net/url`. Preserved Zod's ECMAScript trimming and non-normalized output, HTTP(S)-only favicons, and the separate unvalidated navigation string field on Browser tabs. The dependency is pinned and vendored with its license; Node is not introduced into the native runtime. Regenerated vendor and reapplied the existing MyGo font patch.
- One-off differential execution compared **2,092** complete source-schema/normalization outcomes against Go: missing/null/type-invalid fields, all tab kinds, defaults, old Browser/Sidebar forms, source-control preferences, placeholder union precedence, malformed placeholder pane ownership, and the URL parser dependency's URL test inputs evaluated through the actual original schema. Acceptance/rejection and all successful JSON outputs matched. The temporary copied-output test was removed; this corpus is evidence, not a claim of exhaustive malformed-input equivalence.
- Retained domain scenarios exercise full-session recovery of future resource data and legacy Browser history; ambiguous/duplicate/orphaned placement rejection; atomic failed parsing; and Terminal placeholder ownership. Changed the move scenario from Go pointer equality to durable identity plus recovery payload equality: the original Zod parser clones objects, while resource ownership remains ID-based.
- Verification passed: `go test -race ./...`, `go build ./...`, all six workspace typechecks, and the vendored MyGo literal-font compatibility check. The final failed-parse atomicity assertion also passed separately with `-race`.
- At this parser checkpoint Runtime session-store/navigation were pending; the section above records their implementation. UI store integration, SQLite transactions/old-database upgrades, actual startup/crash/close recovery and native workbench remain pending. No UI changes or visible reference windows were introduced in this parser-only unit; previous original live workbench evidence remains limited to the recorded split/preview scenes. This does not establish live recovery or full application parity.

### File, Diff and Terminal resource parsing and recovery

- Added `internal/contracts/resource_schema.go` at repository root, porting FileTabSchema, GitDiffTabSchema, FileDiskBaselineSchema and TerminalTabSchema. Parsing distinguishes missing values from explicit null, applies original UTF-16 length limits and UTC date validation, strips unknown object fields, preserves explicit empty drafts, validates external filesystem identities and conditional-write baselines, and defaults the Terminal custom title. Parsing does not authorize filesystem or process access.
- Added `internal/core/workspace_resources.go` for the original post-schema resource normalization steps.Terminal pane/layout mismatches and duplicate pane identities fail; only a stale active-pane reference is repaired to the first configured pane, preserving its Provider, host and cwd.
- One-off execution compared 149 inputs against the actual TypeScript schemas and original `normalizeWorkspaceSession`, including missing/null fields, invalid dates, astral-character path limits, external identities, unsafe/missing baselines, read-only Diff transforms and Terminal ownership errors. Acceptance/rejection and complete successful outputs matched. The temporary copied-output test was removed.
- Retained domain scenarios prove malformed file disk baselines are rejected, and Terminal selection repair cannot rebind or silently discard process owners.
- Verification passed: `go test -race ./...`, `go build ./...`, and all six workspace typechecks. No visible windows were opened by these checks.
- At this checkpoint, complete Workspace parsing/normalization was still pending; the subsequent section above records its implementation. Storage migration and actual startup/close workflows remain pending. No native startup recovery or crash-recovery UI has been exercised, and no full business module is accepted from these checks.

### Workspace placement and resource ownership

- Traced `features/workspace/workspace-state.ts`, the original app-store close/move/split actions, all of `packages/core/src/workspace.ts`, and persisted workspace/terminal/file-baseline contracts. Added typed Go payloads for Chat, Subagent, Simulator, File, Git Diff, Browser, Terminal and opaque recovery placeholders. Explicit empty drafts and activation histories survive JSON round trips.
- Ported preview replacement/promotion, activation history, main-group close selection, sidebar tool/document interleaving, move/reorder/split limits, empty-group collapse and split ratio clamping. These pure operations retain document payload identity and publish new placement snapshots. Removing a tab here does not dispose a resource or bypass application-owned close guards.
- One-off differential execution replayed 43 operations plus initial creation against the actual original TypeScript implementation and Go, comparing all 44 complete snapshots except `updatedAt`. All matched. Temporary copied-output comparison tests were removed; retained domain tests cover pinned recovery, snapshot ownership, MRU close selection, rejected split/reorder integrity, sidebar neighbor ownership and opaque future payload preservation.
- Ran the original Electron scene with isolated reference data: created an empty preview without sending a Provider request, moved it to a right split, observed promotion (Pin absent afterward), and closed it to observe empty-group collapse. Quit the created reference instance. No native workbench scene exists yet; this is original live behavior plus pure-state differential evidence, not end-to-end parity.
- At this checkpoint, schema validation/defaults and recovery were pending; the subsequent sections above record their implementation and removal of the decode-only path. Asynchronous close guards/rollback, app-store subscription/persistence and runtime ownership remain pending. Placement validation alone does not authorize external IO.
- Verification passed: `go test -race ./...`, `go build ./...`, and all six workspace typechecks. Visible reference inspection was separate from the default suite. No business module or workbench is marked aligned.

- `design/`: Go-only token snapshot generator reads original root/dark/semantic aliases and referenced Tailwind colors; resolves premultiplied sRGB/OKLab mixes, all shadow layers and original timing curves. The original 12 paired theme families and appearance resolver are now integrated; full settings UI and persistence remain pending.
- `ui/`: native unstyled bases now draw initial Button (all variants/sizes), Input, Textarea, Switch (both sizes), Separator and Progress counterparts. These are **in progress**, not component acceptance. Shadow transitions and remaining composition semantics still need comparison/correction. Extended Checkbox/Switch targets have since been implemented and checked for setting ownership; full visual/interaction parity remains pending.
- Retained domain test: changing theme and font size must preserve a typed Chinese draft and its undo history. This is a non-window test, not an IME acceptance test.
- Manual component window inspected in light/dark: Chinese paste and switch state observed. CUA typeText did not enter Chinese characters; paste succeeded. System IME composition remains unverified.
- The manual component window is an inspection tool with a visible label; it is not a rebuilt application or a business-flow substitute. Default application entry remains Electron.

### Verification in this implementation turn

- Original Electron source built and launched with `HEARTH_TERMINAL_TEST_ROOT=/tmp/hearth-ui-reference-20261107-native`; inspected its workbench and General Settings while implementing native controls. Reused only the installed Electron engine because this worktree lacks its own executable.
- Native component window built and opened on macOS. Inspected dark/light drawing, switch toggling and Chinese paste. Both inspection applications were closed and their processes exited.
- Corrected MyGo automatic disabled dimming (the source opacity must apply only once) and Textarea soft-wrap growth after inspecting framework behavior. These final corrections compiled and passed the non-window suite; a new final screenshot comparison remains pending.
- `go test -race ./...`: passed, including the draft/undo ownership scenario.
- `go build ./...`: passed.
- `bun run typecheck`: all six workspace packages passed.
- No changes to tracked Electron/shared UI sources. No full component/page parity, IME, animation-interruption, other-platform or packaging acceptance claimed.

### Checkbox, Toggle, Badge and Kbd implementation

- Added native Checkbox (off/on/mixed, original Tick02 indicator), Toggle (selection independent of popup state), Badge variants and Kbd/KbdGroup (original arrow SVGs, tooltip context).
- Added a Go-only Hugeicons generator. It finds imports in the original desktop/shared UI, extracts 215 original vector definitions from the existing 4.3.0 package, converts attribute spelling, and validates each SVG with MyGo before writing the embedded catalog. No Node.js in the native runtime.
- Checkbox and Switch transparent hit regions reproduce the original expanded target without increasing layout bounds or adding a keyboard stop. A retained ownership test proves the intended bound setting changes and a disabled switch cannot be changed through that region.
- Inspected original SSH Settings → Add Host dialog for Input/Checkbox context. Canceled the form without saving, connecting or configuring SSH. Inspected native Checkbox mixed→checked and Toggle off→on in the actual macOS component window; dark-theme icons and badge variants were visible. This is component evidence, not equal-scene page acceptance.
- Both created reference applications were closed. Final hidden-label/hover adjustments still require broader screen-reader and visual-state verification.

### Appearance resolver and palette integration

- Generated all 12 light/dark theme families directly from `packages/ui/src/lib/color-themes.ts`, preserving explicit primary text, syntax theme names and ANSI colors. Generation runs in Go and records the source hash.
- Ported `color-theme-state.ts` preference recovery, scoped reset, derived colors, reversed polarity, contrast adjustment and actual applied-token selection. In particular, default Hearth light mode applies its three derived foreground tokens; accent-only customization retains Hearth neutral surfaces.
- `ui.NewThemeForAppearance` builds a fresh token set on changes, preventing previous palette overrides from leaking. Syntax highlighting loaders, settings controls and persistent preference storage are not implemented by this resolver.
- One-off differential verification executed the original TypeScript functions and compared complete Go results for 120 cases: 12 families × 2 modes × 5 override combinations. All matched, including actual `applyAppearance` output. The temporary copied-output test was removed; retained tests protect scoped reset and recovery of valid choices beside malformed saved fields.
- Launched the original Electron application using the isolated reference root, inspected Appearance Settings and its 12-family preview menu, then closed it. No original preference or Provider request was changed by this inspection.
- In the native component window, switched Hearth → GitHub → Catppuccin and dark → light, observed the final colors and verified a pasted Chinese draft remained. This is not equal-scene settings-page acceptance or animation timing acceptance. Both reference applications exited.
- `go test -race ./...`, `go build ./...` and all six workspace typechecks passed after integration. Full UI, IME, animation and packaging acceptance remains open.

### Typography preferences and native font compatibility

- Ported the original `typography-state.ts` font family normalization, ordered literal stacks, persisted size parsing and edit-time size clamping to `design/typography.go`. UI identifiers keep the original UI preference plus monospace fallback; UI and code preferences remain independent.
- `Theme.SetTypography` changes render preferences without recreating input ownership. The retained draft/undo test now changes both the font family and size, in addition to appearance.
- One-off execution compared original TypeScript output with Go for 4 family-array cases (invalid entries, duplicates, Unicode whitespace and punctuation) and 16 stored sizes, checking both UI and code limits. All matched; the temporary copied-output test was removed.
- Inspected original Appearance → Add UI Font, including system-font listing and searching Menlo; canceled without selecting or changing preferences. In the native inspector, changed to Menlo/PingFang SC at 16 DIPs: pasted Chinese/Latin content remained, and Command-Z still undid the paste. Both reference instances exited.
- Found and corrected a pinned MyGo compatibility defect: `internal/text/engine.go` split quoted family names on commas and retained escaped spellings incorrectly. The original change carried a reproducible patch in `vendor/` and added a focused native-dependency compatibility check. See the [later Go Modules migration](#native-go-modules) for the current fork. Go module tidy additionally resolved MyGo's existing cross-platform x/net dependency; no framework version upgrade or Node runtime was introduced.
- Patched dependency compatibility check, Go race suite, Go build and six workspace typechecks passed. Live rendering was checked with ordinary installed fonts; fonts containing punctuation were not exercised in a live shaping comparison. The parser check proves literal family selection only. Font picker UI, preference persistence, editor/Terminal typography integration and other platforms are still pending.

### Field composition and label activation

- Added native FieldGroup, vertical/horizontal Field, Label/FieldLabel, FieldDescription and FieldError. These preserve source spacing, typography, disabled opacity, group and alert roles. Associated controls use MyGo LabelledBy/DescribedBy/ErrorMessage; layouts do not invoke business callbacks or invent submission rules.
- A retained domain scenario verifies that visible-label activation changes only its bound setting and cannot mutate a disabled setting. It complements the existing expanded-target ownership scenario.
- Inspected original SSH Settings → Add Host, including vertical fields and the multiline checkbox description; clicking Username's label focused its text field. Canceled without saving, connecting or changing SSH authorization.
- Native component fixture verified clicking Host label focuses its input, errors appear in its accessibility help alongside the description, Enabled setting toggles via its label, and clicking a disabled label does not toggle. The fixture intentionally presents component states, not a replacement SSH workflow. Both reference processes were closed.
- Field/Label remain in progress: equal-scene geometry, rich label content, nested interactive children, screen-reader announcements and all caller-specific overrides still require verification. Native horizontal label growth is applied by callers with Grow(1); this is not yet an automatic equivalent of the source descendant selector.
- Final checks for Field/Label changes: `go test -race ./...`, `go build ./...` and all six workspace typechecks passed. No complete form/page acceptance claimed.

### Dialog foundation and modal lifecycle

- Added controlled-open DialogState presence, DialogTrigger/Close, Portal, styled Content, unstyled Surface, Overlay, Header, Footer, Title and Description counterparts. The caller owns business open/draft state and can reject Escape, outside-pointer or close-button dismissal independently.
- Styled content uses original semantic colors/elevation, 384-DIP desktop maximum, 16-DIP outer clearance/padding, 18-DIP corners, responsive footer, original close SVG, CSS ease and 100ms opacity/95%-scale motion. The live subtree and modal input barrier remain mounted during exit; reduced motion completes immediately. Specialized Surface has no default animation or chrome.
- Implemented the 4-DIP backdrop blur and 10% black layer through MyGo's native shader API. Actual macOS inspection found that positioned backdrop paint covered the panel; an explicit panel stacking level corrected it, and a second screenshot verified sharp text over a blurred background.
- Original SSH Add Host was opened for live reference again; its initial text field shows a focus ring. Native text input focus rings now follow editable-field focus independently of pointer modality, drawn without MyGo's keyboard-only suppression. Final live inspection confirmed the ring, Escape/outside close and return to the explicit DialogTrigger; Tab cycled among only modal controls. Canceled the original form without saving or connecting, then closed all created windows.
- Retained domain test verifies that a dirty/busy dismissal veto preserves the caller's draft, background actions cannot run while the modal is present or exiting, and actions become available after exit. This is not a pixel/animation assertion.
- A second retained ownership scenario exercises nested surfaces: outside-pointer dismissal cannot execute the parent action, Escape closes only the top decision, both caller-owned drafts survive, and parent actions recover after the child closes. This headless scenario does not establish nested popover or live animation parity.
- Final checks passed: `go test -race ./...`, the vendored literal-font compatibility check, `go build ./...`, and all six workspace typechecks. The added nested-dialog scenario also passed separately with `-race`.
- Still pending: exact animation/interrupt recording, live nested modal/popover comparison, nonmodal variants, caller-specific auto-focus overrides, long-content and narrow-window comparison, and cross-platform shader/accessibility verification. This foundation is not acceptance of any full settings or business dialog.

### MorphingTabs state, reorder ownership and liquid geometry

- Read the complete shared MorphingTabs implementation and workspace-tab-layout integration. The source uses a custom continuous surface and per-tab springs, not a generic platform tab control. Document close, preview promotion, retained panels and cross-region transfer remain workspace-owned.
- Added controlled/uncontrolled selection, equivalent-parent order retention, disabled/fixed/closable distinctions, arrow selection and Alt-arrow reorder, pointer threshold and captured slot geometry, fixed-item barriers, external drag delegation, cancellation, click suppression and external insertion slots. Reorders commit only after the renderer reports settling; a unique generation rejects stale completions even when the mouse pointer ID is reused.
- Added the original three-tier compression calculation, measured toolbar budget and every liquid path segment using MyGo native vector drawing. The manual inspector shows first/middle/last surfaces at 620, 310 and 190 DIPs. These are geometry inspection controls, not an implemented application or complete tab rail.
- Original Electron was launched with the isolated reference root. Inspected its live rail, promoted an empty preview by double-clicking, created another empty Chat without sending, and observed ArrowRight selection and Alt-ArrowLeft reorder retaining the selected tab. No Provider turn, Git edit or SSH connection was triggered by these actions. Closed the created reference instance.
- Native macOS inspection verified the curve renders at first/middle/last positions across wide and compressed surfaces; closed the inspector afterward. This is visual geometry evidence, not equal-scene full rail or animation acceptance.
- Retained ownership tests cover controlled-selection/close requests, fixed reorder barriers, selection preservation, concurrent item removal, stale animation generations and external-transfer ownership. Full rail input/capture integration, spring settling, content transitions, accessibility relationships, toolbar/custom render slots, multi-window drag and retained-panel lifecycle are still pending. Do not mark MorphingTabs or the workbench aligned from these foundations.
- Verification passed: `go test -race ./...`, `go build ./...` and all six workspace typechecks. The final default-value and unmount-cancellation refinements were followed by the focused MorphingTabs race suite and another Go build, both passing.

### MorphingTabs native rail and panel integration

- Added a native render owner integrating the state/geometry with keyed tab targets, original dimensions and semantic colors, label/icon/close slots, inset focus indication, measured start/end controls and toolbar budget. Selection and close requests still go through workspace callbacks. Caller render/style hooks and external insertion rectangles remain separate from document ownership.
- Wired native primary-pointer capture, double-click notification, Arrow and Alt-Arrow handling, Escape/system cancellation and delayed reorder commits. The dragged/displaced tabs and liquid surface use the source glide spring parameters; content presence uses the source standard/lightweight/reduced-motion branches and removes a deleted active panel without a normal exit. Exact frame/timing equality is not yet established.
- Preserved PanelOverlay as direct, stable panel children. An added retained-input scenario caught an extra stacking container intercepting the editor's input; removing it restored editing and undo ownership across tab switches. This is a component-level ownership proof, not integration of real Diff/Monaco/Terminal content.
- Added a retained native-input scenario covering controlled pointer/keyboard selection, close veto ownership, dragging a background tab without activating it, and system-canceled reorder. Earlier state-only cases remain because they additionally cover external transfer and stale asynchronous completion ownership.
- Reopened the original Electron reference, selected tabs with pointer/ArrowLeft and closed an empty background tab; its active item remained unchanged. No Chat turn was sent. Closed that reference instance.
- macOS native inspection exercised pointer and accessibility activation, ArrowRight selection, Alt-ArrowLeft reorder, background-tab drag and background-tab close. The activity stayed on the selected panel during reorder/close. Fixed a discovered paint-order defect where the dragged background layer covered its label; a second live screenshot showed the label correctly. Also fixed explicit focus after accessibility activation and verified subsequent ArrowRight navigation. All created windows were closed.
- Outstanding: same-data/icon/style workbench comparison; continuous recording of spring/content transitions and interruption; narrow-window resize (the attempted native window resize did not change its dimensions); real cross-rail/window coordinator; screen-reader announcements and non-macOS input; application-owned retained panels and all caller-specific overrides. The component and application remain **in progress**, not aligned.
- Final verification passed after the input, stacking and retained-panel corrections: `go test -race ./...`, `go build ./...`, and all six workspace typechecks. The default suite opened no windows; live reference/inspector runs were separate and opt-in.

## Local project activation — 2026-11-07

Production entry: `apps/desktop-native/cmd/hearth`, supervised process:
`apps/runtime/cmd/hearth-runtime`. Launch with
`node apps/desktop-native/scripts/dev.cjs --data-root /absolute/isolated/profile`.
The component inspector is not involved in this flow.

Implemented chain: native directory picker → `project.add` contract → original
non-Git confirmation → real Git/SQLite mutation → `project.list` refresh → main
Workspace selection → Workspace session read → application session persistence →
project rows and the real session's MorphingTabs rail. Cancelled picker/confirmation
does not add a project. New workspaces have an empty rail, without fabricated tabs.

Live macOS evidence, isolated profile `/tmp/hearth-native-flow-20261107`:
- Selected `plain-project`; received the non-Git dialog; selected Open as Folder;
  observed the project, selected Workspace, and accessibility tab group.
- Restarted the application and observed the same selected Workspace and rail.
- Cancelled the directory picker and dismissed the palette; the selection remained.
- Rebuilt and verified Enter from the palette input opens the native directory
  picker, then cancelled it. Final restart retained both projects and selection.
- Closed the run-created Electron and native instances; process inspection found
  no remaining matching application or Runtime processes.
- Selected `git-project`, chose Initialize Git; observed actual `master` Workspace
  activation; clicked `plain-project` to switch back. SQLite inspection confirmed
  both project records and the persisted final selection.
- Ran Electron simultaneously with an isolated profile. Inspected its source
  palette, confirmation, project tree, active workspace heading and resource rail.
  Corrected native palette alignment, search-field composition, footer, main-panel
  corners and the incorrect no-project prompt after activation.

Retained domain checks cover confirmation without mutation, duplicate add retaining
IDs/user names/draft recovery, restart persistence, real Git initialization and
subdirectory identity, and failure to read a session not claiming activation.
Full `go test -race ./...`, `go build ./...`, and `bun run typecheck` passed.

Status: **local project data flow implemented and exercised; visual/interaction
parity still in progress, not accepted as fully aligned**. Clone/create/SSH host
entry branches, resource creation, search/settings, project action menus, title
pickers, right tools/status content remain disconnected in the application entry
and are disabled rather than handled with inspection callbacks. Existing resource
snapshots are retained without rewriting them. Provider discovery, Chat hydration,
and resource-bearing workspace switch/save ownership still need integration before
this entry can replace Electron. Automatic project icon capture is not connected.
The project tree is not yet the original virtualized/navigation-history tree;
full keyboard palette navigation and animation interruption remain unaccepted.

## Project presentation and title navigation, 2026-11-07

This section supersedes the earlier statement that all project menus and title
pickers are disconnected. It does **not** supersede the incomplete resource flow.

- `cmd/hearth/workspace_title.go` now follows the original two-step project →
  Workspace selection. Choosing a project does not commit selection. Cancelling
  the intermediate Workspace picker left the previous Workspace active in the
  live native application; choosing `git-project/master` activated and persisted
  it. The Electron title pickers were opened and inspected alongside native.
- `cmd/hearth/project_menu.go` now calls the actual `sidebar.pin`, `sidebar.move`
  and `project.update` Runtime methods. Native pin/unpin and move-up were operated
  live; the first/last-item move constraints updated after reordering. Electron
  pinning was operated on its isolated fixture as the reference.
- The real edit dialog saves name and icon together. Both Electron and native
  rename/save flows were operated. Native icon/color selection, cancelling an
  unsaved rename, and restart restoration of the saved name/icon/pin were checked.
  The storage regression verifies presentation changes preserve Workspace identity
  and dirty recovery, reject blank names, retain omitted icon preferences and
  survive reopening SQLite.
- `ui/project_icon_picker.go` uses the original 40-icon catalog and the installed
  emoji-picker-react 4.22.2 English/Japanese/Simplified/Traditional Chinese data
  and category SVG geometry, embedded with its license. No Node.js runtime is
  required. Palette colors come from the current Tailwind OKLCH values. Source
  screenshots and native observations exposed and corrected the unintended
  system accent fill from MyGo `Selected()`; `AccessSelected()` retains semantics
  without restyling the controls.

Status: **实现中**, not fully aligned. Remaining: resource creation and actual
Chat/Terminal/Browser content are still disconnected; Add Command, SSH Repository
and Remove Project menu flows are absent. Automatic project images, emoji recent
usage/skin-tone selection, full popup keyboard navigation, shared moving highlight,
project action hover reveal and the complete Workspace sidebar section still need
migration. These are implementation gaps, not proven MyGo limitations. The current
entry must not replace Electron, and disabled resource buttons are not acceptance.

Validation: full `go test -race ./...`, `go build ./...`, and `bun run typecheck`
passed during this change. Later popup styling/collision fixes were rebuilt and
checked separately with the native UI package tests and visible application.

Final live follow-up: restarted after the popup fixes, observed persisted reordered
projects, opened the icon/emoji picker, confirmed the emoji panel stayed inside
1100×780 window bounds, pasted a Chinese search query, selected its result and
cancelled the surrounding edit form. The saved blue code icon remained unchanged.
Both run-created application instances exited normally; process inspection found
no matching native app, native Runtime or Electron reference processes remaining.


## Project menu keyboard and pin flow, 2026-11-08

Scope: TODO P-06/P-08, production `cmd/hearth/project_menu.go`, not the
component inspection window. Reference sources: `workspace-sidebar.tsx`
(ProjectNavigationRow), `sidebar-preferences.tsx` (SidebarOrderMenu), and
`packages/ui/src/components/context-menu.tsx`.

Changes:
- Enabled-action Up/Down navigation, Home/End, keyboard opening and Tab dismissal.
- Restore focus to the same project's action trigger after a successful sidebar
  mutation moves that project between groups or positions. Clear stale errors
  when a new sidebar operation starts.
- Match the source menu item's compact font, normal weight, padding, icon gap,
  disabled opacity and minimum row height. Remove the extra separator before Edit.

Live macOS observations using the retained isolated fixtures:
- Electron: `/tmp/hearth-native-reference-20261107`; opened the real project menu,
  unpinned the project, observed its return to Projects, then pinned it again.
- Native: `/tmp/hearth-native-flow-20261107`; opened the production project menu,
  used Down to focus Pin and skip disabled Move Up, then independently observed
  Home and End selecting the first/last enabled items. Enter pinned/unpinned the
  project with actual sidebar mutations; the active master Workspace remained.
- After the group changed, focus followed the same project's action trigger.
  Keyboard reopening showed the corresponding Pin/Unpin action. Tab dismissed
  the popup and returned focus to the trigger.
- Quit and restarted native; its pinned project and active Workspace were restored.
- Screenshot comparison identified the original compact font and taller item rows,
  prompting the final typography correction.

Checks: relevant application/runtime/UI Go race suites, `go build ./...`, and
workspace `bun run typecheck` passed. No style/structure assertion tests added.

Acceptance remains open: the native menu still lacks Add Command, SSH Repository,
Remove Project, right-button invocation, typeahead and the original moving highlight
and context-menu clip animation. The source sidebar includes Workspace cards,
create-Workspace controls and mixed Workspace pins that native has not aligned.
These are implementation gaps, not framework limitations. No TODO checkbox was
marked complete by this work. The two fixtures do not contain identical projects,
so their screenshots do not constitute an equal-data visual acceptance comparison.

Final follow-up: rebuilt and opened the final typography changes in native; menu
rows were inspected live. Both run-created applications were then quit normally.
Process inspection found no matching native application, reference Runtime or
Electron development process remaining.

## Project context menu and command creation — 2026-11-08 (in progress)

The production project action trigger now uses MyGo's context-menu input owner
with Hearth-painted rows, pointer-origin clipping, retained inert exit surfaces
and a moving highlight. Secondary click and normal button click both opened the
menu in the real native workbench. Down skipped disabled ordering actions and
Enter opened Add Command. The initial missing Hugeicon mapping caused a panic
on opening; it was corrected to the original Add01Icon and reopening succeeded.

Add Command now reaches the Runtime's script.list/create/createMany/discover
methods and SQLite persistence. The dialog includes discovery/manual modes,
Workspace choice, search, ecosystem/status filters, candidate details, explicit
selection, refresh and saving. Discovery has request-generation ownership;
unchanged refreshes preserve reviewed edits and ordered selection, while changed
source commands or Workspace switches invalidate them. The isolated read-only
scanner reuses the original source through Goja; it does not ship Node.js or run
project commands. See apps/desktop-native/third-party/README.md for the boundary,
source hashes, generation check and dependency notices.

Live flow evidence (both real applications, 1100x780 DIPs, dark, zh-CN):

- Both opened Add Command for the same isolated directory,
  /private/tmp/hearth-native-ui-fixtures/plain-project. A local fixture package.json
  exposed build/test through bun; both lists returned the same two commands.
- Expanded build details, changed the command to `bun run build -- --parity`,
  selected it, refreshed, observed the edit/selection retained, then saved.
- Both SQLite databases contained `(build, bun run build -- --parity, .)`.
- Both manual forms rejected `../outside` as the working directory. Restoring `.`
  enabled Save; both persisted `(manual parity, echo manual-parity, .)`.
- No command execution was triggered. These files/databases are isolated fixtures.
- Screenshots exposed wrong native single-Workspace rendering, discovery spacing,
  inline-code fill/width/typography and detail-directory description placement;
  these were corrected against the source. The latest native filter popup was
  inspected live. A keyboard test exposed focus remaining in the mode switch;
  explicit select-trigger focus was added and still requires a rebuilt live retest.

Verification: retained Go suites for native app state, Runtime client, contracts
and Runtime passed; focused script discovery/atomic persistence tests passed with
-race; workspace typecheck and the vendored font-family compatibility check passed.
The discovery generator's --check passed. Subsequent UI changes still require a
fresh complete build/live check. No layout/source-spelling tests were added.

P-06/P-08/P-09 remain unchecked. Outstanding acceptance includes SSH Repository
and Remove Project actions/owners, mixed project/Workspace pins and sidebar action
reveal, select keyboard wrap/typeahead/focus behavior, animation interruption and
reduced motion, responsive dialog overflow, command-list publication, plus a final
same-state visual comparison. Intermediate screenshots and successful persistence
are not complete UI/interaction/animation acceptance. Reference applications may
remain running during this ongoing goal; close only this run's instances at the
end of validation.

Follow-up live verification: after rebuilding, selecting the ecosystem with
Down/Enter changed it to Node.js without switching the dialog mode. Escape closed
only the select and retained trigger focus and the command dialog. The manual
creation flow also persisted identical records in both databases. A subsequent
code review found unkeyed overlay siblings could remount the dialog when the
context-menu exit finished; dialog and exit surfaces now have stable owner keys.
Scrollable dialog overflow and these stable-key changes await the next live run.

The full `go build ./...` gate passed after the stable-overlay and scroll changes.
Both applications created for this validation round were quit normally; app
inventory and process inspection confirmed no matching native application,
reference Electron process or development launcher remained. The goal is still
active; SSH/remove and remaining acceptance work have not been declared complete.

## Project action reveal and removal navigation — implementation follow-up

The project action slot now keeps the source 64-DIP reservation and reveals with
opacity/4-DIP translation on row hover, child keyboard focus or an open menu.
Enter/exit use 200/150 ms with the original standard easing; reduced motion skips
the transition. The project name's independent hover fill is suppressed in favor
of the whole-row state surface. This change builds but has not yet received the
required dual-application live acceptance.

ProjectActivation now has AfterProjectRemoval, based on the original sidebar's
activateRemovalFallback. It uses the pre-removal application selection because
Runtime can clear durable selection before returning. It activates the first
available remaining Workspace, retains unrelated selection, or persists standalone
Chat when none remain. It is not wired to a removal menu action yet. This helper
and the UI reveal do not complete P-08; removal inspection, live owners and cleanup,
confirmation UI, SSH actions and live acceptance remain required.

## Project removal owner orchestration — in progress

Added the original inspection/removal sequence as ProjectRemoval, requiring real
live-resource and remote-binding owners at construction. It checks recoverable
drafts, deduplicates blockers, serializes Project mutations, rechecks after remote
unbind, deletes application metadata, then closes file resources and forgets
session/navigation ownership. No permissive owner implementation or production
menu route was added. These owners and the confirmation UI still need connecting;
P-08 remains incomplete. The storage deletion scenario verifies that checkout
content and unrelated Project metadata survive while owned Workspace rows cascade.

Removal ownership verification: a retained domain scenario now starts from a real
ProjectAdder folder project and SessionSnapshotStore. After a clean inspection,
new running-agent state and a newly recoverable dirty draft each block deletion.
After clearing blockers, successful removal closes file ownership, forgets
navigation and retires queued snapshots; flushing cannot recreate the removed
Workspace. Both this scenario and checkout-preservation passed with -race.
PROJECT_REMOVE_BLOCKED now includes the original blockers details. Runtime client
wrappers validate the inspection's Project identity and the complete list returned
by removal. Production owners, UI wiring and dual-app acceptance remain pending.

## Removal confirmation UI integration — in progress

The production Project menu now includes its destructive Remove Project entry and
separator. It opens an alert-dialog-role confirmation using the original header,
description and footer; Cancel receives initial focus, outside presses do not
dismiss it, Escape obeys the busy lock, and removal remains unavailable until a
successful inspection with no blockers. Async inspection completion is scoped to
the exact still-open dialog instance. Submission calls the typed Runtime client,
then the previously ported navigation fallback, Sidebar refresh and local mounted
Workspace-state release. Build of the production application passed.

The Runtime currently has no production implementation of all required removal
owners, and its routing has not been enabled. Opening this entry therefore cannot
pass inspection yet. This is an explicitly unfinished integration, not an accepted
feature or a framework limitation. No permissive no-op guards were installed to
make the button appear functional. End-to-end removal and UI acceptance remain
required before P-08 may be checked.

## Production local removal route — live verification in progress

Runtime now constructs WorkspaceResources and ProjectRemoval and routes the real
inspection/removal RPCs. The ledger tracks execution release, Agent activities,
file close callbacks and navigation; failed file closes remain owned for retry.
SSH removal fails closed until its remote owner is attached. The current Runtime
has no Terminal/Chat execution routes; future execution services must register
before publishing resources. This is not proof of complete Terminal/Chat parity.

Race tests verified the real ledger retains terminal/Agent blockers, releases
confirmed exits, retries failed file closure and rejects absent SSH ownership.
Production native and Runtime builds passed.

Launched original reference (session 23987) and native (session 71334) with the
previous isolated data roots. In native, right-clicked plain-project's action
trigger, selected Remove Project, observed the real inspection enable the action,
and confirmed removal. The project disappeared from the Sidebar; unrelated
pinned Native project edit remained. Its fixture package.json still exists on
disk. Reference comparison, current-project fallback and restart acceptance remain
pending. Both reference apps remain running for the continuing acceptance pass.
P-06/P-08 remain unchecked; SSH and the other recorded parity gaps remain open.

Current-project/last-project removal was executed in both applications. Both
persisted null currentProjectId/currentWorkspaceId and currentView standalone-chat;
Cancel received initial focus, and native Tab advanced to Remove Project. Native
restart restored the empty project list and standalone navigation. Live comparison
found the native main view still used the old add-project empty screen; it now
renders the original standalone PlaceholderContent icon/title/description. The
rebuilt view was inspected in both apps. Native description wrapping differed;
Balance was added to match the source text-balance behavior, pending next rebuild.
Full shell differences (including bottom bar) remain tracked separately. Test
instances remain running for continued validation. P-06/P-08 are not complete.

## SSH Project operation contracts — in progress

Added native ProjectHostBindInput and ProjectCloneInput parsing from the original
workspace contracts and enabled validated project.add/clone/sync/remove.inspect
requests/results in the remote RPC codec. Clone admission rejects option/helper
forms, embedded passwords, path-escaping decoded names and Windows reserved names;
valid HTTPS, SSH and SCP forms retain the expected checkout directory. The
retained remote RPC boundary scenario and existing remote RPC/relay checks passed.
This adds the missing transport contracts, not a completed SSH menu action. Remote
binding orchestration, deployment, authentication UI and live SSH acceptance remain.

SSH bind/sync implementation now uses RemoteRPCClient for the selected host,
preserves the caller's operationId and 120/180-second add/clone timeouts, rejects
non-Git repositories, conflicting host roots and Workspace identity theft, and
mirrors successful results while retaining desktop Project metadata. A new binding
and all projected Workspaces commit atomically. Sync rereads binding ownership
after Project queue admission and refreshes navigation/script projections through
the host owner. The original relay-lifecycle upgrade-required/pending distinction
is retained. Real production relay acquisition/deployment and refresh owners are
still to be wired; no SSH end-to-end success is claimed. Native client bind/sync/
unbind calls are prepared for that production path. Atomic projection ownership
scenarios passed with -race; full Go build passed.

SSH unbind now follows the original guard order: require the selected relay,
reject local bindings, retain dirty drafts, inspect each remote Git Workspace
while allowing main-worktree/dirty-files alone, close registered Workspace file
resources, atomically detach local mirrored rows and the binding, then forget
session/navigation state. Project removal calls the already-admitted unbind path
to avoid recursively entering the same Project queue. Remote Workspace inspection
now has the complete original result contract. Atomic detach validation confirms
local bindings cannot be unbound, and remote detach preserves the logical Project
and local Workspace. Relevant remote ownership/clone scenarios passed with -race.
Production host acquisition/deployment/authentication and projection owners remain
required before enabling the SSH menu workflow; no SSH acceptance is claimed.

SSH production connection preparation: OpenSSHConnector now authenticates through
the packaged native askpass executable and publishes a transport only after the
chosen host completes a bounded exec probe, with the original 180-second readiness
limit and cancellation-owned cleanup. Development builds include the askpass
binary. Runtime constructs actual SSH targets/connections and exposes target and
connection lists, pending prompts, answers and disconnect through their existing
owners/events. Connect/bind still require the remote-service owner and deployment;
no successful live SSH workflow is claimed. Go build and retained OpenSSH/askpass/
connection checks passed before the final readiness-bound follow-up; final build
passed as well. P-06/P-08 remain open.

Native remote-service implementation: added framed RemoteRelayServer dispatch
with existing method/result validation, host/channel admission limits, liveness
responses and mutation ownership independent of channel lifetime. Added durable
SQLite operation receipts: pending IDs remain outcome-unknown after restart,
completed responses replay, and IDs cannot be reused for different requests.
These receipt scenarios and existing RPC boundary scenarios passed with -race.
This is still an unexposed server component: authenticated listener/attach,
deployment/startup, lifecycle and event replay must be completed before production
SSH routing. Current control handling must not be mistaken for completed event
subscription/replay. No SSH workflow or P-08 acceptance is claimed.

Native service listener/attach now runs through a token-authenticated loopback
connection and a private endpoint file, with an exclusive lifetime lock. Service
shutdown closes channels and waits for accepted host operations before releasing
the endpoint. POSIX checks reject foreign-owned, non-private or symlink endpoints;
Windows lock support compiles in source but its filesystem ACL hardening and live
verification remain pending.

A real network/SQLite/ProjectAdder scenario passed with -race: invalid tokens
receive no RPC channel, a second daemon cannot steal the endpoint, authenticated
requests add a real isolated Project, and a new attached RPC client retries the
same operation ID and receives the original Project without duplication. This is
service-boundary integration evidence, not full SSH deployment or native UI
acceptance. Executable entry, installation, lifecycle/event replay and production
SSH owner wiring remain required. TODO checkboxes remain unchanged.

Remote host Project operations now have real Git clone/sync implementations.
Clone retains the source URL/destination validation, noninteractive environment,
progress phases, 120-second timeout and partial-checkout preservation on failure.
Sync retains Project identity/presentation and Workspace IDs, including an explicit
retained owner when canonical Git roots change. A real file-transport Git clone,
sync, and non-empty-target preservation scenario passed with -race. No mock Git or
network Provider was used. Remote executable dispatch/progress event transport and
SSH deployment are still incomplete, so this does not count as SSH UI acceptance.

Native remote executable now builds as apps/runtime/cmd/hearth-relay, with private
service mode and --attach stdio mode. It dispatches real Project list/add/clone/
sync and removal inspection operations. Clone progress has its complete migrated
contract, is persisted in the event journal, and crosses subscription/ACK replay
with the original 32-outstanding-event window. Event schemas are validated before
publication or cursor advancement. Lifecycle upgrade and other remote method
families remain incomplete and are not advertised as implemented capabilities.

Actual executable verification (isolated native service and attach subprocesses,
real file-transport Git clone, RPC frames and SQLite) passed: handshake, clone,
preparing/finalizing progress events with ACK, and sync preserving Workspace ID.
Both subprocesses were terminated and waited for by the verification script.
Focused service/receipt/clone race checks passed. This proves the native remote
process path; SSH binary deployment, authentication UI, menu wiring and full UI
acceptance remain outstanding. P-06/P-08 remain unchecked.

NativeRelayInstaller now detects remote platform/architecture, selects a packaged
Go artifact, validates its manifest/size/local SHA-256, uploads via authenticated
SSH stdin, verifies the host-side hash before executable promotion, and starts or
attaches the native service. An existing live incarnation is attached first and
its build compatibility preserved rather than silently overwritten. POSIX and
PowerShell deployment paths are implemented; live SSH and Windows process/ACL
verification remain pending. Build-time artifact generation caches binaries by
source build ID; application deployment does not invoke Go or Node remotely.
Host-platform artifact generation and full Go build passed. Production owner/menu
wiring and end-to-end SSH acceptance remain required; TODO status is unchanged.

Production Runtime now constructs NativeRemoteHosts with the actual SSH connection
manager and installer; bind/sync/unbind RPCs use RemoteProjectBindings, connection
RPC uses SSHConnectionService, and Project removal delegates remote checks to the
same binding owner. Attachments are shared per host, scoped to transport/Runtime
lifetime, and cleaned up before storage closes. Forwarded clone events acquire the
selected SSH execution host and persist their remote cursor before acknowledgement.
The original Agent navigation/Script-run post-bind refresh is still unported; its
unimplemented callback requirement was removed rather than supplying a no-op.
That missing behavior remains an explicit acceptance gap and must be restored.

Development bundle generation now includes cached relay assets for Darwin/Linux/
Windows on x64/arm64; all six cross-builds completed successfully. This is build
compatibility evidence, not six-platform execution proof. Full Go build and focused
SSH/service/projection/clone race checks passed. UI authentication/project dialogs,
real SSH deployment and original-app end-to-end comparison remain outstanding.
P-06/P-08 are still unchecked.


## 2026-11-08 — Project menu and real SSH application flows

The original Electron application and the production native application were run
with isolated roots `/tmp/hearth-native-reference-20261107` and
`/tmp/hearth-native-flow-20261107`, at 1100 × 780 DIPs, Chinese locale and dark
appearance. The localhost SSH fixture has separate `reference` and `native` HOME
directories under `/tmp/hearth-p06-p08-ssh`; it inherits no Provider credentials.
The fixture uses ssh2 as a test server only. Native host deployment uploads and
runs the packaged Go relay, without a remote Node dependency.

Verified in the actual native window: host fingerprint prompt, password prompt,
first binary upload/service startup, binding an existing real Git checkout,
refresh, unbind, durable binding across application restart and renewed password
prompt. Original Electron bind/refresh/unbind were operated too. A native remote
file-transport Git clone also completed from the real dialog; retrying into the
existing checkout failed without overwriting its marker or creating a partial
binding. Unbind preserved both the original and cloned remote checkouts and the
unrelated local Workspace. The remote `workspace.remove.inspect` method now
checks actual worktree registration, Git status/base ancestry, dirty drafts and
live execution ownership instead of failing as an unported method.

Live verification exposed and corrected two implementation defects: the native
secret field was bound to a temporary snapshot variable, and an expected missing
service probe invalidated OpenSSH's credential cache before the next bootstrap
channel. Authentication now uses persistent input state cleared with its prompt;
bootstrap probes preserve authenticated credentials while deployment and normal
SSH failures still follow their existing ownership rules. Presentation errors now
use all ordered original `user-error-message.ts` rules, preserving curated-message
allowlisting instead of exposing raw host diagnostics. Removing a selected SSH
Workspace also reconciles the in-memory application/session/tab projection; that
selected-remote scenario still needs a new live two-application comparison.

The previously reported disabled directory picker was an automation-input issue,
not a proven framework limitation: text written through accessibility had not
committed to the active macOS editor. Entering the same directory through real
keyboard events enabled Open and successfully added/activated the real Project.
No workaround or relaxed path validation was added to the application.

Mixed pins were compared against the original: standalone Workspace pins render
in stored order alongside Project pins and disappear from the Project subtree.
Project pin/unpin, move above/below a Workspace, boundary states, keyboard unpin,
and restart recovery were exercised; SQLite pin ordering agreed semantically.
The native pre-existing Workspace pin was created through the actual Runtime
`sidebar.pin` API as fixture setup; this does not claim a migrated Workspace
context-menu pin entry. Workspace cards now share the original border/state fill,
28-DIP header, source/host names, pinned Project suffix, disclosure controls and
200 ms measured-height/opacity transition. Workspace collapse ownership survives
Project row movement. Activity-bearing Agent subtrees and HoverCard remain open
migration items.

Sorting originally lost keyboard focus because `IgnoreInput` removes a hidden
button from keyboard navigation, unlike CSS `pointer-events:none`. Hidden action
buttons now use pointer hit testing while retaining their Tab order. After an
actual move the accessibility focus was the Project actions button; Shift+F10
immediately opened the menu, and Enter unpinned the Project without removing its
independent Workspace pin. Right-click was also verified with a real pointer
click on the visible native action button. Menu padding and conditional tree-only
separator now follow the source; retained closing surfaces have independent keys.

Known proof limits: original clone-mode comparison, selected-remote unbind UI,
activity-bearing Agent/Script projection refresh, Workspace context menu and hover
information, action Tooltip, continuous exit/interruption/reduced-motion visual
acceptance and non-macOS live execution remain outstanding. The original open SSH
dialog also retains a stale binding row after unbind until reopened; the current
native dialog updates it immediately. This is a recorded visible difference,
not a completed parity claim. P-06/P-08/P-10 remain unchecked as whole features;
the TODO now checks only the individual flows actually verified.

Validation: Runtime/App/Runtime-client suites passed with `go test -race`; the new
presentation-boundary scenario proves raw host secrets cannot be displayed as
errors.

Follow-up live verification completed original clone mode against the same
isolated bare Git source, followed by activation and unbinding. Both applications
preserved marker contents in existing and cloned checkouts, removed their SSH
bindings, and retained the unrelated local Workspace. The selected-remote unbind
comparison exposed an additional navigation mismatch: native applied full-list
navigation reconciliation to a single-Project mutation and displayed standalone
Chat. The original `applyProjectMutation` does not navigate. Native now preserves
that live navigation mode while removing the orphaned visible session, matching
the original add-Project empty state after unbind. A rebuilt native application
repeated the complete bind, select, unbind and dismiss flow successfully. Runtime
still reconciles durable selection independently for restart. This supersedes the
earlier selected-remote proof limit above; Agent-bearing resources were not part
of this fixture.

Both menus also passed Down-key disabled-item skipping, End-key last-item
navigation and Escape dismissal. The original clone comparison and selected
remote unbind are now checked as individual TODO scenarios. The full P-06/P-08
and P-10 items remain open for their explicitly listed missing UI and ownership
coverage.

`go build ./...` and workspace `bun run typecheck` passed; the latter checks
TypeScript packages, not Go. Runtime/App/Runtime-client and i18n race suites
passed. Updated relay assets cross-compiled for all six configured platform/arch
targets; this is not live platform execution or signed-package acceptance.
The final navigation correction was rebuilt and exercised in the full native
application. Both test applications were quit and their absence confirmed through
the macOS app inventory; the isolated SSH server and both owned remote daemons
were terminated. No unrelated applications or daily data were changed.

## 2026-11-08 — Chat creation, local Codex execution and draft recovery (partial)

The Chat work is now connected to the actual native workbench instead of a
component-reference window. Original references inspected include
`features/chat/chat-view.tsx`, `chat-composer.tsx`, `chat-details-panel.tsx`,
`chat-interaction-panel.tsx`, the App Store, `chat-manager.ts`, `storage.ts`,
`chat-navigation-storage.ts`, the Codex adapter, and the shared message/bubble
components. The Electron application was run throughout the reference scenarios.

Implemented runtime boundaries include atomic Thread/Tab creation, bounded
user-turn-based message reads, compare-and-swap draft writes, independent edit
draft persistence, durable command receipts and Composer submission backups,
local Codex startup/resume, streaming text/reasoning/item projection, explicit
interrupt ownership, queued-message persistence and queue actions, and startup
queue pausing. The native entrypoint now owns its data-root lock and waits for
Chat executions and outstanding discovery probes before closing storage.
Accepted work registers in the Workspace resource ledger so Project removal
cannot delete its execution owner. Unported Provider/account/SSH/rich-context
execution paths return errors rather than silently dispatching different input.
These are implementation boundaries, not acceptance of their complete features.

The native draft owner serializes persistence while retaining newer editor
generations. It holds the editor state through submission acknowledgements and
uses original draft revisions for failed-submission recovery. Runtime stores the
original Composer payload in `chat_composer_submissions`; receipt replay does not
start another execution. Domain scenarios cover duplicate initial Tabs, SQLite
reopening, stale draft writes, startup failure, lossless restoration of original
whitespace, occupied-Composer protection, child-versus-root completion, and
recovery that never dispatches queued work unattended. Draft-owner race scenarios
also cover typing while a prior save is in flight and a submission-clear event
arriving before its acknowledgement.

Live application evidence:

- Reference data root: `/tmp/hearth-native-chat-reference-20261108`; native data
  root: `/tmp/hearth-native-chat-20261108`. Both use the isolated checkout at
  `/tmp/hearth-p06-p08-ssh/native/checkout` as a local Workspace. Native Project
  fixture setup used the real Runtime `project.add` and application-session
  methods after a directory-picker automation problem; it is not additional
  native directory-picker acceptance.
- In both actual applications a new Chat sent the identical request
  `Reply exactly HEARTH_NATIVE_CHAT_OK. Do not use tools or modify files.`.
  Both received `HEARTH_NATIVE_CHAT_OK` from the real Codex Provider. Native
  SQLite contained the actual user/assistant messages and a completed logical
  Turn with no remaining active Turn; this was not a mocked answer.
- A second native Chat retained its ordinary text draft across Tab switches.
  Quitting and restarting the actual application restored both Chat Tabs and
  that draft. The first Chat retained its transcript, then a continuation asking
  it to repeat the prior confirmation returned `HEARTH_NATIVE_CHAT_OK` again.
  Its existing Provider session record was retained.
- Accessibility typing encountered changing-state errors and one automation
  timeout during the continuation attempt. Rebinding the automation session and
  using an actual paste event produced stable input and successful continuation.
  No application fix is claimed for that automation issue; full IME/input
  acceptance remains open.
- The original screenshots/AX states exposed substantial outstanding native UI
  differences: sidebar Agent navigation, Provider glyphs and model/mode controls,
  Chat details placement, message timing/actions, Markdown and activity rendering,
  and animation/focus behavior. The current rendering is not accepted as a
  substitute for those original components. No pixel-diff or animation recording
  acceptance was performed, and none of C-01 through C-21 is checked as a whole.

Remaining Chat work includes the other execution adapters and account/host
ownership, complete structured content and Timeline projection, actionable
approval/question/Plan UI, queue UI, native history/import, branching/version
operations, all Sub Agent surfaces, archive/restore/removal and navigation,
context/resource reload, complete details and Source Control/commit flows,
status/minimap/change-tree views, and exact UI/interaction/animation verification.
Only the specific live or domain scenarios above are checked as TODO subitems.
No goal mode was started.

Verification: related Runtime, Codex transport/session, native App and
Runtime-client suites passed with `go test -race`; subsequent targeted Chat race
checks passed after lifecycle/fingerprint corrections. `go build ./...` and
workspace `bun run typecheck` passed (the latter checks TypeScript, not Go).
Native relay assets were built by the development launcher; cross-platform live
execution, signing and packaging were not accepted in this Chat verification.
Both test applications were quit and their absence confirmed through the macOS
application inventory. No unrelated applications were closed.

## 2026-11-09 — Chat interactions, queue and Composer keyboard (partial)

Reference sources read during this work:

- `apps/desktop/src/renderer/features/chat/chat-message-queue.tsx`
- `apps/desktop/src/renderer/features/chat/chat-composer-banner.tsx`
- `apps/desktop/src/renderer/features/chat/chat-interaction-panel.tsx`
- `apps/desktop/src/renderer/features/chat/chat-interaction-state.ts`
- `apps/desktop/src/renderer/features/chat/chat-view.tsx`
- `packages/runtime/src/chat-interaction.ts`, `chat-manager.ts`, `storage.ts`, `providers/codex/index.ts`
- The installed Codex CLI's generated JSON schemas, produced by `codex app-server generate-json-schema --out /tmp/hearth-native-codex-schema-20261109`.

Implementation:

- Original `chat.approval.respond` and `chat.userInput.respond` route to the current process-owned Codex Session. Persisted activities alone grant no authority. Structured approval proposals retain their original JSON and option index; contradictory replies and uncertain delivery cannot silently resend or report success.
- Native approval/question surfaces replace the ordinary Composer while leaving its draft intact. Question progress uses the existing `draftDocument.interactions` owner; secret answers stay transient, use masked input, and are excluded from durable answer details/history. Single/multiple choices, custom responses, previous/next, optional skips, confirmation, stop and read-only answer history are connected. Their full live two-app acceptance remains outstanding.
- Queue banner/actions use the original RPC and draft revision checks. Body input during a running Turn sends to the queue; empty body exposes Stop. Editing transfers queued content only into an empty revision-owned draft; removal does not rewrite the transcript; explicit resume dispatches through the same execution owner. Rich attachments and complete motion/focus acceptance remain outstanding.
- Messages and activities now share ordinal ordering instead of rendering all tool events after all messages. Added tool/request disclosure and scroll state. Complete Markdown/math/Mermaid, tool previews/grouping and manual scrolling acceptance remain outstanding.
- Composer handles Enter through MyGo `OnTextKey`, retaining text already typed before the key; Shift+Enter remains a newline and IME keys stay with MyGo's composing editor. The simple textarea is not the completed rich Composer.
- Outgoing tab content relinquishes input and accessibility authority during its visual exit.
- Added the original configuration mutation and its typed input validation, capability normalization, Provider/account locking and immutable active-Turn settings. This service is not evidence that the Provider/model/account UI has been migrated.
- Crash and terminal reconciliation retire outstanding requests. Cross-Thread message/activity identity collisions fail their transaction instead of silently skipping a write.
- Fixed MyGo macOS dispatch ordering: a Go update can enqueue native frame work after the native queue was drained. The callback now drains both queues until native work is empty. Earlier speculative event/dispatch wake changes were removed; the retained fix addresses the observed queued-frame ordering.

Actual application verification used the isolated original and native data roots recorded in the preceding entry. No component-check window was used.

1. Launched Electron and entered a real Codex streaming Turn; submitted a second message and observed the original queued banner, edit/remove controls and Composer layout. Captured its UI through computer-use observation. This comparison also confirms that the native Chat still lacks the original details panel and complete Composer controls.
2. Native real Codex: submitted during streaming, observed the pending banner, moved that message back to the draft, requeued it, then removed it. These actions used Runtime/SQLite, not local list callbacks.
3. Native Shift+Enter retained the newline; Enter sent `Reply exactly ENTER_SHORTCUT_OK.\nDo not use tools.`. Provider returned `ENTER_SHORTCUT_OK`; both complete user body and completed assistant message were verified in SQLite and the application after reopening.
4. After the macOS dispatch fix, sent `Without tools, reply exactly AUTO_REFRESH_OK.`. With no further input, a later AX observation showed the assistant's `AUTO_REFRESH_OK` and the idle Send button. This verifies automatic asynchronous UI refresh, not all streaming/scroll behavior.
5. Native complete stop/resume flow: sent a long streaming request, queued `Reply exactly QUEUE_RESUMED_OK, without tools.`, stopped the current Turn, observed the localized paused reason and Resume control, then resumed and observed real `QUEUE_RESUMED_OK`. Final SQLite state: idle, activeTurnId null, empty unpaused queue, latestTurn done, user/assistant messages done.
6. Requests to run `/usr/bin/true` and a public `curl --head https://example.com` completed without presenting an approval. They do **not** establish real approval-card acceptance. No permission was granted through a fabricated or forced approval response.
7. Closed both test instances. Process inspection confirmed their Electron, native UI and native Runtime processes were absent; unrelated applications were preserved.

Verification:

- Relevant Runtime, Codex Session, app state, Runtime client and native UI race suites passed.
- Added retained ownership scenarios in existing suites: structured approval cannot become an unoffered grant; crash cannot revive approval authority; queue edits cannot consume a newer draft; tab switches/newlines cannot submit another Chat's draft.
- `go build ./...` passed; workspace `bun run typecheck` passed (TypeScript only).
- Native UI/backend integration for real pending questions/approvals, all Providers/accounts, rich editing/references/attachments, full animation/IME/accessibility, Plan/branch/history/Agent flows and the remaining C/E items are not accepted. No parent C/E checkbox was marked complete.


## 2026-11-09 — Native message rendering and Composer surface (implementation, not accepted)

- Inspected `chat-markdown.tsx`, `chat-composer.tsx`, `chat-composer-document.ts`, `chat-content.ts`, `index.css`, shared `code-block.tsx` and `agent-code.tsx`.
- Bundled the same installed remark parser/plugin versions into an embedded Goja module. The build uses browser plus react-native export conditions to select the DOM-free entity decoder. No Node.js executable or browser UI is used to parse messages at runtime.
- The actual Chat message view now consumes the parsed tree. Implemented native heading ratios, emphasis, strike-through, paragraph breaks, nested and ordered/task lists, quotes, measured table columns/alignment, inline code and fenced code surfaces. Code copy uses the real clipboard; wrap and horizontal scroll are retained per source block offset.
- Parsing runs away from the UI thread and coalesces streaming changes. Code/HTML remain untrusted data; a retained test verifies that Provider text cannot replace the embedded parser or execute as JavaScript.
- Corrected the shared Bare textarea variant so the Composer owns its surface, edge and elevation rather than drawing a second input card.
- This is not complete C-04, E-01 or E-09. Math, Mermaid, image display, native Browser/file/reference navigation, complete HTML rendering, syntax tokens, source-specific rich editor and full motion remain pending. Unsupported math/image/HTML source is retained, not presented as completed native rendering.
- Started both isolated application instances for comparison. Computer-use reported that the Mac was locked and automatic unlock failed. Requested manual unlock; no new live visual acceptance was claimed. The grammar, native UI/app non-window race suites and workspace TypeScript gate passed; Go builds passed. The changes still require actual two-app visual and interaction validation after unlock.

The locked-desktop comparison attempt was ended after non-window checks. Only the two test UI processes created for this attempt were terminated; process inspection confirmed their native UI/Runtime and original Electron main process were absent. No live UI or graceful-window-close acceptance is inferred from this cleanup.

## 2026-11-09 — Unlocked two-application message and streaming/draft comparison

Reference application: current `apps/desktop` with `packages/ui`; native: the actual `apps/desktop-native/cmd/hearth` workbench, not a component demo. Both windows used 1100 × 780 logical points, the existing dark theme, Chinese UI and 14-point UI/code preferences. Isolated roots: `/tmp/hearth-native-chat-reference-20261108` and `/tmp/hearth-native-chat-20261108`.

Implemented against `chat-markdown.tsx`, `chat-scroll.ts`, `chat-response-footer.ts`, `chat-view.tsx`, `index.css`, `message-bubble.tsx` and the shared code-block surface:

- Corrected heading size/weight/line-height, quote italics/curly quotes, intrinsic table measurement, viewport-filling table width and numeric alignment. Tables scroll horizontally when intrinsic columns exceed the available width.
- Code toolbar labels use the original language normalization, including `Plain Text` for unsupported Go. Copy writes the source without fences. Fixed a live-observed defect where disabling wrap still wrapped: unwrapped code now uses horizontal scrolling and preserves explicit newlines; wrapped code uses available width. The wrap control exposes toggle state and selected tokens.
- Long user messages use the original UTF-16 length/line threshold and four-line measured preview, fade mask, expand/collapse labels, arrow and source spring parameters. Reduced motion uses a height transition without spring/rotation. Final motion parity is not accepted from endpoint screenshots.
- Fixed manual scrolling: MyGo `ObserveInput` does not observe scroll routing, so the scroll owner now uses `HandleInput` without consuming default scrolling. Upward scrolling releases following. The original localized return-to-bottom action restores following. Complete smooth-follow/anchor parity remains pending.
- Added localized short/full message times, user-right/assistant-left metadata placement, hover/focus fade and real copy feedback. Ported response-tail ownership: a trailing tool hosts its settled response's actions, while the copy source remains that response; an active response has no completed footer. Full edit/branch/share actions are still absent.
- A live long-code request completed in Runtime/SQLite while one native instance retained a running UI. Reopening recovered the response; a subsequent diagnostic request refreshed normally, so the original failure's root cause was not conclusively isolated. Removed diagnostic logging. Applied the original Store's committed event state before invalidation reads, retained refresh ownership, and rejected older snapshots. The retained regression proves completion and the next draft survive a late refresh; the later live combined flow passed. This is evidence for the updated flow, not proof that every update race is resolved.

Actual verification:

1. Sent identical Markdown instructions to both real Codex conversations. Both replied with heading, bold/italic, inline code, list, quote, table and a two-line code fence. Inspected both windows and corrected the observed table/header/quote/collapse differences. The original details panel still narrows its conversation lane; native details/layout remain outstanding, so this is not full-page visual acceptance.
2. Copied the two-line fenced code in each application and pasted it into its Composer. Both contained exactly the source lines, without fences. Cleared these test drafts without sending them.
3. Sent the same 18-repeat long-line request to both real Codex sessions. Operated original wrap, then native wrap on/off. After correction, native displayed one horizontally overflowing line when off and the entire line across multiple visual lines when on. Horizontal scrolling through the full line remains unaccepted: a direct computer-use scroll attempt returned a window-position error.
4. Operated expand/collapse in both applications. Native restored the collapsed preview and retained the independent Composer draft. Continuous spring timing, animation interruption and all reduced-motion states were not recorded/accepted.
5. Sent the same 120-line request to both applications. During real streaming, scrolled into history and entered `UNSENT_DRAFT_DURING_STREAM_20261109` without submitting it. Both completed with `STREAM_DRAFT_PARITY_DONE`, kept the draft and remained away from the bottom. Native's bottom action returned to the completed response. SQLite confirmed idle and the identical unsent draft; reopening native retained it.
6. Native keyboard navigation from Composer to the final response copy action made its timestamp/action visible. Footer ownership is also covered by the retained domain regression with trailing tools and a subsequent running Turn.
7. Closed only the two test applications using their normal quit flow. Computer-use inventory and process inspection confirmed the reference Electron, native UI and native Runtime had exited. The isolated unsent test drafts remain available for recovery checks.

Checks: native command, Markdown, UI, app state and Runtime-client race suites passed; `go build ./...` and the actual native application build passed; workspace `bun run typecheck` passed. No Windows/Linux, packaging/signing, all-Provider, full rich Composer, math/Mermaid/image/link, real pending approval/question or full animation acceptance is inferred. C/E parent items remain unchecked; only the specific accepted scenarios were added to the TODO.

## 2026-11-09 — Integrated Composer configuration and real Codex sending

Reference: current `provider-model-effort-picker.tsx`, `provider-model-preferences.ts`, Provider icons, `segmented-slider.tsx`, `bubble-burst.tsx`, Chat configuration Store/Runtime and shortcut registry. Same two isolated data roots, dark Chinese UI, 1100 × 780 logical points and 14-point typography as above. Both full applications were used; no component demo.

Implemented:

- The real Composer now opens the model/effort picker and runtime-access menu. Its model catalog comes from the admitted Registry, including live checking state; missing adapters remain absent snapshots, not fabricated readiness. A narrow typed `chat.configuration.catalog` projection deliberately excludes secrets and installation/maintenance metadata. It does not claim full `provider.list` or all Provider adapters are wired.
- Model selection uses the original option normalization and returns to the main panel without dismissal. Effort, Fast, Auto/variant capability branches, runtime mode and Plan actions call `chat.thread.updateConfiguration`. Writes serialize and retain the latest pending intent; sending waits for configuration writes. Explicit empty options clear previous model options over transport.
- Ported exact Provider SVG geometry, model-description suppression and shared search ranking. Native list navigation supports arrows/Home/End/Enter and active-descendant semantics; searchable catalog navigation uses TextInput's IME boundary. All-Provider search, favorites/hidden/order/account presentation and full keyboard/accessibility parity remain outstanding.
- Added the source segmented effort track/knob, semantic color interpolation, Fast chip/filled bolt, swap spring, speed lines and glow pulse; the model trigger reflects Fast. Added the source Plan shortcut, native rings/particles and delayed exit action. The delayed action retains its originating Thread and sets default explicitly. Source entry/hover fades, all slider microanimations and continuous interrupted/reduced-motion comparison remain outstanding.
- MorphPopover relinquishes modal/input authority during exit, restores its trigger focus and schedules another frame when a callback changes open state. This corrects a live-observed stranded menu that hid the Composer's input tree.
- Reproduced committed settings/tab changes waiting for another input to repaint. The existing dual-queue drain alone was insufficient. The retained macOS correction also wakes AppKit's NSEvent wait when a background goroutine signals the main queue. After rebuilding, tab loading and Plan exit refreshed without extra input; a final real response also refreshed without any further input. This verifies these flows, not every background/occlusion/platform lifecycle.
- A diagnostic build exposed MyGo's stateful SliderBase key-order requirement. Corrected it to Context.Key before construction and extended the retained menu/input-ownership scenario with the real slider/Fast controls; reopened and exercised the final picker successfully.

Actual verification:

1. Inspected original main/model/access screens; operated its model list, Fast on/off and Plan shortcut/exit. Compared native stable popover appearance and corrected Fast label truncation and slider placement. The original details panel and Composer's remaining rich controls still differ from native; no full-page parity is claimed.
2. Native actual installed Codex catalog: changed effort to xhigh with the slider keyboard, selected Luna and Astra using list Home/Down/Enter, observed the selected main panel, and verified model/options in SQLite. Configuring did not change `UNSENT_DRAFT_DURING_STREAM_20261109`.
3. Both real Codex conversations used GPT-6-Luna/medium for `Without tools or file changes, reply exactly CONFIGURED_COMPOSER_OK.` Both returned the exact requested response and idle Send. The later native-only final build request `COMPOSER_REFRESH_OK` also completed and appeared without any additional input. Fast was off for these requests; no expanded access was granted.
4. Operated Fast on/off in both applications without sending a Fast request. Final native stable screenshot showed the full chip, trigger bolt, correctly placed knob and glow. Reopening retained the actual setting; final configuration restored Fast off.
5. Operated Shift+Tab and the exit Plan control in both applications. Final native build automatically removed the badge and kept the draft. SQLite confirmed default interaction mode. Plan generation/approval/execution cards were not exercised.
6. Native menu Escape reexposed the Composer; tab switching returned to the independent draft. Restored the disposable draft marker in both applications after real request verification. Shutdown/cleanup is recorded below after completion.

Retained tests prove current-Turn configuration and draft ownership, locked Provider/account boundaries, explicit option clearing, catalog ownership, and draft/undo input ownership after menu dismissal. No copied layout/constants or animation assertions are used as acceptance evidence. Parent C/E items remain unchecked. Rich document editing, references/attachments, Skills/Slash, all account/Provider modes, Plan/history/branch/Agent flows and remaining C/E functionality are still required.

Final checks and cleanup: `go test -race ./apps/desktop-native/cmd/hearth ./apps/desktop-native/internal/ui ./apps/desktop-native/internal/runtimeclient ./internal/runtime` passed after the final changes; `go build ./...` passed; workspace `bun run typecheck` passed (TypeScript gate only). Normal quit closed both test applications; computer-use inventory and process inspection confirmed their Electron, native UI and native Runtime were absent. Final native SQLite state was GPT-6-Luna/medium, idle, default interaction mode, Fast off and the retained unsent marker. No Windows/Linux, packaging/signing, all-Provider or complete motion/rich-Composer acceptance is inferred.

## 2026-11-09 — Shared UI implementation and live project dialog comparison

Scope: public UI counterparts in `apps/desktop-native/internal/ui`, integrated
into the real native application's project edit/removal, add-project palette,
Chat messages, warnings and activity disclosure. This is not full U-001–U-068
acceptance. No parent U checkbox was checked.

Implementation:

- Added dedicated AlertDialog semantics and slots, including cancel-first focus,
  outside-dismiss rejection and caller veto during an asynchronous mutation.
  Project removal now uses these slots instead of an ordinary Dialog substitute.
- Added InputGroup controls/addons/buttons and integrated the real project edit
  form. Native input/IME/undo ownership remains with the existing text control.
- Added Command input/list/group/item/empty/separator/shortcut/dialog counterparts,
  ported the installed search ranking algorithm, and integrated the current local
  source list. Filtering, keyboard movement, disabled selection and activation
  share one selected action. Grouped visual and keyboard order are the same.
  Existing missing Git/create/host product flows remain missing; this work does
  not turn those disabled product entries into delivered functionality.
- Added Alert, Avatar, Breadcrumb, Empty, ButtonGroup/SplitButton, Sheet, Spinner,
  HoverCard, MotionButton/Link, Magnetic, NumberTicker and shared message slots.
  These are component implementations, not evidence that every original caller,
  public variant or arbitrary rich-content combination has been migrated.
- Replaced current default tooltip calls with a product Tooltip. The public
  transient-overlay provider and portal observers close hints on blur and require
  fresh active-window input before reopening after focus restoration.
  后续修复公共 Tooltip 箭头与触发控件间距。两端实机对照「放弃所有更改」的下方提示，Native 同时验证「创建分支」的上方提示和 Escape 关闭。离屏渲染复核四个方向、窗口边缘翻转和横向避让。
  2026-11-12 U-036 回归修复（TEST-ONLY，macOS arm64，native 工作树）。对照 `packages/ui/src/components/tooltip.tsx` 和 `use-transient-overlay.ts`，在 Native `ui/tooltip.go` 复现并修复 Tab 聚焦后移至另一控件、再移开时旧提示重新弹出的问题。离屏复测覆盖 Tab／Shift+Tab、移出同一控件、切换提示、点击／Escape 关闭，以及窗口失焦、恢复后静止和恢复后重新悬停。编辑器与添加项目的剩余直接 MyGo Tooltip 调用已改用公共组件。此次未复验双端工作台。
- Added native glyph-layer TextShimmer/ThinkingShimmer; the shader preserves text
  shaping and alpha and recolors the text with the source gradient and clock.
  ThinkingShimmer is connected to the existing reasoning display; a live thinking
  animation was not triggered during this run.
- Shared Message/MessageContent/Bubble/Content/Footer now render actual Chat
  messages. Soft and ghost materials, user/assistant alignment and failed text
  color use the shared implementation. Other variants and message exits still
  require acceptance. AgentDisclosure now retains activity contents and exposes
  height/transition/frame overrides. Warning activities use Alert.
- Separator now exposes its AX orientation. Skeleton stops its decorative pulse
  and frame requests under reduced motion. New text-xs/base sizes follow the
  original additive typography tokens rather than proportional scaling.

Live comparison used the original Electron application and the complete native
application at 1100 × 780 logical points, Retina scale, Chinese and the default
14-point dark appearance. Data roots were `/tmp/hearth-native-chat-reference-20261108`
and `/tmp/hearth-native-chat-20261108`. Existing test conversation data was reused;
no new Provider request, project removal or project-file mutation was triggered.
Only isolated application validation state could be persisted.

Observed in both applications:

1. Actual Project actions → Edit project shows the name and icon in one input
   group. Entering `checkout-ui-draft`, opening the icon menu and pressing Escape
   preserves the draft and returns focus to the icon trigger. A second Escape
   dismisses the form; the project remains named `checkout`.
2. Original initial edit focus is the icon trigger. Native initially focused the
   name field; this was corrected and reverified: initial focus is the icon and
   Tab enters the name field.
3. Actual Project actions → Remove project starts on Cancel. Enter dismisses the
   confirmation with the project retained. Native outside-click rejection was
   also exercised. Description wrapping was corrected and the final screenshots
   show the same two-line break and 384 × 168 logical-point surface. AX-driven
   activation still showed a native Cancel focus ring absent from the reference
   screenshot; pointer/keyboard modality needs further comparison before full
   AlertDialog acceptance.
4. Add project → search `zzzz_no_source` shows the same no-results message. Enter
   performs no source action; Escape returns to the workbench. Screenshot review
   caught the search icon's vertical placement, row line-height and footer text
   sizing; these were corrected. The final footer stretch adjustment was built
   and tested after the last screenshot and has not received a fresh screenshot.
5. Actual native Chat retained the existing conversation after restart and showed
   the new shared message materials, alignment and failure text. The reference
   has an additional details pane and different loaded conversation position;
   this is not an equivalent-data full Chat visual acceptance.

Verification:

- `go test ./apps/desktop-native/internal/ui ./apps/desktop-native/cmd/hearth`
  passed after the component and integration changes.
- `go test -race ./apps/desktop-native/internal/ui ./apps/desktop-native/cmd/hearth`
  passed (UI approximately 194 seconds). Final presentation-only footer adjustment
  passed a fresh command-package race check and `go build ./apps/desktop-native/...`.
- Retained new domain scenarios prove cancel cannot default to a destructive
  action, busy confirmation veto cannot be bypassed, addon actions preserve the
  draft/undo owner, and filtering/disabling cannot dispatch a stale command.
  No style/constant/structure assertion was added.
- Workspace `bun run typecheck` passed. This verifies the TypeScript workspace,
  not the Go UI.
- Both created application instances were closed normally and CUA inventory
  confirmed neither `dev.hearth.native` nor `dev.ifhearth.dev` remained running.

Remaining: U-033 Toast, U-037/U-038 ActionSwap, U-043 StatefulButton and U-066 TodoList
are unimplemented. The other 63 U entries remain partial: complete public APIs,
actual caller coverage, light/dark and font-size variants, responsive edges,
keyboard/accessibility, reduced motion, interruption and continuous animation
comparison have not all passed. Avatar loading/blend behavior, rich Tooltip/Kbd,
HoverCard production integration, Sheet overlay timing and full Agent/code/tool
compositions require specific work. No limitation of MyGo is inferred from these
unimplemented or unverified items.


## 2026-11-09 — Shared UI motion, notifications and task list implementation

This entry supersedes the five unimplemented U entries in the preceding entry.
It does not supersede the remaining API and product-integration gaps of the
other shared components. No whole U ID is marked fully aligned by this entry.

Implemented counterparts:

- `ui/action_swap.go`: blur/roll/cascade Text, Icon and Button; retained inert
  outgoing layers, measured spaces, controlled requests, click veto, no-cycle,
  spring/stagger/blur transforms and reduced-motion handling.
- `ui/stateful_button.go`: idle/loading/success/error, separate leading and
  trailing icon lifetimes, cascading labels and width spring. Loading prevents
  an action immediately, independently of decorative exiting layers.
- `ui/motion_choices.go` and `motion_input.go`: dedicated MotionCheckbox,
  MotionRadioGroup/Item and MotionInput. These are not the ordinary controls
  counted a second time: sizes, SVG trim/drawing, shared indicator, press spring,
  validation shake and retained error exits follow their separate source files.
- `ui/toast_store.go` and `toast.go`: five toast kinds, ID replacement, three-card
  display budgets, queueing, pause/host transfer, current recovery actions,
  keyboard dismissal and live focus recovery. The production workbench owns a
  Toaster; Chat message/code clipboard errors now enter it. OS clipboard failure
  has not been deliberately induced in the actual application.
- `ui/todo_list.go`: full status vocabulary, optional progress/detail/render
  slots, controlled disclosure requests, completion collapse, append reopening
  and scroll, retained row exits, count roll, SVG status paths and layout spring.
- `ui/toggle_group.go`: distinct single/multiple selection, clearing, orientation,
  segmented/spacing/outline/size, disabled items, roving focus and controlled
  requests. Single items have radio semantics; multiple groups have toolbar
  semantics. Focus navigation never changes selection by itself.
- `ui/slider.go` with the narrow MyGo `MultiSliderBase` patch: multiple thumbs,
  sorted crossing/focus transfer, minimum distance, vertical/inverted range,
  keyboard steps and distinct edit/commit callbacks. New low-level input support
  does not carry Hearth colors into MyGo.

MyGo compatibility fixes:

- `NaturalHeight/Width` reset intrinsic sizing. `ui.Auto` is an automatic-margin
  sentinel, not an intrinsic height; using `Height(Auto)` made Toast height
  infinite. The existing block InputGroup used the same mistaken height and was
  corrected too.
- `FocusBookmark` resolves a retained owner and element identity against the
  current live frame. Notifications cannot restore an old ephemeral Element,
  another window's focus, or a hidden/disabled owner.

Live comparison used guarded manual component references:

- Original: `apps/desktop/test/public-ui-reference.manual.electron.cjs`, loading
  the actual `packages/ui` components and desktop stylesheet at loopback only.
- Native: the former `cmd/ui-reference` entry, enabled by `HEARTH_INSPECT_PUBLIC_UI=1` at the time of verification.
- Both identify themselves as component references, not the application. They
  use equal local data at 1100×780, default dark/14 and light/16 variants. Neither
  reference connected to a Runtime or sent Provider requests. Both runs required
  `HEARTH_RUN_WINDOW_TESTS=1`. Current Native acceptance uses the main application.

Observed with CUA:

1. blur, roll and cascade buttons changed First action → Second action on both
   sides; final label spacing was checked by screenshots. This is endpoint and
   interaction evidence, not a frame-by-frame animation acceptance.
2. StatefulButton cycled through idle/loading/success/error. MotionCheckbox mixed
   state, Radio First → Second, input validation/success, and NumberTicker
   019 → 032 were operated on both sides. Existing Draft text survived validation,
   theme and font changes. Screenshot comparison caught and corrected a misplaced
   mixed mark and an emphasized state icon stroke.
3. TodoList 3/3 completion collapsed; appending a task produced 3/4 and reopened
   both lists. The completion strikethrough originally covered the whole native
   row; it now follows intrinsic title width. Accessible count labels match.
4. Toast queue, persistent recovery, same-ID replacement and Retry current were
   operated on both sides. The current action ran and the toast disappeared.
   Native decoration initially blocked that button despite exposing it through
   accessibility; the gap bridge is now pass-through. A retained domain test
   proves the actual button is reachable and focus returns to the unchanged draft.
5. Multiple Bold + Italic selection and clearing First filter matched. For range
   values 20/30/80, Right was rejected by minimum spacing; Home produced 0/30/80;
   Shift+Right crossed to 30/50/80 and focus followed the middle thumb on both
   sides. Screenshots exposed a 10-DIP native slider layout-height discrepancy,
   corrected to the original six-DIP track height.
6. A later screenshot exposed competing Toggle and segmented background animation
   channels. Segmented material now owns a separate channel. The final color
   correction was rebuilt and screenshot-checked. macOS returned
   `noWindowsAvailable` for coordinate scrolling/raising, but direct AX-targeted
   clicks and keyboard input worked after re-binding the current bundle. Using
   those controls, both vertical sliders stepped 25 → 30, and Alt+T focused Retry
   current followed by Escape closing the toast on both sides. Coordinate drag
   and continuous-motion acceptance remain pending.

Separately, the actual Electron and native workbenches were launched using the
existing isolated verification roots. Existing native Chat history restored; the
project action menu → Edit project → Escape path was operated in both apps.
No new Provider request was sent. Different restored Chat data/scroll positions
prevent a full equal-data Chat visual acceptance; component references are not
used as a substitute for that missing production proof.

Verification:

- `go test ./apps/desktop-native/internal/ui ./apps/desktop-native/cmd/hearth`
  passed again after the final presentation correction.
- Full `go test -race` on these packages passed (UI approximately 198 seconds).
  After the later range/controlled-input corrections, the targeted Toast,
  ToggleGroup and Slider race scenarios passed again.
- `go build ./apps/desktop-native/...` passed.
- Workspace `bun run typecheck` passed; this is not Go UI verification.
- Retained domain tests prove display budget ownership across pause/host transfer,
  stale recovery rejection, reachable recovery and draft focus, controlled action
  veto/loading exclusion, controlled disclosure veto, independent multi-selection
  and valid sorted range commits. No layout/style/animation-constant test was added.

Remaining acceptance includes rich slots, complete size/orientation/RTL variants,
continuous motion interruption/reversal, reduced-motion OS settings, accessibility
announcements and actual caller coverage. MotionSelect multiple selection, full
AgentCode/approval/tool output/PromptInput compositions and other previously
listed public-API gaps are still incomplete; existing partial implementations do
not make the whole U section complete. Platform packaging, signing, Windows and
Linux live checks were not run.

Final targeted Toast/ToggleGroup/Slider race scenarios passed after the last
color-channel correction. Final workspace typecheck and whitespace checks passed.

Cleanup: both manual component references and both actual workbench instances
were closed normally. CUA inventory confirmed that Electron, Hearth Dev,
Hearth Native and Hearth UI Reference no longer remained running; unrelated
applications were preserved. No desktop unlock action is needed for this run.


### Responsive public UI and MotionSelect continuation (2026-11-10)

Source inspection and implementation:

- The production Electron window defaults to 1100×780 and is constrained to
  840×620. Native now preserves those minimum dimensions. Component-reference
  windows deliberately allow smaller widths to exercise shared component media
  queries; those checks do not prove production workbench parity below its minimum.
- Sidebar's media query is 768 DIP. Native now separates temporary mobile Sheet
  state from persisted desktop open/width preferences, uses the original 288-DIP
  mobile width, and removes desktop inset rounding/shadow while mobile. The
  retained ownership scenario crosses 767, 560, 639, 640 and 1100 widths, proving
  no preference write and no lost/obscured editor mutation.
- Dialog and AlertDialog retain the source 640-DIP width/footer boundary. Small
  AlertDialog uses Cancel then Action in equal columns at every width; it no
  longer inherits the narrow default footer's reverse order. Sheet uses 75%
  width below640 and a384-DIP cap above it, unless Sidebar requests288.
- Input/Textarea now apply text-base below768 and text-sm from768, including their
  source line heights, without replacing their editor/IME owner. Sheet title/body
  line heights and centered AlertDialog body widths were also corrected.
- Composer measures its own surface, not the viewport: below620 it uses the
  existing compact permission MorphPopover; above it uses the shared ghost Select
  with mode icon, label, full explanation and source full-access orange color.
  Runtime configuration ownership and serialization remain in configureChat.
- MotionSelect no longer delegates navigation/selection to MyGo's single-choice
  Select. It supports independent multi-selection, controlled veto, real option
  focus, looping arrows, Home/End, Unicode prefix matching with500ms reset,
  Escape, Tab back into the form, disabled options, scrolling, placeholders and
  rich option bodies. The existing motion channels and inert retained exit remain.
  A retained domain scenario proves correct action/selection/draft ownership;
  it includes pointer-to-keyboard continuation and Unicode matching.

Live evidence and limits:

Both opt-in component references were rebuilt/restarted. Their menus change the
actual content dimensions through560,639,640,767,768,840,1100,1440 widths. Both
workbenches from the prior continuation were also opened at different desktop
sizes using native window menus. No new Provider request was sent.

At1100 width, source/native references displayed independent Alpha+Beta choices
with the panel remaining open. Screenshots exposed native incorrectly matching
panel width to the240-DIP trigger; the source panel is intrinsic with128-DIP
minimum. Native was corrected and rebuilt; the later screenshot showed the narrow
panel and source-spaced multi-value separator. The pointer activation then exposed
that keyboard focus stayed on the previous option; it now moves to the clicked
option, with a domain regression proving the next Space cannot toggle another
operation. That last change still needs a fresh live check.

macOS continues returning noWindowsAvailable for coordinate actions. Some AX
menu/click actions work, but Electron viewport labels and captured frames can
remain stale after resize. Therefore the complete resize matrix, continuous
motion/reversal, drag/scroll gestures, and final production Composer appearance
remain unaccepted. This is not evidence of a MyGo renderer limitation. Normal GPU
rendering remains the product default; an earlier software-renderer diagnostic
instance was terminated after becoming unresponsive. HeaderToolbar overflow,
Bottom bar and complete Agent/PromptInput compositions remain separate unfinished
production work. No full U identifier is marked complete from this continuation.


Later live continuation in the same run:

- Coordinate input briefly became available. Both actual reference windows were
  resized through639/640/767/768 while the Dialog remained open. Both retained
  RESIZE_DRAFT_PRESERVED; native continued editing after768. Stable captures
  showed the original639 column-reverse footer and640 trailing row, and the
  384-DIP desktop panel. Input font tier changes were compared as well.
- Small AlertDialog at560 showed identical320-DIP width, centered Media and equal
  Cancel/Continue columns in the same order. Right Sheet showed420-DIP width at
  560 and384 at640, with matching description wrapping. These are specific
  component subchecks, not complete public-API acceptance.
- The final pointer-focus Select correction was rebuilt and operated: clicking
  Beta selected it and focused Beta; Space then removed Beta while Alpha remained
  selected. A retained domain scenario proves the same action ownership.
- Dialog initial text selection still differs: the source selects the first input
  on opening; native initially places its caret at the end. Fine vertical text
  metrics also differ in Dialog/Sheet captures. Neither is marked fully aligned.
- Actual native and Electron workbenches were rebuilt/restarted with the isolated
  roots. The default native Composer used the labeled mode Select. A narrow-window
  AX snapshot exposed the compact mode button; later window-menu operations and
  cross-display captures did not provide a stable equal-size final comparison.
  Coordinate drag then again returned noWindowsAvailable. The complete production
  Composer responsive pass remains open. Restored histories/models/drafts differ;
  these snapshots are not equivalent-data Chat acceptance. No Provider message
  was submitted.

All four applications created for verification were closed through their normal
application Quit menu. CUA inventory confirmed no Electron, Hearth Dev, Hearth
Native or Hearth UI Reference remained; unrelated applications were preserved.

The first full race run failed only because the new pointer ownership scenario
clicked Gamma before its entrance exposed a hit-testable area. The scenario now
advances the headless clock before that pointer action; it does not assert timing
or animation constants. The full non-window UI and application suites passed
again after that correction. Final race/build/typecheck results are recorded below.


Final verification after the pointer timing correction:

- `go test ./apps/desktop-native/internal/ui ./apps/desktop-native/cmd/hearth`
  passed (UI28.086s).
- Full `go test -race ./apps/desktop-native/internal/ui ./apps/desktop-native/cmd/hearth`
  passed (UI334.185s). No race reports remained.
- `go build ./apps/desktop-native/...` passed, including the latest title/Sheet changes.
- Workspace `bun run typecheck` passed. A temporary configuration extending the
  desktop tsconfig and including `test/public-ui-reference.tsx` also passed
  TypeScript checking; the temporary config was removed.
- `git diff --check` passed. Packaging/signing and other-platform live checks were
  not run. No full U identifier was promoted to complete.

## 2026-11-10 — Production Settings entry, preferences and Appearance

Scope: A-01/02/03/04/15/17/18/22. These are partial identifiers; no complete A
identifier is accepted by this record. The original Settings navigation contains
11 sections. Native currently mounts General and Appearance; Global Search,
notifications, shortcuts, Git, Provider/SSH settings, Skills, MCP, plugins and
archived-Chat management still require their full pages and business wiring.

Source reference:

- `features/settings/settings-page.tsx`, `settings-sidebar.tsx`,
  `settings-section.tsx`, `settings-search.ts`, `settings-search-items.ts`;
- `general-settings.tsx`, `appearance-settings.tsx`, `color-theme-settings.tsx`,
  `font-family-input.tsx`, `settings-options.ts` and Renderer Settings CSS overrides.

Implemented in the full native application, not the component inspector:

- Sidebar Settings and Cmd+, open a retained Settings surface. Returning retains
  the workbench, Chat input, undo and Runtime owners. Repeated open requests do
  not replace the opener's focus bookmark; return restores it after rebuilding
  the visible workbench.
- General mounts language selection and Auto Save mode/delay preferences. Atomic
  preference replacement is independent of Runtime/session persistence. Auto Save
  execution is not wired: native file and editable Diff products are not mounted.
- Appearance mounts system/light/dark modes, theme-family Aa previews, accent
  presets, per-family/per-mode HEX and picker colors, individual and current-mode
  reset, font stacks, independent UI/code sizes, and pointer-cursor preference.
  Invalid HEX and Escape cannot commit a later blurred draft. Enter submission
  uses MyGo's Submitted event; a single-line input consumes the raw Enter shortcut.
- Font discovery is asynchronous and generation-owned; searching, manual names,
  deduplication, add/remove/reset and pointer/keyboard reordering operate on the
  saved ordered stack. The loading/refresh row sits between search and results.
  Full drag animation and font-discovery failure presentation remain open.
- Settings search covers mounted General/Appearance rows only. NFKC-normalized
  whitespace tokens all have to match. Results retain source icon/title/section
  presentation; selection navigates and reveals a real control without executing
  its setting action. Other static/dynamic index entries remain unimplemented.
- Theme, typography and locale apply immediately. Pointer preference currently
  covers shared Button/Switch/Select; all remaining interactive elements need an
  audit. Native picker internals still expose Hue/Opacity in English.

Live verification used isolated roots `/tmp/hearth-native-chat-reference-20261108`
and `/tmp/hearth-native-chat-20261108`, not everyday projects or preferences.
The original Electron General/Appearance pages and font popup were opened and
observed while developing the native equivalents. Native was rebuilt and restarted
for final verification. Observed flows:

1. Cmd+, → Settings search `代码 字体` → Down/Enter → Appearance's actual code-size
   row, including scrolling and focus. This did not mutate a setting.
2. Code size 14 → 20 applied while UI size stayed 14; editor undo survived the
   live update. Restored size 14 afterward.
3. System font discovery → search Menlo → Enter adds it to the code stack →
   Restore default removes the explicit stack.
4. System → Light mode applied immediately; custom accent HEX and current-mode
   reset worked. Restored System. Final rebuild separately verified Enter commits
   `#123456` immediately, invalid HEX reverts without a saved mutation, reset
   restores the original color, and the color swatch opens its real picker.
5. System language → English changed Settings and native menus immediately;
   selecting System returned to Chinese.
6. In the real Chat composer, pasted `SETTINGS_RETURN_UNSENT_20261110`, opened
   Settings with Cmd+,, then returned. The same draft and input focus remained;
   Cmd+Z removed the original paste, proving the undo owner survived. No message
   was sent and no Provider request was initiated.

Display proof is partial. Electron was observed at 864×1003 DIP and native at
1100×780 DIP (2× captures). Attempts to drag native window edges did not resize
it; equal-size screenshots and the complete responsive/state/motion matrix are
not accepted by this record. Native retains the original 640/768 Settings layout
branches, but source-code correspondence is not live responsive acceptance.

Verification after the final implementation:

- `go test ./apps/desktop-native/internal/app ./apps/desktop-native/internal/ui ./apps/desktop-native/cmd/hearth` passed.
- Targeted race run of those packages with `-run 'TestSettings|TestPreferences|TestCommand' -count=1` passed.
- `go build ./apps/desktop-native/...` passed; final application bundle binary rebuilt.
- Workspace `bun run typecheck` passed. This is the TypeScript gate, not Go validation.
- `git diff --check` passed. Signing, packaging, Linux/Windows live checks and
  actual Auto Save behavior were not run.

Cleanup: closed Hearth Native and the original Hearth Dev through normal Quit;
closed the remaining Electron default window as well. CUA inventory then showed
no Hearth/Electron verification applications. Unrelated applications were left
running. Verification draft, font stack, colors, language and theme mode were
restored before cleanup.

## 2026-11-10 — A-03 closure work, isolated from other A identifiers

Per the user's correction, work now stays on A-03 until it passes acceptance;
other A identifiers are not expanded while this one remains open. Its scope is
mode/family/colors/reset/immediate application. Fonts and pointer preferences keep
their existing A-04/A-18 acceptance boundaries.

Changes made specifically for A-03:

- Added a native drawing replacement for the browser-owned color chooser:
  saturation/brightness plane, hue slider, preview, RGB/HSL/HEX channels, format
  cycling, initial focus and channel selection, cyclic Tab, Enter close, and
  Escape restoring the entry color before a subsequent Escape closes the chooser.
  Colors remain opaque. Format-only navigation does not mutate the chosen color.
- Added AppKit NSColorSampler through a small cgo boundary; canceled samples do
  not mutate preferences and wide-gamut results are clamped into sRGB. Completion
  retains the initiating theme family and mode even after navigation. Windows /
  Linux sampling is not implemented; their platform boundary returns an explicit
  error. This is a remaining platform gap, not evidence of a MyGo limitation.
- Browser-owned labels have a separate five-language native catalog; the original
  application's translation catalogs are unchanged. An initial nested-catalog
  mistake was found live (raw semantic keys were visible) and corrected to flat
  catalog keys. The corrected binary still needs live rechecking.
- Aligned outer HEX's seven-character limit, the preset/input/reset grouping and
  gaps, swatch border, Settings line height, and full-width controls below 640.
- Select now animates trigger colors, allows explicit widths below its default
  minimum, and measures real option heights before choosing panel placement.
  Theme-family preview rows must not use the text-only height estimate forever.

Reference material for the browser-owned picker, after observing its accessibility
controls in the real Electron application:

- Chromium 150.0.7871.224 [picker CSS](https://chromium.googlesource.com/chromium/src/+/150.0.7871.224/third_party/blink/renderer/core/html/forms/resources/color_picker.css)
  and [picker behavior](https://chromium.googlesource.com/chromium/src/+/150.0.7871.224/third_party/blink/renderer/core/html/forms/resources/color_picker.js).
- Apple's [NSColorSampler](https://developer.apple.com/documentation/appkit/nscolorsampler)
  for an explicit user-controlled native sampling session.

Verification fixtures now resize the actual applications without changing their
normal menus or product minimum sizes. Both require the existing visible-test
opt-in; they are not included in default tests:

- Electron: `HEARTH_RUN_WINDOW_TESTS=1 HEARTH_TERMINAL_TEST_ROOT=/tmp/hearth-native-chat-reference-20261108 NODE_OPTIONS='--require=/Users/jon/.codex/worktrees/native/hearth/apps/desktop/test/settings-reference-hook.manual.cjs' bun run desktop:dev`.
  This is a preload hook in actual Main, not a component inspection page. Its
  first attempt ran before Electron initialized app; installing on nextTick fixed
  that startup ordering and the original Runtime/workbench started normally.
- Native: `HEARTH_RUN_WINDOW_TESTS=1 HEARTH_VALIDATE_SETTINGS=1` with the actual
  `cmd/hearth` bundle and `/tmp/hearth-native-chat-20261108` data root.
- `Validate viewport` offers 840×620, 864×1003, 1100×780 and 1440×900. Actual
  menu operations and screenshots confirmed both at 864×1003. The native chooser
  was opened and its RGB controls and native plane were visible.

Acceptance is not complete. macOS then reported a locked desktop and automatic
unlock failure. The user has been asked to unlock it; no screenshots after that
error have been accepted. Final corrected-label/spacing binary, sampler
selection/cancellation, all families and the remaining viewport/motion matrix are
still pending. Test windows are retained for resumption while this explicit
handoff is pending. A-03 remains unchecked and no other A item was promoted.

Non-window checks after the final picker input/sampling-focus corrections:

- Related full non-window suites passed for `cmd/hearth`, `internal/ui`,
  `internal/app`, `internal/design`, `internal/i18n` and `internal/platform`.
- Targeted race run passed for Settings, preferences, appearance ownership and
  MotionSelect in the application/UI/app/design packages.
- `go build ./apps/desktop-native/...` and the actual application bundle binary
  rebuild passed. The final binary has not been restarted since the lock error.
- Workspace `bun run typecheck`, scoped `go vet`, the manual hook's `node --check`,
  and `git diff --check` passed. `CGO_ENABLED=0` platform package compilation also
  passed; this only verifies its explicit unsupported-service path, not sampling.
- A second read-only CUA observation again reported that the Mac was locked.
  No A-03 checkbox was changed and no further A module was started.

### A-03 resumption after desktop unlock

The user confirmed unlock. Restarted the actual native application using the
final corrected-label/line-height binary. The picker now exposes localized
Chinese well/hue/RGB/format labels. Live editing R from 217 to 21 produced
`#157757`; first Escape restored the entry color `#d97757` while retaining the
chooser, as the original picker does. The manual field's focus outline was still
pill-shaped because it reused the shared Input's custom drawing; replaced that
browser-owned field chrome with a rectangular native TextInputBase shell.

Screen sampling remains unaccepted. Diagnostic output confirmed that the native
picker reached `NSColorSampler`, but no selection/cancellation callback followed
CUA's simulated inputs. The machine reports macOS 27.2 (26B123). A ColorSampler
XPC helper started during this run survived its original app instance; it was
terminated by its exact PID (42685) to clean up that test session. AppKit sampler
presentation is now deferred to the next main-queue pass, outside native drawing.
Diagnostics are gated behind the opt-in Settings validation flag and record no
sampled color or screen content.

An equivalent tool-driven attempt in the Electron chooser also did not produce
a changed HEX value. This does not prove that its native sampler was successfully
invoked or that the root cause is an OS defect. The Chromium implementation and
an Apple developer-forum report of a similar sampler issue are investigation
leads only; no framework limitation is asserted.

A required manual handoff is pending: asked the user to cancel any active sampler
with a physical Escape key, then use the native chooser's eyedropper with a real
mouse and report whether the magnifier appears and a color is selected. No more
CUA actions will interrupt that handoff. The final same-size/family/motion matrix
still needs completion, so A-03 remains unchecked and other A items are untouched.

### A-03 physical input reproduction and macOS 27 replacement

The user physically tested the sampler: the magnifier appeared but could not
move, click or select a color. This confirms failure with real input, beyond the
previous automation-only observation. Removed only this run's newly created
ColorSampler helper (PID58398, started 10:46:30) to release its stuck session.
The similar report on [Apple's developer forum](https://developer.apple.com/forums/thread/845184)
is corroborating context, not proof that MyGo itself is defective.

Replaced the sampler backend on macOS27 and later:

- ScreenCaptureKit captures each display into session-owned memory; no screenshot
  file or network destination is configured. Cursor capture is disabled.
- Application-owned AppKit panels show the captured displays and a pixel loupe,
  tracking pointer movement and allowing mouse/Return selection, Escape/right
  click cancellation and arrow-key pixel movement. Closing releases the panels,
  bitmap owners and restores the originating key window; no ColorSampler XPC
  process is started on this path.
- Display placement converts AppKit/Quartz coordinates independently of display
  order and backing scale. Selected colors are converted to sRGB and clamped to
  opaque eight-bit channels. Invalid samples report failure, not black success.
- The sampler exposes a localized title/help and current color through AppKit
  accessibility. The original AppKit sampler remains the older-macOS path.
- ScreenCaptureKit is loaded dynamically only for this path. `otool -L` confirmed
  no new required ScreenCaptureKit dependency; the original Electron deployment
  boundary is macOS12.0, where this newer framework must not prevent launch.
- Permission preflight returns a typed permission error without requesting or
  granting access. The chooser displays localized explanation, Request access
  and Open System Settings actions. An error accompanied by a color must not
  mutate the saved color; the retained ownership scenario now proves this too.

Built and launched the replacement in the actual application. Permission
preflight returned missing access; CUA verified the visible explanation and both
actual actions. No system permission was granted. Asked the user whether to
request/grant Screen Recording access for Hearth Native, explicitly explaining
all-display access, memory-only sampling and revocation in System Settings.
This is a required authorization boundary, not a new migration module. A-03
stays unchecked until the grant (if approved), real selection/cancel/lifecycle
verification and the remaining same-viewport theme matrix are complete.

Related application/UI/app/design/i18n/platform non-window suites passed. Scoped
Settings race checks, scoped vet, actual native binary builds and diff whitespace
checks passed. These do not validate the new capture/panel lifecycle on a real
display before permission is granted. No other A identifier was expanded.

### A-03 authorized sampler verification and standalone permission ownership

The user approved Screen Recording authorization and completed the system's
Touch ID step. In the development-launched instance, actual ScreenCaptureKit
capture then succeeded: arrow keys changed the accessible sampled color, Escape
returned to the chooser without changing its RGB values, and mouse selection
published a sampled color into the real preference. No extra input was needed
to display that result.

This verification exposed a crash when Enter closed the chooser: an input
observer called Focus on an expired Element. The swatch now binds a persistent
Handle. A retained ownership test accepts a sample, closes with Enter and
reopens the saved preference; the corresponding actual-window retry returned to
Appearance with #202239, focused the swatch and did not crash. The color also
survived application restart.

Development bundles previously retained Go's a.out linker signature without a
bound Info.plist. The development launcher now signs and verifies the complete
bundle with dev.hearth.native. Its isolated launch configuration belongs in
Resources rather than MacOS, where codesign interpreted the JSON as nested code.
The application reads that Resources configuration on macOS. The actual updated
bundle passed codesign --verify --strict.

Crucially, a standalone LaunchServices restart still returned the permission
error, while the development-launched process could capture. Therefore the
earlier success does not prove independent Hearth Native authorization. System
Settings did not show a Hearth Native row; tools stopped opening its Add picker.
Requested the user's physical completion of the already-authorized addition of
the signed bundle. Standalone capture remains pending; no TCC database or other
application's permission was changed by the agent. The existing Hearth.app row
must not be treated as the native bundle's authorization.

Related non-window application/app/UI/design/i18n/platform suites, scoped Settings
race checks, the native build, launcher syntax and diff whitespace checks passed.
A-03 stays unchecked, including the remaining viewport/theme/motion matrix and
the absent Windows/Linux sampler. No other A item was started.

### A-03 continuation after the user deferred screen authorization

The user explicitly asked to skip the permission-dependent sampler and continue
the remaining work. No more authorization actions were attempted; System
Settings was closed. Independent sampler acceptance remains deferred, without
blocking ordinary Appearance work.

Actual source/native comparison now covers:

- All twelve theme families in light and dark modes. The three displayed color
  values agree, including uppercase catalog HEX values (Solarized, One and
  Night Owl were separately checked rather than ignoring uppercase strings).
- All six accent presets, short HEX expansion (#abc to #aabbcc), invalid input
  rejection, white background/black foreground, single-color reset and reset
  of the current mode's full palette.
- A light-mode #123456 override survives GitHub/Hearth switching while the
  dark-mode Hearth accent stays #d97757. Both applications returned to default
  Hearth/System preferences after the checks.
- Production-page screenshots at 840x620, 864x1003, 1100x780 and 1440x900.
  Theme rows, descriptions wrapping at narrow widths and centered max-width
  content at wide sizes were compared. Other settings navigation entries are
  still absent in native, as the separate A identifiers already record.

This found the font-size row shrinking its nominal 96px field. It now reserves
the source control group's 96+12+20 width and disables child shrinking; the
1100x780 comparison of the final build confirmed the corrected field width.

One misleading intermediate capture stretched an old native frame after the
covered window was resized. MyGo deliberately holds occluded-window frames;
an activation/input frame produced the correct new layout. An attempted backend
wake modification did not resolve that observation and was reverted. No such
backend change is included. Captures above were compared after activating the
corresponding application. They do not prove animation timings or interruption.

The non-window Settings regression suite, native rebuild, workspace typecheck,
launcher syntax and strict bundle signature verification passed. Full motion,
reduced-motion and color-plane/HSL interaction matrices remain unchecked.

Additional final-build native-window checks: HSL 120/100%/50% wrote #00ff00;
switching to inner HEX and entering #ff wrote #0000ff. Arrow keys edited the
color well, and Escape restored the chooser-entry color before a second Escape
closed it. Defaults were restored afterward. The original browser color well
did not open through the attempted tool press/keyboard action in this run, so
these native checks are not reported as source/native interaction parity.


## 2026-11-10 — A-01 through A-22 renewed execution

Scope: all A identifiers. No goal mode. Screen-sampling authorization remains
explicitly deferred; other permission boundaries retain their own requirements.
The actual Electron reference is running with isolated settings data under
/tmp/hearth-native-chat-reference-20261108. Existing unsent draft is preserved.

Read current native production settings, preferences, provider settings client
and original Settings navigation/page/search, general, appearance, power,
notification, external-application, Git, plugin, Skills, MCP and archive entries.
All 22 parent items remain incomplete: A-01/02/03/04/10/13/15/17/18/20/22 have
partial implementation; A-05/06/07/08/09/11/12/14/16/19/21 lack their production
flows. This agrees with the existing 11 partial/11 missing classification; no
item was promoted by this read-only audit.

A-01 owns the current delivery flow. Its missing destinations depend on the
remaining A pages. A-05/A-19 are the active page dependency, with criteria frozen
in native-todo.md before implementation. Original source navigation has four
groups and eleven destinations. Actual original General displays language,
autosave, installed external applications, prevent-sleep and updater; the
external picker exposed VS Code/Zed/Android Studio/Xcode/Warp/Terminal/Finder.
Native currently exposes only General and Appearance; adding unconnected
navigation is not an accepted implementation of the missing pages.

### A-01 dependency: production Notifications, ongoing 2026-11-10

- Source reference `dev.ifhearth.dev` and the packaged `dev.hearth.native` were operated on the actual Notifications page, at 1100×780 content size. This is the application Settings route, not a component reference window.
- Both apps: selected every one of the 12 bundled sounds, observed the conditional volume row, used Home then Right to commit volume 1, selected never and observed disabled sound/category controls without losing their values, then restored when-unfocused. No playback error appeared during the catalog operations; this does not establish subjective audible output or the failure-path acceptance condition.
- Native persisted `{timing:"never", permissionEnabled:true, questionEnabled:true, sound:"bell", soundVolume:1}` at the disabled-state checkpoint. The retained product test now checks that a pointer drag does not persist intermediate volume, release persists it, and disabled controls do not alter the independently saved choices.
- Native OS permission was read as not-determined. The user explicitly approved notification permission; clicking the real request action put it in checking state. CUA refused access to `com.apple.UserNotificationCenter` with “Computer Use is not allowed to use the app … for safety reasons.” The user was asked to operate that system dialog manually; no permission-state substitution was made. Screen sampling/recording remains deferred and was not requested.
- Added global Chat transition tracking, stale dispatch revalidation, source-format notification copy and notification-click navigation. Added `chat.tab.open` with existing/closed Thread reuse, branch redirection, Workspace/archived/group validation and preview placement. Relevant retained tests cover stale activity, duplicate events, old completed history, independent preferences and invalid navigation targets. These additions have not yet passed actual notification delivery/click acceptance.
- Added source-equivalent pending-interaction reads independently of transcript pagination, because a notification must not depend on the currently loaded page. Source interaction presentation and the exact Provider receipt remain separate.
- Added the source tab status ring's cubic paths, channel retargeting, source timing and reduced-motion handling alongside Provider marks; actual ongoing/interrupt/reduced-motion observation remains pending. Tailwind activity colors now come from the local source palette generator.
- A-05 and A-19 changed from not implemented to partially aligned. No new acceptance checkbox has been checked at this checkpoint; A-01 remains the parent owner and the full A-01…A-22 request remains active.

### A-01 dependency: General / Power, ongoing 2026-11-10

- Actual original General page shows the prevent-sleep switch off. Source policy is host-owned and counts only Runtime-confirmed live connecting/working Agents; approval/input waits do not retain the assertion. Frozen criteria are A-20-AC-01…05.
- Notification permission is explicitly authorized by the user. The next CUA access reports “The Mac is locked and automatic unlock could not unlock it”; a manual unlock was requested. No notification grant or delivery/click acceptance is inferred. Screen sampling remains deferred.
- Added checked platform assertion implementations and atomic device preference/policy ownership. Linux source `systemd-inhibit` acknowledgement and error retention are being implemented. These additions remain unconnected until the canonical Agent navigation source, host observer and production General controls are wired. No AC is checked by this checkpoint.
- Linux amd64 CGO-disabled native entry cross-build passed after the D-Bus dependency was vendored. This proves compilation, not a live Linux inhibition.

- A-20 implementation checkpoint: production General now contains the real prevent-sleep control (and Linux-only lid control), backed by the host-owned power service and `power-preferences.json`. A canonical `workspaceSession.agentSnapshot` and `agent.navigation.changed` projection now expose Chat execution ownership independently of mounted views; the host observer repairs gaps and failed snapshots. Settings switches update the durable policy before acquiring resources.
- `HEARTH_RUN_POWER_TESTS=1 go test ./apps/desktop-native/internal/platform -run TestDarwinSleep -v` passed against real IOPM: a new owner is inactive, acquires and verifies its own assertion, and releases it idempotently. This is OS-resource evidence only; production Agent/UI parity remains NOT-RUN while the desktop is locked.
- Retained domain tests passed for preference-write failure, actual assertion acquisition, retry/release failure, synchronization loss, and host shutdown. Runtime navigation test passed for persisted-running versus resident execution, approval priority, release and detached snapshot ownership. Cross-process observer test passed for work/wait transitions, event gap repair, snapshot failure and recovery after correcting an invalid error envelope in the test child. The earlier race run used that faulty child and failed; it is not reported as a passing final race check.
- Windows amd64 and Linux amd64 cross-builds passed for the wired power host and General controls. Target-device behavior remains unverified. Terminal Agent summaries are not produced because the native Terminal execution owner is still absent; A-20-AC-02 and A-05 cannot pass their full scope on Chat-only evidence.

### Actual Chat / Power comparison and notification identity repair, 2026-11-10

- The user restored desktop visibility and reported no notification prompt. Actual `UNUserNotificationCenter` requests returned UNErrorDomain code 1. macOS `usernoted` logged “Failed to find or validate client” for the temporary-directory native bundle. Code now logs request errors instead of silently losing that diagnostic.
- Signing the same temporary bundle with the existing Apple Development identity (user completed the Keychain approval), adding bundle version metadata and force-refreshing its own Launch Services registration still reproduced the client-validation failure. These steps alone are not claimed as the fix.
- Copying that same signed/versioned bundle into the worktree's `.native/notification-validation/Hearth Native.app` resolved the client connection. At 16:39:17 macOS connected to that exact bundle path, then at 16:39:22 recorded `Authorization … allow: YES`; the API callback recorded `didGrant: 1 hasError: 0`. The Native Notifications page then showed the authorized presentation. Permission was not inferred from preference state. The dev launcher now uses a stable `.native/desktop` location, includes original desktop version metadata and launches the bundle through Launch Services. A sole valid local Apple Development identity is selected automatically; explicit identity and truthful ad-hoc fallback remain available. Final launcher end-to-end launch still needs verification.
- A-20 actual Native production flow: enabled General prevent-sleep, created a separate Chat, sent a no-tools 100-line request. `pmset -g assertions` showed PID 50824's `PreventUserIdleSystemSleep` named “Hearth Agent tasks are running”; on `NATIVE_POWER_FLOW_DONE` the assertion disappeared. A second no-tools request retained the assertion while the Chat view was unmounted by opening Settings, then explicit Stop released it; read-only SQLite confirmed interrupted/no active turn. After an input frame, Composer showed disabled Send. Restart recovered the enabled policy; it was then restored off and the preference file confirmed false. No ordinary user project was modified.
- A-20 original comparison: created a separate Chat without submitting the pre-existing `UNSENT_DRAFT_DURING_STREAM_20261109` draft, enabled the original prevent-sleep preference and sent an equivalent no-tools request. `pmset` showed the source Electron PID 64264's NoIdleSleepAssertion while working, including while Settings was open; it disappeared on completion. The source switch was restored off. This is a Chat happy-path/background/stop/restart comparison, not full A-20 acceptance (Terminal, all failure paths and Windows/Linux device checks remain).
- Canonical navigation now drives Native notification transitions. Removed the previous desktop-start-time completion inference; initial snapshots seed silently and only active Runtime summary transitions notify. Navigation invalidation/gap repair rejects stale dispatch. A delayed OS permission result cannot notify for a resolved/inactive interaction. Native-only automated checks and actual delivery/click evidence remain distinct.
- Despite the user's new visibility confirmation, the next source slider drag again returned `noWindowsAvailable`; AX and keyboard interactions work. The pointer-drag comparison remains NOT-RUN, rather than a parity pass. No screenshot path is claimed for transient CUA images.

- A-05/A-19 delivery checkpoint: with timing explicitly set to always, the no-tools `NATIVE_ALWAYS_NOTIFICATION_OK` Chat completed. At 16:44:12 usernoted accepted `chat:8e324143-fb4f-4387-a150-e6b2c0dd9b03:8932:done`, scheduled it for delivery and recorded “Presenting … as banner”. This proves the real Runtime transition → configured native delivery route, not a validation-generated notification. The earlier when-unfocused attempt is not a pass because no delivery was observed. Native was switched to a different Chat; the user was asked to click the actual notification manually because CUA prohibits Notification Center access. No click result has yet been observed.
- A-02-AC-02 in progress: the production General row now resolves the original ordered application allowlist using actual platform installation discovery (macOS bundles/Spotlight, Windows App Paths/shortcut targets, Linux desktop entries). A CLI alone does not prove GUI installation. Icons are read from the host, and explicit IDs are saved independently of other preferences. Missing inventory falls back without overwriting the saved ID. Domain tests cover removal/reinstall and restart ownership. The running notification-click instance predates this row; its UI comparison is NOT-RUN until it is rebuilt after the manual handoff.

- A-05-AC-03 existing-tab click, NATIVE-ONLY: the user clicked the delivered `NATIVE_ALWAYS_NOTIFICATION_OK` notification. The actual native tree changed from the first Chat selected to target Thread `8e324143-fb4f-4387-a150-e6b2c0dd9b03` selected, and its response text was visible. No replacement Thread was created. This does not check the whole AC: closed target/restart/removed target and the corresponding original-app scene still require their specified evidence.
- A-02 numeric reference: on the original production General page selected after-delay; the real control is a number stepper. Up changed 1000→1100. Atomic paste 1550 then Up gave 1600, Down gave 1500. Source delay was restored to 1000 and mode to off. Per-keystroke typing invokes the source's immediate clamp, so it was not substituted for atomic paste. Native now uses a retained shared number input with keyboard, pointer-repeat and accessibility stepping; the existing Settings search/typography undo scenario still passes with the correct stepper role. Live native number-field acceptance remains pending the rebuilt bundle.

### Production General and Notifications continuation, 2026-11-10

- A-02-AC-02, partial live comparison: original and Native General menus both listed VS Code, Zed, Android Studio, Xcode, Warp, Terminal and Finder in the source order with host icons. Both selected Zed through their production picker; the Native preference file retained `defaultExternalApplicationId: zed`. Native popup finally appeared in a fresh screenshot; earlier CUA images had retained a preceding frame. No rendering fix was inferred from those old images. A temporary bounds diagnostic was removed with no retained Select code diff. Full error/empty/loading and other platform device matrices remain unaccepted.
- A-02-AC-01, partial live comparison: Native atomic paste 1550, Up 1600 and Down 1500 match the recorded original sequence. The actual stepper and focused spinner were visible. Restored delay 1000 and mode off. This verifies the settings control, not the unimplemented file editor's save lifecycle.
- A-19-AC-01, NATIVE-ONLY failure/recovery: the opt-in validation menu failed exactly one preview; selecting Correct answer produced the real settings toast `无法播放通知声音。` while preserving the selected preference. Selecting Digital quick afterward recovered without that error. The equivalent original one-shot failure was NOT-RUN: DevTools blocked pasting before execution; its protection was left intact and DevTools closed. No source playback method was changed.
- A-19-AC-03: stable `.native/desktop/Hearth Native.app` restarted through Launch Services and its actual Notifications page displayed the authorized presentation without a request notice. This adds default developer-path evidence to the earlier signed-copy permission diagnosis.
- A-19-AC-04, partial layout comparison: both production Notifications pages at 840×620 show the same fixed sidebar width, description wraps, sound control width and expanded volume-row height after a fresh Native input frame. The first post-resize Native screenshot showed a scaled preceding frame; it is not accepted as the new layout. The original uses when-unfocused/Digital quick and the Native screenshot used always/Correct answer at this checkpoint; these preference differences are explicit. Whole animation and pointer-drag matrices remain pending.

- A-05-AC-03 existing-tab comparison: at 17:35:16 the original's real no-tools Chat completion was delivered as `chat:85a4dc7f-8d54-4c93-a989-1058c84d35b8:753:done` and usernoted recorded banner presentation. Switched the original to its other existing Chat, preserving its prior draft. The user then clicked the actual SOURCE_ALWAYS_NOTIFICATION_OK notification; fresh original AX showed the original target Chat selected again, the other tab deselected and the matching response visible. Together with the earlier Native manual click, this passes this single existing-tab scene on both apps. It does not pass the entire A-05-AC-03: closed targets, removed targets, restart and other Workspace scenes remain.
- A-02-AC-02 restart/keyboard continuation: rebuilt and relaunched Native, General showed Zed with its host icon. Opened the picker, Up moved focus to VS Code; Enter selected it and the actual preference file confirmed vscode. Each dependent key was observed in a separate input frame; rapid batched CUA keys had not reliably committed earlier choices.
- A-02-AC-05/A-20 dependency implementation: production host now aggregates actual window visibility/focus, renews Provider demand on key/pointer input (including shared portals), sends the original 45-second lease at the original 25-second cadence and forwards MyGo lock/suspend/resume events to the Runtime. Requests use one serialized, coalescing owner and are canceled on shutdown. This is code/compiled evidence, not a live lock/suspend acceptance pass.
- macOS throttling uses NSProcessInfo thermal-state notifications and IOKit CPU speed-limit notifications, with blocking CPU reads off the UI thread and stale generations ignored. Battery charging is not substituted for CPU throttling. The API reference used is the pinned [Chromium thermal observer](https://raw.githubusercontent.com/chromium/chromium/150.0.7871.224/base/power_monitor/thermal_state_observer_mac.mm); the bridge is an independent implementation. Windows speed-limit events and CGO-disabled macOS thermal observation remain missing; those builds report unknown thermal state. No platform parity is claimed for them.
- Actual popup comparison exposed the Native ClipInset removing its own overlay shadow. Changed the Select to animate the outer panel's height while clipping only children, measuring the uncompressed list and retaining the top/bottom anchor through exit. Relevant retained UI/Settings tests passed; live rebuilt comparison still pending at this checkpoint.

- Production host-policy wiring correction: the opt-in `validation-host-activity.json` recorded a real `unsupported native method: provider.backgroundActivity.report` response. The existing domain/fixture tests had not exercised the production entry. Mounted the actual ProviderBackgroundService and Scheduler in hearth-runtime, replacing its parallel ad hoc startup probes with the original sequential startup owner, five-minute periodic policy gating and real maintenance discovery/publication. No account-usage owner is started by a demand report; that separate missing A-10 dependency remains explicit.
- Added an opt-in production-binary protocol check (`HEARTH_RUN_NATIVE_RUNTIME_TESTS=1`), with isolated HOME/PATH/data and update networking disabled. Actual valid host-power/activity requests succeed and malformed constraints are rejected; navigation snapshot RPC remains usable. Passed on macOS. A separate attempted provider.list read exposed absent non-Codex adapters; the incomplete list route was not exposed, and that work remains A-10 rather than being replaced with fake readiness.
- Extended the existing Registry ownership scenario: background handles reject superseded adapters, maintenance uses current readiness instead of an old HTTP snapshot, foreign execution configuration cannot publish, detached snapshots cannot mutate owned models, and removal revokes background authority. Relevant Registry/background tests and race checks passed.
- Native Select rebuilt live screenshot now shows its full overlay shadow and all seven application options; Escape restores trigger focus and leaves VS Code selected. Keyboard option rings differ from the source's outline-none treatment; code now removes the extra ring and animates option state colors, with retained Select/Settings tests passing. That final small change was included in the next rebuild; continuous animation comparison remains unaccepted.
- A new no-tools Chat completed NATIVE_UNFOCUSED_NOTIFICATION_OK in actual SQLite, but its Native AX/visual frame remained stale until input and no OS delivery was observed. This scene is FAIL/under investigation, not a parity pass. Window occlusion/focus and dispatcher timing have not yet been separated. A read-only opt-in host-policy evidence file now records only boolean OS/demand fields and RPC errors in the isolated data root; it contains no Chat content.

- A-05/A-20 follow-up distinguished real OS focus from CUA input routing: AX actions against Hearth Dev had not necessarily deactivated Native, so the earlier unfocused scene is not valid delivery evidence. Actual Window → Minimize on Native produced `visible=false, focused=false` while the Chat remained running; no dispatcher failure is established by the occluded AX frame.
- NATIVE-ONLY / original reference: Native real no-tools Chat `bd3628a4-f671-438f-af13-8134605a6f76` was minimized at 18:16:27 before completion. usernoted scheduled `chat:bd3628a4-f671-438f-af13-8134605a6f76:10540:done` at 18:16:40.980 and displayed it at 18:16:41.101. Restoring the window showed `NATIVE_MINIMIZED_REAL_OK`. Original Chat `9469979c-2d3e-4743-893e-4cc99918b6cd`, minimized before completion under the same when-unfocused policy, scheduled its completion at 18:18:53.256 and displayed at 18:18:53.360; restored contents included `SOURCE_MINIMIZED_REAL_OK`. These prove the specific minimized-completion delivery scene, not the entire notification or host-policy criterion.
- Closed-target click handoff: each target tab was closed through its real Close control after restoration. Fresh AX confirmed both targets absent and another Chat selected. A manual click request is pending for the two latest notifications; preserve both running instances until that result is observed. The earlier user reply “原版已点击” concerns the preceding existing-tab scene, not this newer closed-target scene; do not reuse it as closed-target acceptance.
- A-02-AC-04 implementation continuation: added the host-owned application-update state owner and signed MyGo SDK adapter, mounted the real General settings row and conditional Sidebar action. States retain checking, available, downloading, preparing, ready, installing, retry and terminal errors; stale check results cannot regain authority after disposal. Successful check timestamps persist atomically in `app-updates.json`. Disabled UI derives from the real build's production/feed/key configuration rather than a static placeholder.
- The SDK preparation patch separates signature verification/extraction from installation. The host's OnWillQuit barrier follows window draft flush, stops subscriptions and the business Runtime, then commits the prepared update before requesting quit/relaunch. Busy cancellation and draft-save failure retain the downloaded update and clear install intent. This production lifecycle wiring is implemented but has not yet been live-tested; formal native feed/public key/release artifacts are not configured, and no Electron release feed is reused.
- TEST-ONLY: relevant Go app/platform/host and SDK tests passed; targeted update race checks and host vet passed. The SDK signed-archive preparation scenario confirms download/preparation, cancellation and invalid signatures leave the installed application unchanged. The app-owner scenario verifies canceled close cannot install and late checks cannot publish/persist after disposal. Further successful commit and production quit/relaunch validation remain necessary.
- SDK compatibility: CGO-disabled Windows amd64 and Linux amd64 desktop cross-builds passed before the final Sidebar drawing addition; JS/wasm SDK build passed. Release-size comparison for unchanged hello and counter-native examples is byte-identical before/after the SDK patch: 9,681,090 and 9,714,434 bytes respectively. These checks do not prove target-device behavior or whole-product parity.

- Update follow-up checks: successful owner commit now writes the prepared application only after the host explicitly invokes CommitInstall; repeated commit does not overwrite later installed state. Disposing the owner cancels any in-flight commit before awaiting its file ownership. Targeted and full app/platform/host race checks passed, workspace typecheck passed, and latest Windows/Linux desktop cross-builds passed including the new Sidebar drawing. Formal signed Native feed and live production quit/relaunch remain NOT-RUN; no AC checkbox was changed.
- The SDK notification and update patches were originally tracked in Hearth and are now maintained in the [MyGo fork](#native-go-modules). Development launcher now injects the actual package version and stable native identifier on platforms without Info.plist; no production updater feed, private key or release is silently created.

- A-02-AC-04 NATIVE-ONLY real installation scenario: the opt-in manual launcher built two complete production-configured native bundles with an ephemeral in-memory Ed25519 key and a loopback-only feed, separately identified as `dev.hearth.native.update-validation`. Data: `/var/folders/vw/r_lcy16j3xlbzhvwhtt81_4r0000gn/T/hearth-update-parity-ljD593`. The first actual check returned HTTP 503; General displayed the real error. Clicking Check recovered to Download Hearth 0.2.1. The first archive transfer returned 503; Retry download recovered, with actual progress observed at 1% and 93%, then Ready. Leaving Settings retained the Sidebar Restart update action.
- Preparation left the installed bundle at 0.2.0, SHA-256 `2be6808a6d2f0adf37d022ed0dc847878ebc57614641501c7efad28c6b2cf61e`. Through the real Add project → Open as folder → New Chat entry, typed unsent draft `UNSENT_NATIVE_UPDATE_DRAFT_20261110` and clicked Sidebar Restart update. The old process exited; without using CUA getApp to launch a replacement, process inventory and OS app inventory confirmed automatic relaunch. The installed bundle became 0.2.1, SHA-256 `a8934130097a3a1f7585e06c97a88fdfcab32e68cbea211f20a799fe1726b37f`, exactly matching the signed next build. Fresh UI restored the same Workspace/Chat and full unsent draft; General showed Current version 0.2.1 and Up to date. `app-updates.json` retained the successful check timestamp.
- The update sandbox was quit normally after verification; process lookup confirmed its host and Runtime exited. Main notification-validation Native and Hearth Dev instances were preserved for the pending manual closed-target notification clicks. This proves the actual native download/install/relaunch/recovery path against a disposable local release. It does not prove Electron UI parity across sizes/languages/motion, formal published Native release/notarization, other platforms, or every editor/Terminal dirty-content shutdown path; A-02-AC-04 remains unchecked. The manual script never writes a private signing key, publishes an artifact or bundles Node.js into the application.

- A-02-AC-05/A-20 Windows continuation: Electron's installed declarations include Windows speed-limit events, so the former constant-100 fallback was incomplete. Added an independent `CallNtPowerInformation` observer using the original underlying [Windows sampling rules](https://raw.githubusercontent.com/chromium/chromium/150.0.7871.224/base/power_monitor/speed_limit_observer_win.cc) and the documented [power information levels](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/wdm/ne-wdm-power_information_level): processor/system-idle counters, noise suppression, sustained averaging and change-only publication. It does not substitute AC/battery state. Windows amd64 and arm64 desktop cross-builds passed; physical Windows throttling, recovery and shutdown remain NOT-RUN. This supersedes the preceding checkpoint's missing Windows observer implementation, not its missing target-device acceptance.
- Update recovery storage was checked read-only after normal sandbox exit: the same Thread `705ef167-c0b3-4e07-b057-742ff7f1bccc` retained the full unsent draft at revision 1; `chat_messages` and `chat_composer_submissions` each contained zero rows. No Provider request was sent in this installation scenario. The sandbox server exited normally and no sandbox host/Runtime/server process remained.
- Current external blocker: the next CUA inventory reported `The Mac is locked and automatic unlock could not unlock it`. Original/Native visual comparison and the pending manual closed-target notification clicks require the visible unlocked desktop; no screenshot or click acceptance is inferred from this error. Requested unlock/result through the existing asynchronous handoff. The running main reference instances were preserved, and no further UI actions were attempted while locked. Screen-color sampling stays deferred by the user.

- A-05-AC-03 closed-target continuation: user confirmed both completion notifications clicked after unlocking. Before any navigation, fresh original AX showed the restored `通知送达检查文案生成要求` tab selected, both preceding tabs deselected, and `SOURCE_MINIMIZED_REAL_OK` visible. Fresh Native AX showed the restored `Without tools or file changes, write 20 short numbered lines about desktop notif` tab selected, all three preceding tabs deselected, and `NATIVE_MINIMIZED_REAL_OK` visible. Both were absent before handoff, so this is the actual closed-tab restoration scene, not reuse of the existing-tab click. This scene passes on both apps; removed/archived targets, restart and cross-Workspace cases remain outside this evidence. Desktop accessibility is available again; the prior lock blocker is cleared.


<a id="project-clone-create-2026-11-10"></a>
## 2026-11-10 — 添加项目：本地 Git URL 和创建项目

用户指定范围 P-03／P-04，AC 冻结在 native-todo.md；A 部分保留原缺口。原入口 add-project-palette.tsx → app-store.activateAddedProject → contracts/workspace.ts → worktree-manager.ts。已在隔离 Hearth Dev 中打开两个真实表单，观察默认父目录 ~/hearth、自动焦点、位置浏览、Enter／Backspace／Esc 提示及空值禁用提交。原版克隆失败内联并保留输入；新建后端失败 toast 并关闭；创建必须先验证双 Git 身份，再 init 和空初始提交。以下补充本次对应证据，未覆盖的维度继续保持未通过。


### 实现与验收，2026-11-11

- 生产链：`cmd/hearth/project_add.go` → `runtimeclient/projects.go` → `hearth-runtime` 的 `project.clone`／`project.create` → `ProjectAdder.Clone/Create` → SQLite；成功经 `ProjectActivation.ActivateProject` 读取权威列表、选择 `isMainWorktree` 并保存 ApplicationSession。没有 Node.js 功能进程或组件演示替代业务入口。
- 验证构建：当前 `native` 工作树未提交改动，基础 HEAD `994c4026`；`.native/desktop/Hearth Native.app`，同源构建的 Go Runtime，macOS arm64。原应用使用当前工作树源码和 opt-in viewport hook。Native 数据 `/tmp/hearth-project-native-20261110`，原版数据 `/tmp/hearth-project-source-20261110`；日常预览 `/tmp/hearth-native-chat-20261108` 保留。
- 实机环境：两端先用简体中文、浅色、UI／code 14px，1100×780 和840×620；随后两端通过真实设置切 English／Dark，840×620。临时 CUA 截图仅在会话中观察，没有捏造保存路径。修正 Command 内层4px padding、标题说明行高、预览圆角与行高、busy 焦点、系统目录选择器本地化声明。主机选择器仍沿用既有本机禁用入口；SSH 选择属于 P-10，不算本次两条本地来源已完成。

| AC | 证据结果 | 步骤、预期和实际 |
| --- | --- | --- |
| P-03-AC-01 | 部分 PARITY-PASS，整体未通过 | 两端来源搜索 Git＋Enter 进入克隆，默认父目录均 ~/hearth；首个输入自动焦点。浏览取消保留输入；系统“前往文件夹”选择隔离父目录后仍停在原表单。两端 Back → 再选 Git 均保留 URL／位置、清空错误；Escape 空闲关闭，再打开清空表单。Native 输入中 Backspace 编辑，Tab 到按钮后 Backspace 返回，与原版表单外返回已实测。**差异**：原版表单输入框 Return 未触发提交（鼠标点击可提交），Native 当前按表单语义触发提交；已向用户请求选择，未用源码中的 footer 提示冒充实际键盘对齐。 |
| P-03-AC-02 | PARITY-PASS | 两端 not-a-url 显示同一语义错误；英文下 relative 父路径显示 `Enter an absolute parent path or a path starting with ~/.`。两端不存在的 file:// 仓库实际失败后保留 URL／父路径，修正为真实仓库可重试成功。两端真实 HTTP Git 克隆时显示 preparing 0%、禁用输入／返回／浏览／提交，并用 Escape 核实弹窗保留。Native 首次 HTTP 实测受 GUI 继承代理影响而120秒超时，界面随后恢复且未注册项目；隔离验证包仅为 localhost 临时 NO_PROXY 后真实 HTTP 克隆成功，不修改产品或用户代理。操作 ID 在生产事件封套中保留，UI 订阅匹配本次 operationId，迟到事件不更新已关闭／下一次打开。 |
| P-03-AC-03 | PARITY-PASS | 原版 HTTP 克隆和 Native file://／HTTP 克隆成功，弹窗关闭，侧栏新增项目及主 Workspace，真实标签栏出现并选中对应 Workspace。两端重启保留已添加项目及选中 Workspace；生产 RPC／激活／关闭再重启集成检查再次证明相同所有权。三份 checkout 的 HEAD 均为 `7893f28acd739f7068ed9a49508bafe6a36eccd9`。Native 失败的 HTTP 目标未进入 projects 表；没有虚构文件或 Chat 标签。 |
| P-03-AC-04 | 部分 PARITY-PASS，整体未通过 | 两端中文浅色和英文深色的真实表单、错误、空值、禁用／进度，1100×780／840×620 下对照；小窗口内容和 footer 可见。现有共享 Dialog／Button／Progress 保留原 motion 和系统 ReduceMotion 路径，但尚无本次连续进出／中断动画证据；临时修改 macOS Reduce Motion 的授权已询问，未获答前不修改系统偏好。不得以截图证明动画通过。其他平台构建／实机不包含在本次 macOS 证据中。 |
| P-04-AC-01 | 部分 PARITY-PASS，整体未通过 | 两端创建入口、名称／位置、~/hearth 默认、浏览、取消、预览、空值禁用、输入焦点及 Escape 已操作。原版与 Native 的 `../invalid` 显示相同安全名称错误并留在表单。Enter 差异同 P-03-AC-01，等待用户决定。 |
| P-04-AC-02 | PARITY-PASS | 对照原 WorktreeManager.createProject：Git 可用性 → author／committer 双身份 → 父目录 → 受保护空目标 → init → 空初始 commit → 注册。保留的领域场景用真实 Git 验证两种缺失身份均不创建父目录；成功主 Workspace／唯一初始 commit；失败不覆盖标记文件、不得多注册项目。两端实际创建 parity-created 和 slow-created，四个仓库均恰有一条 `Initial commit`；两端 protected-project/keep.txt 均仍是 user-owned。原有 overlap 检查在 canonical target 上继续生效。 |
| P-04-AC-03 | PARITY-PASS | 两端 protected-project 非空目标失败后同为“项目创建失败”及安全错误 toast，并关闭弹窗，旧 Workspace 保持。普通无效名称仅内联留表单。两端用隔离 Git 配置及真实3秒 pre-commit hook 实测：创建中输入／浏览／返回／提交禁用，footer“正在创建项目…／请稍候”，Escape 不关闭；提交后弹窗关闭、项目加入及主 Workspace 激活。未修改用户 Git 配置；验证配置仅通过被测进程环境注入，后续预览包恢复正常环境。 |
| P-04-AC-04 | 部分 PARITY-PASS，整体未通过 | 创建表单复用相同 native 表单组件，对照中文浅色两种尺寸和英文目录／标签切换；完整连续动画和 reduced motion 矩阵仍与 P-03-AC-04 一起待验收。 |

### 自动检查与实际修复

- TEST-ONLY：`go test ./...` 通过；`go test -race ./internal/runtime ./apps/desktop-native/internal/app ./apps/desktop-native/internal/runtimeclient ./apps/desktop-native/cmd/hearth` 通过；`bun run typecheck` 全 workspace 通过；macOS 生产 app／Runtime／Relay 构建及 codesign verify 通过。
- TEST-ONLY：`HEARTH_RUN_NATIVE_RUNTIME_TESTS=1 go test ./apps/desktop-native/internal/runtimeclient -run TestNativeRuntimeProjectCreationCloneAndActivation -count=1` 通过。直接构建并启动生产 Runtime，真实创建及克隆、校验 operationId 封套／completion、激活主 Workspace、拒绝不安全名称并重启恢复，不用 fixture dispatcher。
- TEST-ONLY：真实 Git 缺失双身份、非空目录保护、提交后注册、取消 HTTP 传输不得遗留连接／注册项目的领域测试通过。HTTP 超时实测暴露旧实现仅终止父 Git，已补 darwin／linux 独立进程组的 SIGTERM／有界 SIGKILL；其他平台沿用 CommandContext，进程树生命周期仍需目标平台验证，不冒充跨平台通过。
- FAIL → 修复／重验：新加的 Input key 初次放在控件构造后，MyGo 在键盘进入表单时 panic；改为 Context.Key 在构造前设置。重新搜索 Git → Return 进入真实表单、切换来源及输入／返回已通过，最终完整 Go 检查及 app 构建使用修正版。没有隐藏这次失败或将最早构建当成最终证据。
- 下一步仅处理当前剩余条件：用户决定 Enter 是否复制原版行为、授权或明确暂缓 reduced motion；获得授权后完成该维度及连续动画观察。上述业务 AC 通过不连带勾选父项；未实施的 SSH Host 选择、Terminal、Browser 等维持原编号状态。

- 最终只读持久化核对：原版 ApplicationSession 指向 source/slow-created，Native 指向 native/slow-created，均为 currentView=workspace，各自 Workspace ID 与创建的主 Workspace 一致。隔离 HTTP 服务器和两端验收实例已正常退出；正常预览构建移除临时 NO_PROXY、Git 配置及测试菜单，恢复用户预览数据根。
- 当前未通过项的停止边界：Enter 对齐方案等待用户明确选择；reduced motion 等待临时系统偏好授权，未擅改系统。当前 CUA API 仅提供动作／状态／静态截图，没有录屏接口，100ms 进出动画未取得连续画面，不能据静态端帧勾选 AC-04；恢复时须补连续观察证据，不把这一限制改写为已通过。其余本次请求的业务实现和可运行验证已经完成。


### 用户确认及动画验收续接，2026-11-11

用户明确同意 Native 保留 Enter 提交，此差异属于获批行为，不修改 Electron 原版。用户允许临时开启 macOS Reduce Motion，完成后恢复；已在系统设置 → 无障碍 → 动态效果观察到“减弱动态效果”初始 off，其余开关不动。正在使用同一隔离数据恢复两端验收。


### 本次续接结果与恢复，2026-11-11

- **P-03-AC-01／P-04-AC-01：PARITY-PASS（含用户批准差异）**。用户选择“Native 保留 Enter 提交”。保留生产代码中已有的 Enter 提交，未修改 Electron 原版；该批准解除先前两条 AC 因 Enter 差异而未通过的状态，其他已通过的布局／输入／返回／浏览／取消／重开证据继续有效。
- **P-03-AC-04／P-04-AC-04 的 reduced motion 场景已补两端实机证据，完整 AC 仍未通过**。系统设置 → 无障碍 → 动态效果，实际观察 `AX_REDUCE_MOTION` off → on；同一隔离数据、English／Dark、14px 两端进入添加项目、切换创建及克隆表单。Native 通过 Enter 实际创建 native/reduced-created，原版通过按钮创建 source/reduced-created，均关闭弹窗并激活主 Workspace。两端随后真实 file:// 克隆至 reduced-native／reduced-source，成功关闭并激活。只读 Git 核对两条创建各恰有一条提交，两个 checkout 的 HEAD 同为 `7893f28acd739f7068ed9a49508bafe6a36eccd9`；SQLite 分别选中相应 reduced checkout 的项目及 Workspace，没有只以静态表单代替业务验收。
- 恢复系统设置：完成上述场景后实际操作 `AX_REDUCE_MOTION` on → off，并在重新绑定系统设置后再次看到 off；“自动播放动图”仍 on，“首选非闪动光标”仍 off，车辆动态提示仍 off。返回原先“通用”页面，保留用户原本已运行的系统设置应用。
- 焦点复核：早先 Native 表单截图未见焦点环，重新将窗口置于前台后实际看到与原版相同的输入焦点环；未据背景／旧帧猜测或修改 Input 实现。Native 一度仍显示 preparing 0%，只读 SQLite 已存在并选中新 clone；把测试窗口移到可见外接显示器后，AX 和截图均显示弹窗关闭、真实项目侧栏及对应标题。未将旧帧判为新的克隆业务失败。
- 普通 motion：恢复 off 后，连续三次 Native 截图得到“未打开 → 半透明且略缩小 → 完整显示”的真实画面；关闭时得到完整弹窗及关闭后的画面。截图回调完成时间分别约138／700／797ms（打开）和144／782／872ms（关闭），这些是采集完成时间，**不等于动画持续时间**。该证据只补 Native 打开过程，不能替代原版的中间帧、退出和中断完整比较。
- 原版普通打开／关闭的连续截图均在动画结束后才返回，未取得中间帧。系统 Screenshot 录屏入口启动返回 RBS／POSIX 162，完整路径重试超时；QuickTime 新建录屏也没有产生可读取视频。后续原版 getAXState 返回 ScreenCaptureKit `-3811`。已尝试原版正常退出及重置 CUA，未冒称获得完整录像。此次没有创建可引用的录屏文件；CUA 临时截图只保留会话观察，不捏造磁盘路径。
- 当前仍缺的条件：P-03-AC-04／P-04-AC-04 的原版／Native 进出、动画中断的完整连续对照。系统偏好授权已经解决，**不再以等待用户授权为理由**；恢复录屏／捕获环境后，从该具体场景继续，不重做已通过的业务流程。其余实现不因捕获故障删除或简化。
- 收尾：原版参考实例正常退出；QuickTime 通过应用菜单退出，CUA 清单确认不再运行；Native 隔离验收实例退出，重新构建正常预览包，恢复 `/tmp/hearth-native-chat-20261108`。未改动用户 Git 配置、系统代理或屏幕录制权限。本次只补实机验收和文档，未新增产品代码；此前 Go／race／typecheck 结果没有冒充本次重新运行。


<a id="native-window-header-2026-11-11"></a>
## 2026-11-11 — 工作台及设置页顶部窗口交互修复

用户指定修复主内容顶部及设置页的拖动／双击。原版 workspace-tab-layout.tsx 的 MorphingTabs 为 window-drag-region，tab／close／content 为 window-no-drag；settings-page.tsx、settings-sidebar.tsx 的顶部 spacer 均为 h-13 shrink-0。Native 原标签栏未设置 DragWindow，8px 顶部 inset 无拖动目标，设置 spacer 未固定 shrink。修复沿 MyGo DragWindow 调用平台 startDrag／titleBarDoubleClicked；交互子控件先于祖先处理，正文未设为窗口拖动区。验收前不勾选整个 S-01／A-01。


### 实机结果与检查

- 本轮只修 S-01／A-01 的窗口标题区域，未勾选整个工作台或设置模块。沿用此前用户数据隔离：原版 /tmp/hearth-project-source-20261110，Native /tmp/hearth-project-native-20261110；最后恢复用户预览 /tmp/hearth-native-chat-20261108。
- 原版实际工作台：点击主内容顶部空白处双击，窗口截图从1680×1240变为3456×2006；与原源码 window-drag-region 的系统缩放行为一致。原版设置页面已实际打开，header spacer 源码为52px shrink-0；后续原版捕获 -3811，未把未完成的设置页坐标操作冒称通过。
- Native 工作台顶部空白处双击：2200×1560 →3456×2006。设置页顶部双击恢复至2200×1560；长内容 Appearance 页面在顶部拖动执行成功，双击2200×1560 →5120×2820，再在上沿留白双击恢复2200×1560。尺寸是实际截图像素，不是 DIP，显示器不同所以最大尺寸不同。极顶边4px采样仍落在系统边框，未触发缩放；14px上沿采样已成功恢复。没有手动模拟 zoom 回调代替真实双击。
- 第一次坐标拖动连续出现 noWindowsAvailable；重新 Raise／更新状态后仍失败。通过 Window → Move to U27P2G6B 将 Native 验证窗口移到可见显示器后，工作台及设置页顶部 drag 调用实际完成，不再返回错误。工具窗口截图不包含全局窗口坐标，所以该记录不声称额外测得精确移动像素。
- 交互隔离：折叠 Sidebar 后创建按钮可打开 New Chat 菜单，并成功创建真实空 Chat；双击 New Chat 标签前后截图同为2200×1560，没有错误触发窗口缩放；关闭按钮正确关闭标签。未发送 Provider 请求。展开 Sidebar、进入 Appearance 和打开 Mode 菜单均正常。
- 折叠 Sidebar 的系统控件避让补齐原 macTitlebarStartContentClass：非全屏112 DIP、全屏40 DIP；实看折叠状态中系统窗口按钮／Sidebar toggle 在左，Chat 标签及创建按钮在后。全屏分支保留源规则，未实测进入全屏。
- 检查：go test ./apps/desktop-native/internal/ui ./apps/desktop-native/cmd/hearth ./apps/desktop-native/internal/app 通过，补避让后重新运行通过；bun run typecheck 全 workspace 通过；真实 macOS app／Runtime／Relay 构建及签名通过。未新增样式／结构／常量测试，未把这些检查当作所有功能对齐验收。

- 无项目场景：用独立 /tmp/hearth-window-chrome-empty-20261111 启动真实应用，确认“暂无项目／添加一个项目，开始构建”。移到可见显示器后，主内容顶部双击截图2200×1560 →5120×2820；顶部拖动调用完成，再次双击恢复，随后正常退出。并非只修有 Workspace 的标签栏。
- 本次指定缺陷的实现和可操作实机验证完成；原版后半段截图捕获故障的边界如上保留。正常用户预览构建恢复原数据根，不保留测试菜单，不改变 macOS 的双击偏好；MyGo 平台入口沿用 AppleActionOnDoubleClick，支持系统的 Zoom／Minimize／None。


<a id="native-sidebar-live-width-2026-11-11"></a>
## 2026-11-11 — Sidebar 宽度随动及拖动入口核查

范围：用户指出 Sidebar 拖动时内容宽度滞后，并要求排查其他宽度拖动。原版 sidebar-resize-handle.tsx 在 pointermove 时更新共享 CSS 宽度并临时禁用 transition，结束后才提交偏好；Native Workbench 外层用 dragWidth、内部仍读 Layout.Width，且拖动时未同步 AnimateTo 通道。修复让实时布局、副栏约束和内容共用本次 Resolve，拖动用 Jump 同步动画状态，开始拖动以当前可见宽度而非最终动画目标为起点。折叠时保留按当前窗口约束解析的展开宽度，避免用 closed 的零 MaxSidebar 将内部挤到208。未改变已保存偏好直到手势结束，不重建 Sidebar 所有者。

全 Native 源码排查：实际面板宽度 Dragged 入口只有 Workbench.shellResize；另外两个 Dragged 在设置取色平面／色相，不调整面板宽度。MorphingTabs 的 tab 重排改变顺序／位置，不是面板宽度；slider/range 调整值，不复制这套宽度状态。右侧工具栏、工作区分栏、Terminal 分屏的宽度拖动尚无 Native 生产接线，继续保留 S／T 原 TODO 缺口，不以“搜索无结果”表示这些功能已完成。Workbench 的 Tools 约束现在也基于预览 Sidebar 宽度重新解析，避免未来接入消费者读到旧 MaxTools。

### 本次验证及边界

- 保留源指针原点语义：累计未裁剪的dx，Resolve及最终提交再裁剪；避免指针越过最小／最大宽度后反向移动时提前离开边界。无新增结构／样式／常量断言测试。
- 使用隔离数据启动原版实际工作台，在840×620窗口真实拖动256→360 DIP；搜索快捷键、项目右侧动作及Workspace内容同步移到新边界。Native以1100×780窗口真实拖动256→400→208→350 DIP，截图中搜索快捷键、添加按钮、Workspace折叠按钮及卡片右边界随动，松手后保持新宽度。此处记录真实手势及截图采样，不将离散截图称为完整逐帧动画证明。
- Native折叠／展开保留350；焦点在分隔条时Right调整至358，正常退出重启后截图边界716物理像素（2倍缩放），与持久化358 DIP一致。后续真实缩窄358→208，Home／Right结果216 DIP，六次总Right步进最终恢复隔离数据原256；确认shell.json已恢复。原用户预览数据宽度208未修改。
- 最窄208 DIP暴露项目名换行，原版workspace-sidebar.tsx的项目名使用min-w-0 flex-1 truncate。Native项目名补MinWidth(0).SingleLine，复验parity-created／reduced-created显示单行省略，尾部动作仍保留空间；没有缩小字号。
- 相关Go ui／app／cmd测试通过，新增单行修复后再次通过；既有TestShellPreferencesPreserveExplicitChoicesAcrossWindowChanges覆盖窗口约束不覆盖显式宽度、折叠和持久化。bun run typecheck全workspace通过；真实macOS app／Runtime／Relay构建与签名通过。本次没有新增并发代码，未额外重跑race或平台打包矩阵。
- 本次指定缺陷完成，整个S-03仍不勾选。临时窗口约束的持久化有领域测试证明，未声称已实测尚未接入右侧工具栏的组合窗口约束。结束时关闭本次原版参考和隔离Native，恢复原用户预览数据根的正常Native构建。


<a id="native-file-explorer-2026-11-11"></a>
## 2026-11-11 — File Explorer migration

User scope: implement the actual File Explorer from apps/desktop, including virtual rows, directory expansion/collapse and original file icons. Preserve all source UI, interactions and business rules. No goal mode. Old Native preview was closed; subsequent windows use isolated validation data.

Frozen source-derived acceptance criteria (unchecked until verified):
- [ ] FE-AC-01 — Files toolbar entry opens/closes the real Workspace tools panel; root toolbar, tool tab, sizing, theme, typography and window resizing match the source. Workspace switches retain their own state.
- [ ] FE-AC-02 — Lazy directory reads, directories-first numeric ordering, 32 DIP rows / 16 DIP indent, bounded mounted rows, long-name horizontal scroll, fast scrolling and inline input ownership match the source.
- [ ] FE-AC-03 — Click and keyboard expansion/collapse, remembered descendants, parent/child focus, Expand All bounded to six readers, high-cost exclusions, cancellation, reveal and Collapse All match the source; stale reads cannot reopen collapsed paths or cross Workspace ownership.
- [ ] FE-AC-04 — All 119 original SVG resources, exact-name/prefix/longest-extension fallback, theme palettes, open/closed folder icons, ignored presentation and Git decorations match the source. Dotfile/ignored visibility persists independently per Workspace.
- [ ] FE-AC-05 — Inline new file/folder and rename preserve Enter/Escape/blur/error/pending behavior; duplicates never overwrite; successful mutations reconcile directory caches, selection and file tabs.
- [ ] FE-AC-06 — Root/entry context menus, copy/paste, relative/absolute path, system reveal, external applications, download and trash confirmation execute actual host-owned actions; symlinks retain source restrictions. Failed or canceled operations preserve user data.
- [ ] FE-AC-07 — Watcher refresh, external create/change/delete/rename, explicit refresh and Workspace lifecycle reconcile loaded directories without losing inline edits or dirty file drafts. File clicks open/reuse real tabs and file identities update after rename/trash.
- [ ] FE-AC-08 — Two-app isolated end-to-end validation covers normal/failure/cancel/retry/restoration, keyboard, long paths, large directories, two themes and multiple window widths; hover/menu/motion are actually observed. Relevant Go tests/race/build and workspace typecheck pass; unrun platform proof stays explicit.

Source entrances: features/files/file-explorer.tsx, file-explorer-tree-model.ts, directory-loader.ts, expansion.ts, visibility.ts, session-state.ts, watch-reconcile.ts, git-decoration.ts; components/file-type-icon.tsx and virtual-tree/. Runtime owner: packages/runtime/src/file-manager.ts. Native uses Go runtime, never filesystem calls inside row rendering.


Implementation evidence (not acceptance):
- Closed the prior normal Native preview and confirmed it absent from the app inventory. Reference Electron uses /tmp/hearth-project-source-20261110; Native uses /tmp/hearth-project-native-20261110. Both active fixture roots are the respective reduced-source/reduced-native parity-origin directories. Created explorer-fixture with matching nested folders, representative language filenames and 2,000 TypeScript files in many/; normal user profile remains untouched.
- Actually opened the source Files toggle, observed tools/tab/root-toolbar layout, created explorer-check through the source inline New Folder/Enter flow, inspected its complete right-click menu, and expanded explorer-fixture. Source uses a neutral hover/focus surface; native List's default orange accent was a regression, also reported by the user. Scoped default selection paint is being removed in favor of the source state-hover/state-selected surfaces; this is not an accepted whole FE criterion yet.
- Native now dispatches real Workspace-scoped directory/creation/rename/copy/read/target operations to Go Runtime. os.Root contains IO across symlink replacements; exclusive creation and descriptor-relative no-replace rename refuse duplicates. The retained SQLite suite TestExplorerFileOperationsPreserveWorkspaceOwnershipAndExistingData passed, proving traversal/symlink escape rejection, duplicate non-overwrite, nested-link copy identity and stale-draft conflict protection.
- Source icons are generated at build time from the authoritative filename/prefix/extension and theme tables; all 119 SVGs are embedded and parsed once. No Node runtime is added. Native actually expanded explorer-fixture and created native-explorer-check via inline input/Enter; on-disk existence was checked. Source/native full visual parity is not yet accepted.
- Real launch exposed two wiring defects and a construction error: files vs file-explorer identity, unbundled Files02Icon instead of source Files01Icon, and Key after List initialization. Corrected using core.OpenWorkspaceSidebarTool, the source icon and Context.Key before List. Temporary panic logging was removed after identifying the last issue. These failures must not be described as environment blockers.
- File opening is being wired to MyGo ui/editor from the same pinned SDK (previously not vendored), retaining buffers and undo owners; a plain TextArea is not the intended editor implementation. Full F-04/F-05/F-09 parity is not implied by this dependency work.

2026-11-11 File Explorer follow-up evidence (working tree; no whole FE AC accepted):
- FE-AC-02/04, NATIVE-ONLY plus source comparison: the reported orange directory fill came from MyGo List's default accent selection. The file tree now scopes native selection/hover paint to transparent and renders source `state-hover` for pointer/focus and `state-selected` while the entry menu is open. Actually clicked `nested` in both running applications: grey focus surfaces, unchanged Git/name colours; opened Native's right-click menu and observed its neutral active row. The later indentation correction was rebuilt and actually rechecked: the active file row begins after its nesting inset instead of painting the ancestor whitespace. Restart restored the real file tab and automatically revealed its validated parent chain. Colour transitions use source timing, with reduced-motion handling. No other list or application's accent was changed.
- FE-AC-03, NATIVE-ONLY: MyGo assistive Expand on explorer-fixture now actually exposes its children; directory primary click expands nested and exposes child.go. A retained row accessor plus explicit expansion-request consumption replaces duplicate nested accessibility rows. Manual keyboard/full cancellation/reveal still need the latest-build run.
- FE-AC-05/06/07, local normal-flow comparison: both applications actually created explorer-fixture/nested/parity-created.go through the row menu and Enter, opened a real file tab, edited/saved text, copied the file and pasted into nested. Both produced parity-created copy.go with success feedback. Native disk content was read back as `package parity\n\nconst Verified = true\n`. Both then renamed the original file to parity-renamed.go; the tab title/path followed. Source's first two rename attempts exposed an automation focus race; after observing the input and setting its value explicitly, the final name matched. These are normal-flow observations, not failure/pending/lifecycle acceptance.
- Implementation corrections after those observations: serialized immutable Workspace snapshots and coalesced drafts prevent a late acknowledgement from replacing a newer editor draft; undo-to-saved content clears dirty state. Added file close/application close save/discard/cancel handling that retains Runtime through session writes and checks inactive Workspace sessions. These lifecycle changes have not yet been accepted through both applications. Downloads now use a sibling temporary file, sync and final rename; errors never truncate the chosen destination.
- Source audit corrections: all high-cost directory names are protected; visibility-policy changes cancel old recursive expansion; refresh traverses validated parents first with six readers; active-file reveal uses the shared revisioned loader. External application discovery was repeatedly retriggered by the hidden settings surface; it now refreshes on actual settings opening or first File Explorer use, not on every hidden render.
- TEST-ONLY: retained Workspace/data-ownership tests and loader tests passed under `-race` before the latest conditional-write additions; they prove superseded reads follow the newest result, subtree removal prevents resurrection, and one canceled waiter does not cancel another consumer's shared read. Workspace `bun run typecheck` passed. Latest Runtime/native build and race rerun are pending; no Linux/Windows live proof is claimed.

- FE-AC-05/07 local close-flow comparison: both source and Native actually edited parity-renamed.go, attempted Close, canceled, then repeated Close → Save. Both retained the tab on Cancel and removed it after successful Save; Native disk content was read back. Application quit/discard/inactive-Workspace failure paths remain unaccepted.
- FE-AC-02 NATIVE-ONLY and source comparison: expanded many/ with 2,000 files, scrolled ten pages and used End. Native exposed a bounded set of viewport rows and selected the last root README; source did the same using its pooled rows. This exposed x/text Numeric collation placing file-0.ts last; a bounded read-only Runtime probe confirmed all 2,000 entries remained present. Corrected natural digit comparison now reports file-0.ts, file-1.ts, file-2.ts, file-3.ts first. This sorting correction still needs the next visible Native build.
- FE-AC-06 implementation plus TEST-ONLY: downloads now use source-named files.preview.open/read/close methods, 1 MiB chunks, an owner and immutable version, and a retained Runtime descriptor. Another owner is refused; replacing the file invalidates a later read. Registry resources are released on owner/Workspace/application close. The source browser-compatible ignore@7.0.6 matcher is embedded unmodified with its license and runs in the already linked pure-Go Goja interpreter, without Node or host bindings; a temporary source-generated corpus covering 41 path/rule cases passed and was removed from the retained suite. This supersedes the earlier handwritten matcher and Git check-ignore approximation. Windows/Linux builds passed before these latest Runtime additions and must be refreshed.
- FE-AC-02/04, current macOS build: reopened the isolated Native profile, confirmed automatic reveal of file-205.ts, collapsed the tree, and expanded many/. Visible rows started at file-0.ts and continued numerically. Clicked nested and observed the neutral inset focus fill. The More menu exposed right-side checkmarks and the detected VS Code action.
- FE-AC-05, two-app local comparison: created a file under nested using the existing child.go name. Both refused the duplicate and kept the input focused with the original value. Changing it to zz-retry-created.go and pressing Enter succeeded and opened a real editor tab in both.
- FE-AC-06, two-app local cancellation and NATIVE-ONLY save: both opened the system Save panel for child.go and canceled successfully. Repeated in Native with an isolated destination and compared the downloaded file byte-for-byte to the original. SSH, overwrite, reveal, and trash remain separate acceptance paths.
- FE-AC-07, two-app local watcher comparison: an external create, rename and delete under the expanded nested/ directory appeared automatically in both running trees without manual refresh. The Native tree subscribes to typed Runtime events; the SSH relay routes files/watch requests to the owning host. An in-process relay test verifies resource ownership and refusal to fall back locally; live SSH is unverified.
- FE-AC-07, NATIVE-ONLY draft verification: edited file-205.ts, switched Workspaces and returned. SQLite contained the dirty draft for the original Workspace while the disk file remained unchanged. Cancel kept the editor and draft; Discard closed the tab and removed it from the persisted session. The narrow Runtime draft update protects ownership and revision across metadata writes. Rename/trash now queue reconciliation against the owning Workspace's latest session and wait for any affected save; inactive-Workspace mutation and application-close variants still need live verification.
- FE-AC-02/03/04, two-app macOS comparison: at 1100×780, both light and dark themes showed neutral inset directory focus. Both expanded 2,000 files starting at file-0.ts. In both, F2 on file-0.ts kept the same value and keyboard focus after scrolling ten pages; Escape canceled without renaming. Expand All opened ordinary/deeper while leaving node_modules closed, and click-collapse followed by Right restored remembered descendants. Native's horizontal thumb exposed the long filename's end, including after dragging the Files divider; Electron's horizontal gesture was not reproduced by the automation tool.
- FE-AC-04/06/07, two-app local comparison: toggling Git ignored files hid the fixture matched by .gitignore while leaving .hidden visible; toggling dotfiles hid .hidden while preserving ordinary files. Native retained both settings across restart. Trash of a disposable open file reported one dirty tab in both apps; Cancel retained the file and tab, and confirmation moved the fixture to system Trash and removed both row and tab.
- FE-AC-07, NATIVE-ONLY: entered a draft, switched to another Workspace, triggered application quit, canceled, then repeated with Save. Native exited, persisted the file to disk and cleared its saved draft in SQLite. The original Workspace reopened with the saved text after restart.
- FE-AC-08, TEST-ONLY: workspace typecheck, macOS Native development build, Linux/Windows amd64 cross-builds of the desktop and Runtime/relay, and Go race checks for Runtime, runtime client, app state and desktop command passed. The full size and motion matrix, real SSH UI and packaged Linux/Windows runtime were not verified. The isolated profile has no SSH target; live relay acceptance needs a test target. Both macOS test instances were closed.

<a id="native-file-editor-2026-11-11"></a>

### 2026-11-11 Native file editor (F-04 / F-08)

Acceptance scope: the file editor uses the existing pinned MyGo native
`ui/editor`, current Hearth settings and Workspace draft ownership. Search uses
RE2 as approved. Markdown modes share one buffer and the split mode survives
a session restart. Markdown rendering is native, including figures and
Workspace image grants. Electron is the comparison baseline for its source
and preview modes.

- **Two-app comparison, macOS:** opened equivalent isolated TSX and Markdown
  fixtures in Electron and Native. Confirmed the source preview contains table,
  task list, highlighted code, inline and block math, Mermaid, image and links.
  Compared the find/replace layout and ran the three-match replacement in both.
- **Native-only, macOS:** verified accessible find toolbar controls, RE2 capture
  groups, keyboard Replace All and one-step undo. Unsupported lookbehind showed
  an invalid-expression status and disabled navigation/replacement. Opened
  Go/TSX/Python/Rust files and observed the Settings change from Hearth light to
  Catppuccin dark affect background, syntax colors and selection in an existing
  buffer. The full live theme/font/IME/selection matrix remains unchecked.
- **Native-only, macOS:** actually dragged the Markdown splitter, switched among
  source/preview/split while retaining the draft, and restarted with the split
  mode restored. An unsaved heading appeared in the preview. Scrolling either
  pane aligned its counterpart by source block. Both formula forms and Mermaid
  labels were visible. A valid Workspace PNG rendered and the relative link
  activated the existing TSX tab. An invalid image produced an alt fallback.
  A document above 300 KiB kept its source available and disabled preview.
- **Implementation limits:** RE2 does not accept lookaround or pattern
  backreferences, and replacement uses Go capture expansion. Shiki colors map
  onto MyGo token kinds, so grammar-specific TextMate scopes can differ.
  MyGo's native Markdown layout and MathJax/Pele renderers differ from the
  original HTML/KaTeX/Mermaid renderers. Full diagram and formula compatibility,
  every theme and font combination, and live non-macOS behavior remain
  unverified. F-04 and F-08 remain partial.
- **Automated:** checked recognized source language coverage and per-family
  syntax assets, native figure generation with a retained Mermaid label,
  relevant Go race checks, macOS development build and workspace typecheck.
  Both isolated GUI instances were closed and only the test drafts discarded.
  The full shared UI suite passed without race instrumentation. With race
  instrumentation, the focused appearance and draft-ownership tests passed.
  The broader UI run was stopped after 205 seconds in the alert test. A retry
  omitting that test timed out during software rasterization in the responsive
  Sidebar test. Full shared UI race coverage is therefore unverified.

### Native File Explorer sidebar motion and toolbar icon

- **S-03 / S-08, local evidence.** Electron's `workspace-tab-layout.tsx` and
  `index.css` retain the right Sidebar in layout and transition its width with
  the 200 ms linear shell motion. The header toolbar uses 8 DIP horizontal
  padding and the shared button supplies a 16 DIP default-stroke icon.
  Native `file_explorer_shell.go` now retains the workspace content, clips the
  Explorer at the animated width, and places its 16 DIP Files icon in the
  padded toolbar. The closing Explorer cannot receive keyboard focus or input.
- In isolated Electron and Native workspaces on macOS, operated Files while
  the TSX fixture was active. Native preserved the active file across the
  toggle and kept the new width after dragging the divider and reopening. A temporary Go build overlay sampled the Native width on render:
  337 → 183 → 0 DIP on close and 0 → 183 → 337 DIP on open, both about 200 ms.
  Regular and race tests for the Native command and app packages passed. The
  Native animation uses MyGo's reduced-motion-aware channel. System reduced
  motion was not toggled in this run. S-03 and S-08 retain their prior checkboxes.

- **F-04, Native-only layout follow-up.** The file find/replace toolbar uses
  aligned field frames and a disclosure button spanning both field rows,
  following the supplied VS Code screenshot. On macOS, checked the expanded
  toolbar with the TSX fixture at full width and after narrowing the editor
  to 360 DIP. Verified collapse retained the query, and Cmd+Enter replaced
  three matches with one-step undo. Native build and command/shared UI tests
  passed. The F-04 checkbox remains unchanged.

<a id="native-file-saving-2026-11-11"></a>

### 2026-11-11 Native editor save and conflict recovery (F-05 / F-06)

- **F-05-AC-01.** Ordinary dirty files save on explicit command, after the
  configured delay, when the editor loses focus or the Workspace changes,
  and when the window loses focus, as selected in General settings.
  Save All includes inactive tabs and durable Workspace drafts. Keep
  draft and owner identity during retries and asynchronous writes.
- **F-05-AC-02.** A clean editor reloads after an external change. A dirty
  editor keeps its draft and shows conflict actions after a failed save.
  Compare shows the disk version and draft. Overwrite immediately attempts
  a conditional write, and Revert loads the latest disk version. Auto Save
  pauses for the conflicted file. The editor watches independently of File
  Explorer visibility.
- **F-05-AC-03.** A stale baseline, missing file, failed write, or failed
  persistence never loses the draft. Closing and Workspace switching must
  retain active saves. Verify local and SSH paths and concurrent edits.

Source: `file-editor.tsx`, `app-store.ts`, and renderer window blur
handler. Native: `file_autosave.go`, `file_conflict.go`, `file_content.go`
and existing Runtime conditional write and draft ownership.

- **Historical two-app comparison.** Used the isolated TSX fixtures on macOS,
  edited the buffer and then changed the file on disk. Both showed Compare,
  Reload and Keep My Edits. Both opened a disk-versus-draft comparison and
  showed the Undo action on Reload. Native Undo restored the draft. Native
  also detected a new change with the File Explorer closed and wrote the
  retained draft only after Keep My Edits followed by explicit Save.
- **Native-only.** Changed General settings and checked actual disk bytes
  for delayed save, editor focus loss, window focus loss and Workspace
  switch. Executed Save All with dirty TSX and Python tabs and confirmed
  both files reached disk. An early build tied batch progress to paint;
  the callback-driven fix wrote the fixture while the window was hidden.
  Both isolated apps exited and the modified fixture files were restored.
- Remaining evidence includes restored inactive Workspace batch save,
  missing and binary-changed file variants, permission/write failures,
  concurrent timing across close and rename, real SSH and non-macOS
  behavior. F-05 and F-06 remain partial.


- **VS Code conflict flow, Native macOS.** In an isolated profile, verified
  that a clean TSX tab picked up a disk edit, a dirty tab retained its
  draft with no prompt until Save, and Compare displayed both versions.
  Overwrite from Compare wrote the draft without a second Save. After a
  delayed Auto Save hit a conflict, restored the original disk baseline,
  edited again and checked the unchanged disk bytes after the configured
  delay. Revert then loaded a newer disk version and cleared the conflict.
  Closed the test window and restored the fixture.


<a id="native-local-terminal-2026-11-11"></a>

## 2026-11-11 — 本地 Terminal：MyGo／Ghostty 与 Runtime PTY

Electron 参考入口是 `features/terminal/terminal-tab-view.tsx`、`features/shell/workspace-shell.tsx` 和 `packages/runtime/src/terminal-manager.ts`。本批验收范围是生产工作台本地单窗格。Native 的 Runtime 按 Workspace、标签、窗格持有 PTY 和权威屏幕；桌面按标签保留原生视图，通过窄 RPC 传入键盘和网格变化，按帧应用 Ghostty 屏幕镜像。

| 编号 | 本批验收证据 |
| --- | --- |
| T-01 | macOS 开发包的生产工作台打开隔离 Git Workspace `parity-origin`，从「新建终端」运行 `pwd`、`stty size` 和 PID 检查。cwd 为该 Workspace，`ps` 确认 zsh（16224）由 Hearth Runtime（16018）直接持有。 |
| T-02 | 在终端内启动 Python curses 全屏 TUI（16307）。打开、关闭右侧 Files 工具栏改变终端宽度，网格实测 91×42 → 56×42 → 91×42。边框及顶部、居中、右下三个定位标记均正确重绘；退出 TUI 恢复原 Shell 画面和历史输出。桌面与 Runtime 均从应用包加载 Ghostty 动态库。 |
| T-06 | TUI 运行时打开同一 Workspace 的 README 标签，再切回终端；Shell PID 16224、TUI PID 16307、56×42 网格及三个定位标记均未变。退出 TUI 后重新输入命令仍得到 Shell PID 16224。 |
| T-08 | 新建标签显示 Terminal；关闭确认的 Cancel 保留标签，Stop and close 移除标签并返回原标签。退出测试应用后，通过 `ps` 确认桌面进程、Runtime 和测试 Shell 均已退出。 |

本批是 Native macOS 实机验证，未做 Electron 逐项运行对照。完整 Terminal 仍包括跨窗口与重连、分屏、原版主题和快捷键、SSH／Provider、链接及其他平台验收，模块条目继续保留未勾选。

检查结果：Native macOS 开发包构建与签名校验、相关普通 Go 测试、桌面入口和 Runtime 的 race 检查，以及 workspace typecheck 通过。共享 UI 的 race 检查在既有 MyGo headless 渲染用例中卡住或超时，未计为通过。验收窗口已关闭。


### T-08 — 本地终端关闭确认

Electron 的 `TerminalManager.closeTab` 在终止前检查 PTY；macOS/Linux 的普通本地 Shell 以 PTY 前台进程组判断活动，Windows 以 Shell 子进程判断。Native 将该检查和终止放在同一次 Runtime 请求中：空闲或已退出时直接关闭；有前台命令或无法确认活动时返回确认所需的 Shell 和目录，只有确认后才终止。确认框使用与原版相同的 Dialog 结构和文案键。

macOS 两端用隔离配置和真实 Git Workspace 对照：空闲 Shell 直接关闭；运行 `sleep` 时两端显示确认框及 `zsh` 和 Workspace 位置。Native 取消后原命令 PID 保持运行，再确认终止后命令和标签均消失；短命令自然结束、重新出现提示符后直接关闭。测试窗口已关闭，保留用户原先打开的 Native 实例。本次只验收本地单窗格关闭，T-08 保持未勾选。

### T-02 — 终端外观联动

按 Electron 的 `terminal-tab-view.tsx` 和 `terminal-theme.ts` 应用外观。终端使用当前背景、前景、光标和焦点内外选区色。Hearth 系列保留专用 ANSI 表，其余系列使用设置中的 ANSI 表。浅色模式应用原版的最低文字对比度。桌面与 Runtime 同步默认颜色，使终端程序的 OSC 颜色查询与画面一致。

macOS Native 实测在已打开的终端中切换 Hearth 深色与 Catppuccin 深色，背景从 `#262624` 变为 `#1e1e2e`。将 Catppuccin 深色背景改为 `#162837`，再切到浅色 `#eff1f5`，三次查询的 Shell PID 均为 28647，已有输出保留。前景、光标及 ANSI 红色查询也返回了各模式对应值。Native 构建、相关 Go 测试及桌面入口和 Runtime 的 race 检查通过。此记录未逐一验收所有主题或选区状态，T-02 保持未勾选。

T-02 字体补充。Native 使用 Electron 的终端专用回退顺序及 400／600 字重、1.05 行高，代码字体和字号偏好继续作用于已打开的终端。macOS 实测从默认字体和 14 号切换到 Monaco 和 20 号，中文、字形与网格重新渲染，PTY 从 39 行 96 列更新为 24 行 68 列，Shell PID 32171 与已有输出保留。Native 构建与相关 Go 测试通过。尚未逐平台比较缺少字体或字重时的实际字形。

<a id="native-terminal-core-audit"></a>

### T — Native Terminal 核心审计（2026-11-16）

原版以 `terminal-tab-view.tsx`、`terminal-shortcuts.ts`、`terminal-manager.ts`、`terminal-output-flow.ts` 和 `terminal-execution-target.ts` 为基准。Native 的生产入口为 `apps/desktop-native/cmd/hearth/terminal.go` 和 `internal/runtime/native_terminal.go`，渲染、键盘编码与镜像由实际挂载的 MyGo／Ghostty 提供。

- **T-01-AC-01 · PARITY-PASS。** macOS 签名包 Runtime 使用隔离 Workspace 和 zsh。正式 RPC 创建本地 PTY，验证 `TERM=xterm-256color`、`COLORTERM=truecolor`、`stty size` 返回 31×90、Ctrl+C 中止前台任务状态为 130、Shell 退出码 7 正常上报。Workspace cwd 沿用前述真实窗口证据。
- **T-02-AC-01 · PARITY-PASS。** 前述实机验证覆盖 ANSI、全屏 TUI、光标、配色、字体、resize 和保持原 PID。Ghostty 提供屏幕和绘制，无需迁移 xterm 渲染／适配。**回看 · FAIL。** 固定 90×31，一次输出 5,200 行编号短行。原版视图配置 `scrollback: 5_000`，Native 当前为 2 MiB；活跃镜像收到 2,578 个不同编号，重附着镜像在末尾 5,000 行中少 2,422 行。需要先修复容量和输出留存，再验收选区、滚动与大量输出。
- **T-06-AC-01 · PARITY-PASS。** 沿用真实窗口切标签、隐藏侧栏和切 Workspace 保留会话证据。这次更换 stream 后收到可用的镜像首帧，旧 stream 被拒绝，重新查询 Shell PID 与原会话一致。Runtime 权威 Ghostty 状态和按需镜像帧替代 xterm 的 snapshot／ready／ack 机制。回看容量见 T-02；跨窗口交接仍未覆盖。
- **T-08-AC-01 · PARITY-PASS。** 沿用本地 macOS 标签关闭的既有实机证据。Runtime 当前还拥有退出清理和清屏路由。批量终止和退出时多会话、未保存内容协调不由 Ghostty 自动覆盖。
- **其它产品差异。** T-03 生产视图只接受单窗格；T-04 已接入的标准输入和剪贴板由原生组件处理，原版的 IME／修饰键路径和图片／标注仍需补验或接线；T-05 Ghostty 链接回调已挂载但直接拦截，缺 Hearth 路由；T-07 本地 Provider 启动、参数／环境和钩子已接入，Codex／Claude 受管账号当前会被拒绝；T-09 的创建条件及 Runtime 都拒绝 SSH Workspace，Go SSH Files／Git 路由不提供远端 PTY。

### Native Terminal 实施复验

- **T-01-AC-02、T-05-AC-01 · PARITY-PASS。** 隔离 macOS Runtime 经正式 RPC 验证持久化固定 cwd、Shell `cd` 后相对链接按实际进程目录解析、带行列的文件、符号链接实际目标在工作区外、脚本仅定位以及拒绝远端 `file://`。显式向 PTY 前台进程组发 SIGINT，Shell 报告 130。在 Native 实际点终端链接菜单，工作区 README 正确打开为编辑器标签；其他目标的窗口打开仍待验证。
- **T-02-AC-02 · PARITY-PASS。** 90×31 的 PTY 输出 5,200 行全部到达。120×35 的宽行测试重附着时镜像超过单块 256 KiB，仍完整保留最近 5,000 行。更新前的回看缺失记录见上。
- **T-02-AC-03 · PARITY-PASS。** 滚动与选区是原版 Terminal 的产品行为，由 Native Ghostty 视图承载。macOS 隔离 Native 工作台以 `ed842683` 的 Terminal 实现输出 5,200 个编号行，末屏显示 5200 和 Shell 提示符。用滚动条从尾部拖回开头找到 0001，拖选 0001–0004，向下滚动三页看到 0117，再向上滚动三页回到同一选区，四行高亮仍保留。容量和重附着沿用 T-02-AC-02 的 Runtime 证据。
- **T-04 · NATIVE-ONLY。** Runtime 验证 PNG 暂存文件字节和终端退役时删除。标注接收端要求已就绪的 Provider 和 bracketed paste，拒绝后删除本次暂存文件。真实系统剪贴板的图片粘贴、IME、修饰键及 Browser 端交接仍待验证。
- **T-04 · 终端右键菜单。** macOS 隔离 Native 实测 Hearth 菜单显示原有操作和快捷键。无选区时复制禁用，左键拖选后可通过菜单复制并粘贴回 Shell。开启 SGR 鼠标上报的 TUI 收到左、右键的按下和释放事件，右键未打开菜单。独立终端显示同款菜单，且可通过菜单移回主窗口。
- **T-06-AC-02 · PARITY-PASS。** Native 主窗口创建 Shell，设置变量后移到独立窗口并迁回。两次输出 Shell PID 2561 和同一变量值，原有输出也可见。实现只移交同一个 Ghostty 视图的宿主窗口，继续使用原 stream。
- **T-08-AC-02 · PARITY-PASS。** Native 菜单的终止全部对话框可取消，确认后移除本次隔离会话。Runtime 验证清屏后重新附着不会恢复已清历史、退役后清理 PNG、以及旧 Workspace 快照不能恢复退役标签。
- **T-07 · NATIVE-ONLY。** 隔离配置禁用状态钩子；Codex、Claude Code、OpenCode 和 Pi 的实际安装 CLI 各经 Runtime PTY 用 `--version` 启动并以 0 退出。使用隔离受管 Codex 账号记录再次启动，走正式账号移除 RPC，确认该账号的目录和终端被清理、Pi 标签保留。真实登录、TUI 与状态钩子未在本轮覆盖。
- **退出 · FAIL。** 原始路径和规范化路径的隔离实例均报告 CEF teardown watchdog，完整应用退出仍未通过。Terminal PTY 现在显式在 CEF drain 前清理，并置于现有草稿保护之后。正式 Runtime 验证有活跃前台进程时 shutdown 结束 PTY、拒绝新附着、保留已存标签。完整草稿和多会话退出仍需复验。

### Native Terminal 缺口复验（2026-11-16）

- **T-01-AC-03 · PARITY-PASS。** macOS 签名隔离包从 `terminalContent` 尝试恢复带固定 cwd 的标签。目录缺失时显示本地化原因并保留标签，重新创建目录后点击重试，Shell 的 `pwd` 等于原固定目录。另用含历史 `shellProfileId` 的标签实测确认切回默认 Shell，配置只清除失效 ID。检查 Electron 的 `terminal-tab-view.tsx` 和 Runtime，当前入口没有可独立配置的 Shell Profile 管理。Windows／Linux Runtime 交叉编译通过，未做两平台实机。
- **T-04-AC-01 · PARITY-PASS。** 在 Native 打开 Python raw PTY 记录真实按键，传统 Shift／Ctrl+Enter 分别输出 `1b0d` 和 `1b5b32373b353b31337e`，Kitty 分别输出 `ESC[13;2u` 和 `ESC[13;5u`。在 macOS 预览中复制 24×24 PNG，再 Cmd+V 到 Terminal，Shell 收到带引号的暂存 PNG 路径，文件格式与尺寸正确，退出后清理。尝试切换系统拼音时仍输入 ASCII，系统输入菜单的自动化查询超时，未完成组字和选词验证。
- **T-05-AC-02 · PARITY-PASS。** 在 Native Terminal 对 `../second/terminal-fresh.md:2:5` 使用「打开链接」，切到另一 Workspace 并打开文件源码，第二行成为编辑器当前行。修复新标签序列化前未设置源码模式导致的定位丢失。通过终端路径打开工作区外目录和普通文件，Finder 和 TextEdit 分别打开目标。选择默认打开本地 HTTP 链接后，系统浏览器发出请求，测试服务返回 200。
- **T-07-AC-01 · PARITY-PASS。** 用正式菜单启动已安装的 Codex、Claude Code、OpenCode、Pi，确认四种可执行进程均为正式 Runtime 的 PTY 子进程、持久化标签分别绑定正确 Provider。Pi 中输入文本后切到 OpenCode 再切回，原输入保留。Claude Code 受管配置归属、隔离凭证及不继承共享密钥的 Go race 测试通过。
- **T-08-AC-03 · 草稿保护。** Native 整应用退出弹出未保存文件提示，取消后草稿保留、磁盘仍为旧内容，两个 Shell 及其任务 PID 均存活。选择保存后文件落盘。修复关闭期间活动 Terminal 不再提供内容时触发的 MorphingTabs 崩溃，并让 CEF 在 AppKit 退出回调期间关闭页面、在应用循环退出后销毁进程级资源。

### Native Terminal 退出与链接复验（2026-11-17）

- **T-04 · NATIVE-ONLY。** 用 MyGo 的实际 macOS 窗口和 Terminal 视图调用 AppKit 文本输入客户端。多次替换标记文本和取消时连接未收到字节，提交「你好」和「中」各收到一次完整 UTF-8。系统输入法自身的候选窗与选词仍待实测。Browser 标注入口按用户决定延后。
- **T-05-AC-03 · PARITY-PASS。** 使用隔离 Runtime 的签名 Native 实例从 Terminal 打开 Hearth Browser，本地页面加载成功。发现窄窗下原生链接只取被点击的物理行，可能丢掉 URL 最后一个字符；补丁与 Electron `terminal-file-links.ts` 的软折行规则一致，从 Ghostty 拼回逻辑行。随包库的回归测试覆盖完整 URL、带行列的 Unicode 路径、宽字边界、首段滚出视口和硬换行。折行修复已签名构建，点击坐标到目标的回归由 Ghostty 测试复验。
- **T-07 · NATIVE-ONLY。** 隔离 Claude 终端以受控 CLI 触发 `UserPromptSubmit` 和 `Stop`，两个状态请求均获 204，Native 图标随后显示等待状态。正式 Runtime 的实际 PTY 测试通过替换 stream 验证 Provider ID、PID 和屏幕保持，并拒绝旧 stream 的输入。实际账号登录后的会话仍待验收，Windows Provider 启动路径仍待接通。
- **T-08-AC-03 · PARITY-PASS。** 签名 Native 在隔离数据目录恢复实际加载的 CEF 页面和本地终端，通过同一 Runtime 附着第二个 PTY。两个 Shell 及各自任务存活时发送正常退出信号，应用以 0 退出，无 teardown watchdog，Runtime、两路 PTY 及任务均结束，SQLite 保留两个终端和 Browser 标签。Go race 测试以两个忽略 SIGHUP 的实际 Provider PTY 验证首次请求超时、重试等待退出、拒绝后续附着和保留可恢复标签。
- **验证。** `go test -race ./...`、随包 Ghostty 的专项链接和 Runtime 竞态测试、macOS 签名构建和严格签名验证通过。已关闭测试窗口与本地 HTTP 服务。
- **T-08-AC-01 · Provider 关闭回归。** 主内容区的关闭按钮经过现有 Terminal 确认流程。Runtime 之前把直接占用前台进程组的 Provider 误判为停在提示符的 Shell。用真实 PTY 复现跳过确认，修复后验证未确认的关闭请求会返回确认信息，原进程仍可重新附着。专项 race 检查通过，本次未复测弹窗界面。
- **Terminal 标签标题。** Electron 读取 OSC 标题并优先保留用户自定义标题。Native 现在从 Ghostty 镜像接收标题变化，实时更新主区、右侧栏、独立窗口和快速搜索中的显示标题。用随包 Ghostty 验证连续两次 OSC 标题更新和自定义标题优先级，专项 race 检查通过。
- **T-07 · Provider Terminal 会话标题。** 按 Electron 的会话事件和记录读取规则，Native 从已绑定会话取得首条提示和 Provider 标题。用隔离 hook HTTP 请求、Codex SQLite WAL 与索引、Claude 和 Pi JSONL、OpenCode 只读 API 和会话更新事件验证标题替换、迟到的标题写入和终端隔离。会话切换取消旧的标题查询，Hearth 的自定义标签标题优先。专项 race 检查通过，未用真实账号在主窗口发送提示复验。
- **T-07／T-08 · 恢复标题与左侧 Workspace。** 恢复钩子触发标题解析，Pi 优先上报 Session Manager 中的名称，未命名的恢复会话可从所属记录取首条用户消息。OpenCode 未发出切换事件时使用当前会话的 OSC 标题。主标签、Workspace 导航条目和关闭确认使用同一个标题解析规则。隔离目录中的本机 Pi 经真实 `switch_session` 切换两个已有会话并上报各自 ID 与标题。专项 Go 测试验证恢复时无需新提示、关闭文案、Workspace 归属与关闭后条目移除。未在现有主窗口逐项点击复测。
- **T-07 · 应用重启恢复 Provider Terminal。** 复用 Electron 的 `terminal_agent_recovery` 表。Runtime 按认证 hook 的当前会话保存 Workspace、标签、窗格、Provider 和账户归属。应用退出保留记录，显式关闭标签删除记录。Go race 测试使用两个真实 PTY 和隔离 SQLite，验证 Runtime 关闭后重新打开数据库会按原 Pi 文件启动，关闭一个标签只删除其自己的恢复记录。覆盖四种恢复参数与 Pi 文件归属检查。未在生产窗口用实际 Provider 账号执行整应用重启复验。
- **T-07 · 恢复记录未写入的回归。** 本机数据库只读检查确认恢复表为空。隔离配置复现 Codex 缺失结束标记导致所有 Provider 的 hook 事件被忽略。修复后隔离配置可正常解析，原有设置和授权保留，重复注册的 TOML 字节一致。Go race 测试验证 Codex 配置仍有错误时，Claude 的认证 hook 仍能写入原会话 ID。当前运行实例和日常配置未改动。
- **T-07 · 退出 Provider 后返回登录 Shell。** Electron 的本地 launcher 在同一 PTY 等待 Provider 退出后启动登录 Shell。Native macOS／Linux 接通同样的交接。Go race 测试验证重启恢复、非零退出后原 PTY 可继续输入、Provider 环境和恢复记录清理、空闲 Shell 关闭无需确认。macOS 另用已安装的 Claude Code CLI 在隔离 PTY 验证零退出并执行 Shell 命令。未复测主窗口交互式退出和 Windows。
- **T-07 · 退出 Provider 后移除导航条目。** Runtime 将返回 Shell 的状态随终端帧交给桌面层。左侧项目导航移除已退出的 Provider，主区继续保留原 Shell 标签和自定义标题。实际 PTY 及导航状态测试通过 race 检查，尚未在新版主窗口复测。
- **T-05 · 普通点击与应用内外部文件。** 按 Electron 的悬停验证及主键菜单接通 Native。Ghostty 测试覆盖 `LICENSE`、长列表文件名、转义空格、软折行、OSC 8、拖选及 TUI 鼠标归属。真实 Runtime PTY 验证外部文件授权在来源终端关闭后仍能读取。文件授权测试覆盖未授权路径、相邻文件、关闭释放和符号链接替换。竞态检查及 macOS 签名构建通过。系统未提供鼠标事件注入权限，主窗口交互仍待手动复验。
- **T-05 · TUI 鼠标追踪时的链接悬停。** Native 将悬停识别与点击归属分开。Ghostty 竞态测试验证启用鼠标追踪时无需修饰键即可获得网址下划线范围，普通单击仍归 TUI。桌面编译通过，待主窗口复验。
- **T-05 · TUI 中的链接单击。** 用户复测发现下划线已显示，普通单击仍被鼠标追踪拦截。有效的文件、目录和网址现在由 Hearth 接收单击，其他位置仍交给 TUI。工作区目录可在文件树打开，外部目录可显式添加为项目或交给系统。Ghostty 鼠标追踪与桌面菜单动作测试通过 race 检查，尚未在新版主窗口复验。
- **T-05 · 链接快捷键。** 文件、目录和网址共用 Native 快捷键注册表中的应用内与系统打开命令。菜单键帽与鼠标事件读取同一绑定，作用域限 Terminal 链接。竞态测试覆盖精确修饰键、主键和作用域隔离，桌面与 Runtime 编译通过。
- **T-02／T-07 · 从 Shell 启动的 Provider 出现黑白。** 只读检查确认 Native 与 Runtime 继承了启动环境的 `NO_COLOR=1`。隔离 PTY 中同一版 Claude Code 在设置与取消该变量时分别输出 0 和 10 条颜色 SGR。普通终端和 Provider 退出后回到的 Shell 采用自身的 PTY 颜色能力，登录配置仍可选择无色。Runtime 真实 PTY 竞态测试验证两个 Shell 入口，桌面及 Runtime 编译通过。未在主窗口复测。
- **T-04／T-05／T-07 · Terminal 审查回归。** 真实 PTY 验证标注 RPC 使用活动 Provider 的 hook，以及回退 Shell 状态在 SQLite 中可读且旧界面快照无法恢复 Provider。外部 Markdown 的本地链接和图片不能借用 Workspace 文件权限。隔离 OpenCode 1.19.5 通过 TUI 路由 API 切换两个真实会话，观察器读到两个 ID。Runtime 测试验证无需发送新提示即可保存选中会话，并拒绝旧会话迟到事件。显式覆盖 `OPENCODE_TUI_CONFIG` 的启动保留原配置与原有事件链路。未在主窗口复测。


<a id="native-source-control-parity"></a>

### Source Control 与 Diff Viewer

Electron 原版工作台已走查 Source Control 入口、提交编辑器、变更分组与行操作，以及点击变更进入 Diff 工具栏。固定验收条件如下。

| 条件 | 场景和预期 |
| --- | --- |
| G-01-AC-01 / S-08 | 打开工具，切换 Files 和 Source Control，调整宽度，树／列表、筛选、选择和分区恢复，Git 外部变化刷新。 |
| G-02-AC-01 | 同一路径同时有暂存和未暂存变更时独立操作，批量暂存／取消暂存，确认或取消丢弃及删除，保留其它路径。 |
| G-03-AC-01 / F-12 / F-13 | 从工作区、暂存、比较引用、历史、轮次进入只读 Diff。首次打开和显式跳转定位到对应文件，普通刷新保留位置。搜索弹层支持同路径不同阶段、键盘和无匹配。文件内查找覆盖删除行及折叠上下文，逐个跳转。工具栏统计、展开状态和默认布局随实际状态更新，同轮事件刷新已打开的轮次 Diff。对照二进制、超限、缺失、加载失败及重试，并验证长列表、窄窗、侧栏切换、选区、滚动、动效和重启恢复。 |
| G-04-AC-01 / C-19 | 暂存／全部提交、amend、signoff、失败恢复和状态栏 upstream 操作。 |
| G-05-AC-01 / A-09 | Git 设置切换布局、模型、effort 和提示词，生成成功／取消／失败，保护用户随后输入。 |
| G-06-AC-01 | 历史分页、作者与范围筛选、图谱、提交文件和 Diff 跳转。 |
| G-06-AC-03 | 接近提交列表末尾时自动请求下一页，每个游标只自动请求一次。手动加载及重试入口位于列表末行，随列表滚动。加载成功保留滚动位置，最后一页移除入口，筛选或引用变更不混入旧页。 |
| G-07-AC-01 | 分支搜索、增删改切、upstream／tracking、ahead／behind，覆盖 detached HEAD 和占用 worktree。 |
| G-08-AC-01 | 创建标签，merge／rebase 及四种进行中操作的继续／中止和冲突恢复。 |
| G-09-AC-01 | 隔离远端的增删改、fetch／pull／push／sync、部分成功、确认和重试，验证 SSH 主机归属和升级提示。 |
| G-10-AC-01 | 复制可应用的 Patch，覆盖不支持的来源、二进制和超限，验证轮次证据与状态栏入口。 |
| G-06-AC-02 | 有可用 GitHub 远端时，提交菜单打开该提交的 HTTPS 页面，优先使用 origin。其它远端不显示此动作，链接不携带凭据。 |
| G-07-AC-02 / G-09-AC-02 | 远端分支菜单打开跟踪检出确认框，默认使用远端分支名，可更改本地名。取消不修改 Git。同名同 upstream 时切换，同名不同 upstream 或被其它 worktree 占用时保留原状态并反馈错误。 |
| G-01-AC-02 / G-04 / G-06 / G-09 / S-08 | 同一干净仓库及有改动的状态下，对照右侧工具标签的切换、关闭及排序，比较栏悬停、键盘与搜索，提交输入及拆分按钮，历史筛选与范围入口，分区标题、数量、折叠和远端菜单。用窄、宽两种工具区检查裁切和动效。 |
| G-01-AC-03 / G-06 / G-07 | 折叠提交时历史内容不覆盖相邻分区，重复展开后保留原状态。提交折叠时打开工作区和 Git 提交变动都会刷新标题数量。分支采用原版图标、行内状态和行菜单，保留搜索并检查顶部间距。 |

G-04 至 G-10 复验范围以本表为准。另核对提交后的远端部分失败、四个 Provider 的生成与取消、历史作者头像、远端与分支两步选择、活动 Git 操作的确认方式、远端超时及结果提示，以及从剪贴板取出 Patch 并在干净检出应用。

### G-04 to G-10 live acceptance

- **G-04-AC-01.** 两端分别使用本地 Git 检出和独立 bare 远端。pre-commit 拒绝暂存提交后，HEAD 未变，编辑器保留原稿。移除测试故障后用原稿重试成功。两端均验证全部提交、signoff trailer、amend 保留提交数量，以及 push 被远端拒绝后本地提交存在而远端未更新。状态栏不同 upstream 状态、提交并同步和失败后单独重试远端操作仍待双端验证。
- **G-05-AC-01、AC-02.** Native 接通四个 Provider 的提交消息模型和 Runtime 执行，修正设置保存时误用 Codex 限制。真实子进程测试验证 Claude Code、OpenCode、Pi 收到来自 stdin 的合成输入，在独立目录执行。现有 Git 测试验证生成期间索引变更后取消发布过期结果。最终签名包内的 Runtime 在隔离环境中成功保存 OpenCode Big Pickle，真实请求返回 `TEXT_GENERATION_TIMEOUT`。真实账户的成功、取消、失败与手写保护仍需完整双端矩阵，已有 Codex 实测见下文。
- **G-06-AC-01 至 AC-03.** Native 提交菜单为可识别的 GitHub noreply 作者请求头像，保留姓名缩写回退。此前实测的历史分页、文件跳转和公开提交链接继续有效。头像在真实窗口的回退与加载、复杂图谱、分页失败重试以及 Electron 点击外链需补验。
- **G-07-AC-01.** 两端实机从现有分支选择远端和远端分支。只有一个远端时预选它，实测保存后两个仓库的 `@{upstream}` 都是 `acceptance/verify-upstream`。取消、移除已有 upstream、detached HEAD 和其他 worktree 占用的双端矩阵仍待覆盖。
- **G-08-AC-01.** 两端真实 merge 冲突出现活动操作提示，点击中止后直接退出 merge，工作树恢复。新增真实 Git 测试覆盖 merge、rebase、cherry-pick、revert 各自的继续和中止。标签及其他操作的双端窗口矩阵仍待复验。
- **G-09-AC-01、AC-02.** 两端通过抓取全部完成包含 46 秒延迟的远端操作，更新到同一目标提交。Native 调整远端操作超时，并在汇总与刷新失败时分别显示结果。所有远端写操作、SSH 提示和部分成功恢复的双端窗口验收仍待完成。
- **G-10-AC-01.** 两端从实际 Diff 菜单复制 `git apply` 命令。从剪贴板取出 Patch，在各自干净检出执行 `git apply --check` 后应用，内容与原提交相符。Native 对证据不足的历史轮次显示专用提示，仍可查看当前 Diff。历史导入的等价样本、二进制与超限提示在两端的窗口验证仍待完成。
- 工作区 TypeScript typecheck、相关 Go race 检查、Native macOS 签名构建和 bundle 签名验证通过。隔离窗口已退出。启动时写入 Claude 用户配置的 11 条隔离实例 hook 引用已按完整命令删除，并复查 Codex 和 Claude 配置内没有该测试目录引用。

### Native-only Git follow-up

2026-11-16，按用户指示将 G-04 至 G-06 标记为完成。此状态更新沿用下列实测记录，未验证的场景仍按原记录保留。

2026-11-16，macOS。主窗口使用独立数据目录并禁用 hooks，Git 使用临时检出与本地 bare 远端。新增的正式 RPC 验证通过签名包内的 `hearth-runtime`。

- **G-04-AC-01／G-09-AC-01.** 实际窗口验证有暂存内容但无 upstream 时状态栏打开提交对话框，干净 detached HEAD 则禁用提交／推送。RPC 验证设置本地远端、编辑 push URL、重命名、发布、删除远端分支、force-with-lease 入口及移除。让远端拒绝同步的推送，确认返回 `failedPhase=push`、本地提交保留，恢复远端后只推送即可同步。仍缺有 upstream 的状态栏同步／重试窗口、远端失败提示窗口和旧版 Relay 升级提示验证。
- **G-05-AC-01.** 在隔离 HOME 直接运行已安装的 OpenCode，Big Pickle 和 Beam Free 均报告免费额度用尽后未及时退出。按用户指示暂缓这一额度／超时场景。Claude Code 和 Pi 在隔离配置中均返回授权相关错误，真实模型成功生成仍待有可用的测试账户时验证。
- **G-06-AC-01.** Native 提交菜单已观察到普通作者姓名缩写回退。GitHub 头像加载、复杂图谱和失效分页后的窗口重试仍待验证。
- **G-07-AC-01／AC-02.** 在实际窗口打开 upstream 设置后取消，Git 验证原 upstream 保持；使用分支菜单移除 upstream 后，Git 确认清除。检出 detached HEAD 验证干净状态下状态栏动作停用。正式 Runtime 验证新建、重命名、切换、删除、跟踪、ahead 和取消上游。另沿用已通过的占用保护、拒绝覆盖和跟踪同名冲突测试，以及实际窗口的分支搜索与冲突重试证据。
- **G-08-AC-01.** 从实际提交行菜单创建标签，校验标签精确指向所选对象。用真实冲突触发恢复条，Native 中止 rebase 和 cherry-pick 后 Git 恢复原分支与干净工作树。解决真实 revert 冲突后点继续，确认新的 revert 提交。结合此前 merge 窗口证据，`TestSourceControlRecoversAllSupportedConflicts` 覆盖四种操作的继续与中止。
- **G-10-AC-01.** 将已有 Electron 格式的轮次数据库复制到隔离数据目录，将所属 Workspace 和 Thread 映射到等价隔离会话。正式 Runtime 返回原文件列表和与旧快照完全相同的前后内容，即使磁盘文件已被删除。二进制导出包含 `GIT binary patch`。修正输出超限被当成普通失败，超过 6 MB 的补丁现在返回 `tooLarge` 且不返回残缺内容。已有 Native 窗口证据覆盖正常剪贴板导出、历史导出提示和状态栏入口。
- 相关 Go race 检查、macOS 签名构建和签名验证通过。独立 Native 窗口已退出。旧记录中的双端验证要求已由当前验收规则取代。

G-03-AC-01 复验：

- **Electron 与 Native 主窗口**：使用等价的隔离 Git 数据、Hearth 浅色主题和简体中文，窗口尺寸不同。从更改列表进入靠后的文件，在跳转菜单中搜索同路径的暂存和未暂存项，按 Enter 选中暂存项。查找 `needle` 时两端均能从首项按 Shift+Enter 回绕至第 3 项，Native 能定位折叠的未改动段及第 721 行的改动，Escape 后焦点回到文件标题。二进制和超限文件均显示相同的专用提示。二进制存在时汇总显示破折号，在隔离仓库恢复该文件后，两端均显示 21 项、+22／−22。
- **Native 主窗口**：验证跳转的无匹配反馈、全部展开／折叠的按钮切换、右侧工具栏收起／恢复后文件保持展开。已打开的默认 Diff 随 Git 设置切换；标签手动选回并排后，再更改默认布局仍保持并排。重建并重开时恢复了先前打开的 Diff 标签。两端隔离实例均已关闭。
- **自动验证**：真实 Git 回归覆盖二进制、超限与缺失；文件查找覆盖折叠上下文去重和新旧侧。轮次快照重开时从轻量索引读取统计，无需访问工作树；同轮新版本在加载期间保留待刷新请求，其他 Workspace、会话、轮次及重复事件不会触发串更。Go 测试及相关 race 检查、macOS 签名构建和签名校验通过。
- **失败重试与比较引用，双端实机**：只在隔离仓库将 `16-header.txt` 设为不可读。两端显示「无法加载此差异」「重试」，恢复权限后原卡片均恢复内容。选择 `comparison` 后，从「已提交的更改」打开 `src/committed.txt`，两端显示分支名、提交里的原始一行和 +1／−0。Native 初测在单独重开时误计末尾换行，改用 Git 统计后，真实 Git 回归和新签名包复验通过。工作树后来改动同名文件，Native 比较 Diff 仍使用提交快照。
- **真实 Codex 轮次，双端实机**：先改一个文件，再等候并在同轮改第二个。Native 在进行中打开 Diff，已打开的标签随输出由 1 个文件更新为 2 个。Electron 在首个文件已改、轮次仍在运行时只显示工具活动，当前轮结束后才出现「本轮变更」。原版的 `ChatTurnChanges` 明确等待这一状态。完成后，两端打开各自的轮次 Diff，显示两条归属正确的文件和统计。Native 补上原版的「已编辑文件」标签，重建后已核对。
- **等宽和长文件，双端实机**：两端窗口均为 1100×780，Hearth 浅色简体中文。对 1,400 行的同一份暂存 Diff 展开全文并滚动，查找 `needle added`，均为 1/1。两端收起／恢复右栏时保留查找，Native 通过分隔条键盘调整侧栏至 240 pt，重启也恢复查找、第 721 行的选区和文件内滚动锚点。两端坐标拖动均返回 `noWindowsAvailable`，仍缺鼠标拖动、手工多行选区、精确像素位置及正常／减少动态效果的连续画面对照。两端隔离实例已经关闭。按用户确认，G-03 标记为已完成，以上场景仍记录为未复验。

本轮证据：

- **G-01／G-02／G-03／S-08／F-12／F-13，Native 实机**：在隔离 Git 仓库让同一个 README 同时有暂存和未暂存改动，分别看到两条记录。未暂存 Diff 的旧侧含索引内容，新侧额外含工作树改动。取消丢弃保留内容；单行暂存后分组刷新。打开历史 Diff 后切换 Files／Source Control，历史内容保留。浅色中文界面实测折行按钮、展开入口及行内切换。
- **G-04／G-06／G-07，Native 实机**：状态栏弹窗提交暂存内容后，未跟踪文件保留，新的提交出现在历史，展开可从 README 打开提交前后 Diff。创建本地测试分支成功。
- **G-05，Native 实机**：真实 Codex 从隔离仓库的单个暂存文本文件生成消息。取消后草稿仍为空；再次生成时输入 `Keep my manual draft`，生成结束后保留原文。测试仅发送合成文件的变更。
- **G-09，Native 实机**：新增本轮创建的本地 bare 远端并抓取；用「推送到…」推送到 `native-check`，仓库内检查提交 ID 一致。另用监听本机回环地址的独立 OpenSSH 实例、独立主机密钥和数据根运行原生 Relay；Native 从绑定的 SSH Workspace 看到远端独有的 README 行，暂存操作只修改远端索引。
- **G-02／G-03／G-06／G-07／G-08／G-09／G-10，真实 Git 自动验证**：暂存与工作树基线分别正确，拒绝用 untracked 丢弃跟踪文件，丢弃工作树修改保留索引；整组 Patch 在新检出中恢复两层改动及未跟踪文件；根提交从提交对象读取，hash 查询受引用范围约束；merge 冲突只能由匹配的操作中止；push-to 拒绝变动的来源提交，远端改名保留 upstream；轮次捕获保留已有草稿的前像，拒绝把不匹配的工作树内容当成轮次后像。
- **Electron 实机参考**：检查了变更分组、单行暂存／丢弃入口、提交框、Diff 展开和工具栏、历史／分支／远端分区。在无暂存时确认主操作为「暂存全部」。两端测试仓库的内容不同，上述对照不能作为所有状态及逐像素一致的验收。

- **G-03／G-10，Native 实机补充**：应用重启后同一提交 Diff 保持行内布局，手写提交草稿恢复。真实 Codex Chat 修改 `turn-fixture.txt` 后出现「1 个文件变更」，点开可见轮次前后内容。将磁盘文件换成不同文字后，刷新历史 Diff 仍显示该轮记录。历史内容保存在与原版同格式的独立数据库；自动测试覆盖重开与跨 Workspace 拒绝。
- **G-06／G-07／G-09，真实 Git 补充**：测试合并提交保留两个父提交、文件 Diff 基于第一父提交；分页不能混入新引用。多 worktree 用真实 Git 验证分支占用和拒绝切换，另验 detached HEAD。两个隔离远端中一个失败时保留另一端的 fetch 结果。二进制、超限和缺失各自返回专用状态。

待完成的窗口验收：同一多 worktree 仓库的分支占用与 detached HEAD；复杂引用图谱、分页、二进制、超限和 Electron 历史轮次的实机对照；Git 设置、Chat 详情、不同宽度、焦点、动画与 reduced motion；其余恢复操作、部分成功与 Relay 升级提示。macOS 锁屏后窗口工具无法继续点击，解锁后从 Git 设置及窄／宽工作台开始复核。全部对应条件通过前保留复选框未勾选。

本轮结束时已关闭两个隔离测试实例及临时 SSH 服务，未关闭用户的其他窗口。最后一次构建包含历史范围、图谱和错误反馈的后续修正；这些修正尚无锁屏后的窗口证据。Go 测试（含 race）、workspace typecheck、Native 构建及 `git diff --check` 通过。

解锁后复验：

- **G-03-AC-01／G-05-AC-01／A-09**：用浅色中文界面检查两端 1100×780 与 840×620 的 Git 设置。Native 按原版调整字段顺序，把提交模型与推理强度合到同一入口，提示词改为失焦保存、Escape 放弃。输入两行提示词并失焦、选择「中」与行内布局，重启后在 UI 查到已保存的提示词及「中」选项。Escape 后原提示词仍在。已打开的轮次 Diff 保留并排布局，新开的文件 Diff 使用行内布局。选择器样式、键盘与动画，以及不同 Provider 的模型切换仍待对照。
- **G-04-AC-01／C-19／S-08**：在两端实际打开 Chat 的工作区信息：840×620 窗口且侧栏打开时为浮层；达到宽布局后显示内嵌详情（Native 使用 1440×900，Electron 在 840×620 收起工具栏以增加 Chat 可用宽度）。两端都能从标题按钮折叠内嵌详情。在 Native 窄窗点击「更改」会打开 Source Control，保留浮层，与 Electron 的点击行为一致；Escape 退出后焦点回到标题按钮。Native 状态栏和 Chat 详情共用提交／推送的动作判定。不同 upstream 状态的完整实机矩阵、工作区卡片其余内容，以及等宽条件下的动效对照仍未完成。
- 两端使用隔离数据；仓库快照不同，不能用这些结果证明变更数、行数和像素已全部对齐。测试窗口均已关闭，用户原有 Native 实例保留。

- **G-06-AC-02，实机与自动验证**：从同一公开仓库的独立检出中，Electron 提交右键菜单和 Native 提交的更多菜单均出现「在 GitHub 上打开」。Native 点击后默认浏览器显示 `octocat/Hello-World@7fd1a60`。自动测试覆盖 origin 优先、备用推送地址、去掉凭据及拒绝仿冒主机。浏览器随后限制 Computer Use，尚未实测 Electron 点击，也未确认测试实例清理。
- **G-07-AC-02／G-09-AC-02，真实 Git 自动验证**：远端分支菜单接入可编辑本地名的确认框，失败后保留输入。真实 Git 覆盖创建跟踪分支、同 upstream 复用、拒绝同名不同 upstream、拒绝符号 HEAD 及 worktree 占用。弹窗的取消、重试与成功切换还需两端窗口验收。

- **G-01-AC-02／S-08，macOS 窗口对照**：在同一公开仓库的两个隔离检出中，对照了右侧标签选中与关闭、原版的比较栏、干净状态的提交区、提交筛选和远端分区。两端都能打开「文件」和「源代码管理」标签，点击选中，关闭活动 Git 标签后切回「文件」。Native 实测 320 DIP 工具栏和 840×620 窗口，分支名聚焦后展开比较入口，输入 `origin/test` 后按 Enter 选择。剩余检查包括拖拽排序及重开恢复、窄宽两端动画、键盘遍历及减少动态效果。
- **G-06／G-09-AC-02，macOS 窗口补充**：两端的历史搜索旁均有筛选浮层。Native 可选择「今天」、清除筛选，查询不存在的提交时列表清空且标题仍显示范围内的 4 条提交。实测发现空列表仍可显示刷新图标，已调整空态判定，该文案待用最终构建确认。两端远端分支行右键可打开「检出并跟踪」，预填相同本地名。Native 同名冲突保留输入，随后改名成功；两端均切到 `scm-checkout-ui`，Git 验证 upstream 均为 `origin/octocat-patch-1`。同名冲突的本地化反馈和取消路径待最终复验。已关闭两端隔离实例。
- **G-01-AC-03／G-06／G-07，macOS 窗口复验**：隔离 Native 工作区的提交分区保持折叠时，外部新增提交后标题从 5 自动更新为 6。关闭并重新启动隔离实例后，标题也从加载态自动变为 6。展开能看到新提交，收起立即从窗口树移除历史控件，保留相邻分区和分支搜索状态。对照 Electron 的分支图标、当前分支高亮、状态徽标和行右键，保留 Native 分支搜索并增加内边距。实测占用分支显示锁图标，右键禁用切换和删除，搜索仅保留匹配分支。两端隔离窗口已关闭。该复验不覆盖 G-06／G-07 的其它流程。

- **G-06-AC-03，macOS 分页实测**：使用含 110 个以上提交的隔离仓库。Electron 与 Native 首屏均无固定的「加载更多」，向下滚动自动显示下一页。Native 从第 50 行附近自动接上下一页，原可见提交仍在原位，继续滚动可到达第三页及根提交，末页没有分页入口。Git 状态查询禁用可选索引写入后，分页不再被自身触发的监听刷新打断。Runtime 测试覆盖游标失效时拒绝混入新引用。手动重试失败页未做窗口注入验证，G-06 整项保持未勾选。隔离测试实例已退出。

- **G-01-AC-01／G-02-AC-01／G-06-AC-01，macOS 实机对照**：在两份隔离 Git 检出中创建包含嵌套目录的提交，并保留未暂存与未跟踪文件。对照原版后，Native 的提交展开只显示文件，目录支持压缩与独立折叠，引用用带图标的徽标，图谱贯穿工作树、提交文件和后续提交。两端核对窄面板隐藏作者和日期、宽面板显示。Native 操作验证工作树和提交同时展开、树／列表切换、提交右键显示元数据、点击文件打开对应提交 Diff。更改行实测整行悬停覆盖操作区、Tab 聚焦动作、暂存和取消暂存，以及取消删除保留文件。两端隔离实例已退出。合并图谱与分组退场动画待复验，菜单中的作者头像当前使用姓名缩写。G-01、G-02、G-06 仍保留未勾选。

<a id="native-cef-browser-basics"></a>

## 2026-11-12 — CEF Browser 基础功能

基准是当前 Electron 的 `features/browser/browser-tab-view.tsx`、`features/shortcuts/content-find-bar.tsx`、`store/app-store.ts` 和 Main 的 `did-attach-webview`。Native 入口为 `apps/desktop-native/cmd/hearth/browser.go`，使用工作区会话的 BrowserTab 和最近访问字段。CEF 页面通过 AppKit 子视图接入 MyGo 的裁切、遮挡和键盘焦点层。验证使用 macOS 27.2.1 arm64、Retina、中文深色 UI、隔离工作区及同一 loopback HTTP 测试页。

| 验收条件 | 证据 | 仍需核对 |
| --- | --- | --- |
| B-01-AC-01 新建、切标签／Workspace、恢复、关闭与异常 | NATIVE-ONLY。正式工作台新建标签，切换到 Diff 再切回保留表单。两个 Workspace 之间往返，画面显示原表单内容。正常退出后观察到 CEF Helper 退出，重启重新加载已保存 URL。只终止隔离实例的 renderer 子进程，标签显示加载失败，点击重试恢复页面。 | 两端完整生命周期矩阵。 |
| B-02-AC-01 地址解析、导航和元数据 | NATIVE-ONLY，部分 Electron 对照。两端从 localhost 输入加载同一测试页。Native 测试重定向、Alt+方向键历史、停止慢请求、保留失败地址和重试。普通搜索词生成同编码规则的 Google 搜索 URL。页面标题和蓝色 PNG favicon 显示在标签中，URL 和 favicon 可在快照复查。 | 两端相同窄宽条件的导航交互矩阵。 |
| B-03-AC-01 空白页、最近访问 | NATIVE-ONLY。原版空白页有独立搜索输入。Native 接入相同入口，新建、移除和重开最近记录实测，关闭和重启后保留工作区记录。列表显示最多 8 条，持久化最多 20 条。 | 本地服务发现属于该编号的其余范围。 |
| B-04-AC-01／B-16-AC-01 缩放和持久配置档 | NATIVE-ONLY。页面内设置 Cookie 和 localStorage，两 Workspace 的默认档都能读到。切换到各自 Workspace 档时隔离，第二个 Workspace 档写入的数据在第一个 Workspace 档仍不可读。重启后原档可读。Cmd+等号改变缩放，通过更多菜单确认百分比。 | 私密档、设备视口、配色和清除数据在本批范围外。 |
| B-05-AC-01／B-13-AC-01／B-17-AC-01 查找、外部打开和焦点 | NATIVE-ONLY，部分 Electron 对照。两端同一查询均得到 2 个匹配，Native 可在 CEF 页面焦点按 Cmd+F 打开浮层、选中匹配并用 Escape 返回页面。地址栏外部打开与网页 target=_blank 均在系统浏览器显示相应 URL。更多菜单和查找浮层覆盖网页，窗口缩放后表单仍在。 | 中文粘贴、选区和输入焦点已验证。切换到中文输入源后，工具发送拼音仍直接产生拉丁字符，系统 IME 候选与组字没有实机证据。完整菜单、动画和两端等尺寸矩阵待验收。 |
| B-12-AC-01 沙箱、导航与构建 | TEST-ONLY。CEF 156.0.28 固定下载与 SHA-256，签名构建包含 Framework、Helper 与许可证。CEF 子进程用 sandbox helper，进程参数有 `seatbelt-client`。顶层只允许 HTTP(S) 与 about:blank，应用桥未注入，媒体与权限请求由宿主拒绝。Framework 的 LC_BUILD_VERSION 为 macOS 13.0。 | 完整权限矩阵和 Developer ID 公证发行验收。 |

最终签名构建复验了普通刷新、最近访问打开、首个查找匹配自动选中及更多菜单的连续缩放。缩放到 110% 后退出，再启动时仍显示 110%，并恢复同一 URL、配置档和站点数据。Native 在 2200×1560 与 5120×2820 的 Retina 窗口截图中均能显示同一页面及操作区。Electron 也实际检查了默认与放大窗口，两个应用的放大窗口尺寸不同。测试窗口、外部验证标签、CEF Helper 和 loopback 服务已关闭，原系统输入源恢复为 ABC。

<a id="native-project-sidebar-parity"></a>

### Project list and mixed pins

Source: Electron `workspace-sidebar.tsx`, `sidebar-preferences.tsx`, `sidebar-agent-history.tsx`, `sidebar-fx.ts`; Native production: `project_menu.go` and `workspace_sidebar.go`.

- **W-07-AC-01**: Right-click a Workspace and invoke the menu with the keyboard; pin, move and unpin it independently from its Project. Check mixed order, disabled boundaries, no duplicate rows, focus after moving, and pin order and disclosure after restart.
- **W-07-AC-02**: Show active sessions, attention/read status, paged history, load/retry and empty states in normal and pinned Workspaces. Navigate to and reopen the owning tab; preserve scroll anchors and show compact active sessions on collapse.
- **W-07-AC-03**: Archive and delete via row actions and context menu, including cancel, running state, rejection, and navigation fallback. Verify the archive capsule enters the bin and delete dissolves the row into particles; check sibling reflow, focus and reduced motion. Check rapid interruption and persistence after restart.
- **P-07-AC-01**: Drag Projects, sibling Workspaces and mixed pins within the corresponding list; compare drag preview, insertion marker, scroll, cancellation and keyboard menu equivalents. Crossing invalid boundaries must leave order unchanged.
- **P-06-AC-01 / P-08-AC-01**: Compare regular/pinned project and workspace rows, automatic icons, hover cards, Create Workspace, menu focus and tooltip, cancel/error, narrow layout, and interrupted/reduced motion. Compare Git, folder and SSH variants.

2026-11-12, macOS arm64, branch `native` based on `e77e4d0b`. Used the actual Hearth Dev and signed Hearth Native workbenches with isolated copies of application data and synthetic Chat fixtures. No feature test window was used.

| Acceptance | Evidence and remaining differences |
| --- | --- |
| W-07-AC-01 | **NATIVE-ONLY + partial Electron reference**: Workspace secondary-click, independent pin/unpin, no duplicate on reparent, focus follows the moved row, Shift+F10 reopens its menu, mixed boundaries disable unavailable actions, restarted app preserves pin order and disclosure. Electron Workspace pin removed its old tree row; the full keyboard/restart matrix was not repeated there. |
| W-07-AC-02 | **NATIVE-ONLY**: opened a Chat from a pinned Workspace, verified the owning Workspace and selected Tab, and saw active Chat remain as a compact entry after collapse and relaunch while the history-only Chat was hidden. Indexed paging and viewport culling are wired. Full project-tree virtualization, long-scroll anchor checks, and remote Agent/Terminal projections are still open. |
| W-07-AC-03 | **NATIVE-ONLY / TEST-ONLY**: both apps archived equivalent synthetic conversations. Observed Native capsule and bin during flight; after restarting Native the archived Chat was present in Settings, and restoring put it back in the same Workspace. Injected a SQLite write rejection on both sides for the removal fixture, observed Native particles, and confirmed the Native row leaves and returns with an error while the Chat survives. Runtime test verifies successful deletion removes its Tab and failed deletion leaves the Tab attached; archive/restore retains the draft. On the final signed build, a delayed test-only rejection exposed the raster-sampled frame: parts of the actual title and icon dispersed, then the same Chat returned to the list. The effect reverses from the failure position. The ash tint is a texture multiply instead of the Electron pixel-color interpolation. Running removal, real Provider archive, animation interruption and reduced-motion comparisons are not parity passes. |
| P-07-AC-01 | **NATIVE-ONLY**: dragged a Project above a pinned Workspace using the production sidebar and verified order in SQLite and after restart. Project-only and Workspace-only scopes, auto-scroll, cancellation and the matching Electron drag matrix are not fully exercised. |
| P-06-AC-01 / P-08-AC-01 | **NATIVE-ONLY**: observed Workspace details card; created and activated a real local Git worktree through the project-row action; renamed its display label independently of the branch; inspected and canceled removal. Native now loads repository icons and has Relay routes for workspace creation, rename and detach. Live SSH, icon fallback variants, narrow windows, theme/font combinations and all hover/exit animations remain open. |


<a id="native-sidebar-stability-and-quick-open"></a>

### 2026-11-12 — 首页侧栏切换、最后一条会话、状态与快速打开

- **W-07-AC-02 / AC-03，NATIVE-ONLY / TEST-ONLY**。对照 Electron `workspace-sidebar.tsx`、`sidebar-agent-history.tsx` 和 `agent-activity-indicator.tsx`。Native 在 `file_autosave.go`、`notifications.go` 区分导航与其他忙碌状态，保持侧栏按钮外观。两端主窗口以隔离数据切换 Workspace 并归档最后一条会话，验证原有项目行和最后的「没有对话」。Native 离屏逐帧检查 archive／remove 在普通和 reduced-motion 下的 pending、成功和退出后位置，确认下方 Workspace 未因内容高度归零而上移。此处未逐帧录制双端删除，也未触发真实 Provider 状态。
- **W-07-AC-02，IMPLEMENTED**。`sidebar_agent_activity.go` 迁移原状态图标、运行轨迹、连接旋转、浅深配色和 reduced motion。展开行、折叠组和详情卡共用状态；已读按 Renderer 当前会话的 completion ID 确认。SSH 和 Chat 来源徽标按原路径绘制。Native 主窗口验证四个同组会话折叠后显示三个入口与溢出按钮，打开溢出列表可选择第四条并关闭浮层。焦点、悬停期间的状态重排和真实 Terminal／SSH Agent 投影仍待完整验证。
- **P-07-AC-01，NATIVE-ONLY**。插入方向按目标 header 中点判定，标记按整组边缘定位并受侧栏 viewport 约束。Native 主窗口将普通项目内的 `Sidebar verified worktree` 拖到同级 `main` 上方，UI、SQLite 顺序和重启恢复一致。长列表边缘自动滚动、全部混合顺序及取消矩阵仍待双端操作。
- **A-07 / A-21，NATIVE-ONLY + Electron 参考**。`quick_open.go` 接入标签、文件、命令、Workspace、项目五类结果，复用 `core/quick_search.go` 的排序和 Runtime 的 Workspace 文件能力。Electron 与 Native 实测相同路径的 `Beta.ts` 搜索。Native 通过侧栏入口与 Cmd+P 开启，在最终构建中异步选中 `Alpha.ts` 后按 Enter 打开真实标签。领域验证覆盖 Workspace 外路径不进入结果。SSH、不可用及失败状态、全部选择动作与焦点恢复仍待验收。
- **P-06 / P-08，IMPLEMENTED；Provider 更新入口，NATIVE-ONLY**。项目操作 Tooltip 使用原版悬停延迟，文件夹的创建 Workspace 提示保留可读的禁用原因。底部 Provider 更新接入现有 Registry、刷新与原生命令确认。实机展开「智能体有更新」，看到 Codex 可用更新，打开命令确认并取消，未执行更新命令。GitHub 任务入口、实际 Provider 更新执行，以及 SSH 和全尺寸矩阵仍待验收。

### 2026-11-12 — U-011 公共 ContextMenu 展开动画

- **验收条件**。以 Electron `context-menu.tsx` 和 `globals.css` 为准。菜单定位完成后才绘制，从调用点展开并淡入。键盘打开直接显示，减少动态效果时只淡入淡出。菜单关闭或重新打开时不应重复绘制。
- **NATIVE-ONLY / TEST-ONLY，加 Electron 实机参考**。在 Hearth Dev 主窗口打开项目操作菜单；在同一工作树的签名 Hearth Native 主窗口打开项目操作与 Workspace 右键菜单，按 Escape 关闭并重新打开。临时离屏逐帧检查确认测量时无可见像素、展开面积逐帧增加、触发按钮位移时菜单坐标不动，并检查键盘与减少动态效果路径。通过相关 Go 测试、workspace typecheck 和签名构建，隔离实例已退出。两端实机逐帧录屏及 U-011 其余组件变体待验收。

- **U-011-AC-01（关闭回归）**。在主工作台打开公共 ContextMenu，通过原 Trigger 再次点击、Escape、外部点击或执行菜单项关闭。退出从当前可见形状开始，保持测量后的外框，连续缩小并淡出。减少动态效果时只淡出。一次 Trigger 点击只关闭当前菜单，下一次独立点击可以重新打开。
- **U-011-AC-01，NATIVE-ONLY / TEST-ONLY**。Hearth Dev 项目菜单用于对照 Escape 退出和原版裁剪／透明度时序；实测原版再次点击同一位置仍显示菜单，Native 依用户要求关闭。签名版 Hearth Native 在隔离主窗口通过坐标点击同一 Trigger 验证开／关／重开，外部点击和 Escape 关闭，并实测 Workspace 右键菜单。离屏逐帧复现旧实现在同一时间戳内丢失退出帧，修复后从关闭首帧开始连续检查像素和外框，覆盖 Trigger、Escape、外部点击、选择命令及展开中打断，在普通与减少动态效果模式通过。未录制两端实机逐帧视频，未勾选 U-011。

- **U-011 阴影对照**。从 Electron 使用的 Tailwind `drop-shadow-md` 生成 Native 菜单阴影，并转换为 MyGo 的模糊半径。根菜单、退出画面和子菜单共用同一参数。已在隔离的 Electron 与签名 Native 主窗口截图对照浅色项目菜单，也复测了 Native 同一 Trigger 关闭和 Workspace 右键打开。深色和子菜单的实机视觉对照待补。

<a id="native-agent-settings-parity"></a>

### 智能体设置

Electron 基准为 `provider-settings.tsx`、`provider-model-list.tsx`、`provider-accounts-section.tsx`、`settings-search-items.ts` 和 RuntimeHost。Native 入口为设置外壳、Provider Registry 和本地 Runtime RPC。原版实机已观察到通用设置、四个智能体卡片、模型目录与两个支持管理账户的实例。Native 基线实机仅观察到四个卡片名称及 Codex 版本和更新入口。

| 条件 | 验收场景 |
| --- | --- |
| V-01-AC-01 | 打开页面，逐个刷新及刷新全部，核对四种智能体的已安装、缺失、检查中、认证和错误状态、时间与真实模型。禁用及重新启用后旧探测结果不得覆盖当前配置。 |
| V-11-AC-01 | 保存默认模型、推理选项及标题模型，重启后创建聊天并观察自动标题及回退。已有聊天配置、手工标题和 Git 提交设置保持原有语义。 |
| A-10-AC-01 | 切换状态钩子并观察受应用管理的钩子和终端状态。切换更新检查并验证后台检查、手动刷新和侧栏表现。 |
| V-06-AC-01 | 展开实例并编辑通用和特定字段，验证自动保存、无效值、失败恢复、环境绑定及非默认实例删除。核对模型详情、键盘与拖拽排序、隐藏／恢复及模型选择器联动。 |
| V-09-AC-01 | 在隔离环境确认直接安装和更新、手动命令、取消、失败及重试，版本更新后重新探测并同步侧栏。 |
| V-07-AC-01 | 在 Codex、Claude Code 验证系统默认、脱敏、添加／取消／重认证、切换及删除。验证已有和新建 Chat／Terminal 的账户归属、凭据隔离和失败反馈。 |
| A-22-AC-01 | 用设置搜索打开对应智能体、定位真实控件并恢复焦点。对照窄窗口、深浅主题、键盘和减少动态效果，以及展开、保存、维护和登录的正常及异常交互。 |

2026-11-12：使用隔离数据运行原版 Electron 和正式 `Hearth Native.app`，两端均已退出。以下是证据，尚无条件整项通过：

| 条件 | 本轮证据与待验收 |
| --- | --- |
| V-01-AC-01 | 本机 Runtime 对 Codex、Claude Code、OpenCode、Pi 真实探测返回 ready，分别读取 8、13、12、3 个模型。Native 实机刷新全部、显示版本及认证，刷新后保留新名称；隔离 RPC 验证禁用和重启持久化。缺失、错误、重新启用竞态及模型元数据逐项对照仍未验收。 |
| V-11-AC-01 | 真实 Codex Runtime 保存默认模型及标题模型，新建 Chat 使用配置模型；发送一条隔离测试消息后独立的只读标题请求返回并落库。其他智能体还只有目录读取，不能作为 Native 生成模型；实机更换默认模型后，选择器摘要显示新模型。原版标题同步、失败重试、手工标题、重启及模型选择器的完整 UI 对照仍待验收。 |
| A-10-AC-01 | 更新检查偏好由 Runtime 保存，隔离重启核对开关值；未验收后台调度和侧栏全部状态。受管状态钩子与 Terminal 状态已接通，验收范围见下文 V-12。 |
| V-06-AC-01 | Native 实机展开 Codex、Enter 保存名称，刷新后保留；环境变量绑定按变量名走契约，不显示值。模型列表实机隐藏、展开隐藏分组、恢复至可见列表末尾。仍需验证拖拽与键盘排序、失效配置恢复、Terminal 启动参数、非默认实例删除。 |
| V-09-AC-01 | 生产安装／更新入口调用 Runtime 的预览、确认和执行，手动命令可复制。实机打开 Codex 更新确认，取消后安装版本不变。尚未运行真实安装或更新，也未验收错误和重试状态。 |
| V-07-AC-01 | 实机显示脱敏的系统账户状态。Codex／Claude Code 受管账户增删、切换、重新认证及 Chat／Terminal 归属尚未接生产入口。 |
| A-22-AC-01 | 两端观察普通宽度的浅色页和原版模型弹层；Native 实机搜索 Shadow home 后展开并聚焦真实配置行。窄窗、深色、减少动态效果、焦点回退和完整动画仍待对照。 |


2026-11-12 后续核验：智能体更新按钮按 Electron 调整图标尺寸、颜色、悬停、复制反馈和三次提示动画。签名版 Native 实机确认绿色更新图标、Terminal 参数输入框和删除确认，取消后实例保留。隔离 Runtime 用真实 PTY 验证了 Terminal 启动参数中带空格的值、反斜杠和字面变量，且子进程未继承仅存在于 Runtime 的测试环境变量。隔离 Runtime 确认不含受管账户的非默认实例从存储和 Registry 移除，并拒绝删除默认 Codex。受管账户、状态钩子、带账户的实例删除及完整两端验收仍保持待办。


2026-11-12 状态钩子补充验证（A-10-AC-01、V-12）。签名版 Native 使用隔离数据与 CLI 配置目录。在真实 Terminal pane 调用已安装的 Codex 钩子脚本并观察蓝色活动环。在设置页关闭开关后观察标签恢复普通 Terminal 图标。隔离 Runtime 双 PTY 验证工作中、等待权限和完成只出现在来源 pane，关闭时移除四种 CLI 的 Hearth 钩子及 Codex 信任条目，保留用户已有钩子，旧脚本的后续事件被忽略，重新开启后同一 pane 恢复接收。另在隔离的真实 PTY 中运行已安装的 Codex CLI，用本机模拟模型响应，确认 Codex 自动触发受信钩子并显示工作中和完成。Claude Code、OpenCode、Pi 的自动发报尚未验收。原版的 spool 恢复和 Windows／WSL 尚未覆盖，V-12 仍保持未勾选。

2026-11-13 状态钩子配置回归（A-10-AC-01、V-12）。重启主应用后，本机 Codex 的 5 个事件和 Claude Code 的 11 个事件均由每事件两条 Native 钩子合并为一条，其他集成的钩子内容保持一致。Codex CLI 读取配置成功，5 条信任哈希均匹配新命令。OpenCode 和 Pi 各有一份固定路径的 Native 扩展。隔离回归覆盖两个安装目录使用同一 Provider 配置、保留用户钩子的 matcher、重复启用和关闭后移除受管脚本。此轮验证覆盖配置迁移，Provider 自动发报的验收状态沿用上一条记录。

2026-11-14 目录迁移（A-10-AC-01、V-12、L）。Electron 的 `data-root.ts` 和 `installManagedAgentHooks` 将应用数据和受管 worktree 分开，Codex／Claude 命令脚本位于应用的 `agent-hooks/`。Native 开发版现使用 `~/.hearth-native-dev` 和 `~/hearth-native-dev/work`，并把数据库和 SSH 信任文件分别归到 `hearth.sqlite3` 和 `ssh/known_hosts`。启动签名后的 Native 主应用，确认原项目和会话恢复，SQLite quick_check 通过，Codex 的 5 条和 Claude Code 的 11 条 Native 注册均指向新目录，旧 Provider 内脚本已移除，两端 Electron 注册仍存在，Codex TOML 可解析。隔离回归覆盖用户 matcher、旧信任哈希迁移、重复启用、关闭和既有 checkout 路径。验证窗口已关闭。此轮未重跑各 Provider 的实际事件发报。

2026-11-14 文件命名（A-10-AC-01、V-12）。脚本沿用 Electron 的 `hearth-agent-session-*.sh` 命名。共用 Provider 配置时以命令标记识别 Native 注册。签名包 Runtime 在本机完成迁移，Codex 和 Claude Code 两端分别保有 5 和 11 条注册，Codex Native 信任哈希全部匹配。旧钩子目录已清理，早期项目数据库更名为 `projects-archive.sqlite` 后通过 SQLite 完整性检查。Electron 隔离回归验证保留 Native 注册和 TOML 信任区块。

2026-11-13 启动去重验收（A-10-AC-01、V-12）。重建 macOS Native 主应用，用独立用户目录和应用数据启动两次。首次将预置的旧 Native 记录合并为每事件一条，第二次启动的 Codex hooks.json、Codex config.toml 和 Claude settings.json 字节与修改时间均相同。通过同一构建的生产设置 RPC 关闭并重新开启，核对 Electron 和用户钩子及 matcher 保留、Native 脚本移除并重装，且 Codex TOML 可解析、已有 trust 记录保留。验证窗口已关闭。此项证据仅覆盖注册和配置生命周期。

<a id="native-chat-composer-primary-flow"></a>

## Native Chat 主发送流程

原版入口为 `chat-view.tsx`、`chat-composer.tsx`、`chat-composer-surface.tsx`、`chat-composer-transition.tsx` 和 `chat-composer-banner.tsx`。Native 生产入口为 `chatContent`，沿用 Chat draft owner 和 `chat.turn.start`／`chat.turn.interrupt`／`chat.queue.action`。Electron 主窗口已观察空会话的 Composer 外观及禁用发送。

| 验收编号 | 场景与预期 |
| --- | --- |
| E-09-AC-01 | 在同一项目的空会话和有历史的会话输入长短草稿，改变分栏与窗口宽度。核对原版两行起步、输入区增长与滚动上限、控件紧凑切换、圆形主按钮及焦点边框。 |
| E-06-AC-01 | 空闲空草稿不提交，普通 Enter 发送，Shift+Enter 换行，IME 候选确认不发送。执行中空草稿显示停止，非空草稿可排队。失败或取消保留正确草稿，焦点回到来源会话。 |
| E-10-AC-01 | 实际执行发送、排队、停止和再次发送，核对主按钮固定尺寸、两图标进退场、队列 banner、审批／提问与正文切换、焦点归还及减少动态效果。 |

- **E-09-AC-01／E-06-AC-01，局部双端实机**。在 macOS 的两端隔离主窗口以约 1100 × 780 逻辑点、浅色和中文运行。两端使用各自的隔离 Git 项目，比较了详情显示／隐藏的 Chat 布局、圆形动作按钮与空草稿禁用状态。Shift+Enter 后两端输入都包含第二行，Enter 后两端进入执行并收到各自的真实 Codex 测试回执。具体断点、深色和中文 IME 待验。
- **E-10-AC-01／C-09，NATIVE-ONLY**。长轮次中提交第二条消息，待发送区显示对应文本。Escape 停止后保留待发送消息并显示「继续发送」，操作后获得真实回复。另一次长轮次中「移回输入框修改」后，整条测试文本回到原输入框且 AX 焦点回归。固定图标槽和 banner 进退场已实现，连续动画和减少动态效果仍待双端核对；审批／提问与 Composer 换场尚未实现。
- **C-03／C-12，NATIVE-ONLY**。签名 Native 主窗口读取隔离 SQLite 的 55 轮合成历史。首次打开显示最新一轮，向上滚动触发旧页读取并看到第 01 轮，「滚动到底部」返回第 55 轮。随后启动真实流式输出，上滚后记录的可见历史和下一条草稿在流式更新与完成后保持。滚动回归测试验证滚动窗口更新保留已加载条目、重叠历史不会覆盖当前消息。双端长历史、分页失败注入、发送锚点与轮次分组仍待验收。

### Composer 与待处理请求换场

| 验收编号 | 场景与预期 |
| --- | --- |
| E-10-AC-02 | Composer、审批、提问按请求身份顺序换场。退出画面失去输入与 AX 所有权，进场结束后聚焦首个可编辑控件或可用按钮。关闭、连续请求、快速撤回、切标签及减少动态效果均不得把焦点交给旧请求或其他会话。 |
| E-06-AC-02 | 两端使用系统中文输入法在 Composer 和提问输入框选词，选词 Enter 不发送、不答复；提交后的正文与草稿保留完整中文。单独按 Enter 仍按所在控件规则执行。 |

- **E-06-AC-02，PARITY-PASS**。在 macOS 使用同一个微信输入法简体拼音，两端 Composer 预编辑 `nihao` 时按 Return，均留在输入框且没有发送。全选后重新拼音选词，候选替换为「你好」，独立 Return 发送，两端 SQLite 均保存含「你好」的用户消息。真实 Codex 自定义提问中复测同样的流程，最终两端回答记录均为「你好」，焦点回到 Composer。初次 Native 提问实测出现「你好nihao」，修正持久绑定后重建签名版，复测不再保留旧拼音。Headless 回归覆盖标记文本期间按 Enter 不派发及选区替换。
- **E-10-AC-02，局部双端实机**。两端真实 Codex 提问均自动聚焦回答框，提交后焦点回到 Composer。两端另用只产生请求的本地 Codex 协议测试程序触发审批，等待时首焦点是「允许本次」，点击「拒绝」后程序记录两条 `decline`，Composer 恢复焦点。程序没有执行命令。Headless 验证待审批不依赖可见历史页，换场时 Enter 无法回复已失效的旧审批。连续动画、快速切标签、减少动态效果尚待实机验收。两端隔离窗口已关闭，隔离 Provider 路径已恢复。

### 模型选择弹层与推理滑块

- **E-05，局部双端实机**。范围为 Chat Composer 打开模型选择弹层后的首屏。以 Electron 的 `provider-model-effort-picker.tsx` 和 `packages/ui/src/components/segmented-slider.tsx` 为基准，Native 入口为 `chat_configuration.go`，滑块由 `internal/ui/segmented_slider.go` 绘制。以 `86dee26a` 加本轮工作树变更构建，在 macOS Retina、浅色、简体中文环境下用两端主应用的隔离 Codex Chat 对照。原版和 Native 均显示 GPT-6.1-Sol，实测调档、极速开关、从首屏进入模型列表。Native 另测了点击、方向键、拖到 Ultra、重启恢复 Ultra 和极速状态，以及 Escape 关闭后焦点回到触发器。最终稳定帧中，低档色条终点与滑钮中心重合，档位文字左对齐，弹层采用与原版相同的菜单阴影。两端未发送新消息，验证实例已退出。
- **E-05，仍待对照**。Auto／variant 模型、其他主题和连续动效（含减少动态效果）未完成实机验收。保留 E-05 未勾选。

- **E-05，Provider 选择路径局部双端实机。** Electron 和 Native 在隔离 Workspace 新建聊天后，均从模型弹层首屏进入「选择智能体」，列出 Codex、Claude Code、OpenCode 和 Pi。Native 实测进入 OpenCode 模型列表、返回智能体列表、再次进入并选择 Beam Free。SQLite 确认新聊天保存 `opencode/beam-free`，消息数仍为 0。已锁定的 Native Codex 聊天仍直达该 Provider 的模型列表。Runtime 回归检查确认仅提供模型目录的探测不会授予执行资格。此轮验收覆盖选择路径与配置持久化，非 Codex 的 Chat 执行未在此轮验证。

### Provider 权限控件对照

- **E-05-AC-01，局部双端实机，2026-11-13。** 基准是 `chat-permissions.ts`、`chat-view.tsx` 及 Electron 各 Provider 的 `probe`，Native 使用 `provider_cli_catalog.go` 和 `chat_configuration.go`。在 macOS Retina、简体中文、浅色主题的两端主应用用隔离 SQLite 和同一 Workspace 切换四种 Provider。两端 Claude Code 均显示四种模式，直连默认「自动模式」。Native 宽版显示图标及说明，紧凑版仅显示标题。实际选择「始终询问」、键盘换项、检查焦点回到触发器，再重启确认「始终询问」恢复。两端 Codex 均显示三项，当前 CLI 默认「自动审查」。OpenCode 仅显示自动接受权限提示开关，Pi 无权限控件。两端验证窗口已关闭。
- **TEST-ONLY。** Bedrock／Vertex 配置、未显式绑定的环境变量、真假值及 CLI 不可用时的默认值用 Go 回归覆盖。Codex 的旧版门槛按源码核对。**NOT-RUN。** OpenCode 自动接受开关的开启和实际批准结果、Claude Code 模式对真实工具请求的影响，以及完整动画与 reduced motion 未验收。Native Chat 发送仍依赖 C-01／V-03～V-05 的执行适配器，目录探测保持 metadata-only。

### Chat Tab 差异核查

| 条目 | 当前剩余差异 |
| --- | --- |
| C-01、C-10、E-05～E-06 | 非 Codex Chat 执行、受管账号、SSH、写入权与重连；模型偏好联动和真实权限行为；发送失败、取消与恢复的完整入口。 |
| C-02、C-09、E-01～E-03、E-07～E-08 | 富文档编辑和引用节点，图片／文件及标注附件，草稿与队列端到端保留，输入召回与历史消息编辑。 |
| C-03～C-07、C-17、C-21 | 轮次分组、思考／工具内容、分页锚点，Markdown 公式／图表／图片，审批与提问的完整恢复；消息菜单、分享、搜索、定位和轮次变更。 |
| C-08、C-11～C-16 | 计划卡片与批准后执行，历史编辑分叉与版本，Provider 历史导入和子 Agent，Compact、资源重载与上下文 Chat。普通历史分页和部分管理入口已有实现。 |
| C-15、C-18～C-20 | 详情里的上下文／Token、模型／账号、任务与轮次进度；宽窄切换、布局恢复、Git 动作及失败反馈的完整对照。 |
| E-04、E-09～E-11 | Skills 与 Slash 命令分组、布局拥挤与展开、连续换场／中断、快速切标签和减少动态效果。 |

E-07-AC-01 的参考入口是 Electron 的 `chat-composer-history.ts` 与 `chat-composer.tsx`。在隔离主应用打开有历史的会话并在空输入框按 ↑，确认召回最近本人发送的消息且不触发发送。按该规则接通 Native 的 Composer、文本编辑器和草稿所有者。

- **E-07-AC-01，双端实机与领域回归。** macOS 主应用使用隔离会话，Electron 和签名 Native 均召回 `Open the isolated approval fixture.`。Native 实际输入字符确认光标在末尾，⌘Z 可撤销召回，已有文本时 ↑ 保留草稿，重启后原会话恢复召回的正文。SQLite 确认未新增消息，草稿无历史文档。回归覆盖通知与乱序旧页不能替换本人最近消息、末尾换行被去掉。附件／引用的完整产品工作流仍在 E-01～E-03。
- **C-12-AC-01，局部双端实机与领域回归。** 原版 `chat-view.tsx`、`app-store.ts`、`storage.ts` 以消息和活动游标加载；Native 的 `chat_history.go`、`chat_timeline.go` 和 `sqlite_chat.go` 接入活动游标，分页头为锚点时将原首条正文作为阅读锚点。两端使用相同的 55 轮隔离 SQLite 样例，从第 55 轮上滚到第 1 轮，再通过「滚动到底部」返回第 55 轮。Native 第一次上滚触发加载后保留第 30 轮在首行。SQLite 回归以缩小页长验证同 ordinal、同时间戳的活动按 ID 连续分页，且已答复请求不再可操作。未做真实窗口分页失败注入、精确像素偏移或切换期间的迟到响应验收。两端窗口已退出。

### Chat 实时状态、工具分组与 Composer 入口

- **C-03-AC-01／C-05-AC-01，NATIVE-ONLY。** 对照 Electron 的 `chat-timeline.ts`、`chat-tool-command.ts` 和 `chat-view.tsx`。macOS Native 主应用使用隔离 Workspace 和本地 Codex 协议样例。发送后观察到「正在思考」及「已工作 0s」到「已工作 8s」；两条连续工具归成读取与搜索一组，完成后显示「工作了 10s」，最终回复独立可见，展开可重新查看工具组。领域回归覆盖正文分组边界、待回答交互及最终回复的归属。滚动实现已接发送锚点、按实际行高补足短回复空间和上滚解除锚点；尚未完成与 Electron 的长流式输出、连续动效及手动滚动矩阵。

- **C-05-AC-01，双端局部验收。** macOS Electron 与 Hearth Native 主窗口使用隔离 Workspace 和同一 Codex 协议样例。展开工具组后对照紧凑动作行、图标、圆弧树线、文件路径及摘要。复合命令在两端呈现读取、搜索、列出、运行四行。Native 在搜索与运行之间切换时只显示一份「命令／输出」；两端均从文件路径打开同一文件。Go race 检查和 Native 签名开发构建通过，两端验证实例已退出。非 Shell 卡片、代码高亮、Diff 预览及完整状态／动效矩阵仍待验收。

- **C-03-AC-02，NATIVE-ONLY。** Electron 的 `setTimelineDisclosureExpanded`／`setToolGroupExpanded` 在手动展开时暂停跟随并保存行锚点。Native 的 `chatTimeline` 将标题所在的虚拟行交给 MyGo 列表保留位置。macOS 隔离主窗口用一条带复合命令的长回复实测：从底部展开轮次时原先贴着视口上缘的标题保持可见，继续展开工具组时标题留在原处，收起后「滚动到底部」返回最后一段。Electron 实测展开同一工具组，但隔离数据中的最终回复与 Native 不同。最终开发构建和 Go race 检查通过。滚动条／键盘接管、流式恢复和减少动态效果未完成双端实测。

- **C-04-AC-01，局部双端实测。** 原版入口为 `chat-markdown.tsx`、`chat-file-links.ts` 和 `website-link-{icon,label}.tsx`。Native 在 `chat_markdown.go`、`chat_links.go` 共享用户消息和助手回复的文件与网址渲染。macOS 隔离主窗口观察到用户内联引用、文件类型图标、目录图标和测试站点声明的 SVG favicon。两端点击用户消息里的文件链接打开同一个文件，Native 定位到第二行。Native 点击测试链接打开工作台浏览器，公开裸网址显示 Example Domain，自定义链接文字保留。Go race、签名构建、私网边界与 favicon 缓存检查通过。外部文件在 Native 通过系统文件管理器定位，旧版的应用内授权预览、SSH 操作和全部图标格式仍待验收。
- **E-02／E-11，NATIVE-ONLY。** 在主应用打开加号菜单，输入 `/init` 后按 Return 插入原版提示词。输入 `@chat-ref` 搜索到隔离 Workspace 文件，Return 选中后焦点回 Composer。提交后 SQLite 分别保存正文和文件引用，协议样例正常完成。当前文件引用在附件区展示。外部文件／图片、内联节点、目录与其他上下文、完整 Slash 资源和命令动作仍待迁移。

### 2026-11-13 — A-01-AC-01 settings sidebar navigation

- Compared the running Electron and Native main windows in Simplified Chinese. All four group labels and eleven entries match in order, label and icon. The first group label (常规) is present in Electron above 通用. Compared the sidebar screenshots at the default scale.
- In the isolated Native instance, selected each new destination: Keyboard Shortcuts, SSH Hosts, Plugins, Skills and MCP. Each opened its own title-only page as requested. Also opened Archived Chats and returned to General. The existing pages retain their content; empty pages add no search results.
- Native command tests and the macOS app build passed. A-01-AC-01 remains unchecked: the five title-only pages still need their product flows. Full search, restoration and responsive acceptance are outside this sidebar change.


<a id="native-skills-settings-parity"></a>

### 2026-11-13 — Skills discovery and Settings (A-11)

- **A-11-AC-01:** Electron and macOS Native main windows used equivalent isolated home fixtures. Both discovered the Claude Code, Codex, OpenCode and Pi entries, showed the shared Skill once with four Provider badges, and classified the Claude cache entry as a plugin and the synced entry as built-in. The packaged Go Runtime returned 13 Skills and no failures with the installed CLIs. The domain suite checks shared-path ownership, account-specific directories, same-name precedence, partial failures, and oversized files.
- **A-11-AC-01, Finder launch regression:** Electron resolves the login shell PATH before dispatching Skills discovery. The Native Runtime now resolves it once for local CLI operations, while workbench reads can proceed. Opened the rebuilt and signed macOS arm64 app from Finder. Settings → Skills showed 90 entries and no partial-failure notice. Codex and Pi each had results when selected, and the Pi results remained available after refresh. The validation instance exited normally. With isolated data, the packaged Runtime also found Skills with a system-only inherited PATH and a login profile supplying Homebrew. A shell that exceeded the five-second deadline fell back to the inherited PATH. Project list requests completed before the probe in both cases. Runtime race checks passed.
- **A-11-AC-02:** Compared the two Skills pages and the shared Skill's Markdown detail. Native source filtering, Settings search with Enter and row focus, and Escape from the actions menu and detail were exercised. The exact animation, window and platform matrix has not been verified.
- **A-11-AC-02, Skills overview:** Compared the Electron and rebuilt Native main windows in dark mode, Simplified Chinese, and the default UI font, using the same installed Skills. Both showed 90 Skills and 65 personal entries. Compared the heading, search, filter spacing, group heading, row typography, and the right-aligned Provider menu with brand icons. In Native, Arrow Down and Enter selected Claude Code and restored trigger focus. Combining it with the built-in filter produced 14 results, and an unmatched search showed the empty state. The Add Skill dialog opened and Escape returned to the list. Native uses the requested square row hover and omits update controls and badges per the Skills update decision. Go UI and command tests and the signed macOS build passed. Narrow-window, alternate-font, and full animation checks remain open.
- **A-11-AC-02, Skill detail, macOS:** Compared the Electron detail source and supplied reference against the signed Native workbench with an isolated Skill and install record. Verified the collapsed repository link, expanded label/value alignment, local Chinese timestamps, visible disclosure control, and Escape back to the list. Native omits update status. External link navigation and the full theme and window-size matrix were not exercised.
- **A-11-AC-01, built-in provenance:** The Native Runtime used an isolated home and the installed Codex binary to discover `skill-installer` as `builtin / codex`. The Settings list and detail localize Provider-owned built-in labels from the Runtime kind. Claude account-synced content and package provenance retain their own source labels. Pi synthetic built-in metadata and package metadata were checked by protocol replay. The signed Native Settings dialog displayed “Codex 内置” in both collapsed and expanded states, with no update-status row.
- **A-11-AC-03:** In the Native main window, disabled the shared Skill, restarted and observed that it remained disabled. Created a personal Skill from the Settings dialog and observed the generated Markdown in its detail. Opened the file-action menu and navigated from the built-in Skill to its owning plugin. Domain checks cover duplicate creation, stale ID rejection, persisted enablement, and explicit invocation of a disabled Skill. Native file launching, clipboard and live Chat invocation have not been exercised in the desktop comparison.
- User scope excludes automatic and manual update checks and installation of updates in Native. Electron remains the reference for the other behaviors.
- The Native Add Skill entry and its creation RPC were subsequently removed at the user's request. The earlier creation checks describe the previous build.

## Native Chat Timeline Scrollbar

- **C-03-AC-03／C-18 局部双端实测。** Electron 的 `ChatDetailsLayout` 与 `chat-details-panel.css` 将滚动视口跨过两列，消息和 Composer 留在第一列。Native 的 `chatContent`、`chatTimeline` 让同一 MyGo 虚拟列表占满 Chat，只为内联详情缩进消息宽度，并按实际 Composer 高度留出底部空间。
- 两端 macOS 主窗口使用隔离长会话、深色及相同窗口尺寸；详情展开时，截图均显示滚动条在 Chat 外侧右缘并延伸至 Composer 旁。Native 通过工作区信息开关收起和重开详情，消息与 Composer 随对话栏重排；实际点击返回底部，确认到达最新回复且按钮消失。
- **NOT-RUN：** Native 桌面工具对坐标滚动和拖拽返回 `noWindowsAvailable`，详情收起时的滚动条稳定帧、窄窗口及右侧工具区下的滚动条交互仍待补验。C-03-AC-03 保持未勾选。

## Native Composer Action Drawer

- Electron 主窗口使用隔离长会话，通过「＋」确认原版内置动作和插件／Skills 菜单。参考 `chat-composer.tsx` 的动作选择及 `chat-composer-menu.tsx` 的布局、焦点和滚动策略。
- **E-11-AC-01，局部双端实测。** macOS 主应用用同一长会话和相同深色窗口检查抽屉位置。Native 复用了原版的横向内缩、相同行内标题与描述、上圆角、滚动遮罩及输入框前景层。Native 按系统减少动态效果设置跳过位移和淡入淡出。原版这层抽屉由触发状态直接挂载；Native 加入了可反向的短过渡。窄窗口及连续动效尚未完成两端验收。
- **E-11-AC-02，NATIVE-ONLY。** 实际操作「＋」、方向键、Escape、Enter 和 Tab。方向键移动选中行，Enter 选择初始化后插入原提示并回到输入框，Tab 打开系统文件选择器。悬停和窗口外部点击仍待补验。
- **E-11-AC-03，NATIVE-ONLY。** 主窗口看到真实插件／Skills 结果，选择会话状态显示会话 ID 和上下文用量，MCP 经 Codex 请求显示真实空列表，附件通过系统选择器导入隔离草稿。压缩进入进行中，停止后 SQLite 和界面均显示已停止。成功压缩、真实 MCP 非空状态、不同 Provider 的原生命令和附件发送仍待验证。Runtime 领域回归覆盖附件作用域，另一 Chat 无法解析已导入附件。

## Native Chat Attachment Presentation

- **E-03／C-04，局部双端实测。** 用 Electron 和 Native 的 macOS 主窗口分别导入隔离 TXT 文件和 PNG。原版草稿在输入区上方展示横向附件栏，文件显示图标、名称和类型，图片展示缩略图；已发送的附件在正文上方靠右排列。Native 通过共享附件栏按草稿、消息两种尺寸展示，图片读取复用 Runtime 的会话归属和大小校验。
- Native 实测一次发送同时含 PNG 与 TXT 的消息。消息正文上方出现两项附件，草稿栏清空，隔离 Codex 协议样例返回完成；持久化记录为 `done`，保留两项附件。从草稿和已发送消息都打开了图片查看器，并在已发送消息里放大至 125% 后按 Escape 关闭。
- **NOT-RUN：** 窄窗口横向滚动、悬停移除、拖拽平移和下载未完成本轮实机验收。E-03 和 C-04 保持未勾选。


<a id="composer-reference-search-and-pointer-selection"></a>

### Composer reference search and pointer selection

- **E-02-AC-01，局部双端实测。** Electron `chat-composer.tsx` → `chat.action/files.search` → `packages/runtime/src/chat-resources.ts`。Native `chat_composer_menu.go` → `chat.files.search` → Chat 所属 Workspace → `FileHostRouter`／Relay。两端用 macOS 主应用、同一隔离 Git 仓库，`@desk/rend` 均先返回 `renderer apps/desktop/src`，再返回 `chat.tsx apps/desktop/src/renderer`；`@ignored` 均无候选。Go 领域测试覆盖空查询、忽略规则、已跟踪的忽略文件，以及远端绑定不读取本机候选。真实 SSH 主应用及跨语言排序边界未实测。
- **E-02-AC-02，NATIVE-ONLY。** 在 Native 主应用按 Tab 选择目录，显示 `apps/desktop/src/renderer` 引用且焦点回 Composer；存储入口写入 `pathKind: directory`。本轮未验收提交和恢复。
- **E-11-AC-02，NATIVE-ONLY／TEST-ONLY。** Native 主应用中，「＋」打开后方向键会更新高亮；临时无窗口验证使用真实 Composer 构建函数和 MyGo 指针事件，确认跨行移动更新选中项、鼠标静止时不覆盖新选择、同一行内重新移动可接管。临时验证代码未保留。桌面工具的坐标操作返回 `noWindowsAvailable`／ScreenCaptureKit `-3811`，未取得可重复的双端真实鼠标验收；条件保持未勾选。


<a id="native-composer-and-user-message-edit"></a>

### Composer 内联编辑与用户消息

- **E-02-AC-02、C-04-AC-02，局部双端对照。** 两端 macOS 主应用用同一隔离项目，从 `Check @chat-ref` 按 Tab 插入文件。Native 正文显示短标签和文件图标，发送后的正文在同一位置提供文件链接。附件包装与 UTF-16 范围有 Go 领域测试覆盖。Browser 标注卡片、导入历史矩阵和全部操作未验收。
- **E-01-AC-01，NATIVE-ONLY。** 在正式 Composer 中输入列表、行内代码和 Go 围栏代码。移开光标后可见项目符号、行内代码背景和 Go 关键字高亮，发送后正文保留对应内容。输入法、跨引用剪贴板、深色及窄窗口场景待实测。
- **E-01-AC-01，Markdown 输入回归，NATIVE-ONLY。** macOS 签名主应用中输入三个反引号，截图确认立即出现一块有内边距的全宽圆角代码区域，光标在区域内。实际输入两行并按 Enter，未发送消息；⌘Z 撤销第二行输入，保留代码块及第一行。随后在行内代码中编辑，确认正文正确。等待异步解析时保留可重定位的格式；未逐帧录像核对闪烁。
- **E-01-AC-01，TEST-ONLY。** 对截图中的软换行场景，用嵌入式 Markdown parser 复现第二行尾部删除期间首行行内代码格式被丢弃。修正过渡渲染后，删除单字、清空第二行、以及后面还有其他段落的场景均保留首行格式。未重启主窗口观察逐帧显示。
- **E-01-AC-01，TEST-ONLY。** MyGo Textarea 在 IME 预编辑期间曾停用整个输入框的行内替换。调整后用模拟预编辑验证跨行和同行的行内代码、文件引用、光标映射及预编辑区命中。Native 桌面包测试和依赖补丁反向校验通过，微信输入法实机复测待做。
- **C-11-AC-01，NATIVE-ONLY。** Native 正式窗口连接隔离 Codex 协议样例。已实测发送带文件引用的消息、重启恢复独立编辑草稿、取消后保留原文、编辑重发后清空新版本 Composer，以及三个版本之间切换并恢复原文件链接。领域测试验证不接受无关版本且两边的独立主草稿不互相覆盖。真实 Codex 和其他 Provider 未验收。
- **E-04、E-07、E-11、C-17，实现记录。** 文件型 Skill 采用与引用相同的草稿范围，并在发起时重新校验可用性；新增已发现命令的菜单插入和能力缺失提示。命令仍受现有 Provider 适配范围约束，Provider 原生派发和全平台剪贴板待验证。

<a id="native-chat-user-stop"></a>

### 用户主动停止 Chat 响应

- **C-10-AC-01，局部双端对照。** Electron 主窗口用本地 Codex 按「停止响应」，时间线显示「工作了 10s」「你在 10s 后停止了」。签名 Native 主窗口用隔离 Codex 协议样例（确认中断延迟 1.25 秒）点击同一按钮，显示「工作了 11s」、保留部分回复、显示「你在 11s 后停止了」，没有错误行。Native 用 Escape 停止后保留草稿和暂停的队列；关标签重开后仍可见同一停止记录、草稿和排队内容。
- **C-10-AC-01，TEST-ONLY。** Runtime 的 SQLite 回归覆盖启动中取消、流式响应中断和独立 Provider 失败；检查停止只产生一条属于该轮的记录，保留已收到的内容，耗时截止于点击，队列不继续发送。相关 Go race 检查及 macOS 签名构建通过。启动中取消及真实失败未做两端窗口对照，AC 保持未勾选。

<a id="native-chat-plan-questions-and-tasks"></a>

### Chat 计划、问答和轮次任务列表

- **C-08-AC-01，局部双端实测。** 同一 native 工作树的 Electron 和 macOS arm64 签名 Native 主应用，在隔离本地 Workspace 和简体中文下用真实 Codex 生成计划。Electron 原版显示可下载的计划卡片，并将 Composer 换成「实施此计划？」。Native 实际点击「跳过」恢复 Composer，计划仍留在时间线；后续计划重开仍显示确认面板。重建后截图确认两个编号在圆形徽标中居中、反馈框有编辑图标且空态显示「跳过」。点击「在新 Chat 中实施此计划」后，新标签收到完整计划，真实 Codex 回复 `PLAN_VALIDATION_OK`，源会话的 SQLite 记录绑定新 Chat 和消息。
- **C-08-AC-01，发现差异。** 实时完成的计划已有持久化请求，但测试窗口切到前台后换场未即时完成；重开可以恢复。补充动画结束帧调度。计划卡片标题、复制／下载和展开按钮按原版入口调整，后续需核对实时换场、快速切换、减少动态效果及失败恢复。未把重开能恢复计为实时换场通过。
- **C-07-AC-01、C-15-AC-01，实现记录。** 从 `chat-interactions`、`chat-plan-card`、`chat-plan-actions` 和 Electron Provider 的事件消费链迁移到 `chat_composer_surface.go`、`chat_plan.go`、`chat_turn_rows.go` 和 Go Runtime 的 Chat 投影。Claude、OpenCode、Pi 接入各自的原生对话协议；任务步骤单独按逻辑轮次存储。真实 Provider 的完整问答、任务进度与中断／恢复矩阵未验收，复选框保持未勾选。
- **C-08-AC-01，NATIVE-ONLY 补验。** 补帧后的签名主应用已在真实 Codex 计划完成时自动换场，反馈输入区获得焦点。点击「是，实施此计划」后同一 Chat 收到续办指令并回复 `SAME_CHAT_PLAN_OK`；另一轮输入反馈后，尾部按钮由「跳过」切成发送，Enter 提交并生成含 `FEEDBACK_PLAN_OK` 的修订计划。SQLite 回归验证：实施请求未结算时拒绝竞争操作，Runtime 启动后释放已失效的实施占用，保留原计划和反馈草稿。新 Chat 中断自动回焦源标签的最后调整仍待实机验收。
- **C-07-AC-01，NATIVE-ONLY 补验。** Native 正式窗口收到真实 Codex 的两道题。选择 Blue 后去第二页，选择 Coffee 提交后真实 Codex 确认两项；随后展开对应轮次和已回答问答，确认显示题目、选项和描述。另一轮等待时点击「停止响应」，历史显示「已中断」，焦点回到 Composer。Claude 的 `stream-json` 初始化和 Pi 的 `get_state` 已由本机 CLI 验证；这不是两端完整功能验收。
- **C-15-AC-01，NATIVE-ONLY 补验。** Native 正式窗口用真实 Codex `update_plan` 更新两项任务，完成后在当前轮展开，看见两个已完成条目；SQLite 有该轮的最终快照。随后按 Electron 生产组件调整任务标题行、计数、状态图标和展开布局，最终样式及流式中间态仍须与 Electron 主应用复验。


<a id="native-richtext-composer-20261114"></a>

### 2026-11-14 — Native richtext Composer

- **E-01-AC-01 与 E-06-AC-02**。以 Electron 的 `chat-composer.tsx` 键盘和输入层为基准，Native 主 Composer 与历史消息编辑改用 MyGo `EditorBase`。验收要求包括编辑器与持久化内容一致、普通 Enter／Shift+Enter／代码块 Enter 各自处理、微信输入法组合与选词不误触发提交，以及改宽度或主题后保留选区和撤销。E-06-AC-02 原有 Textarea 的证据保留，新输入路径待复验。
- **E-01-AC-01，NATIVE-ONLY**。macOS arm64，浅色、简体中文，`3b564f67` 加工作树改动，正式签名应用与隔离 Git Workspace。粘贴三个 ASCII 反引号出现空圆角代码块，粘贴第一行并按 Enter 后可输入第二行，SQLite 无新消息。单独实测 Go 围栏中的 Enter，首轮 Chroma 因未指定 root 状态崩溃，修正后重新构建并复验。输入行内代码后 Shift+Enter，修改第二行并观察到首行代码保留圆角背景，SQLite 保留反引号及换行。实体键在当前输入法下输出的是间隔点，未用该按键证明逐个反引号转换。中文 IME、逐帧观察及主题尺寸矩阵待验。
- **E-02-AC-01／02、E-07，局部双端实测**。同一隔离 Git Workspace，Native 与 Electron 均能用 `@README` 找到 `README.md`、用 Tab 插入并回到输入框。Native 修复布局宽度后实际截图确认光标位于完整引用右侧，粘贴后续字符时 SQLite 中是 `@README.md x`，引用范围仍为 0～10。另验收撤销、重启恢复、同名引用的结构化复制粘贴，SQLite 核对双引用 ID 和 UTF-16 范围。Go 回归覆盖 emoji、同名文件不同目录、撤销和计划来源。SSH、目录排序边界及真实发送待验，AC 不勾选。
- **E-03～E-11，IMPLEMENTED / NOT-RUN**。Native 已接文件拖放／图片与文件剪贴板、受管账号选择、OpenCode 与 Pi 命令检查、Browser 标注卡片及 Runtime 上下文格式化。仍须双端验收导入进度与取消、各 Provider 实际派发和配置、历史重发、队列失败恢复、布局动画及 Browser 标注等价数据。真实 Browser 标注入口按用户决定延后。两端隔离实例已退出。
- **检查**。相关 Go 测试及 race 检查通过，macOS 正式应用签名构建和 MyGo 补丁反向校验通过。仅改变 Go 契约映射，沿用 TypeScript 既有 Browser 标注字段。

<a id="native-chat-timeline-minimap"></a>

### 2026-11-14 — Native Chat TimelineMinimap

- **C-21，消息定位与对话概览，局部双端实测。** 原版入口为 `chat-view.tsx` 的 `TimelineMinimap` 与 `chat-minimap-layout.ts`。Native 在 `chat_timeline.go` 挂载 `chat_minimap.go`，使用虚拟列表的测量与估算值投影当前可见范围。点击或拖动按用户消息定位，打开问题和回复预览，并暂停自动跟随直到用户重新向底部导航。原版与 Native 均在 macOS 主窗口、简体中文、浅色和隔离数据下检查。
- **原版**。在可滚动的长对话中，详情占用导航空间时隐藏；关闭详情后显示标记。点击首条已加载提问，时间线从末尾移至较早位置。**Native**。签名构建 `851024f4` 加本轮改动。使用九条用户消息、不同长度的回复，实测收起详情后出现导航、首次跳到未挂载的消息、跨标记拖动、问题和回复预览、Home／End 和短对话隐藏后切回恢复。两端使用不同长对话样本，因此未判定完整对齐。
- 页面之前的读取位置由现有键控列表和历史加载流程保护。仍需用相同样本专项复测历史分页、持续流式更新、超长导航自身滚动、减少动态效果与键盘无障碍。Native 目前将导航公开为具名的一组按钮，原版另提供带百分比的滚动条语义。
- **Checks.** macOS signed build, desktop Go tests with race detection, regular shared UI tests, and focused shared overlay race tests passed. The complete shared UI race run was stopped after 200 seconds without a result.

<a id="native-archived-chats"></a>

### 2026-11-14 — Archived Chats settings

- **A-14-AC-01, macOS application comparison.** Both production workbenches showed the heading, full-width search, filter row, project counts, Provider cards, and archived timestamps. The first Native capture revealed that the Select trigger was constrained but its outer column still filled the row. The rebuilt application puts the two 192 pt controls 8 pt apart on the left, as in Electron. Native title search reduced the group count, a nonmatching query displayed the no-results message, and leaving and reentering retained the query and reloaded the inventory. Selected the project in the real picker and observed Escape return focus to its trigger. Window drag returned `noWindowsAvailable`; matched narrow-window and motion comparisons remain open.
- **A-14-AC-02 / AC-03, macOS application and isolated Runtime.** Native showed confirmation counts for a single item, a project, a Provider within a project, and all archived chats. The last confirmation included all three entries while the search displayed one. Cancelled all confirmations without writing. In Native, a copied Codex cursor without its Provider history produced the retry toast and retained the row; after removing that unusable cursor in the isolated database, Restore removed the row without leaving Settings and SQLite confirmed the restored state after exit. Separate signed Runtime RPC checks exercised actual deletion of a settled archived chat and refusal to delete the restored one. Race tests covered inactive versions, drafts, partial results and pending archive operations. A live Provider restore and final deletion through the UI remain unverified.
- **A-14-AC-04, macOS application and Relay protocol.** Electron showed its password prompt; cancelling revealed the partial-host warning and disabled bulk action. A Native fixture with an unreachable loopback endpoint kept local entries available, disabled project/Provider group deletion and Delete All, and preserved local entries after Refresh. A Relay protocol connection with separate SQLite stores verified ownership filtering, offline partial results, retry, restore on the owning host, and removal of a local mirror only after the host confirmed deletion. Successful SSH authentication and operations over a physical SSH transport remain open.
- **Build.** Native Go package and Runtime suites passed, along with targeted race checks, `git diff --check`, and the macOS signed bundle build.

<a id="native-settings-mcp"></a>

### 2026-11-15 — A-12 Settings MCP

Electron reference: Settings → MCP in the main application, `mcp-settings.tsx` → `provider.mcp.*` → `mcp-service.ts`, `mcp-edit.ts`, `managed-mcp.ts`, and `managed-mcp-proxy.ts`. Native entry: Settings → MCP in the main workbench.

- A-12-AC-01 — Opening Settings → MCP and using Settings search opens the page. Match list, count, grouping, filtering, refresh, per-instance controls, partial loads and retry across themes and widths.
- A-12-AC-02 — Add, inspect, edit, enable and delete native configurations for each eligible Provider through the form and JSON workflows. Preserve unrelated data and report conflicts. Partial writes and association retries affect only outstanding members after reopening or restarting.
- A-12-AC-03 — Create or adopt a managed HTTP entry, authorize in a system browser, close the dialog during authorization, reopen, cancel, revoke, and export a native entry. Verify callback rejection, credential isolation, and persistence with system secure storage.
- A-12-AC-04 — Start Chat and Terminal with every supported Provider and exercise the configured MCP service. Confirm session isolation, streaming, no replay, cleanup, and external OpenCode restrictions.
- A-12-AC-05 — Compare the two main applications with equivalent isolated data. Exercise resize, keyboard, focus restoration, interrupted transitions and reduced motion. Run Go checks, race, typecheck and macOS signed build, and report platform limits independently.

- **A-12-AC-01 / AC-02, partial macOS application verification.** In the Electron development workbench, observed loading, the Provider filter, and the Add dialog with form and JSON tabs, STDIO default and name guidance. In the signed Native workbench, Settings search opened MCP and a single STDIO add created a grouped row across Codex, Claude Code and Pi. Separate race checks used the installed Codex, Claude Code, OpenCode and Pi CLIs for add, edit, removal and supported toggles. Domain tests rejected an external modification without altering the file and recovered a partial grouped edit after reopening storage, writing only the outstanding member. Still open: equivalent two-application no-provider and partial-failure fixtures, and the complete edit/delete/retry matrix through the workbench.
- **A-12-AC-03, partial macOS application verification.** The two workbenches completed system-browser authorization with one controlled loopback OAuth server. In Native, the editor could close while the list showed authorization pending, and reopening showed the authorized state. Native revoke cleared the state and reauthorization survived an app restart using the login Keychain. SQLite had no plaintext fixture token. Domain checks cover forged state and cancellation followed by a late callback. The on-screen Cancel result, full adopt/export and manual client flows, older Electron records under their original Keychain permissions, and Windows/Linux secure-storage behavior remain unverified.
- **A-12-AC-04, Native-only and protocol verification.** In the signed Native workbench, four installed CLIs ran from Chat and Terminal against the controlled MCP service. The service received authenticated initialization and `tools/list` across those launches. Chat responses used a loopback model fixture. The installed Codex App Server exposed the scoped fixture tool while its native config stayed unchanged. Race checks covered binding isolation and no replay after a failed tool request. Real model-selected tool execution, complete streamed and reconnect behavior, and two-sided external OpenCode restrictions remain open.
- **A-12-AC-05, checks.** Go suites with race detection, opt-in installed CLI checks, workspace typecheck, and the signed macOS arm64 build passed. Windows and Linux secure-storage and host-bridge packages passed compile-only checks. The isolated macOS test workbenches exited. The equivalent-data comparison across window sizes, themes, keyboard focus and reduced motion remains open.
- **A-12-AC-01, Provider badge follow-up, NATIVE-ONLY.** Electron's MCP and Skills lists share the compact badge metrics `settings-provider-badge`. Native now uses one badge renderer for those lists and Skills details, with the dashed outline reserved for disabled Skill providers. In the rebuilt signed macOS app, compared the Codex badge in both Settings pages under the light Hearth theme and confirmed matching type, icon and outline sizing. Native desktop Go tests passed.
- **A-12-AC-01, edit icon follow-up, NATIVE-ONLY.** Electron uses muted foreground for the idle MCP edit button and standard foreground on hover. Native uses the same semantic colors through the shared ghost button. The signed macOS app showed muted icons under the light Hearth theme, and opening and closing the editor returned to the MCP list. Native UI and desktop Go tests passed.
- **A-12-AC-02, editor scrollbar follow-up, NATIVE-ONLY.** The Native MCP form viewport now spans the dialog width, matching the placement in Electron's `mcp-form-scroll`. In the signed macOS app, scrolling the existing HTTP editor showed the thumb at the panel edge, clear of the form fields, with the heading and footer fixed. Native desktop Go tests passed.
- **A-12-AC-02, editor loading follow-up, NATIVE-ONLY.** Native uses the same 24 pt Loading03 spinner as Electron's editor, with the shared one-second rotation and static reduced-motion state. In the signed macOS app, opening Pencil's edit dialog exposed the loading status and Cancel action, then rendered the form and Save after the read. Rotation timing and reduced motion were checked in the shared component source. Native desktop and shared UI Go tests passed.

<a id="native-sidebar-terminal-browser"></a>

### Native Terminal and Browser in the Workspace sidebar

- **S-08-AC-01 baseline.** Electron's Workspace layout persists main groups and sidebar placement separately. Native will use the user-specified top-right actions and keep Provider terminals in the main creation menu. Verify that every creation path opens the sidebar and leaves the main selection visible.
- **S-08-AC-02 baseline.** Verify mixed tool and resource selection, ordering and close fallback. Hide, resize, and switch Workspaces with a live terminal and browser, then verify persisted placement and URL after restart.

- **S-08-AC-01, macOS Native main window.** The top rail places New Terminal and New Browser between Source Control and the sidebar toggle. Both actions open a selected sidebar tab. The main creation menu showed New Chat and all four Provider entries, with neither standalone resource action. Launching a Codex Terminal, running both Quick Open creation commands, and opening a local link from the Chat context menu each placed the resource in the sidebar. Quick Open also revealed a hidden existing Terminal tab. The same Chat stayed selected in the main rail, and its Workspace Information action remained usable with a Browser selected. A workspace core test covers an active main File as well.
- **S-08-AC-02, macOS Native main window and persisted session.** A local shell retained its PID and exported variable across hiding, resource switching, and a round trip between two Workspaces. A loopback CEF page retained its form value across hiding, Source Control selection, a Workspace round trip, and keyboard resizing. The address occupied a separate row at 320 pt and shared the toolbar when widened. Closing a Terminal with a foreground command showed confirmation and Cancel kept the session. Closing a Browser selected the adjacent Terminal, and closing the last sidebar item hid the rail. Keyboard reordering survived restart with width, visibility, and selected tab. After restart the restored Browser loaded its saved loopback URL. Browser shortcut focus isolation and each Provider Terminal launch have yet to be tested separately on screen.
- **S-08-AC-01, 2026-11-17 placement update.** The user moved new Provider Terminal tabs to the main content area. The Native creation test invokes both production creation handlers and checks the validated Workspace snapshots. The Provider tab owns its selected instance and becomes the active main tab. The shell stays selected in the sidebar. This update was verified with Go tests.
- **Checks.** Core Go tests with the race detector, Runtime and desktop Go checks, workspace typecheck, macOS signed build, and strict signature verification passed. The test app used the normal macOS host environment and kept its Runtime, projects, and databases isolated. The test windows and loopback service were closed.

- **S-08-AC-03 baseline.** Electron's `header-toolbar.tsx` consumes the MorphingTabs width budget and folds trailing actions into its shared context menu. For the Native toolbar, resize the window or right sidebar and vary the tab count. Files, Source Control, New Terminal and New Browser should fold from the right and return in order. Chat Information and the sidebar toggle stay in place. Compare direct and menu actions, including availability, selected state, keyboard access and focus when the trigger disappears.
- **S-08-AC-03, NATIVE-ONLY.** The signed macOS main window showed all four controls with space available. Widening the right sidebar with the separator and adding another Chat tab exercised the successive overflow states, including the four-item menu. The fixed controls remained reachable. Arrow keys and Enter in More opened Files and new Terminal and Browser tabs; selecting Source Control updated the isolated Workspace's active tool. Widening the rail restored the inline buttons. Existing Go desktop and UI checks, the signed build, and strict signature verification passed. The isolated test window exited. Keyboard focus during a live resize with More open and an Electron side-by-side run were not independently verified.

- **G-01-AC-02, comparison picker interaction baseline.** The Electron comparison target picker uses Command for grouping, search and pointer/keyboard selection. In Native, verify the same selection path with one shared animated highlight across local and remote rows, immediate updates with reduced motion, and a separate checkmark for the applied comparison target.
- **G-01-AC-02, comparison picker follow-up.** In the signed macOS Native workbench, the comparison picker showed local and remote groups, a single active-row background, and a separate checkmark for the applied branch. Down changed the active row, and filtering by `origin` followed by Enter applied `origin/native`. The retained Command input test now also verifies that Enter dispatches the hovered action and that a stationary pointer cannot override the subsequent keyboard choice. The pointer tracking test ran headlessly because macOS window capture could not deliver pointer motion to the popup in this run. Reduced motion uses the shared MyGo animation preference. Continuous pointer motion and reduced motion were not observed in the desktop window. The isolated workbench exited.

- **G-02, working-tree summary baseline.** This Native follow-up adds the net line delta next to the Changes section heading, independent of the committed branch comparison. Verify that a staged edit followed by another working-tree edit to the same lines counts the final delta once, and that staging or unstaging without changing the final files leaves the totals stable.
- **G-02, Native working-tree summary.** In the signed Native main window, the Changes heading showed `+1 −1` while the same README replacement appeared in both staged and unstaged groups. After using Unstage, the unstaged group alone retained `+1 −1`. Restoring the fixture to HEAD produced Changes 0 and removed the line summary. The Runtime regression test covers staging, unstaging, a new text file, and a staged deletion followed by recreation. Go, targeted race checks, workspace typecheck and the signed macOS build passed. This is a Native product adjustment, while the top branch comparison still uses committed changes.

- **G-01-AC-02, comparison metrics baseline.** In the Native source-control header, changing the target to a diverged branch must keep commit and text-line metrics visible while the picker is focused, and binary files must not erase the text totals. A matching target with no committed changes continues to leave the summary empty.
- **G-01-AC-02, Native comparison metrics follow-up.** In a signed Native workbench with a 300 pt Source Control sidebar, a comparison one commit ahead with a text edit and a binary addition showed `↑1 +1 −1` after selection and while the branch picker was open. Choosing the current branch removed the zero metrics. A Git regression test verifies that uncommitted edits stay out of the Native branch comparison and binary entries preserve the committed text totals. Related Go tests, a targeted race check and the signed macOS build passed.

- **G-05-AC-02, commit generation control baseline.** Electron shares the commit editor across Source Control and the commit dialog. The overlay button uses a sparkle icon at rest, the shared spinner while generating, and a destructive Stop Circle on hover. Its tooltip opens on the left and explains disabled generation. Verify the Native spinner-to-stop swap and cancellation without disturbing the input or its draft.
- **G-05-AC-02, Native UI follow-up.** The signed macOS main window and its commit dialog expose the same overlay control and disabled reason. A headless render of that production control using simulated generation verified spinner rotation, the destructive Stop Circle on hover, spinner restoration on pointer exit, disabled tooltip visibility and a static reduced-motion indicator. The Electron implementation was compared in source. Real generation and cancellation were not rerun in the rebuilt window. Existing Go desktop/UI checks and the signed macOS build passed, and the isolated window exited.

- **G-01-AC-02, Changes menu follow-up.** Removed the Native-only file filter entry from Changes and its transient query, input and tree projection. Tree/List, Refresh, file actions, branch selection and history search continue to use their existing handlers.
  The signed macOS main window showed only Tree, List, Refresh and file operations in the Changes menu. The desktop Go suite and signed build passed.

- **G-04 / G-09, commit action menu baseline.** Electron's split button uses a right-aligned Context Menu with commit, toggles, push/PR, and pull/remote groups. Rows show matching icons, trailing command hints or checkmarks, and status-derived disabled states. Native must route Rebase and Push To through existing Git operations and keep the same keyboard, dismissal, and motion behavior as its shared Context Menu.
- **G-04 / G-09, commit action menu follow-up.** Electron and Native main windows used the same isolated Git workspace with a clean branch and synchronized upstream. Both exposed 16 actions in matching order and availability for that fixture. Native screenshots showed grouping, icons, trailing command hints and the sign-off checkmark. Direction keys skipped disabled items, Enter enabled amend and changed the primary button, and Escape dismissed the menu. Push To opened in both apps with the current branch filled and upstream tracking unchecked. No remote mutations were performed in the UI. The captures used different themes. Compact widths, continuous pointer motion, and reduced-motion playback remain unverified. Both isolated app windows exited.
- **G-04 / G-09, commit action behavior.** The rebuilt Native workbench kept an empty draft empty when entering amend and retained typed text across subsequent toggles. Real Git tests with temporary local remotes verified a merge fallback on divergence, configured rebase, strict fast-forward, and a sync that pushes the resulting merge. The generation input test verified that staging different content invalidates the result even with the same file summary, while an unstaged edit leaves a staged-only request valid. Desktop and Runtime Go tests, targeted race checks and the signed macOS build passed. The isolated window had no generation model selected. Menu actions during a live model request and remote actions from the window remain unverified.
- **G-06, history menu alignment.** The signed Native window showed a leading icon on all four actions, aligned labels, and a trailing checkmark for the selected view. The two view icons match Electron. The Native Clear and Refresh actions use the existing search-clear and Source Control refresh icons. Desktop and UI Go tests passed.
- **G-07-AC-01, create and switch branch.** Electron uses a fixed start point and one branch-name input. The signed Native window displayed the HEAD description, focused the blank field, and disabled Confirm until a name was entered. A duplicate name kept the dialog open for correction. Confirming the corrected name created the branch and updated both the sidebar and Source Control. Real Git tests also verified creation from a selected ref and preserved the worktree and current branch when checkout would overwrite local edits.
- **G-04-AC-01 / C-19, commit dialog alignment.** The Native dialog follows the Electron field order and starts with an empty message and working-tree inclusion enabled. In the signed Native window an isolated repo with one staged and one untracked file showed two selected paths by default and one after clearing the scope checkbox. A manual commit included only the staged file and preserved the Source Control draft. The fixture had no upstream or generation model. Push and generation were not exercised in this run.
- **G-09-AC-01, add remote dialog.** The signed Native window showed the repository and worktree description, labeled blank inputs, and a checked fetch option. A duplicate remote name kept both values available for correction. Enter submitted the valid form. In a local fixture, adding with fetch created the remote-tracking branch, and adding with fetch unchecked left the remote configured without fetching its refs.
- **G-01-AC-01 / AC-02, change disclosure and motion.** The signed Native window restored a folded directory after restart. An external stage of a previously visible file then opened its folded destination area and directory, revealing the file in the staged group. Regression tests cover disclosure after a move and compacted directory chains. The change list retains closing children only while the destination viewport is covered, moves surviving rows relative to the scroll anchor, and settles during scrolling or with reduced motion. Side-by-side motion playback, long-list scroll interruptions and reduced motion remain unverified on screen.
- **G-01, user acceptance.** After the rebuilt Native app restarted, the user reported that the discussed disclosure, refresh, and motion changes passed their hands-on checks and approved marking G-01 complete.
- **G-02-AC-01, discard scope.** The signed Native window showed the directory name and file count for a folder, and the relative path for a single file. Escaping the confirmations preserved both files. Real Git regression tests verify that a path moving out of its confirmed area rejects the mixed discard before any writes, and that discarding an unstaged rename removes the intent-to-add destination while restoring the staged source content. The 1,000-path limit remains pending.
- **G-02-AC-01, large selections, TEST-ONLY.** Electron's `source-control-actions.ts` batches explicit paths per RPC. Native's Source Control actions submit one `git.change` request, and the Go Runtime batches Git arguments under the repository lock. The signed macOS build from `7948c07f` plus the working changes handled stage, unstage and discard on 1,201 selected tracked files over the production RPC in a disposable repo. Discard restored each file and retained an unrelated untracked file. Go tests covered long Unicode paths, mixed discard exceeding 1,000 paths, an invalidated target at the end of the confirmation, and a failing stage batch that kept earlier changes and stopped before later batches. Go race checks, workspace typecheck and the signed build passed. Large-selection interaction and partial-failure presentation in the two main windows, SSH and other platforms were not run.

<a id="g-02-live-acceptance"></a>

### 2026-11-16 — G-02 Source Control acceptance

- **G-02-AC-01, PARITY-PASS (macOS).** Compared the built Electron and signed Native workbenches at 1100×780 in dark mode and Simplified Chinese using equivalent disposable Git repositories. The Electron Source Control panel dispatched through `changeSourceControlPaths`. The Native panel dispatched through `sourceChangeActions` and `openSourceDiscard` into `git.change`. In both main windows the folder action staged and unstaged 1,201 tracked files. The discard confirmation identified the folder and count. Cancel kept all edits. Confirm restored that folder and retained the separately staged content, the conflict and the unrelated untracked file. In both windows, discarding the working-tree version of `two-layers.txt` retained the index's content. The single-file delete named and removed only `outside.txt`. Staging the resolved `conflict.txt` removed its conflict row, retained the merge, and stored the exact resolved content in the index.
- **Partial failure and retry.** A required Git clean filter failed on one long path in a 1,201-file directory. Electron retained 1,000 staged files and displayed a Git error. Native retained 1,005 staged files and displayed its partial-completion message. Removing the filter and using the same folder action for the remaining files staged all 1,201 in both apps. The differing batch sizes reflect the transport limit in Electron and command argument budget in Native. A separate real Git test rejected a stale last discard target before changing any file.
- **Rename outcome and dialog retest.** Both workbenches offered discard on the unstaged rename. Electron left a separate add and delete for the intent-to-add fixture. Native restored the indexed source path and removed the unstaged destination, preserving the intended discard scope. Native now uses the shared Alert Dialog actions and localized number formatting. After rebuilding and starting the signed bundle through Launch Services, Escape preserved the folder and Confirm closed the alert and refreshed the change count without another input. The prior staged set remained intact. Results were checked in the real worktrees with Git. Temporary windows were closed after the run.
- **SSH and checks.** The built Native Relay performed stage, unstage and discard for 1,201 selected files over a real loopback OpenSSH connection with temporary keys, preserving the unselected file. This run exercised the Relay path, while the main-window checks used local workspaces. Electron build, Native signed build, Native desktop Go tests and Source Control race tests passed. Windows and Linux were not run in this macOS acceptance session.

<a id="native-project-management-completion"></a>

### 2026-11-17 — Native 项目管理补齐

验收沿用 Electron 源码行为与已有 Native 主窗口记录。本轮使用 macOS arm64、`78d946c8` 上的当前工作树、签名包内 Go Runtime、隔离的 SQLite／Git／SSH 配置。新增窗口操作因本机锁屏未验收。保留 Native 的 Enter 提交、项目菜单再次点击关闭、解绑后立即刷新绑定行。未启动 Electron。

| 条目 | 证据 |
| --- | --- |
| P-01 | `project_add.go`、`project_add_ssh.go` → `project.host.add` → Go Relay → SQLite。用隔离 loopback OpenSSH、临时密钥和独立远端 HOME，创建主机，确认远端非 Git 文件夹，再次导入得到同一个 Project 和 Workspace，克隆 file:// 测试仓库到远端目录。新增面板键盘、焦点和错误提示留待 Native 主窗口复验。 |
| P-02～P-04 | 沿用 [本地项目激活](#local-project-activation--2026-11-07) 与 [克隆与创建](#project-clone-create-2026-11-10) 的 Native 实际操作、窄窗口及 reduced motion 证据。Go 检查继续覆盖重复添加、初始提交、非空目录保护、失败后保留原 checkout 和重启恢复。 |
| P-05／P-12 | `project.refresh` 使用既有 Git 与 SQLite 同步，启动／聚焦后台接入。打包 Runtime 实际读取外部 git worktree add/remove，保留已经存在的 Workspace 身份。领域检查暂移走目录后标记 unavailable，移回后恢复相同 ID。查找不到自动图标后创建 favicon 可读取，更换／删除后不返回旧图；读失败的结果不再被 UI 固定缓存到退出。P-05 选择器的键盘／长列表和图标变化后的窗口显示待实测。 |
| P-09／P-10 | `project_commands.go` 挂载标签栏及溢出入口；成功保存后更新项目命令列表。打包 Runtime 验证 script.create/list，真实 loopback Relay 验证远端 package.json 命令发现、仓库同步和保留 checkout 的移除。绑定变化刷新历史入口并清除解绑 Workspace 的侧栏缓存。主窗口命令列表交互与活动远端 Agent 投影仍未验收。 |
| P-11 | `native_terminal.go` 在 Project 操作队列内接入 PTY 生命周期。真实 Ghostty PTY 测试中 project.remove.inspect 返回 running-terminal，project.remove 拒绝移除；已有领域检查覆盖活跃 Agent、脏草稿、取消及保留 checkout。实际 SSH Project 移除只释放应有的绑定和应用元数据，远端 .git 目录仍存在。已有 Native [确认、取消与恢复证据](#production-local-removal-route--live-verification-in-progress)。 |
| P-06～P-08 | 保留[已有侧栏验证](#native-project-sidebar-parity)。活动资源置顶、长列表边缘拖动和菜单相关的未测场景留在原条目。 |

#### 解锁后的 Native 主窗口复验

- **P-01**。从项目面板添加隔离 loopback SSH 主机，重启后用方向键与 Enter 选中主机。核对单行主机标签、来源切换按内容宽度展示、长路径在 Textarea 中自动折行且仍能打开相同路径。实际提交空路径并观察内联错误。首次信任弹窗显示本地化说明、主机地址和一条指纹。窗口试验使用与临时 sshd 公钥相符的独立信任库。签名包 Runtime 以全新数据目录运行时自动创建信任库的父目录，只确认一次指纹并落盘，后续 Relay 通道无需再次确认。实际打开非 Git 目录并激活 Workspace，从同一面板克隆 Git 仓库，验证源和目标 HEAD 一致。
- **P-05**。从项目编辑器搜索「火」，用方向键进入结果和移动，按 Enter 选中，焦点回到项目图标触发器。保存后侧栏显示新 Emoji。切回自动图标并在隔离项目加入绿色 favicon 后，主窗口侧栏立即显示绿色图标。
- **P-09**。在主窗口使用工具栏命令入口，对本地及 SSH Workspace 实际发现 package.json 命令、选中保存、检查列表和焦点，对照 SQLite 验证定义归属。
- **P-10**。本次复验覆盖已导入 SSH Workspace 的命令发现和保存。活动远端 Agent 投影仍待对应会话入口。P-06～P-08 未在这轮重验其剩余场景。

<a id="native-project-sidebar-recheck"></a>

#### 2026-11-17 — 侧栏与 SSH 绑定复验

使用签名 Native 主应用、隔离数据目录和真实 Git worktree。SSH 使用独立 OpenSSH 进程、密钥、远端 HOME 和 checkout。

- **P-06-AC-01**。在主 Workspace 启动真实 Pi Terminal 并打开 Chat，将项目置顶后核对两条入口仍在原 Workspace 下且各出现一次。折叠后两条入口以紧凑图标保留，快速反复折叠与展开后仍可用。悬停 Workspace 核对主工作树、分支名与路径，取消项目置顶后核对两个入口仍随原 Workspace 返回普通分组。沿用独立 Workspace 置顶、键盘排序与重启恢复记录。
- **P-07-AC-01**。在 32 个项目的侧栏将 P01 拖到内容区，未改变顺序。再拖到同级 P00 上方，主窗口显示 P01 在前。MyGo 离屏输入驱动正式侧栏滚动逻辑，验证指针静止在底部时后续帧继续滚动，移出侧栏后停止。边缘持续滚动使用离屏帧验证。独立 Workspace 与混合置顶拖拽及重启恢复沿用原 Native 记录。
- **P-08-AC-01**。Native 主窗口验证项目操作菜单快速关闭后重新打开，以及 SSH 仓库路径不存在时显示错误、保留路径并允许取消。在正式项目行用 MyGo 离屏帧补验 Tooltip 延迟显示和离开后退出，并分别开启和关闭减少动态效果。菜单入口、键盘焦点、退出与中断沿用上方 U-011 及项目菜单记录。项目编辑、命令、创建 Workspace 和移除确认沿用各条目的主窗口记录。
- **P-10**。绑定真实 SSH 仓库并进入其 Workspace，项目命令列表显示既有命令，也可发现并保存远端 package.json 中的 `npm run remote-check`。同步后解绑，SSH Workspace 从侧栏移除，本地 Workspace 仍显示两条已保存命令。SQLite 中绑定已清除，命令仍属原项目，远端 `.git` 保留。活动远端 Agent 的场景待 SSH Workspace 中相应会话入口接通后复验。

- **分段选择容器宽度**。Electron 的共享 ToggleGroup 默认按内容定宽。Native 的 SSH 仓库绑定移除整行宽度覆盖。远端添加项目、命令编辑及 MCP 编辑共用的横向分段组件在空间不足时换行。用 MyGo 离屏核对普通宽度下贴合内容、窄宽度下第二个选项换行且可点击。

- **W-03，创建来源复核**。Native 主窗口从 hearth 项目列出本地及远程跟踪分支，已在 worktree 检出的本地分支显示为禁用。abcd 的 Git 仓库只有 master。创建面板新增项目名称，按原版保留搜索前选中的来源以及复用选择，避免筛选隐藏已选本地分支后无法取消复用。离屏验证筛选后的表单操作，隔离 Git 仓库实际从非当前本地分支和远程跟踪分支创建两个 worktree，HEAD 对应各自来源。

- **W-03，创建弹窗调整**。弹窗桌面宽度由 384 pt 增至 448 pt，底部增加取消按钮。离屏点击验证正常表单和加载阶段均可取消，创建提交期间保持弹窗打开。

- **W-03，创建来源选中态**。分支行使用公共状态底色与对勾标识所选来源。浅色和深色主题离屏验证点击另一分支后选中底色随分支移动，Native 桌面和公共 UI Go 测试通过。

- **W-03，创建弹窗加载态**。初次加载引用时显示居中的公共 Spinner，保留读屏状态。离屏验证居中，相关 Go 测试通过。

- **W-07-AC-02，侧栏 Chat 标签**。Native 正式工作台使用隔离项目及两条历史 Chat，依次打开后主区保留两个标签，点击第一条切回原标签。退出后 SQLite 保留两个标签和活动项。Runtime 测试覆盖已打开的预览转为普通标签及重复打开保留身份。

- **P-07-AC-01，拖拽预览与原位放置**。项目、Workspace 和混合置顶拖拽使用跟随指针的卡片预览，源行淡出。预览指示和实际提交共用落点判断。离屏操作确认有效落点显示插入线，回到相邻的原位边缘时不显示且放手不会提交。Go 测试覆盖原位的两侧与实际移动。

- **P-08-AC-01 / W-07-AC-01，侧栏菜单操作栏**。签名 Native 主窗口以隔离数据验证浅色项目菜单与深色 Workspace 菜单。右键、Shift+F10、方向键、Return、Escape、置顶后高亮与焦点恢复通过，边界禁用和本地主工作树限制正常。实测打开并取消项目移除、本地 Workspace 移除和 SSH Workspace 解绑确认；SSH 用隔离的远端绑定记录覆盖入口，未执行网络解绑。Go 检查通过，测试实例已关闭。

- **项目间分隔线**。Native 深色主窗口隔离项目截图核对项目之间的内缩分隔线和半粗标题。折叠项目后确认子 Workspace 收起。签名构建和相关 Go 检查通过。

- **侧栏标题字重**。项目标题恢复常规字重，与 Workspace 和 Chat 一致。

- **项目管理审查修复，TEST-ONLY**。Go 测试用实际 Git worktree 与本地 Relay 验证远端 checkout 解除关联后重开、同一操作 ID 重试和后续重复打开，项目与 Workspace 身份保持一致。SSH 信任弹窗测试覆盖跳板机指纹与主机的对应关系，以及指纹不一致时回退。MyGo 离屏操作验证 Emoji 搜索结果跨分类按上下键及 Enter 选择。图标刷新保留旧图标直至新结果返回，Native 主窗口及真实 SSH 跳板链路本轮未复验。

- **远端项目重试与图标读取，TEST-ONLY**。同版本本地 Relay 和实际 Git worktree 验证打开其他客户端已登记、本机尚未同步的 Workspace，并保留其身份。图标缓存的读取和替换测试通过。远端写入后的激活重试及图标网络等待期间的主窗口交互本轮未实测。

<a id="native-workspace-ownership-audit"></a>

### 2026-11-17 — Workspace 与状态所有权复核

对照当前 Electron 源码和 Native `0e2f56c3`，复用已有 Native 主窗口记录。本轮在 macOS 运行 Workspace、worktree、Sidebar 和项目激活相关 Go 测试，覆盖 core、Runtime、桌面状态、工作台和 Runtime client。未新开应用窗口。保留 Go Runtime／SQLite 的状态所有权，按可观察行为验收。

| 条件 | 已验证 |
| --- | --- |
| W-01-AC-01 | Electron `app-store.ts` 与 Native `project_activation.go`／`file_autosave.go` 保存 Workspace 选择并按 Workspace 持久化。Native [本地切换与重启](#local-project-activation--2026-11-07)及 FE-AC-07 记录验证选中项恢复、切回仍有原草稿、磁盘内容未被改写。 |
| W-02-AC-01 | Electron `workspace-title.tsx` 与 Native `workspace_title.go` 保持两步选择。Native [标题选择实测](#project-presentation-and-title-navigation-2026-11-07)取消第二步后保留原 Workspace，随后选中另一 Workspace 并持久化。 |
| W-03-AC-01 | Electron `workspace-sidebar.tsx` → `worktree-manager.ts` 与 Native `sidebar_workspace_create.go` → `workspace_create.go`。Native [创建来源复核](#native-project-sidebar-recheck)及本轮 Go 测试验证本地创建、选中、占用禁用、筛选保留选择和取消。已有真实 worktree 验证本地及远程跟踪引用均得到正确 HEAD。 |
| W-04-AC-01 | Electron `workspace-sidebar.tsx` 与 Native `sidebar_workspace_actions.go` 用 `isMainWorktree` 区分主／关联工作树。`workspace.update` 的 Native 主窗口记录验证重命名只改变展示名，本轮领域测试验证身份和分支保留。 |
| W-07-AC-01 | Electron `workspace-sidebar.tsx` 与 Native `workspace_sidebar.go`／`sidebar_order.go`。复用[侧栏实测](#native-project-sidebar-parity)和[后续复测](#native-project-sidebar-recheck)，覆盖独立置顶、混合顺序、边界、键盘焦点与布局恢复。 |
| W-08-AC-01 | Electron `workspace-shell.tsx` 的 standalone 分支显示 `PlaceholderContent`。Native `main.go` 显示同一空态。既有最后一个项目移除实测验证清空选中 ID、保存 `standalone-chat` 并在重启后恢复。 |

实施前差异：

- **W-01／W-09**。Electron 在 `app-store.ts` 用切换代数使较早的异步响应失效。Native 生产入口 `file_autosave.go` 在忙时忽略随后点击，且 `main.go` 直接持有一次启动的 Runtime client。已有领域层的过期响应保护和恢复测试；仍需核对工作台快速切换、活动资源及连接重建后的恢复。
- **W-02／W-03／W-04**。Native 标题 Workspace 选项使用统一分支图标，缺 Electron 的 SSH 状态变体和共享移动高亮。Workspace 创建返回的 `Warning` 在 Native 成功回调中未读。Native Git 事件只在 Source Control 状态已初始化时更新侧栏分支；仍需验证未打开 Source Control 时的分支变化及 SSH 恢复。已有本地不可用路径恢复和远端重命名领域测试。
- **W-05／W-06／W-10**。Native 已有移除、解除关联与真实 Git 删除入口。两种移除在 `commitSidebarWorkspaceRemoval` 共用只寻找同项目主工作树的回退，Electron 还寻找同项目其他可用 Workspace、其他项目。Native 弹窗未显示未合并警告、刷新和 `PreservedBranch`，删除分支由已存 Workspace 分支驱动。解除关联须按远端规则显示阻断，复核桌面缓存释放和实际重启后远端 checkout 保留。
- **W-07／W-08**。历史分页和会话行裁剪已接线。全树虚拟化、滚动锚点、远端活动和归档／删除的剩余验收仍开放。空 Chat 迁移已有事务和 Workspace／上下文校验；Electron 按源标签是否预览分别插入，Native 的 `chat_move.go` 始终按普通标签插入，目标执行主机及失败后的会话归属也需复验。
- **W-11**。Native `workspaceHoverDetails` 已显示路径及 SSH 状态，`sourceChatDetails` 已显示 Git 摘要。Electron `chat-details-panel.tsx` 的详情操作仍有缺口，包含路径复制、外部应用／仓库、打开终端和创建 PR。

<a id="native-workspace-ownership-implementation"></a>

### Workspace 状态所有权实施与验证

| 条件 | Native 实施与验证 | 后续验证或依赖 |
| --- | --- | --- |
| W-01 | `file_autosave.go` 在已有导航结束后处理最近一次侧栏选择，保留耐久写入的串行顺序。沿用 W-01-AC-01 的草稿与重启实测。 | 主窗口快速切换时的 Provider、PTY、Browser 和 SSH 资源。 |
| W-02 | `workspace_title.go` 复用 `MorphPopover` 的共享高亮，显示 SSH 状态。TEST-ONLY：生产标题入口离屏验证不可用项过滤、键盘选择和退出焦点。 | 主窗口指针移动及减少动态效果。 |
| W-03 | `sidebar_workspace_create.go` 显示创建警告并区分确定失败与 SSH 结果未知。TEST-ONLY：实际 Git worktree 通过同版本本地 Relay 创建。 | 真实 SSH 环境的警告、重试和激活。 |
| W-04 | `file_explorer_shell.go` 在 Git 订阅启动和收到变化时刷新分支标签，主工作树身份仍按 `isMainWorktree`。 | 主窗口关闭 Source Control 后改分支，及 SSH 断线恢复。 |
| W-05／W-06 | `project_activation.go` 与 `sidebar_workspace_actions.go` 共用回退、检查刷新和按 Workspace 清理。TEST-ONLY：回退顺序、本地实际 Git 删除、远端 checkout 解除关联时保留磁盘并移除本地投影。 | 主窗口缓存释放及重启后的完整回退、真实 SSH 解除关联。 |
| W-07-AC-02／AC-03 | `sidebar_chats.go` 裁剪离屏树块，保留可见滚动锚点。Relay 可读历史，桌面保存标签。真实 SSH、真实 Provider 归档和动效证据见[侧栏历史复验](#native-sidebar-history-recheck)。 | 远端 Chat 实时执行及远端 Provider Terminal（T-09）仍缺生产链路。 |
| W-08 | `chat_move.go` 原子更新 Thread 和两端标签状态。TEST-ONLY：迁移源预览只替换目标预览，保留 Thread 及草稿。主窗口激活失败路径采用 Runtime 已提交的源快照。 | 主窗口迁移／失败恢复，以及 SSH Workspace 的 Chat 执行依赖。 |
| W-09 | `supervisor.go` 在 Runtime 子进程退出后重建连接，`workspace_recovery.go` 刷新工作台选择和订阅。TEST-ONLY：子进程与同一 SQLite 验证恢复，确认未收到应答的写入不会重放。原 Runtime 的本地 PTY 已终止，恢复后的标签重新创建 PTY。 | 主窗口故障恢复、跨 Workspace 资源及草稿。 |
| W-10 | `workspace_remove.go` 操作前复核实时分支，并返回保留分支的结果。TEST-ONLY：使用真实 Git 验证过期确认拒绝、删除和保留，离屏验证保留目录后取消分支删除选择。 | 主窗口未合并警告、阻断刷新及分支保留反馈。 |
| W-11 | `source_chat_details.go` 接入项目路径、SSH 状态、复制、外部应用、GitHub 仓库和本地 Terminal。 | 主窗口操作待验。PR 当前打开 GitHub 比较页，Electron 的应用内 GitHub Tasks 仍待接入。 |

macOS 通过 Runtime 与 Native Go 测试、相关 race 检查、workspace typecheck 和 Native 签名构建。生产 Runtime 的项目创建、克隆、激活和重启恢复集成测试通过。

<a id="native-sidebar-history-recheck"></a>

### 2026-11-17 — W-07 侧栏历史复验

- **AC-02，NATIVE-ONLY + TEST-ONLY**。签名 Native 主工作台通过隔离数据运行生产历史入口，逐页读完 60 条。注入第二页读取失败，确认第一批 8 条和原游标保留，恢复后用重试读到第二页，末页无下一游标。Native 离屏测试覆盖 80 条历史中段的裁剪、用户滚动，以及在视口上方加入再删除 4 条后可见 Chat 回到原位。分页和重试共用 Spinner，收起历史保留已加载页。已移除 Workspace 的迟到刷新只会丢弃该请求。
- **AC-03，NATIVE-ONLY + TEST-ONLY**。签名 Native 主工作台通过生产动作入口打开两个历史 Chat。SQLite 拒绝删除时保留同一会话和当前标签，归档后切到相邻标签，随后删除成功。重启后归档仍可查询到，已删除记录未恢复。Runtime 测试确认运行中的会话拒绝归档和删除。另在隔离 Native 主窗口用右键和 Escape 验证只关闭菜单、保留当前 Chat 并把焦点还给 Composer。菜单归档后相邻标签被选中，行按钮归档后立即折叠再展开不会让已归档条目重现。
- **AC-02，SSH**。签名 Native 主工作台通过本机真实 SSH 和生产 Relay 读取远端 SQLite 中的隔离历史。两页共 9 条，打开 Chat 读取远端正文，拒绝同一主机上其他 Workspace 的 Thread。重启桌面后恢复同一只读标签并重新读取正文。协议测试确认桌面只保存标签，未复制远端 Chat 记录。后台未选中的 SSH Workspace 不会因展开历史启动认证。
- **AC-03，Provider 与动效**。隔离启动真实 Codex App Server 和 OpenCode 本地服务，各自创建原生会话并由签名 Native 工作台归档。重启后分别从 Provider 读回已归档状态。主工作台动画采样确认胶囊在 Workspace 折叠前开始绘制，折叠后继续移动并完成。场景沿用上面的菜单、失败回滚和 reduced-motion 证据。两个 Provider 会话用于测试归档 API，未发起模型请求。
- **仍待验证**。真实远端 Chat 继续会话、活动及未读依赖远端 Chat 执行链路，远端 Provider Terminal 依赖 T-09。AC-02 保持未勾选。隔离测试窗口与服务已关闭。

#### 后续验收

| 条件 | 结果与覆盖 |
| --- | --- |
| W-02-AC-01／AC-02 | **PARITY-PASS**。原版 `workspace-title.tsx` 的两步选择、不可用过滤、SSH 状态和共享高亮，对应 Native `workspace_title.go` 与 `morph_popover.go`。沿用此前的 Native 主窗口确认实测。本轮用 MyGo 离屏执行实际标题入口，覆盖普通动画与减少动态效果、鼠标停在选项上时的方向键、SSH 状态的读屏描述、Escape 及 Enter 后焦点归还。 |
| W-05-AC-01 | **PARITY-PASS**。沿用 Native 主窗口的打开及取消确认记录。真实 Git 和生产 Runtime RPC 验证删除目录与保留目录这两条路径、阻断后复查、活跃 Workspace 回退、非活跃 Workspace 移除后选择保持、重启后不重新出现。领域测试覆盖同项目、其他项目和独立 Chat 的回退顺序。Native 缓存测试覆盖尚未加载完成的 Chat，并验证其他 Workspace 的视图仍存在。迟到的标签快照写入由 Runtime 的所属 Workspace 校验拒绝。 |
| W-08-AC-02 | **PARITY-PASS（本地业务条件）**。生产 Runtime 先拒绝无效目标分组并保留源 Workspace 和中文草稿，随后完成同一条空 Chat 的迁移。重启后原 Thread、中文草稿和预览标签均由目标 Workspace 恢复。主窗口激活失败路径及 SSH 条件仍开放。 |
| W-10-AC-01 | **PARITY-PASS**。原版 `workspace-sidebar.tsx` 的删除选项、未合并警告和阻断规则，对应 Native `workspaceRemovalDialog` 和 `workspace_remove.go`。操作实际离屏弹窗验证保留目录时取消分支删除、脏 checkout 禁止删除、刷新后确认可用、未合并警告和取消。生产 Runtime 使用实际 Git 拒绝含脏文件的删除，重新检查后删除；现有实际 Git 检查覆盖过期确认拒绝、保留占用分支及其反馈所用结果。 |

本轮以 Native 为验收对象，使用已有主窗口记录、离屏操作和生产 Runtime 进程。当前进程缺少 macOS 辅助功能权限，本轮未新开主窗口操作。SSH 未使用真实远端端点。

<a id="native-empty-chat-move"></a>

#### 2026-11-18 — W-08 空 Chat 迁移复验

- **AC-03，PARITY-PASS**。原版 `chat-view.tsx` 指定标题可迁移条件，`app-store.ts` 先提交草稿，再迁移标签和 Thread，最后选中目标。Native 通过 `workspace_title.go`、`chat.go` 和 Runtime `chat_move.go` 保持同一顺序。用基于 `0e2f56c3` 的 macOS 签名 Native 构建、两个隔离本地项目和生产 Runtime 操作主工作台。鼠标进入第二步后 Escape 返回标题触发器，原标签和中文／emoji 草稿未变。注入迁移 RPC 拒绝，修复了客户端将空回执当作已提交结果引起的崩溃。最终构建复测：显示错误、焦点回 Composer，使用同一入口重试。另只拒绝目标激活 RPC，确认源标签已移除，侧栏重新进入目标后恢复相同草稿。正常迁移直接切到目标。SQLite 和重新启动的主窗口确认 Thread ID、Tab ID、预览类型和草稿只由目标持有。用 Workspace 文件引用分别核对 Runtime 拒绝、两个标题按钮的禁用说明以及移除引用后恢复操作。两步过渡沿用 W-02 的普通和减少动态效果检查。相关 Go 测试、竞态检查和签名构建通过。隔离实例已关闭；测试启动器在关闭时报告 teardown watchdog，已通过独立重启和 SQLite 校验确认本场景的持久化结果。
- **AC-04，TEST-ONLY／未完成**。Electron `remote-workspaces.ts` 按源 Thread 定位 Relay，Relay 上的 `chat-manager.ts` 要求目标 Workspace 存在于同一存储。Native Relay 目前只开放远端 Chat 归档和只读历史，不能创建可继续编辑和发送的远端 Chat。Go 领域测试确认选择 SSH 目标会被拒绝且原 Thread 与草稿仍可迁移到本地目标；没有把拒绝当作 SSH 迁移通过。需先为 Relay 接通远端 Chat 写入与执行，再按所属主机迁移并复验。这个缺口不依赖 T-09。

#### W-03 SSH 创建验收

- **W-03-AC-02，PARITY-PASS**。原应用的项目行创建对照 `workspace-sidebar.tsx` 和 `worktree-manager.ts`，Native 入口为 `sidebar_workspace_create.go`，由 `remote_workspace_sidebar.go` 将请求路由到所属 SSH 主机。保留 W-03-AC-01 的 Native 主窗口和离屏记录。本次用签名 macOS 包内的 Runtime 与 Relay，通过本机回环上的真实 OpenSSH、公钥认证和独立信任文件连接隔离 Git 仓库。Git fetch 失败返回警告，仍可搜索本地分支，已被其他 worktree 检出的分支返回占用标记。以无效引用提交被拒绝且未创建分支，修正后重试成功。新 worktree 位于 SSH 端隔离目录，HEAD 与所选分支一致。同一操作 ID 返回原 Workspace，磁盘只有一个对应 worktree。生产 `ProjectActivation.Select` 选中该 Workspace，关闭并重启 Runtime 后由 `ProjectActivation.Load` 恢复同一 Workspace。相关创建弹窗离屏 Go 测试通过，SSH 阶段使用生产服务和激活代码，未重复打开主窗口。临时 SSH 服务和数据已清理。

#### W-01 切换及资源归属验收

- **W-01-AC-02，PARITY-PASS（生产状态和资源条件）**。原应用的 Workspace 切换与异步归属来自 `app-store.ts`；Native 由 `file_autosave.go`、`notifications.go` 和 `ProjectActivation` 提交。生产 Runtime 集成测试在隔离的 A 持有实际 PTY、Chat 和 Browser 标签，依次切换 B、C；随后请求无效目标，已保存的选择仍为 C。切回 A，原 Chat Thread、Browser 标签及地址仍归 A，且原 Shell 能读回切换前设置的环境变量。另用签名包与真实回环 OpenSSH，运行 Native `ProjectActivation.Select` 在本地和 SSH Workspace 间往返，再以 `Load` 验证重启保持 SSH 选择。期间修复了历史 Chat 激活先提交 Workspace 选择再写标签，以及新的侧栏选择可能被旧的保存后导航目标覆盖。Go 检查、目标竞态测试、生产 Runtime 集成及 macOS 签名构建通过。主窗口的连续快速点击、正在运行的 Provider 会话、CEF 页面实例和 SSH 活动会话仍未验证。

- **W-01-AC-03，NATIVE-ONLY / FAIL（快速导航）**。临时测试驱动使用 macOS 开发包副本、真实 Native 主窗口和隔离数据，在同一主线程回调中调用生产侧栏选择 B、C。成功试次窗口最终停在 C，Runtime 读取持久选择为 C；请求不存在的目标后仍留在 C，之后可返回 A。另一次在 Pi Terminal 未就绪后触发的切换没有在测试期限内落定，原因未定位。输入由测试驱动直接调用生产回调，未合成系统鼠标点击。
- **本地 CEF 与 Pi Terminal，NATIVE-ONLY / FAIL**。主窗口实际加载本机 HTTP 页面和 Pi Terminal。成功场景中切到 C 后页面隐藏，回到 A 恢复显示且沿用同一 CEF guest 和同一 Provider Terminal stream，HTTP 正文只请求一次。隔离包复跑也出现页面第一次打开一直加载、一次 Pi 探测在测试窗口内未就绪。以上为测试环境中观察到的问题，尚未定位原因。
- **SSH 活动会话，BLOCKED**。在真实 OpenSSH 和打包 Relay 的隔离 Workspace 上，通过生产 Runtime 请求附着 Terminal，返回 `REMOTE_EXECUTION_REQUIRED`。Native 的 `terminalWorkspaceAvailable` 目前只允许本地主机，`chat_execution.go` 也要求本地绑定。W-01-AC-02 已覆盖 SSH 导航和恢复。SSH 活动会话需在对应执行链实现后复测。

<a id="native-workspace-display-verification"></a>

#### W-04 分支与 SSH 展示验收

- **W-04-AC-02，PARITY-PASS**。对照 Electron 的 `workspace-sidebar.tsx` 和 Native 的 `file_explorer_shell.go`、`source_control.go`。macOS Native 主窗口使用隔离 Git 仓库，Source Control 与文件侧栏均关闭。从外部切到 `topic`，原 Workspace 的侧栏标签跟随分支，`isMainWorktree` 保持为真。用生产重命名回调设置自定义展示名，外部再切回 `main`，分支字段自动更新，侧栏继续显示自定义名称。
- **W-04-AC-03，PARITY-PASS**。通过真实回环 OpenSSH 和打包 Relay 打开隔离的关联 worktree。使用 Native 重命名流程设置展示名，验证断开和重新连接后的连接状态。暂时移动远端 worktree 目录，按生产 SSH 仓库同步路径刷新，原 Workspace 仍在并标记不可用。恢复目录再同步，同一 ID 恢复可用并保留展示名。测试驱动在真实 Native 主窗口调用生产回调，并读取侧栏消费的状态，输入未通过物理鼠标。测试窗口、隔离 SSH 服务和 Relay 已关闭。

<a id="native-workspace-detach-verification"></a>

#### W-06 SSH 解除关联验收

- **W-06-AC-01，PARITY-PASS**。Native 开发包副本使用实际 Git worktree、真实回环 OpenSSH 和打包 Relay。真实主窗口选中隔离 SSH Workspace，以生产草稿接口存入未保存内容。解除关联检查得到 `dirty-draft`，直接提交也被 Runtime 拒绝。清除草稿后在主窗口运行生产刷新和确认回调。检查恢复可用，确认后关闭弹窗、释放 Explorer 视图、清除侧栏记录，原桌面会话查询返回错误，选择回退到同项目主 Workspace。取消按钮用实际 Native 确认框离屏操作验证。活动远端资源的阻断沿用 Relay 测试，实际 SSH Terminal 仍属 T-09。
- **W-06-AC-02，PARITY-PASS**。关闭测试窗口及桌面 Runtime，停止测试 Relay，确认旧 Relay 退出后启动新 Runtime 并重新同步，观察到新的 Relay 进程。已解除关联项未重新出现，恢复的选择仍是同项目主 Workspace。远端 checkout 存在，分支、HEAD 和文件内容与操作前一致。相关 Go 测试通过，临时窗口、Runtime、SSH 服务和 Relay 已关闭。

<a id="native-resource-lifecycle-audit"></a>

### 2026-11-18 — R 系列资源创建与关闭复核

在 Native 提交 `6aaf32a9` 复核生产入口与已有实测。基准为 Electron 的 `workspace-shell.tsx`、`app-store.ts`、`application-shortcuts.tsx` 和 `browser-tab-view.tsx`。本轮未新开测试窗口，以下界面证据来自所链接的实际工作台验证。Native 主程序、Runtime client、core 和 runtime 的 Go 测试通过。

| 条件 | 生产链路、证据及剩余差异 |
| --- | --- |
| R-01-AC-01 · PARITY-PASS | Native `chat.go` 的 `createChat` 调用 `ChatService.CreateTab`，由 Runtime 原子保存 Thread 和目标分组的标签。既有隔离本地工作台在真实 Codex 上发送、续聊、切换并重启恢复，见 [Chat 实测](#2026-11-08--chat-creation-local-codex-execution-and-draft-recovery-partial)。 |
| R-01-AC-02 · NOT-RUN／缺失 | Native Runtime 从默认模型设置或可用 Provider 解析配置。仍需验证各 Provider／账号与默认值恢复。Electron 的 `createTab` 创建预览 Chat，Native 当前固定新标签。真实 SSH 历史可读，但 `chat_execution.go` 的执行要求本地绑定。 |
| R-02-AC-01 · PARITY-PASS | `terminal.go` 经 Runtime 启动或附着真实 PTY，由 MyGo／Ghostty 渲染。隔离 macOS 验证普通 Shell 的 cwd、输入、退出和失败后重试，四种 Provider 均实际启动；切换 Workspace 后仍是同一 Shell。见 [Terminal 验证](#native-terminal-core-audit)及[侧栏资源验证](#native-sidebar-terminal-browser)。 |
| R-02-AC-02 · NOT-RUN／DEFERRED | Provider Terminal 按原会话标识恢复的持久化已有真实 PTY 与 SQLite 测试。仍需用真实账号在主窗口重启验证。SSH Terminal 按 T-09 暂缓。 |
| R-03-AC-01 · PARITY-PASS | `browser.go` 创建 Workspace 持有的标签，CEF 打开真实页面。隔离 loopback 主窗口验证默认／Workspace 配置档、最近访问、切换保留表单、重启恢复地址、关闭后选中相邻项。见 [CEF 验证](#native-cef-browser-basics)和[侧栏资源验证](#native-sidebar-terminal-browser)。 |
| R-03-AC-02 · 缺失 | Electron 的 `browserPartition` 支持逐标签私密分区，`prepareNetwork` 按 Workspace 准备 SSH 网络。Native `openBrowserGuest` 只接受默认和 Workspace 配置档。 |
| R-04-AC-01 · PARITY-PASS | 用户指定普通 Terminal／Browser 进入右侧，Provider Terminal 保留主内容区入口。Native `main.go`、`file_explorer_shell.go`、`quick_open.go` 和 `terminal.go` 已接通。见 [S-08 工作台实测、Provider 位置调整和回归测试](#native-sidebar-terminal-browser)。 |
| R-04-AC-02 · 缺失 | Electron 为 `tab.chat`、`tab.terminal`、`tab.browser` 注册独立快捷键，并传递指定分组。Native 有快捷搜索命令，Chat 与 Provider Terminal 创建路径使用当前焦点分组，缺对应的独立快捷键及指定分组入口。 |
| R-05-AC-01 · PARITY-PASS | `closeTerminalTab` 经 Runtime 检查前台进程。实际窗口验证取消保留 Shell、确认后终止和移除，另有批量及迟到快照保护。见 [Terminal 关闭证据](#native-terminal-core-audit)。 |
| R-05-AC-02 · NATIVE-ONLY／NOT-RUN | `chat.go` 负责 Chat 草稿与停止检查，`file_close.go` 处理保存／丢弃，`browser.go` 在会话保存后释放已关闭页面，Diff 关闭释放对应视图。既有验证覆盖文件关闭取消／丢弃、Browser 相邻项和应用退出保存。仍需覆盖活动 Chat 关闭的取消／停止、脏文件单标签保存失败、关闭与跨 Workspace 异步结果交错，以及独立窗口关闭协调。 |

<a id="native-resource-local-follow-up"></a>

#### 2026-11-18 — R 系列本地补齐

基准仍为上节 Electron 入口。SSH Chat、Terminal、Browser 按用户指示本轮暂缓。使用签名 macOS Native 开发包副本、隔离的 Git 工作区、数据目录和 Provider 环境。普通 Terminal／Browser 保留右侧，Provider Terminal 保留主区，快速搜索仍通过原三个创建动作。

- **R-04-AC-02 · PARITY-PASS。** Electron `shortcut-registry.ts` 的三个创建快捷键已纳入 Native 的作用域注册并复用生产创建路径。主窗口按 ⌘⇧A、⌘⇧T、⌘⇧B，实际创建 Chat、右侧 PTY 和右侧 Browser，主 Chat 在创建两个右侧资源后保持选中。从 CEF 页面焦点另按 ⌘⇧B，观察新增右侧 Browser。隔离 SQLite 布置两个已有分组，通过主窗口「创建资源」菜单选择另一分组并创建 Chat，核对该组被选中、SQLite 中原分组仍保留原 Chat。生产创建测试确认 Provider Terminal 可显式指定另一分组，同时保留右侧 Shell 选中项。
- **R-03-AC-02 · PARITY-PASS。** 对照 Electron 的 `browserPartition`，CEF 隐私档按 Workspace 和标签使用内存请求上下文，关闭时释放。用 loopback 页面在默认档写入 localStorage 标记，切到隐私档读到空值。对第一个隐私档写入标记，第二个隐私标签仍为空。正常退出并启动签名包时恢复 URL 和隐私档，第一个标签的标记消失。关闭当前隐私标签后选择相邻标签。应用会话按原版保存 URL 元数据，CEF 隐私档不向磁盘保存站点存储。验收另修复含符号链接的数据目录使 CEF 误将默认档降为内存配置的问题。
- **R-01-AC-02 · TEST-ONLY。** Native 将成功提交的模型、参数和权限偏好保存到 UI 偏好文件，下一条新 Chat 按可用 Provider 目录读取，失效时交由 Runtime 决定默认配置。测试覆盖后到的较旧选择、重新打开偏好文件、模型失效和 Provider 被禁用。保留固定新 Chat 标签，避免连续创建替换尚未发送的草稿。各 Provider／账户的真实首次发送及主窗口默认配置重开未在隔离环境复验。
- **R-02-AC-02 · TEST-ONLY。** Runtime 的现有真实 PTY 恢复和精确会话参数测试覆盖关联的四种 Provider 参数。隔离工作台验证了普通终端重启后的标签恢复；本轮未使用日常 Provider 账号复验特定对话重启恢复。
- **R-05-AC-03 · PARITY-PASS。** 隔离主窗口经快速搜索打开 README、切到源码并输入草稿，关闭弹出保存确认。外部更改磁盘内容后点击保存，主窗口显示冲突并保留标签与草稿，磁盘保留外部版本。再关闭并选择放弃，仅移除文件标签，Chat 和 Browser 均保留。
- **R-05-AC-02 · 部分复验。** Native 关闭 Chat、Browser、文件和 Diff 时针对捕获的 Workspace ID 读取最新会话并移除原标签，Diff 等待保存成功后清理视图。在 Native 将本地终端移到独立窗口并运行前台命令。点击独立窗口关闭后，系统进程检查确认该命令继续运行；窗口观察工具超时，未能确认主窗口恢复输入。活动 Chat 取消／停止、跨 Workspace 异步结果以及独立终端交回仍待复验。

本轮隔离窗口和 loopback 服务已退出。Go 检查、目标竞态检查、macOS 签名构建及 `git diff --check` 结果见本轮执行输出。

<a id="native-resource-local-acceptance"></a>

#### 2026-11-18 — R 系列本地闭环验收

基准沿用本节的 Electron 创建、工作区持久化及 `terminal-manager.ts` 会话恢复。Native 使用提交 `6aaf32a9` 上的本轮工作树签名开发包。验证环境是 macOS arm64、隔离 Git Workspace A/B、SQLite、Provider 配置及凭据。实际安装的四种 CLI 连接受控回环模型端点，发送合成消息。受管账户使用隔离凭据；没有请求生产模型或登记日常配置的钩子。

- **R-01-AC-02 · PARITY-PASS。** 正式 Runtime 通过真实 Codex App Server、Claude Code stream-json、OpenCode 本地服务和 Pi RPC 完成首次发送。四种首轮都落库为 `done` 并保留助手回复。Codex 和 Claude Code 各用显式受管账号再发送一条，线程绑定正确账号并成功落库。Native 主窗口从 Codex Composer 首次发送并显示回复。将 Claude Code 切到「始终询问」，新建 Chat 后继承 Sonnet、高推理及该权限。正常重启后重新创建 Chat，SQLite 仍保存同一 Provider、模型、推理参数和权限。
- **R-02-AC-02 · PARITY-PASS。** 在正式 Native 主窗口从创建 Provider 菜单分别启动 Codex、Claude Code、OpenCode、Pi TUI。均发出一条带不同标记的消息并收到回复；Claude Code 使用已选受管账号。退出再打开应用，依次在原主区标签看到各自原消息及回复。每种 Provider 的持久化标签、会话 ID 及账户字段在重启前后一致，侧栏仍显示该会话。
- **R-05-AC-02 · PARITY-PASS。** 用实际 Codex 和受控慢响应复验活动 Chat。关闭后按 Escape，主窗口同一标签仍可停止响应。再次打开并确认停止，Runtime 保存 `interrupted`，原标签关闭且 Thread 留在历史。切到 Workspace B 再回 A，已关闭标签没有恢复到任一 Workspace。Go 回归将关闭排队后切到另一 Workspace 并向源 Workspace 追加标签，关闭仍只处理源 Workspace 的最新快照，保留晚到的标签及当前窗口状态。独立 Terminal 关闭回调在子窗口完成关闭后聚焦主窗口。主窗口、独立窗口、交回后三次读取 Shell PID 完全一致；关闭独立窗口时前台任务仍在，交回后在主窗按 Ctrl+C 并输入新命令均成功，恢复了输入权。
- **SSH · DEFERRED。** R-01-AC-03、R-02-AC-03、R-03-AC-03 按本轮用户范围暂缓。此前通过的右侧栏资源归属、主区 Provider Terminal 和快速搜索创建仍作为 R-04 证据。

相关 Go 测试、专项 race、macOS 签名构建及严格签名验证通过。隔离验证窗口、Runtime 和回环服务均已关闭。

**R-01-AC-02／R-04-AC-02 · TEST-ONLY。** 审查后补充回归。Electron 等待在途配置后读取新 Chat 的默认值，并屏蔽弹窗外的创建快捷键。Native 在 `createChatInGroup` 等待配置队列完成，Go 测试验证另一条配置失败不会提前释放创建，成功的权限更新会成为新 Chat 的默认值。MyGo 无窗口测试通过生产 Workspace 重命名弹窗及资源快捷键分派，验证打开时拦截、关闭后恢复。本次修复未重跑 macOS 主窗口和 CEF 焦点实测。

<a id="native-runtime-consolidation"></a>

## Native Runtime 架构整理

基准为当前 Native 的桌面监督、本地 JSONL 和 Relay SSH 路径。Electron 的 Project 入口、Workspace 路由及持久化仍作为产品行为基准。此处记录结构变更的回归证据。

- **NR-AC-01**：从 Native 目录构建 Hearth、Runtime、Askpass 与六种 Relay 产物。开发包按原路径组装，生成器、嵌入资源、签名和 manifest 校验通过。已有 Relay 的 Build ID 兼容判断、升级与持久化回执可验证。
- **NR-AC-02**：从 Runtime 和 Relay 入口调用 Project 创建、添加、克隆，得到各自原有的校验、取消、进度和结果。Relay 继续按原方法集合、主机归属和回执规则处理请求。
- **NR-AC-03**：实际 Runtime 进程启动时持锁迁移数据，保留 PATH 和 Agent hooks 就绪顺序。启动失败能释放已取得的资源。正常退出、SIGTERM、监督重启及并发锁竞争维持数据和进程所有权。

验证基准为 `4f4ef11d`，验证构建为叠加本轮改动的 macOS arm64 开发包。所有运行时场景使用独立数据目录。

- **NR-AC-01 · TEST-ONLY / NATIVE-ONLY。** Native Runtime 源码移至 `apps/desktop-native/internal/runtime`，Runtime、Askpass、Relay 与两个诊断命令归入 Native 的 `cmd`。macOS 开发包及严格签名校验通过。六种 Relay 产物的大小和 SHA-256 均与 manifest 匹配，Native 命令通过 Linux 与 Windows amd64 交叉编译。插件及脚本发现生成器通过 `--check`，SQLite Schema 导出与迁移前一致。脚本发现生成器从仓库根目录构建，保留了依赖许可证。用真实前后版本 Relay 和本地 Shell 传输走 installer。新版上传后识别仍在运行的旧实例，旧实例退出后启动已安装的新二进制，重新连接时通过 Build ID 校验，并读回旧操作回执。实际 SSH 认证与远端主机安装、升级仍待独立测试主机验证。
- **NR-AC-02 · TEST-ONLY / NATIVE-ONLY。** `ProjectAdder.HandleLocalProjectMutation` 由本地 Runtime 和 Relay 各自的分发器调用。生产 Runtime 子进程测试验证创建、克隆进度、Workspace 激活和持久化。最终包的真实 Relay 进程通过 `--attach` 验证创建、添加、克隆、进度事件、目标目录冲突时保留文件、拒绝桌面专用请求及重启后重放旧回执。Go race 套件覆盖远端请求取消与结果未知、Workspace 主机归属。
- **NR-AC-03 · TEST-ONLY / NATIVE-ONLY。** `cmd/hearth-runtime` 的入口、启动和请求分发分开。实际包内 Runtime 验证排斥第二个数据目录所有者、忽略 SIGINT、stdin 仍打开时通过 SIGTERM 正常退出、旧数据库名迁移、启动中途因已知主机文件路径失败后可恢复，并通过 EOF 正常关闭。再次读取同一 Project ID。通过 `HEARTH_RUN_NATIVE_RUNTIME_TESTS=1 go test -race ./...`、`go build ./...` 和工作区 TypeScript typecheck。未重跑真实 Provider 和 Native 窗口交互。

<a id="native-go-modules"></a>

## Native Go 依赖迁移

基准为 `63d012b6` 的 Native 构建与 MyGo 补丁。此项只验证依赖获取和构建接线。

- **ND-AC-01**：在空 Go 模块缓存中从 GitHub 解析、校验锁定的 MyGo 提交。Hearth 的构建和 Go 测试使用该提交，其他依赖按 Go Modules 解析。工作树中无需 Git 跟踪的 `vendor/`。
- **ND-AC-02**：生产开发包从同一 MyGo 模块读取 Terminal manifest，并保留 Ghostty 库的 SHA-256 校验。macOS 开发包可签名，六种 Relay 产物可构建并与 manifest 一致。相关依赖兼容测试通过。

- **ND-AC-01 · TEST-ONLY。** 核对公开 MyGo 补丁分支（当时为 `hearth/patches-main`，现已并入 [`patches/hearth`](https://github.com/JonZhang3/mygo/tree/patches/hearth)）指向 [`b0e78e89785368762e9946959f4f9b8a3af28107`](https://github.com/JonZhang3/mygo/commit/b0e78e89785368762e9946959f4f9b8a3af28107)。Hearth 的 `go.mod` 固定到该提交的 Go 模块版本。重新生成旧依赖作对照，MyGo 以外仅有换行符和上游说明文件差异。从不含 `vendor/` 的源码快照和空 `GOMODCACHE` 跑通 `go mod download`、`go mod verify`、`go build ./...` 和开启生产 Runtime 子进程测试的 `go test ./...`。
- **ND-AC-02 · TEST-ONLY / NATIVE-ONLY。** `scripts/dev.cjs --build-only` 在 macOS arm64 构建并通过严格签名校验。用 `go version -m` 确认包内 Hearth 二进制引用同一 fork 版本。Linux 和 Windows amd64 Native 命令交叉编译通过，六种 Relay 产物与 manifest 的大小和 SHA-256 一致。隔离进程验证旧 Relay 回执在重连后可读，以及生产 Runtime 数据迁移、退出和恢复。MyGo 的字体、Terminal 链接和 Diff 专项 race 测试，以及 Hearth 生产 Runtime 客户端专项 race 测试通过。此轮未重跑完整 race 套件、真实 SSH 或窗口交互。
- 迁移后清理了 Hearth 中的历史补丁副本。维护和验证步骤见 [Native README](../apps/desktop-native/README.md)。


<a id="native-provider-account-acceptance"></a>
## Native Provider 与账号验收

Electron 基准为设置中的 `provider-accounts-section.tsx`、全局 `provider-account-usage-status.tsx`、RuntimeHost 的 `provider.accounts.*` 路由与账号额度服务。Native 由正式工作台设置、Composer、Provider Terminal 和全局状态栏调用 Go Runtime。

- V-07-AC-01 沿用智能体设置的账号生命周期条件。隔离安装的 Codex、Claude Code 分别从设置添加帐号、取消登录、重新认证、选择系统或受管账号、确认删除并重启。验证凭据与存量会话按账号隔离，错误和中断保留可恢复状态，账号身份默认脱敏。
- V-08-AC-01 / O-01～O-05 从正式工作台观察当前账号的会话／周额度与重置倒计时。验证详情、账号切换、逐个及全部刷新、后台节流、延迟响应隔离、无凭据及失败状态，以及窄窗口、键盘、焦点、主题和动画。
- V-08-AC-02 / O-06 验证 Codex 可用重置次数和到期时间、确认和取消、账号及报价改变、重复提交、响应丢失后的同请求重试和结果回写。真实兑换使用明确可消耗的隔离测试 credit。

### 2026-11-18 — 账号、额度和标题

- **V-07-AC-01 · NATIVE-ONLY / TEST-ONLY。** 工作树签名包在 macOS arm64 使用独立 HOME、SQLite、工作目录和 Codex 协议夹具。从设置启动隔离登录，在安全输入栏提交夹具验证码，界面显示一条受管记录及脱敏控制。切换后受管账号成为默认。生产 Runtime 集成验证系统默认、未知账号拒绝和 SSH 不回退本地；领域回归覆盖应用首次提交绑定所选账号、显式系统账号及已开始会话保留既有身份。真实账号登录／重认证、两种 Provider 的设置全矩阵与实机重启仍未验证。
- **V-08-AC-01 / O-01～O-05 · NATIVE-ONLY / TEST-ONLY。** 工作台详情中同一 Codex 实例的系统账号显示 76% 会话额度，受管账号显示 28%，两者各有 89% 周额度与重置倒计时。从详情切回系统默认，观察当前标记切换。Escape 关闭弹层并恢复触发按钮焦点。生产 Runtime 验证系统缺凭据时返回两种 Provider 的不可用状态。未验证真实订阅、完整主题／窄窗口／动画矩阵及原版资源区并排布局。
- **V-08-AC-02 / O-06 · NATIVE-ONLY / TEST-ONLY。** 工作台显示一张可用券与过期时间，进入确认后取消。Go race 回归用隔离 CLI 和受控 HTTP 传输模拟 Codex 已收到兑换但连接中断。重新打开 SQLite 后重试复用第一次请求 ID，读取已兑换结果，重复确认没有发出第三个请求。真实账号未消耗 credit。隔离应用已退出。
- **V-11-AC-01 · TEST-ONLY。** 自动标题以当前会话账号或所选标题模型的默认账号启动独立辅助请求。Claude Code 使用禁用工具、Hooks 和 MCP 的非持久化命令；Pi 使用无会话、无扩展和工具的文本命令。OpenCode 回环回归确认工具被拒绝、成功和错误均清理辅助会话。真实模型和四种 Provider 的标题 UI／失败／手工改名矩阵待验收。

- **V-07-AC-01 · 生产 Runtime 追加验证。** 使用隔离 Codex／Claude Code CLI 登录夹具，分别通过正式 RPC 取消一次登录、添加两个账号、重认证其中一个、切换并移除活动账号。检查两处私有凭据路径互不覆盖，移除后清除目标路径并回到系统默认，另一账号保留。
- **C-13 / V-02～V-05 · TEST-ONLY。** Native 在 Composer 显示本地已绑定会话的访问状态，执行前核对 Provider、账号及路径并拒绝占用；OpenCode 使用配置服务的只读状态路径，回环检查覆盖 busy、retry 和同服务其他会话。Codex 使用当前账号的 rollout 文件所有者，Claude Code／Pi 查现有进程的精确会话标识。跨 Provider 分叉及真实外部 CLI 写入竞争尚未验收。
- **V-07-AC-01、V-08-AC-01～02 · UI 对照与部分实窗验证。** 查阅原应用账号设置、额度弹层的源码，并在 Electron 的隔离工作台打开两处界面。Native 账号设置采用 Provider 图标、当前账号徽章、重新登录和移除图标。Native 额度弹层展示当前账号的额度与重置时间，下拉显示系统及受管账号的摘要。隔离窗口从下拉将会话额度从 76% 切换为 28%，周额度保持 89%。检查关闭额度弹层后焦点回到触发按钮，取消移除后受管账号保留，打开重置确认后用 Escape 取消。未消耗真实 credit，未完成双端同凭据、主题和窄窗验收。
- **V-08-AC-01～02 / O-06 · 审查回归。** Native 在 `readCodexUsage` 和 `consumeOwned` 使用解析后的 Codex home。隔离凭据和 HTTP 夹具覆盖系统账号及受管槽位换号、相同额度产生不同报价、拒绝旧确认、原身份断线后跨 SQLite 重开复用请求 ID。兑换记录回归验证其他事务回滚后仍可读取独立提交的请求 ID。未进行真实兑换。

<a id="native-bottom-bar-audit"></a>

## 全局 Bottom bar 复核（2026-11-19）

基于 `6b4c48ff` 的源码与已有验收记录。复核范围为 [O-01～O-12](native-todo.md#o-bottom-bar)，本轮未操作真实窗口。

- **O-01 · 源码核对。** Electron 的 `workspace-shell.tsx` 挂载额度与资源两区。Native 的 `cmd/hearth/main.go` 经 `workbenchStatus` 挂载额度与条件显示的 Source Control 状态。资源区缺失，额度摘要仍按窗口宽度切换。补齐两区后需验证底栏可用宽度、布局及显示偏好。
- **O-02～O-05 · 源码核对及既有证据。** `provider_usage_status.go` 仍接入生产工作台，复用账号与额度 RPC，按 Provider／账号读取快照并按更新时间应用结果。沿用 [Provider 账号与额度验证](#native-provider-account-acceptance)及[窄窗口额度和只读验证](#native-provider-history-acceptance)，保留四项勾选。
- **O-06 · 源码核对，反馈差异仍在。** Electron `provider-account-usage-status.tsx` 在没有可重置额度或没有券时显示警告；Native `consumeProviderReset` 对这两个结果使用成功提示。既有隔离回归覆盖请求重放。需对齐提示语义，真实兑换未运行。
- **O-07～O-10 · 源码核对及 TEST-ONLY。** Electron `resource-usage-status.tsx` 和 `use-resource-usage.ts` 提供摘要、详情树、快照状态及轮询。Native `internal/runtime/processes/` 有采样，生产底栏尚无资源快照接线。下一步是接通采集、聚合和展示，再验证失败、可见性、唤醒及换代。
- **O-11 · 源码核对。** Electron 从 `resource-management-actions.tsx` 发起主动重启。Native `runtimeclient/restart.go` 的 `RestartManagedRuntime` 只有测试调用方；`cmd/hearth/workspace_recovery.go` 处理运行时失联恢复。仍需底栏确认入口及主动重启后的连接、重订阅和反馈。
- **O-12 · 源码核对及[既有回归](#native-async-workbench)。** Electron 从资源菜单发起全局终止，按返回的 `closedTabs` 更新标签并报告剩余数量。Native `terminal_actions.go` 从 Terminal 右键菜单起步，经 `terminalCloseDialog` 调用 `nativeTerminal.inventory`／`nativeTerminal.terminate` 并同步已退役标签。当前 Runtime 库存限于本地标签；部分失败提示使用标签名称。仍需接入底栏资源菜单，并核对全局库存、并发创建及结果反馈。
- **本轮自动检查。** `go test -count=1 ./apps/desktop-native/internal/runtime/processes` 通过，覆盖采样解析和未知指标。额度、重启及终端的定向复跑在测试启动前遇到 Go 模块缓存目录写入限制；相关行为使用上面链接的既有回归证据。

<a id="native-resource-summary"></a>

## Native 底栏右侧资源摘要（2026-11-19）

Electron 基准为 `workspace-shell.tsx`、`resource-usage-status.tsx`、`use-resource-usage.ts` 及 Runtime 的 `resource-monitor.ts`／`resource-inventory.ts`。Native 本轮工作区通过 `workbenchStatus` 和 `resource_usage_status.go` 接通 `resources.getSnapshot`，由受管 Runtime 的 `resource_monitor.go` 读取系统采样和实时进程归属，按 Workspace 与共享进程汇总。

- **O-07-AC-01 · 隔离 Runtime 与回归。** macOS arm64 的临时数据目录使用正式 Runtime RPC，创建两个 Workspace 并运行真实本地 PTY。两组在运行时均有内存，稳定采样后有 CPU 数据，共享及 Workspace 汇总等于全局值。关闭 PTY 后两组内存归零。隔离 Codex App Server 在活动 Chat turn 中验证 Workspace 归属。采样夹具覆盖嵌套根、重复及复用 PID、重挂父进程后归属、未知指标和远端 PID 隔离。
- **O-07-AC-02 · 隔离 Runtime 与回归。** 从空工作台启动时检出共享 RSS，首次 CPU 未知，随后取得有效读数。RPC 拒绝远端 Host，Runtime 替换后实例 ID 改变且 CPU 基线重新建立。自动化覆盖真实零值的表示、单核百分比、内存单位边界、失败保留旧值、重新采样、取消等待及并发合并。离开或恢复工作台时的迟到响应守卫与过期判断有桌面状态回归。真实系统睡眠和最小化操作留待手动验收。
- **O-07-AC-03／O-01 · 源码核对与离屏。** 生产底栏依次挂载额度、现有 Source Control 和资源摘要。按底栏分配宽度决定额度形态，必要时 Source Control 收为图标。MyGo 离屏以 540、840、1100 DIP 可用宽度、英语／简体中文、浅深色及 14／16 UI 字号核对 CPU／内存与 Source Control 的排列和右边界。未操作真实窗口，手动矩阵仍包含主题、语言、字号、侧栏拖动及 Tooltip 的鼠标／键盘操作。
- **自动检查。** `go test -count=1 ./...`、最终 `go test -race -count=1 ./...`、`go build ./...`、`golangci-lint run ./...` 和 `git diff --check` 通过。全量 Go 测试启用了本地 Ghostty VT，隔离 Runtime 验证在退出后等待了两个 Runtime 实例结束。
- **范围。** 常驻状态与刷新分别为 O-09、O-10 提供局部证据。进程详情树、展开后的轮询与资源菜单使用各自验收项。Linux 与 Windows 本轮未做实机采样。
- **后续调整。** 用户确认移除资源摘要的指标说明 Tooltip。摘要保留数值、异常标识和辅助技术可读的状态说明，说明弹层及其独立键盘焦点已移除。

<a id="native-resource-panel"></a>

## Native 底栏资源面板（2026-11-19）

沿用 Electron 的 `resource-usage-status.tsx`、`use-resource-usage.ts` 和 `resource-management-actions.tsx`。Native 工作台从资源摘要打开面板，按用户此前确认保留无说明 Tooltip 的摘要。

- **O-08-AC-01。** 生产采样核对两个活动 PTY 的 Project／Workspace／Terminal 来源与 Hearth 共享分组。MyGo 离屏调整项目及 Workspace 的展开状态，验证当前 Workspace 默认展开、其他 Workspace 可展开、Hearth 显示和项目折叠。
- **O-08-AC-02。** 按用户确定的 Native 分组，Hearth 仅显示主进程与其他。CEF 原生 frame 回调携带 renderer PID 和创建时间；桌面以 Browser 标签归属生成资源快照请求，Runtime 核对采样中的父子关系与内核创建标识。签名的 macOS arm64 隐藏 CEF 夹具使用两个私有 Browser context 和隔离 Runtime，验证两个 Workspace 各有实际 Browser 内存且各组之和与全局相等、跨站导航换 PID、renderer 退出后重载登记新 PID。回归覆盖两个 Workspace 共用 renderer 时仅计入其他、同 Workspace 多 frame 合计、关页后丢弃迟到回复及 PID 复用不会继承归属或 CPU 基线。隐藏窗口的 CEF 关停未完成，未改动的基线 bridge 在同类夹具中也未完成；生产工作台实窗操作留待手动复验。
- **O-09-AC-01。** 离屏从加载切换到不可用、空态和陈旧状态，陈旧状态保留已有树。采样回归覆盖真实数值和失败恢复，未测得的占用保留为空值。
- **O-10-AC-01。** 生产窗口使用展开 2 秒、收起 5 秒的刷新节奏。沿用隐藏暂停、唤醒立即刷新及请求代次守卫。采样测试覆盖重叠请求合并；隔离 Runtime 验证换代后实例 ID 更新，桌面回归验证旧响应无法覆盖重置状态。真实系统唤醒留待手动验收。
- **O-11-AC-01。** 离屏验证取消确认。临时数据目录中通过监督客户端对正式 Runtime 执行主动重启，确认新实例 ready 且恢复会话。受管进程回归验证重启回调、未刷新的导航状态和独立 Runtime 未被停止。工作台调用既有的文件／Chat 恢复及订阅链，重启失败保留确认以供重试。强制终止使用既有 PID 与创建标识校验。
- **O-12-AC-01。** 离屏验证 Escape 取消。正式 Runtime 测试创建两个本地 PTY 和一个不可由本机终止的 WSL 标签，确认动作后报告两个已退出会话、两个已关闭标签和一个剩余标签。文件标签保留，换代后持久化结果一致，重试未重复报告已关闭标签。当前 SSH／WSL 运行中会话缺少对应的 Native 终止链，保留该范围未勾选。
- **验证环境。** macOS arm64、隔离数据目录及本地 Ghostty VT。离屏检查未打开实际工作台窗口。Windows／Linux 的实机交互和进程终止未运行。
- **自动检查。** 全量 Go 测试、资源与 Runtime 生命周期定向竞态检查、本机构建、全量 lint 和差异检查通过。

### 资源面板审查回归

- **O-08-AC-02。** CEF 对同一次 frame 附着最多重试三次，使用相同请求标识。收到有效回复、frame 脱离或浏览器关闭后取消后续发送。签名的 macOS arm64 隐藏夹具丢弃两个 renderer 的首个回复，实测两者均在重试后登记 PID 和创建时间。
- **O-10-AC-01。** Electron 的 `use-resource-usage.ts` 用墙钟判断快照是否过期。Native 的一秒采样缓存同时检查单调时钟和墙钟。回归覆盖单调时钟仅前进 200 毫秒而墙钟已前进八小时，以及墙钟回拨。实际系统睡眠与唤醒待手动验证。
- **O-11-AC-01。** Electron 的 `runtime-restart.ts` 在 flush 失败后仍会重启。Native 为保留未持久化的草稿和会话，只有确认 flush 成功才停止旧 Runtime。受管进程回归通过 RPC 注入 flush 错误，验证旧实例 ID 与 PID 保持、恢复后可重试。定向回归覆盖 flush 超时。
- **O-12-AC-01。** Electron 的 `terminal-manager.ts` 等待关闭结果再更新 `closedTabs`。Native 等待 PTY 确认退出后再移除标签。回归模拟退出超时，验证未确认退出的标签保留并计入剩余数量、阻止重新启动 PTY、原 PTY 退出后重试可关闭该标签。

- **O-12-AC-01／V-07。** Electron 的 `provider-account-service.ts` 等待终端清理回调，之后才移除账号记录与认证目录。Native 的 `CloseAccountTerminals` 同时检查活动 PTY 和批量终止留下的待退出记录。回归覆盖批量终止超时后，所属账号的清理仍会被阻止，其他实例或账号的清理可继续。
- **O-08-AC-02／O-09-AC-01。** Electron 的 `application-resource-sampler.ts` 从 Electron 进程指标读取 renderer 分类，无 CEF frame 握手。Native 资源轮询可继续查询已耗尽上一轮重试的 frame。归属未确认时沿用陈旧／不可用状态，避免显示临时归入 Hearth「其他」的资源树。macOS arm64 隐藏 CEF 夹具让两个 renderer 均忽略首轮的四次身份请求，验证后续刷新均能登记实际 PID 和创建时间。未操作工作台实窗。
- **O-11-AC-01。** Electron 的 `resource-management-actions.tsx` 直接发起重启，Main 在停止进程前请求 Runtime flush。Native 的 `resource_actions.go` 将单文件保存、Save All 及路径变更纳入门禁，草稿 flush 后再次检查，重启期间暂缓新文件操作和自动保存。回归验证进行中的文件操作会阻止确认重启，以及重启开始后不能启动新的保存、Save All 或路径变更。未操作工作台实窗。
- **O-08-AC-02／O-10-AC-01。** Electron 的 `resource-monitor.ts` 共用正在运行的采样和一秒缓存。Native 在桌面接收快照时核对 PID、创建时间和 Workspace 的归属集合，变化时保留陈旧状态并重新采样。Runtime 仅对相同归属集合合并请求或复用缓存。回归覆盖在途采样期间归属从独占变为跨 Workspace 共享、关页清除归属，以及等价请求顺序不同或含重复项。未重跑 CEF 实窗。
- **O-11-AC-01。** 资源面板采用「重启本地服务」，确认说明区分停止的任务和保留的记录。Native 的 `runSourceAction` 在桌面处理完 Git 写操作的结果前保持重启门禁，提交衔接推送时门禁持续生效。实际重启前复查，重启期间拒绝发起新的 Git 写操作。Go 回归覆盖结果未交付、提交后推送、操作结束和新操作被拒绝。未操作工作台实窗。
- **O-11-AC-01。** Electron 的 `resources:restart` 入口共用资源动作队列。Native 进一步复用窗口关闭的 Provider 维护状态，确认重启、草稿 flush 后和向旧 Runtime 发出停止信号前均检查，重启中阻止开始安装或更新。Git 写操作的桌面超时只限制请求派发，派发后等待该 Runtime 的回执或进程退出。回归验证停止前复查可保留旧 Runtime，以及派发期限已过时仍能接收写操作回执。
- **O-12-AC-01。** Electron 在 `closeTab` 完成后更新批量终止结果。Native 在 macOS 和 Linux 检查 PTY 所属 Unix 会话的各个进程组。同一会话仍有任务，或进程检查失败时，标签保留为待退出。macOS 进程夹具覆盖会话首进程已退出、不同进程组仍存活、任务退出后重新确认。
- **O-07-AC-02／O-08-AC-02。** Electron 从应用进程指标采样，资源刷新无需等待 frame。Native 在 CEF 握手未完成或归属在 RPC 期间更新时仍执行独立采样，继续更新总体、主进程及 Terminal／Chat 等来源。Browser 及依赖其归属的汇总显示未知，确认后恢复按 Workspace 归类。回归覆盖首个独立快照保留非 Browser 指标，未操作真实窗口。
- **O-12-AC-01。** Electron 在 `closeManaged` 内等待进程退出，并在挂断后逐级发送信号。Native 在关闭 PTY 前等待 MyGo 公布 PID 或报告启动失败；超过等待窗口时将标签计入剩余。首次关闭前登记已核验的 Unix 会话成员。再次确认时，重新检查会话 ID 与进程创建标识后才停止已登记的任务，以进程检查和 PTY 退出确认作为关闭依据。回归覆盖启动未完成、迟到 PID、明确启动失败，以及 macOS 实际进程组的身份不符与重试退出。
- **O-11-AC-01。** 在停止原 Runtime 前新增本地 RPC 检查，发现正在启动的 PTY 或待终止记录时拒绝重启。工作台显示等待或重试终止的提示。受管子进程回归证明检查失败后进程实例保持，清除阻塞后可以重启。
- **O-07／O-10。** 两项保留部分对齐。隔离采样、离屏布局、请求合并、换代与缓存过期回归仍有效。O-07-AC-03 的生产窗口矩阵和 O-10 的真实系统睡眠／唤醒待验收。

<a id="native-provider-history-acceptance"></a>

## Native Provider 原生历史

Electron 基准为主标签组的 `provider-history-dialog.tsx`、`chat-manager.ts` 中的 list / preview / import / synchronize，以及四个 Provider 适配器。Native 以主标签组创建菜单和 Go Chat Runtime 为入口。SSH 执行继续暂缓。

- C-13-AC-01 在指定本地 Workspace 浏览四个 Provider 的顶层、未归档会话。验证 Provider 筛选、搜索、预览、分项失败、取消／重开、键盘焦点和长列表，且另一 Workspace 和账号不得混入结果。
- C-13-AC-02 从指定标签组导入，核对消息、历史活动、原生游标和账号；重复点击、并发及重启后重试复用同一 Thread。删除或切换原账号后继续核对归属。历史 Plan 仅作展示。
- C-13-AC-03 导入后原生会话继续变化时，第一次 Hearth 发送前重新读取。确认原生写入者占用时保留草稿，续聊使用同一原生游标和账号。历史读取失败不得启动错误会话。

- **C-13-AC-01 · 部分实窗验证。** Electron 与签名 Native 使用同一 Codex 协议夹具和 1100 × 780 pt 深色窗口，对照创建菜单、筛选栏、折叠列表和行内展开。Native 搜索移除不匹配的行，展开后显示首条提示、最近消息和完整的恢复按钮。相对时间仍沿用 Native 侧栏的简写。完整 Provider 筛选、失败状态、长列表和键盘矩阵尚未走完。
- **C-13-AC-02～03 · 部分实窗验证／TEST-ONLY。** 从折叠行直接恢复，正确打开 Chat 并显示两条夹具消息。早一版签名包从同一原生游标实际续聊并收到夹具回复。Go race 覆盖不同 Workspace 隔离、历史 Plan 保持只读、重启后重复导入复用 Thread、同步保留草稿、发送前同步和后续原生回复。Claude Code、OpenCode、Pi 的完整历史内容和窗口流程，以及真实外部进程竞争尚未验收。

本轮隔离窗口已关闭。签名开发包构建及严格签名验证、完整 Go race（含正式 Runtime 子进程）、工作区 TypeScript typecheck、目标 Go lint 和 diff 检查通过。

### 2026-11-18 — Provider 追加验收

- **C-13-AC-01 · 会话行高亮留白。** 核对 Electron `provider-history-dialog.tsx` 的行容器和分隔线后，在 Native `providerHistoryRow` 的高亮容器上下各留 4 pt。折叠悬停和展开标题使用相同留白。Chat 与 Provider History 相关 Go 测试通过，实窗视觉待手动确认。
- **C-13-AC-01 · 部分实窗验证。** 在 840 × 620 pt Native 窗口验证长列表、四种 Provider 筛选、键盘选择、搜索空态和单一 Provider 启动失败时仍能列出其他会话。修复长列表碰到 macOS 窗口控制区的问题，复验浅色最终布局。相对时间简写与 Electron 仍有差异。触控板长列表滚动未取得可靠实窗证据。
- **C-13-AC-02～03 · 实窗及生产 Runtime 子场景通过。** Claude Code、OpenCode、Pi 使用实际 CLI 和隔离回环模型端点，在 Native 窗口完成预览、恢复和续聊，验证 SQLite 的成功回复及相同原生会话 ID。跨 Runtime 重启复用原 Thread，并通过竞态测试验证并发恢复无重复标签。Claude Code 的共享原生历史复用已绑定的 Thread；系统和受管两种隔离身份均完成续聊。修正非 Codex 回复错误写入 Codex 引用，以及 Pi 续聊文件路径与会话 ID 混用的问题。未验收完整工具、附件与分叉内容。
- **C-13-AC-03 · OpenCode 通过，Pi 外部占用失败。** 独立真实 OpenCode 服务执行隔离阻塞任务时，正式 Runtime 返回占用，未发起第二次模型请求并恢复草稿。取消外部任务后重新报告可用。实际 Pi RPC 进程恢复同一文件后将 macOS 命令行改写为 `pi`，空闲时不持有 JSONL 文件描述符，Native 因此未识别占用并实际提交了测试消息。Electron 基准同样依据进程命令行识别会话；该真实 CLI 场景保持未通过。
- **C-13-AC-01～03 · 审查回归。** Native 历史读取沿用解析后的 Codex home、Claude 配置目录及 HOME。退出最近列表的 Codex 会话仍按绑定游标同步与续聊。Claude JSONL 夹具覆盖只读 Plan 和原始工具回执去重。OpenCode 回环响应覆盖独立的 diff、todo 以及任一端点不可用时仍导入正文。Pi 进程存在但游标不可辨认时阻止续聊，进程夹具通过 `StartTurn` 验证拒绝发送和草稿保留。进程检查提供发送前的状态，真实 CLI 和同时启动的外部写入者未实测。
- **V-08-AC-01～02 · 部分实窗及真实只读验证。** 修复额度弹层在底栏处的放置方向，并按 Electron 额度色值和阈值呈现进度。隔离实窗在 840 × 620 pt 检查浅、深色面板、账号选择、单账号刷新、全部刷新、键盘关闭和重开。使用现有 Codex 系统登录通过正式 Runtime 只读查询，得到周额度和两张可用重置券。App Server 源响应只有 10080 分钟窗口，未返回 300 分钟窗口。当前 Claude Code 系统登录不可用，未进行实际兑换。
- **V-09 · 确认边界实窗验证。** 真实 CLI 的可用更新从侧栏进入确认，核对 Claude Code 命令预览后取消。全套 Go race 覆盖隔离安装器的执行、版本回读、失败和重新确认路径。未执行全局 CLI 更新。

所有隔离窗口和回环服务已退出。签名开发包及严格签名验证、全套含生产 Runtime 子进程的 Go race、追加并发恢复回归、目标 Go lint 与 diff 检查通过。


<a id="native-async-workbench"></a>

## Native 异步工作台专项

基准为 Electron `app-store.ts` 的 Workspace 写队列、`workspace-sidebar.tsx` 的局部操作状态和 `morphing-tabs.tsx` 的内容切换。

- **S-01/W-07**：Runtime 等待期间无关行、工具栏和正文保持可见，无关导航可用。归档的动画仅作用于目标行，失败恢复原行。
- **W-01**：跨 Workspace 连续选择按最后的显式请求落定，较早结果不会替换当前页面。后台写仍留在原 Workspace。
- **R-01～R-05**：Chat 创建、关闭和归档与其它工作区标签写入串行。同目标重复关闭／归档只执行一次，失败保留草稿与可恢复的标签。新建切换的中间帧保持正文底层。
- **工作台其它入口**：覆核项目与 Workspace 管理、文件、Terminal、Browser、Source Control 以及设置中跨对象的等待状态。确认弹窗、持久化与关闭保护继续生效。

### 实现与验证

- **S-01/W-07，TEST-ONLY。** 移除工作台共用忙碌标记。常驻侧栏行和工具栏与各自的操作状态解耦。归档期间可选择其它已打开的 Chat，同一归档只进队列一次。MyGo 离屏以可控在途状态采样，侧栏 Chat 行和 Files 工具按钮保持相同像素与可用性。
- **W-01，TEST-ONLY。** 测试覆盖同一 Workspace 写入按序执行、其它 Workspace 可推进、删除期间的新选择保持可见和持久化、失效的导航请求无法提交，以及 Chat 关闭失败保留后续选中的标签。
- **R-01～R-05，TEST-ONLY。** Chat 创建、关闭、归档、版本切换、历史导入及资源写入复用同一 Workspace 队列。现有 Runtime 归档草稿与标签清理、Terminal 创建和保存测试通过。临时 MyGo 离屏夹具逐帧采样了普通和减少动态效果的正文过渡，确认底色未露出并验证移除当前标签时布局的替换帧。
- **其它入口，源码核对及相关套件。** 项目与工作树管理使用局部门禁。文件打开、浏览器、Terminal 和 Source Control 的会话写入在执行时读取当前状态。设置中的归档操作仅阻止重叠对象，MCP 刷新保留缓存并限制同一 Provider 的写入。
- **检查。** `go test ./...`、全库 race 检查及随后对调度、导航、关闭回滚和归档交互的定向 race 检查通过；Go 构建与增量 lint 通过。两端真实窗口并排复验、CEF 合成帧及逐一延迟所有业务入口未运行。以上证据不改变关联父项勾选。


### 异步工作台审查回归

- **R-05-AC-02／AC-03。** 排队关闭文件只锁定目标编辑器，提交前在主线程复核最新缓冲区和恢复草稿。测试验证尚未提交的输入仍可恢复并且失败释放关闭锁。另一个 Workspace 的 Chat 关闭请求保留原确认目标，确认后只在原 Workspace 处理。离屏验证从其它 Workspace 确认时目标不变。
- **A-05-AC-03／W-01／W-07。** 通知按 Thread 解析所属 Workspace，进入对应写入队列后重新检查归属和归档状态。Chat 激活使用 Runtime 返回的当前分支版本。回归覆盖通知归属、禁止打开已归档目标、打开实际版本，以及已打开 Chat 和 Terminal 的侧栏选择取代在途导航。预览 Chat 继续走 Runtime 的固定打开流程。
- **R-05 相关 Terminal 文件入口。** 在 Workspace 队列中读取最新路径归属，再为最终标签申请文件访问。测试验证同路径的排队打开复用已提交的标签。放弃或失败的新增标签会释放临时文件授权。
- **验证。** `go test -count=1 ./...`、定向 `go test -race`、`go build ./...`、增量 lint、`git diff --check` 通过。真实系统通知和主窗口手动流程未运行。


#### 并发审查复验

- **W-01／A-05-AC-03。** 添加本地项目、创建／克隆和添加 SSH 项目共用 Workspace 导航意图。验证较早的请求无法覆盖新项目，已过期的项目添加仍保留项目记录。失效通知结束时应用移除 Workspace 后已提交的回退。
- **R-05-AC-03。** Files 对正在排队关闭的标签延迟到 Workspace 队列内按路径查找。验证关闭成功后重新创建并选中同路径标签。
- **O-12／R-05-AC-01。** 批量确认覆盖仍在单标签检查的目标，并按每个目标的 Runtime 结果报告成功或未完成。验证重叠目标进入批次及无法执行的目标出现在结果中。
- **验证范围。** 定向回归、全量无缓存 Go 测试、定向竞态检查、Go 构建与增量 lint。未运行真实窗口与系统通知点击复验。

#### Chat 关闭、导航和侧栏复验

- **R-05-AC-02。** 编辑并重新发送可能在关闭操作执行前换绑同一标签。关闭时从 Runtime 会话解析最新绑定。回归覆盖新版本仍在运行时提示停止，以及空闲时刷新实际版本的草稿再关闭。Electron 入口为 `workspace-shell.tsx` 的停止确认。
- **W-01。** Runtime 恢复期间暂停项目和工作树激活，防止恢复读取的旧选择覆盖新项目。较晚的导航取代历史 Chat 请求时，原 Workspace 仍会收到已提交的标签；失败回退保留界面已同步的同 Workspace 会话。回归覆盖激活门禁以及新的导航先失败回退、旧的 Chat 打开后提交的顺序。
- **归档设置。** 删除确认在受理后关闭，同目标继续保持 pending，完成后旧确认无法重提。回归覆盖确认消费和后续独立目标。Electron 的基准入口为 `archived-chats-settings.tsx`。
- **S-01／W-07。** Files 和右侧栏显隐按钮与 Electron `workspace-shell.tsx` 一样从点击时的可见状态确定目标。回归覆盖 Runtime 提交前重复点击开、关、显示和隐藏。
- **验证范围。** 全量无缓存 Go 测试、定向竞态检查、Go 构建、增量 lint 与 diff 检查通过。真实窗口交互未运行。

#### 四轮审查专项优化

- **R-05-AC-03。** 单文件保存与关闭在同一 Workspace 队列执行。关闭锁从确认保持到移除结算，放弃的草稿由 Runtime 在接受移除时清理；失败保留原编辑器。参考 Electron 先结束编辑、再等待会话持久化的顺序。
- **W-01。** 导航使用 Workspace 会话发布版本协调回退和排队写入。回归覆盖旧快照、Workspace 已移除、自动保存等待、恢复与更新项目选择。Runtime 恢复刷新当前会话和各模块；只在当前 Workspace 确认消失且选择仍有效时找回退。
- **R-05-AC-01／O-12。** Terminal 链接使用工作台显示的会话。单个关闭和批量终止按 Runtime 的确认退役结果清理界面，后续读取失败时只重试刷新。回归覆盖即时选择、隐藏来源及退役后的旧快照。
- **A-05-AC-03。** 系统通知的新标识包含 Workspace 和 Thread，保留旧标识解析；移动后的 Thread 重新确认当前归属。回归覆盖新旧标识、移动、归档、删除和失效回退。
- **验证范围。** 全量无缓存 Go 测试、工作台及恢复定向竞态检查、Go 构建、增量 lint 和 diff 检查通过。真实窗口及系统通知点击未复验。

#### 空 Chat、标签栏与侧栏审查复验

- **W-08-AC-03。** 参照 Electron 的 `moveEmptyChatThread`，空 Chat 迁移发布源和目标会话，目标导航使用迁移自己的意图。自动化覆盖目标旧快照与更新的导航，确认迁移标签留在实际所属 Workspace。
- **S-05。** 参照 Electron 的 `workspace-tab-layout.tsx`，按分组持久化的 `TabIDs` 查找并渲染标签。测试覆盖会话重新解析及随后插入标签。
- **A-05-AC-03。** 通知打开与重命名共用目标 Workspace 队列，执行时复核归属和归档状态。
- **S-03。** 工具栏与面板共用展示会话。离屏回归覆盖选中 Terminal 立即显示右侧栏后，在选择尚未持久化时点击隐藏。
- **验证范围。** 全量无缓存 Go 测试、定向竞态检查、Go 构建、增量 lint 和 diff 检查通过。真实窗口和系统通知点击未复验。

#### 文件路径、工作树创建和侧栏选择审查复验

- **R-05-AC-03。** 参照 Electron 的 `renameFileEntry` 保存排他机制，Native 确认保存并关闭时预留目标路径，直到 Workspace 队列结算才解除。回归覆盖已有重命名阻止保存提交、排队保存阻止同路径及父目录变更，以及失败释放锁。
- **W-01。** Electron 创建工作树返回后再发起选择。Native 在提交创建时登记导航意图，通知可在创建等待期间发起更新的选择。创建结果始终写回项目，只有仍有效的意图能自动激活工作树。
- **S-01／W-07。** 参照 Electron 用已展示资源判断选中，Native 每轮侧栏渲染解析一次选中资源，折叠排序与各行共用选中身份。回归覆盖待提交选择、乐观关闭以及不同 Workspace 和 Thread 的区分。
- **验证范围。** 全量无缓存 Go 测试、定向竞态检查、Go 构建、增量 lint 和 diff 检查通过。真实窗口及系统通知点击未复验。

<a id="native-go-tooling"></a>

## Native Go 工具迁移

以迁移前 Native 脚本及其生成产物为基准。

- **NT-AC-01**：Go 开发入口保留隔离配置、构建与启动选项、Ghostty 校验、macOS 签名和 CEF 打包。六个平台的 Relay 与 manifest 一致。
- **NT-AC-02**：继续维护的资源可通过 Go 生成和检查。未使用的历史工具清理后，旧数据库升级和新数据库初始化继续使用各自的既有路径。
- **NT-AC-03**：保留签名更新的手动验收入口、隔离标识和失败后重试行为。
- **NT-AC-04**：Go 工具可重建原 Markdown 解析器。评估纯 Go 解析对 GFM、公式、引用、HTML 和流式块身份的影响，记录当前保留的依赖。

- **NT-AC-01 · TEST-ONLY / NATIVE-ONLY**：在 PATH 中无 Node.js 和 Bun 时，macOS arm64 开发包构建和严格签名校验通过。Go 入口保留原开发包路径、签名标识和隔离配置。Ghostty 按锁定的 MyGo manifest 校验，签名前的副本按摘要缓存。包内六种 Relay 的大小和 SHA-256 与 manifest 一致。构建工具通过 Linux、Windows amd64 交叉编译及 Go lint。真实窗口、其他平台的原生打包和远端 SSH 本轮未执行。
- **NT-AC-02**：Markdown、内置插件、命令发现、编辑器资源及文件图标统一由 Go 命令及 `go generate` 生成，五项均支持 `--check`。编辑器目录与原 JSON 的数据一致，文件图标和插件通过字节检查。命令发现保留原有依赖许可证，并记录 esbuild 另外纳入的 `fast-xml-builder`。SQLite v25 是固定的初始化基线，移除了旧的导出工具，SQL 的可执行语句沿用原产物。`go build ./...` 和含真实 Native Runtime 子进程用例的 `HEARTH_RUN_NATIVE_RUNTIME_TESTS=1 go test ./...` 通过。
- **NT-AC-03 · TEST-ONLY**：未开启 opt-in 时命令在构建及启动本地服务器之前退出。开启后编译并严格验证两个隔离签名包。实际回环请求验证首次检查和首次下载返回 503，重试取得 manifest 和归档数据。应用内安装和重启由手动验收覆盖，本轮未打开窗口。
- **NT-AC-04 · TEST-ONLY**：Go/esbuild 重建原 remark 解析器。225 个完整及流式切片输入与先前的 bundle 返回相同的 mdast JSON，涵盖 GFM、换行、公式、引用、原始 HTML、代码和 Unicode 位置。纯 Go 解析可从 Goldmark 的 CommonMark/GFM AST 起步，但需适配现有的 mdast 节点、remark 公式边界及 UTF-16 偏移，后者用于 Composer 引用和流式块身份。本轮保留 Goja 中的 remark 解析器，公式和图表渲染独立于解析器构建。

<a id="native-chat-markdown-go"></a>

## Native Chat Markdown 纯 Go 解析

- **NM-AC-01**：Native Chat 解析 CommonMark、GFM、引用链接、公式和显式换行，保持现有节点显示、链接目标及原文回退行为。
- **NM-AC-02**：持续追加消息时保留已有块身份。UTF-16 引用位置覆盖中文和 emoji，代码与显式链接保持原有引用边界。
- **NM-AC-03**：通过 Native Chat 的现有入口使用 Go 解析器。移除专用 remark 产物及生成入口，构建与测试仍通过。

- **NM-AC-01 · TEST-ONLY**：基准为迁移前嵌入的 remark、GFM、math 与 breaks bundle 及 Native 的 Chat 渲染节点。Goldmark 接入现有 `Parser.Parse`，以 Go 适配表格行宽、删除线、SoftBreak、公式、引用式链接和原文显示。543 个完整输入和流式前缀的呈现节点与基准相符，比较保留了渲染使用的块起点。额外解析 6,000 个含 Markdown 标记及 Unicode 的不完整输入均成功返回。
- **NM-AC-02 · TEST-ONLY**：保留的回归用例验证流式代码块标识、短表格行与多列内容、任务标记到勾选态的转换。Chat 端通过 `markChatReferences` 验证换行后中文与 emoji 消息中的持久化 UTF-16 文件引用，保留行内代码和显式链接的边界，核对普通和折叠引用的目标。
- **NM-AC-03 · NATIVE-ONLY**：删除 Native Chat 的 `parser.js` 与专用生成入口。全量 Go 测试（含 Native Runtime 子进程）、Markdown 与 Chat 定向 race、lint、Go 构建、macOS arm64 开发包严格签名、Linux/Windows amd64 跨编译及命令发现生成检查通过。公式和图表绘制位于独立的文件预览路径。窗口交互待手动验收。

<a id="native-chat-markdown-direct"></a>

## Native Chat Markdown 直接渲染

- **CM-AC-01**：用户、助手、Plan 与工具正文从 Goldmark AST 直接生成原生 UI。对照当前消息和 Electron 入口，保留文件及 Skill 引用、代码操作、表格和用户消息折叠。
- **CM-AC-02**：原生显示行内与块级公式及有效的工作区、公开网页图片。读取受所属 Workspace 约束，失败保留可读替代内容。
- **CM-AC-03**：Composer 及历史编辑中的 Markdown 图片可见，经过复制、保存、恢复和发送时保留 Markdown 及 UTF-16 引用。输入、撤销及 IME 行为继续由 MyGo 编辑器维护。
- **CM-AC-04**：纯文本流式解析减少 CPU 和分配。缓存与后台媒体任务有界，旧内容的结果无法覆盖新消息。签名开发包及非窗口验证通过，窗口效果和进程数据按同样负载手测。

- **CM-AC-01 · TEST-ONLY**：Native 用户、助手、Plan、工具正文共用按 Goldmark 节点渲染的入口。删除整棵中间 `Node` 树。定向回归覆盖 UTF-16 引用、普通和折叠引用目标、代码保护、流式块位置及命令和媒体回退。保留用户消息的附件处理、折叠及历史编辑入口。
- **CM-AC-02 · TEST-ONLY**：Headless MyGo 验证行内／块级公式、引用式图片和下载失败的替代文字。公式取消测试验证后续消息仍能使用渲染引擎。工作区资源走文件预览所有权及分块读取，公开图片在 Runtime 校验 DNS 和重定向，按 1 MiB 上限传输，限定原始字节、解码像素、缩放尺寸和并发。隔离 HTTP 行为验证公开重定向和非公开目标拒绝。此机网络把实际测试域名映射到 198.18.x VPN 合成 IP，按公开地址策略回退。真实公网显示和窗口效果待手测。
- **CM-AC-03 · TEST-ONLY**：Composer 与历史编辑共享可见的图片标记，回归覆盖 Markdown 原文、引用定义、UTF-16 元数据、复制、保存、恢复和撤销。公式源码保持可编辑，导出保留混合段落中的 TeX 转义。真实系统 IME 待手测。
- **CM-AC-04 · TEST-ONLY / NATIVE-ONLY**：macOS M1 Pro，同输入重复五轮，31 字节流式分片中位数 33.643 ms → 0.735 ms，分配 102,502,427 → 1,101,650 B/op，551,464 → 6,629 allocs/op。128 条独立历史消息解析 0.665 ms → 0.377 ms，2,099,203 → 612,352 B/op。Composer 普通输入单字符编辑并导出快照中位数 23.818 → 18.963 µs，26,158 → 16,120 B/op。富文本快照分配次数 126 → 126。附近 AST 缓存和卸载通过生命周期测试，媒体随可见范围启动，同一键合并并且取消无所有者的任务。全量 Go 测试（含真实 Native Runtime 子进程）、定向 race、增量 lint、Go 构建和 macOS arm64 开发包严格签名通过。上述分配数据来自基准，整机窗口帧耗时、CPU 和进程树 physical footprint 仍待用相同负载手测。

<a id="native-script-discovery-go"></a>

## Native 命令自动发现 Go 迁移

- **X-02-AC-01 · TEST-ONLY**：原应用的入口是 `packages/runtime/src/script-discovery.ts` 和两个生态规则文件。Native 从 `script_editor.go` 经 `script.discover` 进入 `ScriptService`，调用 `internal/runtime/script_discovery.go`。多生态夹具分别以 macOS、Windows 和 Linux 的命令规则比较迁移前 Goja 和迁移后 Go 的候选、ID、工作目录、顺序、来源、提示、参数和诊断。夹具覆盖 Maven 祖先 wrapper、Gradle 模块和版本目录、Cargo 继承的 edition、Xcode Test Plans、Task include、CMake preset 及被忽略的已声明 Workspace。真实 Native Runtime 子进程验证从链接 Workspace 发现、保存工作目录和重复添加去重。
- **X-02-AC-02 · TEST-ONLY**：Go 回归测试覆盖语法错误、XML 实体、超限、绝对符号链接越界、取消，以及扫描和保存期间不执行项目代码。扫描通过 `os.Root` 约束文件访问并限制扫描条目、深度、读次数、体积和候选数。
- **X-02-AC-03 · TEST-ONLY / NATIVE-ONLY**：本地 Runtime 与 SSH Relay 使用同一 Go 扫描器。桌面到 Relay 的集成测试验证目标主机上的候选返回。启动打包后的 macOS arm64 Relay，在隔离数据目录通过 loopback RPC 创建项目并扫描，返回子目录及正确命令。删除 `scripts/discovery.go`、JS bundle、manifest 及生成入口。macOS arm64 开发包构建及严格签名通过，六个 macOS、Linux、Windows Relay 目标构建并打包。真实远程 SSH 连接、Windows 和 Linux 原生运行以及窗口交互未执行。
- **性能 · TEST-ONLY**：Apple M1 Pro 上同一多生态夹具的 Go 微基准，单次扫描 305.74 ms → 4.24 ms，分配 299,618,544 → 350,563 B/op。数据是扫描耗时和累计分配量。含真实 Runtime 子进程的全量 Go 测试、发现／SSH 路由／持久化定向 race 及 Electron 发现相关测试通过。

<a id="native-editor-assets"></a>

## Native 编辑器资源

- **NT-AC-05**：Native 文件编辑器、Diff 及 Chat 使用迁移前的语言识别与主题数据。维护和构建该目录时直接使用 Native 源文件，移除依赖 Electron 语言配置和 Shiki 模块的生成入口。
- **NT-AC-05 · TEST-ONLY**：迁移前 `generate editor-assets --check` 通过。删除生成器、命令分支及 `go:generate` 后，`internal/editorappearance/catalog.json` 的 SHA-256 相同。已有文件名、扩展名、代码块别名及 22 套语法主题继续直接嵌入 Go。仅复制 Go 模块清单和 Native `editorappearance` 目录至隔离目录，`go generate -x` 无生成调用，`go test` 编译通过。Native 主程序相关测试及 `go build ./...` 通过。

<a id="native-file-icons"></a>

## Native 文件类型图标

- **NT-AC-06**：Native 文件树、文件标签、Diff 和 Chat 文件引用读取自有的文件类型图标资源。保留原文件名／前缀／扩展名匹配、SVG、浅色／深色配色和许可证，移除从 Electron 和 npm 复制资源的生成入口。
- **NT-AC-06 · TEST-ONLY**：迁移前 `generate file-icons --check` 通过，映射、119 个 SVG 和许可证逐字节保留。移除 `scripts/file_icons.go`、命令分支和 `go:generate`。隔离目录仅含模块清单和 Native `fileicons` 包，验证嵌入的 SVG 可解析并提供常见文件、复合扩展名和未知类型图标的浅色／深色绘制数据。Native 主程序测试、`go build ./...` 及内置插件生成检查通过。

<a id="native-bundled-plugins-direct"></a>

## Native 内置插件直接嵌入

- **NT-AC-07**：启动 Native Runtime 时直接从 Go 嵌入的插件清单、图标和 Skill 原文件建立目录。保留插件身份、调用名、显示资源、执行主机上的文件内容和快照身份，移除 npm 插件包装和 JS／TS 生成链路。
- **NT-AC-07 · TEST-ONLY**：`packages/plugins/bundled.go` 直接嵌入受选插件目录。Native 加载后四条文件记录与迁移前 JSON 的路径、内容、顺序一致，既有快照哈希一致。保留的测试验证 Go 加载、快照落盘和 Skill 显式展开。含真实 Native Runtime 子进程的全量 Go 测试、Go 构建、旧 Runtime 源码中的 21 个定向插件测试和 TypeScript 检查均通过。旧 Electron 源码仍可从仓库读取插件，安装包分发退出本轮维护范围。

- **NT-AC-08**：暂缓 Native 分发 Code Simplifier，保留源文件及 Go 插件加载入口。Native 构建排除该插件的资源，启动后的插件目录也不提供它。
- **NT-AC-08 · TEST-ONLY / NATIVE-ONLY**：Go 包的嵌入文件清单为空，插件清单、PNG 和 Skill 源文件无变化。全量 Go 测试及构建通过。macOS arm64 开发包构建与签名校验通过，隔离运行打包 Runtime 的 `plugins.list` 返回空数组。

<a id="native-review-regressions"></a>

## Native 审查回归修复

- **CM-AC-03 · TEST-ONLY**：Composer 保存并重新解析引用式图片时保留定义前的段落边界和列表缩进。覆盖普通引用、嵌套引用、列表及引用内列表。
- **CM-AC-01、NM-AC-01 · TEST-ONLY**：GFM 表格后的缩进内容独立进入代码块，保留代码内部空行与后续正文。普通段落仍允许缩进续行。离屏测试经真实选择和复制命令验证全文与单个行内公式均可恢复原始 TeX。链接标签覆盖文本和公式混合、纯公式两种输入。
- **X-02-AC-01 · TEST-ONLY**：UTF-8 BOM 的 `.csproj` 继续返回 `dotnet build`、`dotnet run` 等候选，XML 边界检查继续生效。
- **验证**：上述定向测试和 race 检查通过。含 Native Runtime 子进程的全量 Go 测试及 `go build ./...` 通过。真实窗口未操作。原 Electron 的审查项依用户指示退出本轮范围。

<a id="second-review-regressions"></a>

## 第二轮审查回归修复

- **CM-AC-02 · TEST-ONLY**：块级公式以可选中的文本对象显示，复制会还原包含分隔符的原始 TeX。附近 Markdown AST 命中时重算公式保留集，离屏滚动释放／恢复后的全文及单个公式选择测试覆盖字面私用区字符。
- **CM-AC-04 · TEST-ONLY**：结果入缓存前按 32 MiB 检查计费，优先回收无可见所有者的条目。两张同时可见的 2048×2048 图像不会都入缓存，待有可回收空间后重试。
- **X-02-AC-01 · TEST-ONLY**：原 TypeScript 发现夹具返回 `task 123`、`task test`，并使用先声明的 `Staging` 作为 XcodeGen 的默认调试配置。Go 测试覆盖两个 Taskfile 标量键及 YAML、JSON 中的 XcodeGen 顺序。
- **开发版插件路径 · TEST-ONLY**：开发启动脚本传入仓库插件目录。隔离 Node 进程验证从模拟的 `.vite/build` 路径加载四个源码插件文件。旧应用安装包分发维持原有范围，未打开真实窗口。
- **验证**：含 Native Runtime 子进程的全量 Go 测试、媒体及发现定向 race、Go 构建、旧 Runtime TypeScript 检查及 diff 检查通过。

<a id="native-review-live-acceptance"></a>

## Native 真实窗口复验

- **X-02-AC-01 · 手动实测**：macOS arm64 签名开发包，使用隔离数据目录和本地夹具。项目菜单进入自动发现，实际看到 `task 123`、`task test`、带 BOM 的 .NET build/run 和 XcodeGen Simulator 候选。刷新保留三条选择，批量保存后重启可从命令面板读回。隔离 SQLite 确认 Simulator 命令用先声明的 `Staging`。系统文件夹选择器本次选中临时目录后「打开」仍为禁用，夹具改由生产 Runtime 项目接口导入，目录选择器流程未通过。
- **CM-AC-01／02 · 手动实测**：真实 Chat 对测试回复渲染表格、独立缩进代码、公式链接标签。点击独立代码复制后粘贴得到原代码。正文真实选择／复制／粘贴保留两个公式的原始 TeX（含块级分隔符）及字面私用字符。真实窗口发现 UTF-16 双代码单元对象占位造成行内和块级公式重复绘制，改用单代码单元占位。重新签名打开后两种公式各显示一次，并复验复制结果。滚到历史消息时曾显示原始 TeX，复制结果完整，窗口操作未直接确认附近 AST 缓存命中。
- **CM-AC-03 · 手动实测**：在真实 Composer 粘贴包含引用块和列表定义的 Markdown，隔离库保存了边界和缩进。重启后界面恢复两个图片标记和原定义。
- **CM-AC-04 · 手动实测／自动检查**：两份 2048×2048 本地 PNG，放大窗口时看到一张图片和另一张替代文字，较窄时可见两张。32 MiB 上限的精确计费由已有 Go 测试验证。测试仅使用本地夹具，未运行发现的命令或发送模型请求。验收结束后确认测试窗口及 Runtime 已退出。

<a id="native-preview-markdown-discovery-regressions"></a>

## Native 图片取消与 Markdown 回归修复

- **CM-AC-04 · TEST-ONLY**：原文件 Markdown 在打开预览后才接入中止信号。Native 工作区图片的打开请求现在随加载者取消，经 Runtime 转发给原 Workspace 的 Relay。隔离传输测试覆盖请求截止后立即释放等待、Runtime 或 Relay 的晚到句柄由原所有者关闭，以及实际 Relay 处理器在文件描述符已打开后收到取消并完成关闭。取消后同一 Relay 继续读取工作区文件。真实 SSH 主机未操作。
- **NM-AC-01／CM-AC-02 · TEST-ONLY**：跨行内联 HTML 以完整标签原文呈现。含文字和图片的链接渲染两个内容，保留原链接目标。离屏测试覆盖带引用式图片和强调的混排链接。
- **X-02-AC-01 · TEST-ONLY**：命令发现保留原忽略匹配器对 UTF-8 BOM 的行为。多平台命令规则夹具均验证带 BOM 的首条根目录规则排除了目录内的脚本。
- **验证**：全量 Go 测试（含 Native Runtime 子进程）、三轮定向 race、Go 构建和 diff 检查通过。真实窗口未操作。

<a id="native-composer-definition-directory-globstar"></a>

## Composer 引用定义与目录忽略规则

- **CM-AC-03 · TEST-ONLY**：原 Composer 从 Lexical 读取文本作为草稿内容。Native Composer 的保存和发送通过同一个快照入口导出，保护图片引用定义的源语法。测试覆盖定义后紧接链接或加粗文字、引用块内的相邻正文、编辑图片目标，以及导出后重新解析图片。
- **X-02-AC-01 · TEST-ONLY**：本地命令发现对照原 TypeScript 路径使用的 `ignore` 匹配器。`generated/**/` 排除 `generated` 及其内容，后续否定规则无法重新纳入已忽略目录里的文件。`generated/**` 保留父目录，允许通过否定规则重新纳入指定的直接子文件。Go 发现测试验证实际候选的工作目录。

<a id="native-multiline-image-copy-retry"></a>

## Composer 多行引用复制与 Chat 图片重试

- **CM-AC-03 · TEST-ONLY**：原 Composer 直接复制选区文本。Native 的复制入口为引用式图片补齐独立可解析的多行定义。复制单个图片标记再粘贴和导出，验证普通引用块、嵌套引用块和列表中的目标与标题保持一致。
- **CM-AC-04 · TEST-ONLY**：原应用的工作区 Markdown 图片资源允许再次请求失败的资源。Native Chat 保留仍可见图片的失败提示，最后一个可见实例离开后释放失败缓存。生命周期测试覆盖共享失败结果、重新可见时可重新调度以及成功结果的缓存复用。
- **验证**：全量 Go 测试（启用 Native Runtime 子进程测试）、定向 race 检查、Go 构建和 diff 检查通过。真实窗口未操作。

<a id="native-workbench-performance"></a>

## Native 工作台资源优化

- **PERF-AC-01。** macOS 工作台以 sRGB 八位 drawable 呈现，保持像素尺寸、语义主题和 Browser 自身渲染。对比同尺寸的 drawable 与工作台 footprint。
- **PERF-AC-02。** 空闲工作台及资源面板的 60 秒主进程 CPU 中位数目标 ≤2%，P95 ≤5%。复现过的重绘需按同样操作对比。原 Electron 空态使用支持 reduced motion 的动画 SVG，Native 保留动效并在绘制层独立限频。正常滚动、动画、IME 和 Chat 流式操作保持可用。
- **PERF-AC-03。** 空白标签和不可见的恢复标签不启动 CEF。首次打开真实网页时用生产入口启动，验证恢复、可重试故障、缓存分区与关停。CEF 自身初始化返回失败时依据 SDK 约束要求重启应用。
- **PERF-AC-04。** 按同一时刻的 macOS 内存指标核对资源树。单进程采样失败后涉及该进程的内存聚合保持未知，接口整体不可用时全量使用 RSS，CPU 基线和进程归属保持一致。

- **PERF-AC-01 · 签名测试包。** 在同一 macOS arm64 显示器的 3456 × 2006 输出中注入相同的宽色域颜色，做三次配对采样。自动宽色域时每块 drawable 52.9 MiB，强制 sRGB 时每块 26.5 MiB。三块缓冲合计约 158.7 → 79.5 MiB，主进程 footprint 中位数约 226.2 → 147.7 MiB。截图中的四块缓冲仍按理论差额估算。MyGo fork 固定到 `17f4fac31ea5`，库回归覆盖宽色域显示器上的 sRGB 窗口。
- **PERF-AC-02 · 根因。** 优化前签名包的空工作台的 `MYGO_FRAME_STATS` 在多次复现中记录了连续 120 次完整 rebuild/s，Metal 损伤区域与首页火焰图稿相符。原 Native 火焰每帧构造和解析 SVG，再由 MyGo 栅格化。优化后以 12 Hz 更新局部绘制，循环缓存上限 8 MiB，复用同一纹理。文件树菜单仅在打开时组装，资源面板按显示精度判断是否需要刷新。
- **PERF-AC-03 · 签名隔离包与本地 HTTP。** 用正式 Runtime 持久化 Browser 标签，以生产工作台打开。空白标签和后台恢复标签均未启动 CEF 辅助进程，也没有 HTTP 请求。恢复可见网页后约 0.66 秒收到首个本地请求。正常退出并重启后，服务端收到上次设置的持久 Cookie。用文件暂时阻断 Browser 数据目录后，解除阻断并执行生产重试路径，约 3.9 秒收到请求。所有验收进程均正常退出。该时间包含应用启动，未测实际点击到首帧的延迟。
- **PERF-AC-04 · 生产快照与自动回归。** 隔离包的资源面板确认返回 `physical-footprint` 和可用的主进程、其他及全局内存。定向回归覆盖未授权或已退出的进程不混用 RSS、整份 RSS 回退、身份不匹配和缺失值。全量 Go 测试、定向 race、构建、模块校验、lint 和签名验证通过。
- **PERF-AC-02 · 渲染复验。** 签名隔离包以浅色、自定义主题的文件树以及深色长 Chat（120 条合成消息）启动，均绘制并正常退出。文件树带空工作台的帧诊断中，大多数稳定秒记录 11～12 次局部重绘，已复现的持续整窗 rebuild 未出现。人工窗口交互、多显示器视觉对照和真实 Provider 实况流式验收未运行。
- **PERF-AC-02 · 60 秒采样。** 空工作台前后三轮均使用独立数据目录和 2200 × 1560 输出。剔除一次中途暂停 981 秒的试验并重测。优化前主进程 CPU 中位数为 0.4%、29.0%、33.3%，P95 为 5.2%、33.8%、37.2%。优化后中位数为 0.0%、0.3%、1.0%，P95 为 7.9%、14.8%、6.9%。连续至少 20% 的最长区间由 33 个约 1 秒采样缩至 1 个采样。展开资源面板后的中位数为 0.0%、0.1%、0.2%，P95 分别为 0.2%、0.3%、5.2%。仍未全面通过 P95 ≤5% 的门槛，尖峰的精确触发源未捕获。Computer Use 未获准操作测试窗口，不能锁定前台输入并完成窗口交互矩阵。
- **PERF-AC-02／03 · 整体内存。** 在相同的 2200 × 1560 空工作台场景，将各进程 footprint 求和。三次采样的中位数约 255.6 → 159.1 MiB。原 CEF GPU、网络及存储进程合计约 71 MiB，新版本无网页时未创建这些进程。该场景优化前已经使用 BGRA8，3456 × 2006 宽色域配对的内存差额单独记录。已确认隔离验收进程全部退出。

<a id="native-browser-footprint-review"></a>

### Native Browser 与内存采样审查回归

- **R-03-AC-02 · TEST-ONLY。** 隐私上下文按 Workspace 和标签归属。关闭标签按其身份清理 CEF 内存上下文，覆盖切回默认和 Workspace 档后关闭，并验证相邻标签的隐私数据仍可用。
- **PERF-AC-03 · TEST-ONLY。** 原应用在 guest 未就绪时保存导航目的地，异步准备完成时检查请求是否仍有效。Native 将 CEF 数据目录准备移出 UI 线程，AppKit 主线程在准备完成时只启动当前可见、仍有有效目的地的 Browser。回归覆盖清除失败地址后保存并恢复空白、导航目标替换、切到后台、关闭标签和应用退出后的迟到结果。
- **PERF-AC-04 · 真机进程采样。** 修复前以 `TZ=JPN-9` 复现当前进程的 footprint 被误判为未知。Darwin 的 `ps` 与 Go 身份比较统一使用 UTC。实测 `UTC` 和 `JPN-9` 都读到 footprint，身份不匹配仍返回未知。RSS 回退和混用保护继续由既有回归覆盖。
- **验证。** 启用 Native Runtime 子进程测试的全量 Go race、Browser 与时区定向 race、Go 构建、lint 和 diff 检查通过。未操作真实窗口。

<a id="native-browser-startup-review"></a>

### Native Browser 延迟启动审查回归

- **PERF-AC-03。** 提交有效网址后在 CEF 准备期间切出 Browser 并退出，重启时恢复最后一次有效提交。后台标签不启动 guest，地址提交本身不计入最近访问。
- **R-03-AC-02／PERF-AC-03。** 从工作台请求关闭标签时，排队期间即禁止迟到的准备结果打开网页。关闭失败时恢复标签的启动资格，关闭成功时照常清理隐私上下文。
- **R-03-AC-02／PERF-AC-03。** 提交无效地址后切换配置档，继续以原有效地址打开网页。显式清空地址时保持空白。
- **PERF-AC-03。** 从侧栏提交首个网址后，CEF 准备期间切到 Chat 输入，网页挂载后保留 Chat 输入焦点。

- **源码核对。** Electron 的 `BrowserTabView.navigate` 在 guest 未就绪时更新会话 URL，配置档切换时从会话 URL 装载新 guest。关闭路径在移除会话完成前登记待关闭标签，写入失败后解除。Native 通过 `navigateBrowser`、`switchBrowserProfile` 和 `closeChatTab` 接入同样的生命周期。
- **定向 Go race。** 验证退出时刷新后台标签的最新有效提交、guest 确认后的最近访问、工作台关闭排队及失败恢复、无效地址后切换配置档和显式清空。MyGo 无窗口测试让 Browser 挂载后继续向 Chat 输入文字。未操作真实窗口。
- **全量验证。** 启用 Native Runtime 子进程测试并加载开发包的 Ghostty 库时，全量 Go race 通过。Go 构建、lint 和 diff 检查通过。

<a id="native-browser-quit-review"></a>

### Native Browser 退出和恢复审查回归

- **PERF-AC-03。** Browser 地址保存完成后自动继续已接受的退出。保存失败时窗口继续可用，保留待保存的网址。退出等待地址保存或 Terminal 清理时，即使 Browser 标签可见，迟到的准备也不能启动 CEF。
- **PERF-AC-03。** CEF 确认需要重启后，普通点击 Chat 网页链接使用系统浏览器，已有 Browser 标签继续提供重启提示。
- **PERF-AC-03。** 空白页崩溃后点击重试会回到空白页，无需新建 guest。

- **源码核对。** 原应用等待会话或草稿保存结果后继续退出，并在内嵌打开不可用时复用系统浏览器入口。Native 在 `handleApplicationClose` 接受退出后阻止 guest 启动，在 `finishWorkspaceWrite` 释放写入队列后继续退出。Chat 链接沿用 `OpenExternal`，Browser 重试保留空白目标。
- **定向 Go race。** 通过生产关闭入口和会话写入完成路径模拟慢写入及失败，覆盖等待保存和 Terminal 关闭期间的迟到准备结果。MyGo 无窗口测试通过重试按钮恢复空白页。Chat 链接回退已核对生产分支，未实际唤起系统浏览器或操作真实窗口。
- **全量验证。** 全量 Go race、Go 构建、lint 和 diff 检查通过。
