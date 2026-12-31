// hearth-agent-session
// Forward only the events the Runtime turns into activity or titles. OpenCode
// publishes every bus event here, including streaming parts and file changes.
const forwarded = new Set(["session.created", "session.deleted", "session.status", "session.idle", "session.error", "permission.asked", "permission.updated", "permission.replied", "question.asked", "question.replied", "question.rejected", "tui.session.select"]);
// OpenCode 2 loads this file once for each directory, and every copy gets the
// events of all of them. Share what they know, so that each event counts once
// and reports leave in one order.
const shared = (globalThis[Symbol.for("hearth.agent-session")] ??= { messageRoles: new Map(), childSessions: new Map(), titles: new Map(), prompts: new Map(), answering: new Map(), reported: new Map(), refused: new Map(), queue: Promise.resolve(), queued: 0 });
const { messageRoles, childSessions, titles, prompts, answering, reported, refused } = shared;
// The latest answer of each session, which its notification shows. A copy
// of an earlier release may have made the shared state without it.
const replies = (shared.replies ??= new Map());
const remember = (map, key, value, limit = 256) => { if (!key) return; map.delete(key); map.set(key, value); if (map.size > limit) map.delete(map.keys().next().value); };
const rootSession = (id) => { const seen = new Set(); while (childSessions.has(id) && !seen.has(id)) { seen.add(id); id = childSessions.get(id); } return id; };
const statusOf = (properties) => typeof properties.status === "string" ? properties.status : properties.status?.type;
// Deliver in publication order: a late update must not overtake the idle event.
// A full queue sheds progress reports but never the event that settles a turn.
const settles = new Set(["session.idle", "session.error", "session.deleted", "SubagentStop"]);
const deliver = (payload) => {
  if (shared.queued >= 256 && !settles.has(payload.type) && !(payload.type === "session.status" && statusOf(payload.properties) === "idle")) return;
  shared.queued++;
  shared.queue = shared.queue.then(() => deliverNativeHook("opencode", payload)).catch(() => {}).finally(() => { shared.queued--; });
};
const post = (event) => {
  const type = event?.type;
  const properties = event?.properties || {};
  const part = properties.part;
  const info = properties.info;
  let sessionID = properties.sessionID || properties.sessionId || part?.sessionID || info?.sessionID || (["session.created", "session.updated", "session.deleted"].includes(type) ? info?.id : undefined);
  if (["session.created", "session.updated"].includes(type) && info?.parentID && sessionID) remember(childSessions, sessionID, info.parentID, 1024);
  if (!process.env.HEARTH_AGENT_SESSION_TOKEN) return;
  if (type === "message.updated" && info?.id) remember(messageRoles, info.id, info.role);
  if (sessionID && childSessions.has(sessionID)) {
    const childID = sessionID;
    sessionID = rootSession(childID);
    const status = statusOf(properties);
    const stopped = type === "session.idle" || type === "session.deleted" || type === "session.error" || (type === "session.status" && status === "idle");
    const started = type === "session.created" || (type === "session.status" && ["busy", "retry"].includes(status));
    const waiting = ["permission.asked", "permission.updated", "permission.replied", "question.asked", "question.replied", "question.rejected"].includes(type);
    if (stopped || started || waiting) deliver({ type: stopped ? "SubagentStop" : started ? "SubagentStart" : type, properties: { ...(waiting ? properties : {}), sessionID, agent_id: childID } });
    return;
  }
  if (type === "message.part.updated") {
    if (!sessionID || part?.type !== "text" || part.synthetic === true || typeof part.text !== "string") return;
    const role = messageRoles.get(part.messageID);
    if (role === "user" && !prompts.has(part.messageID)) {
      remember(prompts, part.messageID, true);
      answering.delete(sessionID);
      replies.delete(sessionID);
      deliver({ type: "UserPromptSubmit", properties: { sessionID }, prompt: part.text.slice(0, 4096) });
    } else if (role === "assistant") {
      // A part's text grows as it streams, and arrives whole each time.
      remember(replies, sessionID, part.text.slice(0, 4096));
      if (answering.has(sessionID)) return;
      // One report per turn is enough; streamed text repeats this event.
      remember(answering, sessionID, true);
      deliver({ type: "AssistantMessage", properties: { sessionID } });
    }
    return;
  }
  if (type === "session.created" || type === "session.updated") {
    const title = typeof info?.title === "string" ? info.title.slice(0, 512) : "";
    const changed = sessionID && titles.get(sessionID) !== title;
    if (sessionID) remember(titles, sessionID, title);
    if (type === "session.updated" && changed && title) deliver({ type, properties: { sessionID, info: { id: sessionID, title } } });
  }
  const settled = type === "session.idle" || (type === "session.status" && statusOf(properties) === "idle");
  if (settled) answering.delete(sessionID);
  const reply = settled ? replies.get(sessionID) : undefined;
  if (forwarded.has(type)) deliver({ type, properties: { ...properties, ...(sessionID ? { sessionID } : {}), ...(reply ? { lastAssistantMessage: reply } : {}) } });
};
// Return the queue so a host that awaits its plugins flushes before exiting.
const server = async () => ({
  event: async ({ event }) => { post(event); return shared.queue; },
  // OpenCode 2 tells each command its session. Tell it here too, so that what a
  // command leaves running is found from its Chat, a sub-agent's included.
  "shell.env": async ({ sessionID }, output) => { if (sessionID) output.env.OPENCODE_SESSION_ID = rootSession(sessionID); },
});
// The events of OpenCode 2 say the same things under other names.
const translate = (event) => {
  const data = event?.data || {};
  const sessionID = data.sessionID;
  switch (event?.type) {
    case "session.created":
      return { type: "session.created", properties: { sessionID, info: { id: sessionID, parentID: data.parentID, title: data.title } } };
    case "session.renamed":
      return { type: "session.updated", properties: { sessionID, info: { id: sessionID, title: data.title } } };
    case "session.deleted":
      return { type: "session.deleted", properties: { sessionID } };
    case "session.execution.started":
      return { type: "session.status", properties: { sessionID, status: { type: "busy" } } };
    case "session.execution.succeeded":
      return { type: "session.idle", properties: { sessionID } };
    case "session.execution.interrupted":
      // A server that shuts down goes on with the work when it is back. Before
      // 2.4.5 a run that the user's refusal ended gave the same reason.
      return data.reason === "shutdown" && !refused.has(sessionID) ? undefined : { type: "session.idle", properties: { sessionID } };
    case "session.execution.failed":
      return { type: "session.error", properties: { sessionID } };
    case "permission.asked": {
      const resources = Array.isArray(data.resources) ? data.resources.filter((value) => typeof value === "string").join(", ") : "";
      const asked = typeof data.message === "string" && data.message ? data.message : [data.action, resources].filter((value) => typeof value === "string" && value).join(": ");
      return { type: event.type, properties: { sessionID, ...(asked ? { interactionMessage: asked.slice(0, 4096) } : {}) } };
    }
    case "permission.replied":
      return { type: event.type, properties: { sessionID } };
    case "form.created": {
      const form = data.form || {};
      const fields = Array.isArray(form.fields) ? form.fields.map((field) => field?.title).filter((value) => typeof value === "string" && value) : [];
      const asked = [form.title, ...fields].filter((value) => typeof value === "string" && value).join(" ");
      return { type: "question.asked", properties: { sessionID: form.sessionID, ...(asked ? { interactionMessage: asked.slice(0, 4096) } : {}) } };
    }
    case "form.replied":
      return { type: "question.replied", properties: { sessionID } };
    case "form.cancelled":
      return { type: "question.rejected", properties: { sessionID } };
  }
};
const post2 = (event) => {
  if (!event?.id || reported.has(event.id)) return;
  const { type, data = {} } = event;
  // A Chat's server has no Terminal to report to. It still learns which
  // session started which, so a sub-agent's commands name the Chat's session.
  if (!process.env.HEARTH_AGENT_SESSION_TOKEN) {
    if (type === "session.created") post(translate(event));
    return;
  }
  const child = childSessions.has(data.sessionID);
  if (type === "session.inbox.enqueued") {
    const text = data.item?.payload?.text;
    if (data.item?.type !== "user" || child || typeof text !== "string") return;
    remember(reported, event.id, true, 1024);
    answering.delete(data.sessionID);
    replies.delete(data.sessionID);
    deliver({ type: "UserPromptSubmit", properties: { sessionID: data.sessionID }, prompt: text.slice(0, 4096) });
    return;
  }
  if (type === "session.text.ended") {
    remember(reported, event.id, true, 1024);
    if (!child && typeof data.text === "string" && data.text) remember(replies, data.sessionID, data.text.slice(0, 4096));
    return;
  }
  if (type === "session.text.started") {
    remember(reported, event.id, true, 1024);
    if (child || answering.has(data.sessionID)) return;
    remember(answering, data.sessionID, true);
    deliver({ type: "AssistantMessage", properties: { sessionID: data.sessionID } });
    return;
  }
  const known = translate(event);
  // A form can belong to an MCP server instead of a session.
  if (!known?.properties.sessionID || known.properties.sessionID === "global") return;
  remember(reported, event.id, true, 1024);
  if (type === "session.execution.started") refused.delete(data.sessionID);
  if (type === "form.cancelled" || (type === "permission.replied" && data.reply === "reject")) remember(refused, data.sessionID, true);
  post(known);
};
const setup = (context) => {
  const events = context.event.subscribe()[Symbol.asyncIterator]();
  void (async () => {
    for (let next = await events.next(); !next.done; next = await events.next()) post2(next.value);
  })().catch(() => {});
  return async () => { await events.return?.(); await shared.queue; };
};
// Early versions of OpenCode 1 call the export itself, and OpenCode 2 takes only
// an object. The 1.x program runs from its source tree, in its workers too.
export default /[\\/]src[\\/].+\.[jt]s$/.test(globalThis.Bun?.main ?? "") ? server : { id: "hearth-agent-session", server, setup };
