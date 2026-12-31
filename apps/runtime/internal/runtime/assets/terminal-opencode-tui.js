// Reads OpenCode's actual TUI route, including selections made within /sessions.
import { renameSync, writeFileSync } from "node:fs";

export default {
  id: "hearth-terminal-session-observer",
  tui(api) {
    const path = new URL("./opencode-route", import.meta.url);
    const pending = new URL("./opencode-route.tmp", import.meta.url);
    let last;
    const capture = () => {
      const route = api.route.current;
      const id = route.name === "session" ? route.params?.sessionID : "";
      if (typeof id !== "string" || id === last || (last === undefined && !id) ||
          (id && !/^[A-Za-z0-9][A-Za-z0-9_-]{0,255}$/.test(id))) return;
      try {
        writeFileSync(pending, id + "\n", { mode: 0o600 });
        renameSync(pending, path);
        last = id;
      } catch {}
    };
    capture();
    const timer = setInterval(capture, 50);
    api.lifecycle.onDispose(() => {
      clearInterval(timer);
      capture();
    });
  },
};
