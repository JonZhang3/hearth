# Native file ignore matcher

`ignore-7.0.6.js` is the unmodified browser-compatible CommonJS source from
`packages/runtime/node_modules/ignore/index.js`, the Electron runtime's pinned
`ignore` dependency. `ignore.LICENSE-MIT` retains its upstream license.

The Go runtime executes this library with the existing pure-Go Goja interpreter.
Only platform metadata and .gitignore strings are provided: there is no Node.js,
CommonJS loader, filesystem, network or host execution API in this interpreter.
Refresh this copy when the source runtime upgrades its matcher, then compare the
two engines with escaped rules, negation, parent exclusions and nested scopes.
