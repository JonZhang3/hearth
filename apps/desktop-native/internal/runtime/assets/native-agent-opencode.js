// hearth-native-agent-session
const messageRoles = new Map();
const assistantBySession = new Map();
const childSessions = new Map();
const remember = (map, key, value, limit = 256) => { if (!key) return; map.set(key, value); if (map.size > limit) map.delete(map.keys().next().value); };
const rootSession = (id) => { const seen = new Set(); while (childSessions.has(id) && !seen.has(id)) { seen.add(id); id = childSessions.get(id); } return id; };
const post = async (event) => {
  if (!process.env.HEARTH_NATIVE_AGENT_SESSION_TOKEN) return;
  let properties = event?.properties || {};
  const part = properties.part;
  let sessionID = properties.sessionID || properties.sessionId || part?.sessionID || properties.info?.sessionID || (["session.created", "session.updated", "session.deleted"].includes(event?.type) ? properties.info?.id : undefined);
  if (["session.created", "session.updated"].includes(event?.type) && properties.info?.parentID && sessionID) childSessions.set(sessionID, properties.info.parentID);
  if (sessionID && childSessions.has(sessionID)) {
    const childID = sessionID;
    sessionID = rootSession(childID);
    const status = typeof properties.status === "string" ? properties.status : properties.status?.type;
    const type = event?.type;
    const stopped = type === "session.idle" || type === "session.deleted" || type === "session.error" || (type === "session.status" && status === "idle");
    const started = type === "session.created" || (type === "session.status" && ["busy", "retry"].includes(status));
    const waiting = ["permission.asked", "permission.updated", "permission.replied", "question.asked", "question.replied", "question.rejected"].includes(type);
    if (!stopped && !started && !waiting) return;
    event = { type: stopped ? "SubagentStop" : started ? "SubagentStart" : type };
    properties = { ...(waiting ? properties : {}), sessionID, agent_id: childID };
  }
  if (event?.type === "message.updated" && properties.info?.id) remember(messageRoles, properties.info.id, properties.info.role);
  const role = part?.messageID ? messageRoles.get(part.messageID) : undefined;
  const isText = event?.type === "message.part.updated" && part?.type === "text" && part.synthetic !== true && typeof part.text === "string";
  const isUserText = isText && role === "user";
  const isAssistantText = isText && role === "assistant";
  if (isUserText && sessionID) assistantBySession.delete(sessionID);
  if (isAssistantText && sessionID) remember(assistantBySession, sessionID, part.text.slice(0, 4096));
  const status = typeof properties.status === "string" ? properties.status : properties.status?.type;
  const isDone = event?.type === "session.idle" || (event?.type === "session.status" && status === "idle");
  const lastAssistantMessage = isDone && sessionID ? assistantBySession.get(sessionID) : undefined;
  const payload = isUserText
    ? { type: "UserPromptSubmit", properties: { sessionID }, prompt: part.text.slice(0, 4096) }
    : isAssistantText
      ? { type: "AssistantMessage", properties: { sessionID }, role: "assistant", text: part.text.slice(0, 4096) }
      : { type: event?.type, properties: { ...properties, ...(sessionID ? { sessionID } : {}), ...(lastAssistantMessage ? { lastAssistantMessage } : {}) } };
  await deliverNativeHook("opencode", payload);
};
export const HearthAgentSession = async () => ({ event: async ({ event }) => post(event) });
export default HearthAgentSession;
