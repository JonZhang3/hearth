// Reads OpenCode 2's actual TUI route, including selections made within /sessions.
import { renameSync, writeFileSync } from "node:fs";

export default {
  id: "hearth-terminal-session-observer",
  setup(context) {
    const path = context.options.route;
    if (typeof path !== "string") return;
    const pending = path + ".tmp";
    let last;
    const capture = () => {
      const route = context.ui.router.current();
      // A page of a plugin keeps the session it was opened from.
      if (route.type === "plugin") return;
      const id = route.type === "session" ? route.sessionID : "";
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
    return () => {
      clearInterval(timer);
      capture();
    };
  },
};
