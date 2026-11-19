// hearth-native-agent-session
export default function (pi) {
  let session = {};
  let lastAssistantMessage;
  let deliveryActive = false;
  let pendingSession;
  let pendingPayload;
  const update = (ctx) => { const manager = ctx?.sessionManager; const session_id = manager?.getSessionId?.(); const session_file = manager?.getSessionFile?.(); const session_title = manager?.getSessionName?.(); session = typeof session_id === "string" && session_id ? { session_id, ...(typeof session_file === "string" && session_file ? { session_file } : {}), ...(typeof session_title === "string" && session_title ? { session_title: session_title.slice(0, 512) } : {}) } : {}; };
  const extractAssistantText = (message) => message?.role === "assistant" ? (typeof message.content === "string" ? message.content : Array.isArray(message.content) ? message.content.filter((part) => part?.type === "text" && typeof part.text === "string").map((part) => part.text).join(" ") : "") : "";
  const send = async (payload) => { let endpoint = process.env.HEARTH_NATIVE_AGENT_SESSION_ENDPOINT; const token = process.env.HEARTH_NATIVE_AGENT_SESSION_TOKEN; try { const file = process.env.HEARTH_NATIVE_AGENT_SESSION_ENDPOINT_FILE; const match = file ? require("fs").readFileSync(file, "utf8").match(/^HEARTH_NATIVE_AGENT_SESSION_ENDPOINT=(.+)$/m) : null; if (match?.[1]) endpoint = match[1].trim(); } catch {} if (!endpoint || !token || !payload.session_id) return; await fetch(endpoint + "/hook/pi", { method: "POST", headers: { "content-type": "application/json", "x-hearth-agent-session-token": token }, body: JSON.stringify(payload), signal: AbortSignal.timeout(1000) }).catch(() => { const path = process.env.HEARTH_NATIVE_AGENT_SESSION_SPOOL_FILE; if (!path) return; try { const fs = require("fs"); if (!fs.existsSync(path) || fs.statSync(path).size < 5242880) fs.appendFileSync(path, JSON.stringify({ source: "pi", receivedAt: Date.now(), payload }) + "\n"); } catch {} }); };
  const drain = () => { if (deliveryActive || (!pendingSession && !pendingPayload)) return; const payload = pendingSession || pendingPayload; if (pendingSession) pendingSession = undefined; else pendingPayload = undefined; deliveryActive = true; void send(payload).finally(() => { deliveryActive = false; drain(); }); };
  const post = (eventName, ctx, event, extra = {}) => { update(ctx); const payload = { eventName, ...session, ...(ctx?.model?.id ? { modelId: ctx.model.id } : {}), ...(typeof event?.prompt === "string" ? { prompt: event.prompt.slice(0, 4096) } : {}), ...(typeof event?.toolName === "string" ? { tool_name: event.toolName.slice(0, 128) } : {}), ...(event?.args ?? event?.input ? { tool_input: event?.args ?? event?.input } : {}), ...extra }; if (eventName === "session_start") { pendingSession = payload; pendingPayload = undefined; } else pendingPayload = payload; drain(); };
  pi.on("session_start", (_event, ctx) => { lastAssistantMessage = undefined; post("session_start", ctx); });
  pi.on("session_info_changed", (_event, ctx) => post("session_info_changed", ctx));
  pi.on("model_select", (_event, ctx) => post("model_select", ctx));
  pi.on("before_agent_start", (event, ctx) => { lastAssistantMessage = undefined; post("before_agent_start", ctx, event); });
  pi.on("message_end", (event, ctx) => { const text = extractAssistantText(event?.message); if (!text) return; lastAssistantMessage = text.slice(0, 4096); post("message_end", ctx, event, { role: "assistant", text: lastAssistantMessage }); });
  pi.on("tool_call", (event, ctx) => post("tool_call", ctx, event));
  pi.on("ui_prompt_start", (event, ctx) => post("ui_prompt_start", ctx, undefined, { promptKind: typeof event?.kind === "string" ? event.kind : undefined }));
  pi.on("ui_prompt_end", (_event, ctx) => post("ui_prompt_end", ctx));
  pi.on("tool_execution_start", (event, ctx) => post("tool_execution_start", ctx, event));
  pi.on("tool_execution_end", (event, ctx) => post("tool_execution_end", ctx, event));
  pi.on("agent_settled", (_event, ctx) => post("agent_settled", ctx, undefined, lastAssistantMessage ? { lastAssistantMessage } : {}));
}
