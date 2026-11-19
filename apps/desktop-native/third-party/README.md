# Embedded discovery compatibility

The native Runtime embeds the original read-only command discovery rules from
`packages/runtime/src/script-discovery.ts`, its adapters and their parsers. A
pure-Go Goja interpreter runs this one module in a fresh isolated context for
each scan. It has no module loader, Node.js runtime, process execution or network
API. Go provides Workspace-confined, read-only file handles and path/hash helpers.
Project command strings remain data; scanning and saving do not execute them.

Regenerate after changing the original scanner, its contract or dependencies:

```sh
bun apps/desktop-native/scripts/generate-script-discovery.ts
bun apps/desktop-native/scripts/generate-script-discovery.ts --check
```

The generated manifest records every bundled input's hash and package versions.
The generated notices accompany the application under `Contents/Resources` on
macOS (beside the executable on other platforms). Other native dependencies keep
their upstream notices in `vendor`.

`@nodable/entities` omits its MIT license from the published package. The retained
`nodable-val-parsers-LICENSE` is from the declared upstream repository:
https://github.com/nodable/val-parsers/blob/main/LICENSE

This compatibility boundary covers only discovery. Application UI, state,
commands, persistence and process supervision remain Go/MyGo. Pi extension
compatibility is a separate boundary; this scanner does not introduce Node.js.
