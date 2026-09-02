import { describe, expect, test } from "bun:test";
import { splitTerminalInput } from "../src/renderer/features/terminal/terminal-input";

describe("Terminal input", () => {
  test("splits large UTF-8 input without breaking Unicode code points", () => {
    const input = `${"a".repeat(64 * 1024 - 2)}你🙂`;
    const chunks = splitTerminalInput(input);
    expect(chunks.join("")).toBe(input);
    expect(chunks).toHaveLength(2);
    expect(new TextEncoder().encode(chunks[0]).byteLength).toBeLessThanOrEqual(64 * 1024);
    expect(new TextEncoder().encode(chunks[1]).byteLength).toBeLessThanOrEqual(64 * 1024);
  });
});
