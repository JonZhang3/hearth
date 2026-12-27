import { type MouseEvent, useEffect, useLayoutEffect, useRef, useState } from "react";
import { fill, fillNodes, useMessages } from "../i18n";
import { patches, sampleUsage, testCommand, testResults } from "../lib/sample-project";
import {
  type Walkthrough,
  type WalkthroughState,
  initialState,
  startWalkthrough,
} from "../scenes/walkthrough";
import { Icon, PointerArrow } from "./Icon";

/** The icons of the chapters, whose titles are in the messages. */
const chapterIcons = ["chat", "branch", "terminal"];

function chapterOf({ view, tool, focus }: WalkthroughState) {
  if (tool === "terminal") return 2;
  return view === "diff" || (tool === "changes" && focus === "tool") ? 1 : 0;
}

/** Patch numbers the lines of a small TypeScript diff and colors its strings and keywords. */
function Patch({ id, lines, hidden }: { id: string; lines: string[]; hidden: boolean }) {
  let before = 0;
  let after = 0;
  return (
    <div className="patch" id={id} hidden={hidden}>
      {lines.map((line, index) => {
        const mark = line[0];
        if (mark !== "+") before++;
        if (mark !== "-") after++;
        const tokens = line
          .slice(1)
          .split(/("[^"]*"|\b(?:import|from|export|function|const|let|if|return|instanceof|new|class)\b)/);
        return (
          <div key={index} className={mark === "-" ? "removed" : mark === "+" ? "added" : undefined}>
            <span>{mark === "-" ? before : after}</span>
            {/* The split leaves its matches at the odd places. */}
            {tokens.map((token, place) => {
              if (place % 2 === 0) return token;
              return token[0] === '"' ? <u key={place}>{token}</u> : <b key={place}>{token}</b>;
            })}
          </div>
        );
      })}
    </div>
  );
}

/** Hearth's window with local example data. No command is ever sent to a shell. */
export function Workbench() {
  const messages = useMessages().workbench;
  const { reply } = messages;
  const player = useRef<HTMLDivElement>(null);
  const bench = useRef<HTMLDivElement>(null);
  const pointer = useRef<HTMLDivElement>(null);
  const diff = useRef<HTMLDivElement>(null);
  const walkthrough = useRef<Walkthrough>(null);
  const [state, setState] = useState(initialState);
  const { view, tool, focus, playing, conversation, open, review } = state;
  useEffect(() => {
    const controller = new AbortController();
    walkthrough.current = startWalkthrough(
      bench.current!,
      pointer.current!,
      reply,
      setState,
      controller.signal,
    );
    return () => controller.abort();
  }, [reply]);

  // Opening a file from the list of changes scrolls to its part of the diff.
  useLayoutEffect(() => {
    const pane = diff.current!;
    pane.scrollTop = 0;
    if (!review?.file) return;
    const target = pane.querySelector(`[data-patch="${review.file}"]`)!;
    pane.scrollTop = target.getBoundingClientRect().top - pane.getBoundingClientRect().top;
  }, [review]);

  const [fullscreen, setFullscreen] = useState(false);
  // Where a browser has no full screen for elements, the player fills the page instead.
  const [enlarged, setEnlarged] = useState(false);
  const large = fullscreen || enlarged;
  useEffect(() => {
    const controller = new AbortController();
    document.addEventListener(
      "fullscreenchange",
      () => setFullscreen(document.fullscreenElement === player.current),
      controller,
    );
    document.addEventListener(
      "keydown",
      (event) => {
        if (event.key === "Escape") setEnlarged(false);
      },
      controller,
    );
    return () => controller.abort();
  }, []);
  async function toggleLarge() {
    if (fullscreen) await document.exitFullscreen();
    else if (enlarged) setEnlarged(false);
    else {
      try {
        await player.current!.requestFullscreen();
      } catch {
        setEnlarged(true);
      }
    }
  }

  /** Looking around by hand pauses the tour. Each button says what it opens in a data attribute. */
  function inspect(event: MouseEvent) {
    const tour = walkthrough.current!;
    const button = (event.target as Element).closest("button");
    if (!button) return tour.pause();
    const { action, file, patch } = button.dataset;
    if (patch) tour.toggleFile(Number(patch));
    else if (file) tour.review(Number(file));
    else if (action) tour.show(action);
  }

  const runLabel = fill(messages.run, { command: testCommand });
  const chapter = chapterOf(state);
  const finished = state.results === testResults.length;
  /** The attributes of a tab in the window's header. */
  const tab = (name: string) => ({ "data-action": name, "aria-pressed": name === view || name === tool });

  return (
    <section id="workspace" className="wrap" aria-label={messages.label}>
      <div ref={player} className={enlarged ? "demo-player enlarged" : "demo-player"}>
        <div className="shell">
          <div
            role="group"
            aria-label={messages.window}
            ref={bench}
            className="workbench"
            data-view={view}
            data-tool={tool}
            data-focus={focus}
            onClick={inspect}
          >
            <aside>
              <div className="ws-head">
                <span className="lights" />
                <Icon name="ws-PanelLeftClose" />
              </div>
              <div className="ws-row">
                <Icon name="ws-Search01" />
                {messages.search}
                <small className="end">⌘P</small>
              </div>
              <div className="ws-row">
                <Icon name="ws-Chat01" />
                {messages.newChat}
                <span className="end">
                  <Icon name="ws-ComputerTerminal01" />
                  <Icon name="ws-Globe02" />
                </span>
              </div>
              <div className="ws-row sub">
                {messages.projects} ⌄{" "}
                <span className="end">
                  <Icon name="ws-FolderAdd" />
                </span>
              </div>
              <div className="ws-row">
                <Icon name="ws-FolderOpen" />
                Atlas
              </div>
              <div className="ws-row history current">
                <Icon name="codex" />
                {messages.chat}
                <small className="end">1m</small>
              </div>
              <div className="ws-row history">
                <Icon name="ws-Chat01" />
                {messages.otherChat}
                <small className="end">12m</small>
              </div>
              <div className="ws-row sub">
                <Icon name="ws-FolderOpen" />
                {messages.workFolder}
              </div>
              <div className="ws-row history">
                <Icon name="ws-Chat01" />
                {messages.workChats[0]}
                <small className="end">45m</small>
              </div>
              <div className="ws-row history">
                <Icon name="ws-Chat01" />
                {messages.workChats[1]}
                <small className="end">2h</small>
              </div>
              <div className="ws-row history">
                <Icon name="ws-Chat01" />
                {messages.workChats[2]}
                <small className="end">5h</small>
              </div>
              <div className="ws-row settings">
                <Icon name="ws-Settings01" />
                {messages.settings}
              </div>
            </aside>
            <div className="ws-body">
              <div className="ws-head ws-main-tabs">
                <button {...tab("chat")}>
                  <Icon name="codex" />
                  <span>{messages.chat}</span>
                </button>
                <button {...tab("diff")} hidden={!state.diffTab}>
                  <Icon name="ws-GitMerge" />
                  {messages.uncommitted}
                </button>
                <span className="end">
                  <Icon name="ws-Play" />
                </span>
              </div>
              <div className="ws-head ws-tools">
                <button {...tab("files")}>
                  <Icon name="ws-Folders" />
                  {messages.files}
                </button>
                <button {...tab("changes")}>
                  <Icon name="ws-GitMerge" />
                  {messages.sourceControl}
                </button>
                <button {...tab("terminal")}>
                  <Icon name="ws-ComputerTerminal01" />
                  {messages.terminal}
                </button>
                <span className="end">
                  ＋ <Icon name="ws-SquareArrowExpand01" />
                  <Icon name="ws-PanelRightClose" />
                </span>
              </div>
              <div className="ws-pane ws-chat" hidden={view !== "chat"}>
                <div className="ws-transcript">
                  <p className="ws-bubble">{messages.request}</p>
                  <p className="ws-author">
                    <Icon name="codex" />
                    Codex
                  </p>
                  <p className="ws-reply" data-typing={state.typed < reply.length ? "" : undefined}>
                    {reply.slice(0, state.typed)}
                  </p>
                  <div className="ws-activity sub" hidden={conversation < 1}>
                    <div>{messages.read}</div>
                    <div hidden={conversation < 2}>
                      {messages.changed}　<ins>+32</ins> <del>−2</del>
                    </div>
                  </div>
                  <p className="ws-summary" hidden={conversation < 3}>
                    {fillNodes(messages.summary, {
                      file: (
                        <button data-file="0">
                          <i>TS</i>src/shortcuts.ts
                        </button>
                      ),
                    })}
                  </p>
                  <p className="ws-tests" hidden={conversation < 4}>
                    {messages.tests}
                  </p>
                  <div className="ws-snippet" hidden={conversation < 4}>
                    <div className="ws-row">
                      <Icon name="ws-SourceCode" />
                      Shell
                      <button className="end" data-action="run" aria-label={runLabel} title={runLabel}>
                        <Icon name="ws-Play" />
                      </button>
                    </div>
                    <code>{testCommand}</code>
                  </div>
                </div>
                <div className="ws-entry">
                  ＋ <span>{messages.placeholder}</span>
                  <span className="end">↵</span>
                </div>
                <div className="ws-row ws-context">
                  <span>
                    <Icon name="ws-Folder01" /> Atlas <Icon name="ws-ArrowDown01" className="ws-chevron" />
                  </span>
                  <span>
                    <Icon name="ws-GitMerge" /> feat/shortcuts
                  </span>
                  <span className="end">
                    gpt-5.4 <Icon name="ws-ArrowDown01" className="ws-chevron" />
                  </span>
                </div>
              </div>
              <div ref={diff} className="ws-pane ws-diff" hidden={view !== "diff"}>
                <div className="ws-row ws-divider">
                  {messages.uncommitted}　2 <ins>+32</ins>
                  <del>−2</del>
                  <span className="end">
                    <Icon name="ws-Search01" />
                    <Icon name="ws-Refresh01" />
                    <Icon name="ws-SidebarRight" />
                  </span>
                </div>
                <button
                  className="ws-row ws-divider"
                  data-patch="0"
                  aria-controls="patch-0"
                  aria-expanded={open[0]}
                >
                  <Icon name="ws-ArrowRight01" />
                  <i>TS</i>src/shortcuts.ts
                  <span className="end">
                    <ins>+9</ins>
                    <del>−2</del>
                  </span>
                </button>
                <Patch id="patch-0" lines={patches[0]} hidden={!open[0]} />
                <button
                  className="ws-row ws-divider"
                  data-patch="1"
                  aria-controls="patch-1"
                  aria-expanded={open[1]}
                >
                  <Icon name="ws-ArrowRight01" />
                  <i>TS</i>tests/shortcuts.test.ts
                  <span className="end">
                    <ins>+23</ins>
                  </span>
                </button>
                <Patch id="patch-1" lines={patches[1]} hidden={!open[1]} />
              </div>
              <div className="ws-pane ws-files" hidden={tool !== "files"}>
                <div className="ws-row ws-divider">
                  Atlas
                  <span className="end">
                    <Icon name="ws-FileAdd" />
                    <Icon name="ws-FolderAdd" />
                    <Icon name="ws-Refresh01" />
                  </span>
                </div>
                <div className="ws-row">
                  <Icon name="ws-ArrowDown01" />
                  <Icon name="ws-FolderOpen" />
                  src<span className="end">M</span>
                </div>
                <div className="ws-row leaf">
                  <i>TS</i>index.ts
                </div>
                <div className="ws-row leaf">
                  <i>TS</i>palette.ts
                </div>
                <button data-file="0" className="ws-row leaf">
                  <i>TS</i>shortcuts.ts<span className="end">M</span>
                </button>
                <div className="ws-row">
                  <Icon name="ws-ArrowDown01" />
                  <Icon name="ws-FolderOpen" />
                  tests<span className="end">M</span>
                </div>
                <button data-file="1" className="ws-row leaf">
                  <i>TS</i>shortcuts.test.ts<span className="end">M</span>
                </button>
                <div className="ws-row">
                  <Icon name="ws-FileCode" /> package.json
                </div>
                <div className="ws-row">
                  <Icon name="ws-FileCode" /> README.md
                </div>
              </div>
              <div className="ws-pane ws-changes" hidden={tool !== "changes"}>
                <div className="ws-row ws-divider">
                  <Icon name="ws-GitMerge" />
                  feat/shortcuts
                </div>
                <div className="ws-row">
                  <Icon name="ws-ArrowDown01" />
                  {messages.changes} 2{" "}
                  <span className="end">
                    <ins>+32</ins>
                    <del>−2</del> •••
                  </span>
                </div>
                <div className="ws-commit">{messages.message}</div>
                <div className="ws-stage">＋ {messages.stageAll}</div>
                <div className="ws-row sub">
                  <Icon name="ws-ArrowDown01" />
                  {messages.unstaged} 2
                </div>
                <div className="ws-row group">
                  <Icon name="ws-ArrowDown01" />
                  <Icon name="ws-FolderOpen" />
                  src
                </div>
                <button data-file="0" className="ws-row leaf">
                  <i>TS</i>shortcuts.ts
                  <span className="end">
                    <ins>+9</ins>
                    <del>−2</del> M
                  </span>
                </button>
                <div className="ws-row group">
                  <Icon name="ws-ArrowDown01" />
                  <Icon name="ws-FolderOpen" />
                  tests
                </div>
                <button data-file="1" className="ws-row leaf">
                  <i>TS</i>shortcuts.test.ts
                  <span className="end">
                    <ins>+23</ins> M
                  </span>
                </button>
                <div className="ws-bottom">
                  <div className="ws-row">
                    <Icon name="ws-ArrowRight01" />
                    {messages.commits} 1
                  </div>
                  <div className="ws-row">
                    <Icon name="ws-ArrowRight01" />
                    {messages.branches} 1
                  </div>
                  <div className="ws-row">
                    <Icon name="ws-ArrowRight01" />
                    {messages.remotes} 0
                  </div>
                </div>
              </div>
              <div className="ws-pane ws-terminal" hidden={tool !== "terminal"}>
                <div>
                  <span>Atlas</span> › <code>{testCommand.slice(0, state.command)}</code>
                  <b className="caret" hidden={state.results > 0} />
                </div>
                <pre>
                  {/* The totals after the five tests are blue. */}
                  {testResults
                    .slice(0, state.results)
                    .map((line, index) =>
                      index < 5 ? <div key={line}>{line}</div> : <span key={line}>{line}</span>,
                    )}
                </pre>
                <div hidden={!finished}>
                  <span>Atlas</span> › <b className="caret" />
                </div>
                <button data-action="run" hidden={!finished}>
                  <Icon name="ws-Refresh01" />
                  {messages.replay}
                </button>
              </div>
            </div>
            <div className="status" role="group" aria-label={messages.usage} title={messages.usage}>
              <Icon name="ws-CpuIcon" />
              <span>{sampleUsage[view === "diff" ? "diff" : tool]}</span>
            </div>
            {/* The walkthrough shows and moves the pointer itself, at every frame. */}
            <div ref={pointer} className="ws-pointer" hidden aria-hidden="true">
              <PointerArrow />
            </div>
          </div>
        </div>
        <div className={playing ? "playback playing" : "playback"}>
          <button
            className="play"
            aria-label={playing ? messages.pause : messages.play}
            onClick={() => walkthrough.current?.togglePlay()}
          >
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path className="start" d="M6 4 20 12 6 20Z" />
              <path className="pause" d="M6 5h3v14H6zM15 5h3v14h-3z" />
            </svg>
          </button>
          <div className="chapters">
            {messages.chapters.map((title, index) => (
              <button
                key={title}
                aria-current={index === chapter ? "step" : undefined}
                onClick={() => walkthrough.current?.chapter(index)}
              >
                <Icon name={chapterIcons[index]} />
                {title}
              </button>
            ))}
          </div>
          <button
            className="expand"
            aria-label={large ? messages.exitFullscreen : messages.fullscreen}
            aria-pressed={large}
            onClick={toggleLarge}
          >
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M9 4H4v5m11-5h5v5M4 15v5h5m11-5v5h-5" />
            </svg>
          </button>
        </div>
      </div>
    </section>
  );
}
