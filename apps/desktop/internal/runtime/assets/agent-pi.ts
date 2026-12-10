// hearth-agent-session
export default function (pi) {
  let session = {};
  let lastAssistantMessage;
  let deliveryActive = false;
  let pendingSession;
  let pendingPayload;
  const settled = [];
  const update = (ctx) => { const manager = ctx?.sessionManager; const session_id = manager?.getSessionId?.(); const session_file = manager?.getSessionFile?.(); const session_title = manager?.getSessionName?.(); session = typeof session_id === "string" && session_id ? { session_id, ...(typeof session_file === "string" && session_file ? { session_file } : {}), ...(typeof session_title === "string" && session_title ? { session_title: session_title.slice(0, 512) } : {}) } : {}; };
  const extractAssistantText = (message) => message?.role === "assistant" ? (typeof message.content === "string" ? message.content : Array.isArray(message.content) ? message.content.filter((part) => part?.type === "text" && typeof part.text === "string").map((part) => part.text).join(" ") : "") : "";
  const send = async (payload) => {
    if (payload.session_id) await deliverNativeHook("pi", payload);
  };
  const drain = () => { if (deliveryActive) return; if (!pendingSession && !pendingPayload) { settled.splice(0).forEach((resolve) => resolve()); return; } const payload = pendingSession || pendingPayload; if (pendingSession) pendingSession = undefined; else pendingPayload = undefined; deliveryActive = true; void send(payload).finally(() => { deliveryActive = false; drain(); }); };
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
  // Other reasons are followed by the next session's session_start. Pi awaits
  // this handler, so the final report is delivered before the process exits.
  pi.on("session_shutdown", (event, ctx) => { if (event?.reason !== "quit") return; post("session_shutdown", ctx); return new Promise((resolve) => { settled.push(resolve); drain(); }); });
  pi.on("agent_settled", (_event, ctx) => post("agent_settled", ctx, undefined, lastAssistantMessage ? { lastAssistantMessage } : {}));
}
