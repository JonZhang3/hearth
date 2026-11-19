# Native dependency patches

The root `go.mod` resolves `github.com/egoist/mygo` to a fixed commit on the
[Hearth MyGo fork](https://github.com/JonZhang3/mygo/tree/hearth/patches-main).
The historical patch files here document the previous vendor changes. Maintain
the active patches in the fork, which also contains compatibility changes carried
forward from the vendor tree and adaptations to newer upstream APIs.

`mygo-literal-font-families.patch` corrects MyGo's internal font-list parser:
quoted commas, escaped quotes and backslashes must remain in a single literal
font family, as `typography-state.ts` requires. Without this patch, MyGo splits
quoted names with `strings.Split` and does not decode escaped names. No public
API or platform font-selection order is changed.

`mygo-notification-release.patch` adds explicit release of a notification's
in-process callback owner without removing the delivered OS notification. Late
clicks remain application-owned; an older object cannot detach a replacement.

`mygo-update-preparation.patch` separates signed archive preparation from the
installation commit, allowing the host to flush drafts and stop its Runtime
before files are replaced or the macOS after-exit helper is staged. It also adds
read-only feed configuration detection and matching browser API stubs. Its tests
exercise real signed archives, cancellation and invalid signatures without
starting an install helper or opening a window.

When updating the fork, publish its patch branch, resolve the intended commit
with `go mod download -json github.com/JonZhang3/mygo@<commit>`, and update the
replacement to the reported version. Run `go mod tidy` and verify the module
from the repository root:

```sh
go mod verify
go test github.com/egoist/mygo/internal/text -run TestHearthLiteralFontSelection
go test github.com/egoist/mygo
go test ./...
go build ./...
node apps/desktop-native/scripts/dev.cjs --build-only
```

`mygo-local-drag-preview.patch` lets a local drag source retain a custom
preview painter even after its virtual list row leaves the viewport.

`mygo-terminal-context-menu.patch` lets a host attach a menu to the actual
terminal input element and reuse the built-in clipboard, selection and clear
actions with their effective shortcuts. The terminal handles mouse reports
before the menu can claim a secondary click.

`mygo-terminal-wrapped-links.patch` reads the complete soft-wrapped line from
Ghostty, including scrollback outside the visible viewport, before matching
file paths or URLs. Set `MYGO_GHOSTTY_VT` to the bundled native library and run
`go test github.com/egoist/mygo/plugins/terminal -run TestTerminalLinksPreserveSoftWrappedTargets`
to check link activation against the pinned library.

`mygo-terminal-link-activation.patch` lets Hearth validate hovered paths
asynchronously and handle primary clicks without taking over drag selection.
It also recognizes bare filenames and limits long directory-listing links to
the filename column. Run the Terminal package's `TestTerminalLinks` tests
against the bundled Ghostty library.

The focused native-dependency compatibility check is intentionally outside the
product-domain suite. Ordinary `go test ./...` covers the Hearth module.
Run the focused tests whenever changing the MyGo pin. Remove the patch
when the pinned upstream implementation provides equivalent literal parsing.
Platform font availability and shaping still require live platform verification.

`mygo-tree-row-accessibility.patch` exposes the actual virtual list row Element
and consumes a native assistive expansion request. File Explorer can therefore
provide one directory tree item, normal leaf rows and reachable inline inputs,
without creating a second nested tree item or swallowing Expand/Collapse. The
helpers add no platform imports; unused applications link no additional code.
The production editor reaches `ui/editor` and `internal/diff` from the same
pinned SDK. Reapply the tree patch before the editor patch.

`mygo-file-editor.patch` exposes the editor's independent find toolbar to
assistive technology. It supports preserve-case replacement and prevents a
bounded search result from silently producing a partial Replace All. The native
Markdown package accepts a prepared document and exposes block geometry for
source/preview synchronization. Its theme supports independent code block size
and horizontal table rules.

`mygo-embedded-view.patch` hosts an externally owned AppKit child view in
MyGo's clipped native web layer. It uses the existing placement, overlay hit
testing, accessibility and focus traversal paths. CEF owns guest rendering
and lifetime.

`mygo-list-disclosure-anchor.patch` lets an explicit disclosure preserve a
virtual list row at its viewport position and temporarily pause end following.
The list still clamps the anchor to its content and accepts normal scrolling.

`mygo-inline-object-painter.patch` dispatches inline object painting to the
text span that owns it. Chat links use it to keep icons inside the clickable
text range and participate in normal paragraph wrapping.

`mygo-richtext-composer.patch` exposes application key and clipboard handling,
committed edit notifications and view styling for `ui/richtext`. It also preserves
soft line breaks and semantic attachment tokens in Composer Markdown.
