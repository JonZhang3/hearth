import { type MouseEvent, useEffect, useLayoutEffect, useRef, useState } from "react";
import { fillNodes, useMessages } from "../i18n";
import { type Walkthrough, initialState, startWalkthrough } from "../scenes/walkthrough";
import { Icon, PointerArrow } from "./Icon";

/** The icons of the chapters, whose titles are in the messages. */
const chapterIcons = ["chat", "ws-File01", "ws-PencilEdit02"];

/** How many comments of the example name each topic of the report. */
const mentions = [41, 33, 27];

/** What the status bar shows with each tool open. */
const sampleUsage = {
  none: "3.2% · 286.4 MiB",
  files: "2.8% · 288.1 MiB",
  report: "3.6% · 291.5 MiB",
};

/** Hearth's window with local example data. Nothing is ever sent to an agent. */
export function Workbench() {
  const messages = useMessages().workbench;
  const { reply, followUp, report } = messages;
  const player = useRef<HTMLDivElement>(null);
  const bench = useRef<HTMLDivElement>(null);
  const pointer = useRef<HTMLDivElement>(null);
  const transcript = useRef<HTMLDivElement>(null);
  const walkthrough = useRef<Walkthrough>(null);
  const [state, setState] = useState(initialState);
  const { tool, focus, playing, conversation, draft } = state;
  // The follow-up leaves the composer when it is sent, and then changes the report.
  const sent = conversation > 3;
  const revised = conversation > 5;
  useEffect(() => {
    const controller = new AbortController();
    walkthrough.current = startWalkthrough(
      bench.current!,
      pointer.current!,
      { reply, followUp },
      setState,
      controller.signal,
    );
    return () => controller.abort();
  }, [reply, followUp]);

  // The follow-up and what comes after it scroll into view, as in the app.
  useLayoutEffect(() => {
    const pane = transcript.current!;
    pane.scrollTop = sent ? pane.scrollHeight : 0;
  }, [sent, conversation, focus]);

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
    const action = (event.target as Element).closest("button")?.dataset.action;
    if (action) walkthrough.current?.show(action);
    else walkthrough.current?.pause();
  }

  return (
    <section id="workspace" className="wrap" aria-label={messages.label}>
      <div ref={player} className={enlarged ? "demo-player enlarged" : "demo-player"}>
        <div className="shell">
          <div
            role="group"
            aria-label={messages.window}
            ref={bench}
            className="workbench"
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
                {messages.workFolder}
              </div>
              <div className="ws-row history current">
                <Icon name="codex" />
                {messages.chat}
                <small className="end">1m</small>
              </div>
              <div className="ws-row history">
                <Icon name="ws-Chat01" />
                {messages.workChats[0]}
                <small className="end">12m</small>
              </div>
              <div className="ws-row history">
                <Icon name="ws-Chat01" />
                {messages.workChats[1]}
                <small className="end">2h</small>
              </div>
              <div className="ws-row sub">
                <Icon name="ws-FolderOpen" />
                Atlas
              </div>
              <div className="ws-row history">
                <Icon name="ws-Chat01" />
                {messages.otherChat}
                <small className="end">5h</small>
              </div>
              <div className="ws-row settings">
                <Icon name="ws-Settings01" />
                {messages.settings}
              </div>
            </aside>
            <div className="ws-body">
              <div className="ws-head ws-main-tabs">
                <button data-action="chat" aria-pressed="true">
                  <Icon name="codex" />
                  <span>{messages.chat}</span>
                </button>
                <span className="end">
                  <Icon name="ws-Play" />
                </span>
              </div>
              <div className="ws-head ws-tools">
                <button data-action="files" aria-pressed={tool === "files"}>
                  <Icon name="ws-Folders" />
                  {messages.files}
                </button>
                <button data-action="report" aria-pressed={tool === "report"} hidden={!state.reportTab}>
                  <i>MD</i>
                  <span>{report.file}</span>
                </button>
                <span className="end">
                  ＋ <Icon name="ws-SquareArrowExpand01" />
                  <Icon name="ws-PanelRightClose" />
                </span>
              </div>
              <div className="ws-pane ws-chat">
                <div ref={transcript} className="ws-transcript">
                  <p className="ws-bubble">{messages.request}</p>
                  <p className="ws-author">
                    <Icon name="codex" />
                    Codex
                  </p>
                  <p data-typing={state.typed < reply.length ? "" : undefined} className="ws-reply">
                    {reply.slice(0, state.typed)}
                  </p>
                  <div className="ws-activity sub" hidden={conversation < 1}>
                    <div>{messages.read}</div>
                    <div hidden={conversation < 2}>
                      {messages.created}　<ins>+17</ins>
                    </div>
                  </div>
                  <p className="ws-summary" hidden={conversation < 3}>
                    {fillNodes(messages.summary, {
                      file: (
                        <button data-action="report">
                          <i>MD</i>
                          {report.file}
                        </button>
                      ),
                    })}
                  </p>
                  <p className="ws-bubble" hidden={!sent}>
                    {followUp}
                  </p>
                  <p className="ws-author" hidden={conversation < 5}>
                    <Icon name="codex" />
                    Codex
                  </p>
                  <p className="ws-reply" hidden={conversation < 5}>
                    {messages.followUpReply}
                  </p>
                  <div className="ws-activity sub" hidden={!revised}>
                    <div>
                      {messages.changed}　<ins>+4</ins>
                    </div>
                  </div>
                  <p className="ws-summary" hidden={conversation < 7}>
                    {messages.followUpDone}
                  </p>
                </div>
                <div className="ws-entry">
                  ＋{" "}
                  {draft > 0 && !sent ? (
                    <span className="ws-draft" data-typing="">
                      {followUp.slice(0, draft)}
                    </span>
                  ) : (
                    <span>{messages.placeholder}</span>
                  )}
                  <span className="end">↵</span>
                </div>
                <div className="ws-row ws-context">
                  <span>
                    <Icon name="ws-Folder01" /> {messages.workFolder}{" "}
                    <Icon name="ws-ArrowDown01" className="ws-chevron" />
                  </span>
                  <span className="end">
                    gpt-5.4 <Icon name="ws-ArrowDown01" className="ws-chevron" />
                  </span>
                </div>
              </div>
              <div className="ws-pane ws-files" hidden={tool !== "files"}>
                <div className="ws-row ws-divider">
                  {messages.workFolder}
                  <span className="end">
                    <Icon name="ws-FileAdd" />
                    <Icon name="ws-FolderAdd" />
                    <Icon name="ws-Refresh01" />
                  </span>
                </div>
                <div className="ws-row">
                  <Icon name="ws-ArrowDown01" />
                  <Icon name="ws-FolderOpen" />
                  {messages.folder}
                </div>
                {messages.sources.map((file) => (
                  <div key={file} className="ws-row leaf">
                    <i>{file.endsWith(".md") ? "MD" : "CSV"}</i>
                    {file}
                  </div>
                ))}
                <button data-action="report" className="ws-row">
                  <i>MD</i>
                  {report.file}
                </button>
              </div>
              <div className="ws-pane ws-report" hidden={tool !== "report"}>
                <div className="ws-row ws-divider">
                  <span className="sub">
                    {messages.workFolder}/{report.file}
                  </span>
                  <span className="end">
                    <Icon name="ws-SourceCode" />
                    <Icon name="ws-View" />
                  </span>
                </div>
                <article>
                  <p className="title">{report.title}</p>
                  <div className="summary" hidden={!revised}>
                    <p className="heading">{report.summaryTitle}</p>
                    <p>{report.summary}</p>
                  </div>
                  <p>{report.intro}</p>
                  <p className="heading">{report.topicsTitle}</p>
                  <table>
                    <thead>
                      <tr>
                        <th>{report.topic}</th>
                        <th>{report.count}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {report.topics.map((topic, index) => (
                        <tr key={topic}>
                          <td>{topic}</td>
                          <td>{mentions[index]}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  <p className="heading">{report.adviceTitle}</p>
                  <ol>
                    {report.advice.map((advice) => (
                      <li key={advice}>{advice}</li>
                    ))}
                  </ol>
                </article>
              </div>
            </div>
            <div className="status" role="group" aria-label={messages.usage} title={messages.usage}>
              <Icon name="ws-CpuIcon" />
              <span>{sampleUsage[tool]}</span>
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
                aria-current={index === state.chapter ? "step" : undefined}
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
