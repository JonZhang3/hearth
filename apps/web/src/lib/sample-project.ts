// The example project in the demo window. Its texts are in the messages.

/** The changes of src/shortcuts.ts and tests/shortcuts.test.ts, with the marks of a diff. */
export const patches = [
  [
    '-import { openPalette } from "./palette"',
    '+import { openPalette } from "./palette.ts"',
    " ",
    " export function onKeyDown(event: KeyboardEvent) {",
    "-  if (event.metaKey) {",
    "+  const target = event.target",
    "+  if (target instanceof HTMLElement) {",
    "+    if (target.isContentEditable) return",
    '+    if (target.matches("input, textarea")) return',
    "+  }",
    "+",
    "+  const key = event.key.toLowerCase()",
    '+  if (event.metaKey && key === "k") {',
    "     event.preventDefault()",
    "     openPalette()",
    "   }",
    " }",
  ],
  [
    ' import { onKeyDown } from "../src/shortcuts.ts"',
    '+import test from "node:test"',
    '+import assert from "node:assert/strict"',
    "+",
    "+globalThis.HTMLElement = class {",
    "+  constructor(tag) { this.tag = tag }",
    '+  matches(tags) { return tags.split(", ").includes(this.tag) }',
    "+}",
    "+let opened = false",
    "+globalThis.document = {",
    "+  querySelector: () => ({ showModal() { opened = true } }),",
    "+}",
    "+",
    '+function shortcut(key, tag = "body", metaKey = true) {',
    "+  opened = false",
    "+  onKeyDown({ key, metaKey, target: new HTMLElement(tag), preventDefault() {} })",
    "+  return opened",
    "+}",
    "+",
    '+test("Command + K opens the palette", () => assert.ok(shortcut("k")))',
    '+test("Other shortcuts stay available", () => assert.ok(!shortcut("p")))',
    '+test("Typing in an input stays local", () => assert.ok(!shortcut("k", "input")))',
    '+test("Text areas keep focus", () => assert.ok(!shortcut("k", "textarea")))',
    '+test("K alone is ignored", () => assert.ok(!shortcut("k", "body", false)))',
  ],
];

export const testCommand = "node --test";
export const testResults = [
  "✔ Command + K opens the palette (0.580125ms)",
  "✔ Other shortcuts stay available (0.077125ms)",
  "✔ Typing in an input stays local (0.101208ms)",
  "✔ Text areas keep focus (0.065345ms)",
  "✔ K alone is ignored (0.066041ms)",
  "ℹ tests 5",
  "ℹ suites 0",
  "ℹ pass 5",
  "ℹ fail 0",
  "ℹ cancelled 0",
  "ℹ skipped 0",
  "ℹ todo 0",
  "ℹ duration_ms 99.830917",
];

/** What the status bar shows with each view or tool open. */
export const sampleUsage = {
  none: "3.2% · 286.4 MiB",
  files: "2.8% · 288.1 MiB",
  changes: "4.7% · 291.5 MiB",
  diff: "5.1% · 294.6 MiB",
  terminal: "8.6% · 308.2 MiB",
};
