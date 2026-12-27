import { useEffect, useRef, useState } from "react";
import { useMessages } from "../i18n";
import { repository } from "../lib/site";
import { Icon } from "./Icon";

const scripts = `${repository}/releases/latest/download`;
const commands = {
  unix: { prompt: "$", text: `curl -fsSL ${scripts}/install.sh | sh` },
  windows: { prompt: ">", text: `irm ${scripts}/install.ps1 | iex` },
};
type Shell = keyof typeof commands;
/** How long the check mark stays after copying, in milliseconds. */
const copiedFor = 1800;

/** The install command for the visitor's system, with a switch to the other one. A click copies it. */
export function InstallCommand({ system }: { system: string | null | undefined }) {
  const { download } = useMessages();
  const [chosen, setChosen] = useState<Shell>();
  const [copied, setCopied] = useState(false);
  const code = useRef<HTMLElement>(null);
  const shell = chosen ?? (system === "Windows" ? "windows" : "unix");
  const { prompt, text } = commands[shell];

  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), copiedFor);
    return () => clearTimeout(timer);
  }, [copied]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
    } catch {
      // Without access to the clipboard, the selected command can still be copied by hand.
      getSelection()?.selectAllChildren(code.current!);
    }
  }
  function choose(next: Shell) {
    setChosen(next);
    setCopied(false);
  }

  return (
    <div className="install">
      <div className="install-head">
        <span>{download.commands}</span>
        <div className="install-shells" role="group" aria-label={download.commands}>
          <button aria-pressed={shell === "unix"} onClick={() => choose("unix")}>
            macOS / Linux
          </button>
          <button aria-pressed={shell === "windows"} onClick={() => choose("windows")}>
            Windows
          </button>
        </div>
      </div>
      <button className={copied ? "install-copy copied" : "install-copy"} title={text} onClick={copy}>
        <span aria-hidden="true">{prompt}</span>
        <code ref={code}>{text}</code>
        <span className="install-action" aria-live="polite">
          <Icon name={copied ? "check" : "copy"} />
          {copied ? download.copied : download.copy}
        </span>
      </button>
    </div>
  );
}
