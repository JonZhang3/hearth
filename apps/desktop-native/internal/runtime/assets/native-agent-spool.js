async function deliverNativeHook(kind, payload) {
  const token = process.env.HEARTH_NATIVE_AGENT_SESSION_TOKEN;
  let endpoint = process.env.HEARTH_NATIVE_AGENT_SESSION_ENDPOINT;
  const endpointFile = process.env.HEARTH_NATIVE_AGENT_SESSION_ENDPOINT_FILE;
  if (!token) return;
  if (endpointFile) {
    try {
      const { readFile } = await import("node:fs/promises");
      const settings = await readFile(endpointFile, "utf8");
      endpoint = settings.match(/^HEARTH_NATIVE_AGENT_SESSION_ENDPOINT=(.+)$/m)?.[1].trim() || endpoint;
    } catch {}
  }
  if (!endpoint) return;
  try {
    const response = await fetch(endpoint + "/hook/" + kind, {
      method: "POST",
      headers: { "content-type": "application/json", "x-hearth-agent-session-token": token },
      body: JSON.stringify(payload),
      signal: AbortSignal.timeout(1000),
    });
    if (response.status < 500 && response.status !== 408 && response.status !== 429) return;
  } catch {
    // Transport failures share the retry path with temporary server errors.
  }
  await spoolNativeHook(kind, payload);
}

// Publish only complete payloads. The Runtime owns this pane directory and
// removes it when the user disables hooks, so writers must never create it.
async function spoolNativeHook(kind, payload) {
  const directory = process.env.HEARTH_NATIVE_AGENT_SESSION_SPOOL_DIR;
  if (!directory) return;
  const fs = await import("node:fs/promises");
  const { join } = await import("node:path");
  const { randomUUID } = await import("node:crypto");
  const id = randomUUID();
  const temporary = join(directory, ".pending-" + id);
  try {
    const data = JSON.stringify(payload);
    const size = Buffer.byteLength(data);
    if (size > 128 * 1024) return;
    const files = await fs.readdir(directory, { withFileTypes: true });
    if (files.length >= 1024) return;
    let total = size;
    for (const file of files) {
      if (file.isFile()) total += (await fs.stat(join(directory, file.name)).catch(() => ({ size: 0 }))).size;
      if (total > 5 * 1024 * 1024) return;
    }
    await fs.writeFile(temporary, data, { mode: 0o600, flag: "wx" });
    await fs.rename(temporary, join(directory, kind + "-" + id));
  } catch {
    // The pane may have closed during delivery.
  } finally {
    await fs.unlink(temporary).catch(() => {});
  }
}
