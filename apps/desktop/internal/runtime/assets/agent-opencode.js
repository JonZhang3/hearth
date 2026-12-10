// hearth-agent-session
// Forward only the events the Runtime turns into activity or titles. OpenCode
// publishes every bus event here, including streaming parts and file changes.
const forwarded = new Set(["session.created", "session.deleted", "session.status", "session.idle", "session.error", "permission.asked", "permission.updated", "permission.replied", "question.asked", "question.replied", "question.rejected", "tui.session.select"]);
const messageRoles = new Map();
const childSessions = new Map();
const titles = new Map();
const prompts = new Map();
const answering = new Map();
const remember = (map, key, value, limit = 256) => { if (!key) return; map.delete(key); map.set(key, value); if (map.size > limit) map.delete(map.keys().next().value); };
const rootSession = (id) => { const seen = new Set(); while (childSessions.has(id) && !seen.has(id)) { seen.add(id); id = childSessions.get(id); } return id; };
const statusOf = (properties) => typeof properties.status === "string" ? properties.status : properties.status?.type;
// Deliver in publication order: a late update must not overtake the idle event.
// A full queue sheds progress reports but never the event that settles a turn.
const settles = new Set(["session.idle", "session.error", "session.deleted", "SubagentStop"]);
let queue = Promise.resolve();
let queued = 0;
const deliver = (payload) => {
  if (queued >= 256 && !settles.has(payload.type) && !(payload.type === "session.status" && statusOf(payload.properties) === "idle")) return;
  queued++;
  queue = queue.then(() => deliverNativeHook("opencode", payload)).catch(() => {}).finally(() => { queued--; });
};
const post = (event) => {
  if (!process.env.HEARTH_AGENT_SESSION_TOKEN) return;
  const type = event?.type;
  const properties = event?.properties || {};
  const part = properties.part;
  const info = properties.info;
  let sessionID = properties.sessionID || properties.sessionId || part?.sessionID || info?.sessionID || (["session.created", "session.updated", "session.deleted"].includes(type) ? info?.id : undefined);
  if (type === "message.updated" && info?.id) remember(messageRoles, info.id, info.role);
  if (["session.created", "session.updated"].includes(type) && info?.parentID && sessionID) remember(childSessions, sessionID, info.parentID, 1024);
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
      deliver({ type: "UserPromptSubmit", properties: { sessionID }, prompt: part.text.slice(0, 4096) });
    } else if (role === "assistant" && !answering.has(sessionID)) {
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
  if (type === "session.idle" || (type === "session.status" && statusOf(properties) === "idle")) answering.delete(sessionID);
  if (forwarded.has(type)) deliver({ type, properties: { ...properties, ...(sessionID ? { sessionID } : {}) } });
};
// Return the queue so a host that awaits its plugins flushes before exiting.
export const HearthAgentSession = async () => ({ event: async ({ event }) => { post(event); return queue; } });
export default HearthAgentSession;
