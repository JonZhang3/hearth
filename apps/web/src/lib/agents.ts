import antigravity from "../assets/agents/antigravity.png";
import claudeCode from "../assets/agents/claude-code.svg";
import codex from "../assets/agents/codex-color.svg";
import grok from "../assets/agents/grok.svg";
import opencode from "../assets/agents/opencode.svg";
import pi from "../assets/agents/pi.svg";

/** The class name sets the size of an icon, as each one has its own margins. */
export const agents = {
  codex: { name: "Codex", icon: codex, className: "codex-color" },
  claudeCode: { name: "Claude Code", icon: claudeCode, className: "claude-code" },
  opencode: { name: "OpenCode", icon: opencode, className: "opencode" },
  pi: { name: "Pi", icon: pi, className: "pi" },
  antigravity: { name: "Antigravity", icon: antigravity, className: "antigravity" },
  grok: { name: "Grok Build", icon: grok, className: "grok" },
};

export type AgentID = keyof typeof agents;
