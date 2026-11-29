# Native Header double-click

Electron's draggable regions consume mouse events before the DOM can handle them.
This Node-API binding installs a window-scoped AppKit local event monitor, preserving
native dragging, Mission Control and traffic-light actions. The main process accepts
only double-clicks within Renderer-reported header bounds and outside controls.
Accepted down/up events are consumed to prevent the system titlebar zoom action.

The monitor is removed before the native window is destroyed and on environment
cleanup. It uses public AppKit APIs and requires no Accessibility permissions.
No application state is stored in the binding.

Vite builds the development binding; Forge builds and signs the target architecture
before packaging. `node-api-headers` is a build-only dependency. Use
`node apps/desktop/scripts/build-window-header-macos.cjs` to compile without opening
any windows. Run `bun run --cwd apps/desktop test:tabs` for headless lifecycle/hit-region checks.
Real mouse/Space verification remains an explicit native integration test.
