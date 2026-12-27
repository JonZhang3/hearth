import { useCallback, useEffect, useRef, useState } from "react";
import logo from "../assets/logo.svg";
import { fill, Lines, useMessages } from "../i18n";
import { agents } from "../lib/agents";
import { narrowScreen, useReducedMotion } from "../lib/motion";
import { Icon, PointerArrow } from "./Icon";

/** The steps, whose titles and texts are in the messages, in the same order. */
const icons = ["chat", "terminal", "ws-Globe02", "branch", "ws-ServerStack01"];
const annotateStep = 2;
const reviewStep = 3;

type Scene = {
  step: number;
  /** Grows with every start of a step, so replaying the same one starts its timers again. */
  run: number;
  /** The scripted demo of the step runs until the visitor takes over. */
  playing: boolean;
  /** The first step enters with its sheet when the section scrolls into view. */
  entering: boolean;
  aligned: boolean;
  staged: boolean;
  committed: boolean;
};

export function Workflow() {
  const messages = useMessages().workflow;
  const reduced = useReducedMotion();
  const captions = useRef<HTMLDivElement>(null);
  const demo = useRef<HTMLDivElement>(null);
  const visible = useRef(false);
  // While a chosen caption scrolls into place, the scroll position does not change the step.
  const seeking = useRef(false);
  const [scene, setScene] = useState<Scene>({
    step: 0,
    run: 0,
    playing: false,
    entering: false,
    aligned: false,
    staged: false,
    committed: false,
  });
  const { step, run, playing, aligned, staged, committed } = scene;
  const change = useCallback((values: Partial<Scene>) => setScene((scene) => ({ ...scene, ...values })), []);

  /** start begins a step, or the current one again. A step left behind keeps its result while it fades. */
  const start = useCallback(
    (step?: number, entering = false) =>
      setScene((scene) => {
        const next = step ?? scene.step;
        return {
          ...scene,
          step: next,
          run: scene.run + 1,
          playing: visible.current && !reduced,
          entering: entering && next === 0,
          ...(next === annotateStep && { aligned: false }),
          ...(next === reviewStep && { staged: false, committed: false }),
        };
      }),
    [reduced],
  );
  const stop = useCallback(() => change({ playing: false, entering: false }), [change]);

  useEffect(() => {
    const observer = new IntersectionObserver(([entry]) => {
      visible.current = entry.isIntersecting;
      if (entry.isIntersecting) start(undefined, true);
      else stop();
    });
    observer.observe(demo.current!);
    return () => observer.disconnect();
  }, [start, stop]);

  useEffect(() => {
    if (!playing) return;
    const timers: ReturnType<typeof setTimeout>[] = [];
    const after = (delay: number, values: Partial<Scene>) =>
      timers.push(setTimeout(() => change(values), delay));
    if (step === annotateStep) after(3050, { aligned: true });
    if (step === reviewStep) {
      after(1550, { staged: true });
      after(3000, { committed: true });
    }
    return () => timers.forEach(clearTimeout);
  }, [playing, step, run, change]);

  /** The step whose caption is at the middle of the window. */
  function captionInView() {
    const { top, height } = captions.current!.getBoundingClientRect();
    const progress = Math.min(1, Math.max(0, (innerHeight * 0.5 - top) / height));
    return Math.min(icons.length - 1, Math.floor(icons.length * progress));
  }

  const current = useRef(step);
  useEffect(() => {
    current.current = step;
  }, [step]);
  useEffect(() => {
    if (reduced) return;
    const controller = new AbortController();
    const options = { passive: true, signal: controller.signal };
    let frame = 0;
    const follow = () => {
      frame = 0;
      const inView = captionInView();
      if (inView === current.current) seeking.current = false;
      else if (!seeking.current && !matchMedia(narrowScreen).matches) start(inView);
    };
    const schedule = () => {
      frame ||= requestAnimationFrame(follow);
    };
    const release = () => {
      seeking.current = false;
      schedule();
    };
    addEventListener("scroll", schedule, options);
    addEventListener("resize", schedule, options);
    document.addEventListener("scrollend", release, options);
    addEventListener("wheel", release, options);
    addEventListener("touchstart", release, options);
    schedule();
    return () => {
      controller.abort();
      cancelAnimationFrame(frame);
    };
  }, [reduced, start]);

  function choose(index: number) {
    if (index !== step) start(index);
    if (reduced || matchMedia(narrowScreen).matches) return;
    if (!seeking.current && captionInView() === index) return;
    seeking.current = true;
    captions.current!.children[index].scrollIntoView({ block: "center", behavior: "smooth" });
  }
  function replay() {
    start();
    for (const animation of demo.current!.getAnimations({ subtree: true }))
      if (animation instanceof CSSAnimation) animation.currentTime = 0;
  }
  /** The attributes of a step's scene. Only the current one can be used. */
  const moment = (index: number, name: string) => ({
    className: `moment ${name}${playing && index === step ? " playing" : ""}`,
    inert: index !== step,
  });
  const number = (value: number) => String(value).padStart(2, "0");

  return (
    <section id="workflow" className="walk wrap" aria-labelledby="workflow-title">
      <h2 id="workflow-title">
        <Lines text={messages.title} />
      </h2>
      <div className="track">
        <div ref={captions} className="walk-steps" role="group" aria-label={messages.choose}>
          {messages.steps.map(({ title, short, text }, index) => (
            <button key={title} aria-pressed={index === step} onClick={() => choose(index)}>
              <span>
                <Icon name={icons[index]} />
                <span className="step-title">{title}</span>
                <span className="step-short">{short}</span>
              </span>
              <small>{text}</small>
            </button>
          ))}
        </div>
        <div className="story-device">
          <div
            ref={demo}
            className={scene.entering ? "workflow-demo blueprint entering" : "workflow-demo blueprint"}
            data-step={step}
            onPointerDown={stop}
            onFocus={stop}
            role="group"
            aria-label={messages.demo}
          >
            <div className="flow-sheet" aria-hidden="true" />
            <div {...moment(0, "compose")}>
              <div className="answer">
                <div className="flow-row">
                  <img src={agents.codex.icon} alt="" />
                  Codex
                </div>
                <p>{messages.reply}</p>
                <div className="flow-row edit-file">
                  <Icon name="ws-FileCode" />
                  Download.tsx
                </div>
              </div>
              <div className="flow-content">
                <span className="typing">{messages.request}</span>
                <div className="flow-row context">
                  <Icon name="ws-Folder01" />
                  Hearth <Icon name="ws-GitMerge" />
                  feat/download{" "}
                  <button className="flow-action" aria-label={messages.run} onClick={() => choose(1)}>
                    <Icon name="ws-Play" />
                  </button>
                </div>
              </div>
            </div>
            <div {...moment(1, "run")}>
              <div className="flow-content">
                <div className="flow-row cli">
                  <Icon name="terminal" />
                  Hearth <span>~/website</span>
                </div>
                <div className="command">
                  <b>❯</b>
                  <span className="typing">pnpm dev</span>
                </div>
                <div className="ready">✓ Ready in 326 ms</div>
              </div>
              <button className="local-link flow-row" aria-label={messages.preview} onClick={() => choose(2)}>
                <Icon name="ws-Globe02" />
                localhost:5173
                <Icon name="external" />
              </button>
            </div>
            <div {...moment(annotateStep, aligned ? "annotate fixed" : "annotate")}>
              <div className="flow-row flow-brand">
                <img src={logo} alt="" />
                Hearth
              </div>
              <div className="selection">
                <button
                  className="route dark"
                  aria-label={messages.annotate}
                  onClick={() => change({ aligned: false })}
                >
                  <Icon name="apple" />
                  {messages.button}
                </button>
                <div className="bounds" aria-hidden="true">
                  <i />
                  <i />
                  <i />
                  <i />
                </div>
                <PointerArrow className="flow-pointer" />
              </div>
              <div className="flow-content flow-row">
                <span className="pin">{aligned ? "✓" : "1"}</span>
                <span className="comment">{aligned ? messages.commentDone : messages.comment}</span>
                <button
                  className="flow-action"
                  aria-label={aligned ? messages.review : messages.send}
                  onClick={() => (aligned ? choose(reviewStep) : change({ aligned: true }))}
                >
                  <Icon name="right" />
                </button>
              </div>
            </div>
            <div {...moment(reviewStep, committed ? "review done" : "review")}>
              <div className="flow-content">
                <label className="flow-row">
                  <input
                    type="checkbox"
                    aria-label={fill(messages.stage, { file: "Download.tsx" })}
                    checked={staged}
                    disabled={committed}
                    onChange={(event) => change({ staged: event.target.checked })}
                  />
                  <Icon name="ws-FileCode" />
                  Download.tsx <ins>+3</ins>
                  <del>−1</del>
                </label>
                <pre>
                  <span className="removed">{'− <a href="#download">'}</span>
                  <span className="added">
                    {'+ <a href="#download"\n+    className="flex items-center">\n+   <Apple />'}
                  </span>
                  {`    ${messages.button}\n  </a>`}
                </pre>
              </div>
              <PointerArrow className="flow-pointer" />
              <div className="flow-row submit-row">
                <Icon name="ws-GitMerge" />
                feat/download{" "}
                <button
                  className="dark"
                  disabled={!staged || committed}
                  onClick={() => change({ committed: true })}
                >
                  {committed ? messages.committed : messages.commit}
                </button>
              </div>
            </div>
            {/* scenes/hearthling.ts marks this one as online, so its class must not change here. */}
            <div id="remote" className="moment hardware" inert={step !== 4} aria-hidden="true">
              <svg
                className="art"
                viewBox="0 0 580 390"
                fill="none"
                strokeLinejoin="round"
                strokeLinecap="round"
              >
                <defs>
                  <linearGradient id="alloy">
                    <stop stopColor="#fcfcfa" />
                    <stop offset=".6" stopColor="#d9d9d5" />
                    <stop offset="1" stopColor="#f7f6f3" />
                  </linearGradient>
                  <linearGradient id="side">
                    <stop stopColor="#cbc9c6" />
                    <stop offset="1" stopColor="#f1efed" />
                  </linearGradient>
                  <linearGradient id="glass" x2=".8" y2="1">
                    <stop stopColor="#464440" />
                    <stop offset="1" stopColor="#222220" />
                  </linearGradient>
                  <g id="rack" stroke="#aaa9a5" strokeWidth="1.2">
                    <path d="M-80 0v35q0 4 6 7L-6 75q6 3 12 0l68-33q6-3 6-7V0" fill="url(#alloy)" />
                    <path d="M0 40V76L75 40Q80 39 80 34V0Z" fill="url(#side)" />
                    <path
                      d="M-75-5-7-38Q0-41 7-38L75-5Q85 0 75 5L7 38Q0 41-7 38L-75 5Q-85 0-75-5Z"
                      fill="#fdfdfc"
                    />
                    <g transform="translate(-68 26) skewY(26)" stroke="#85847e">
                      <path d="M0 0h30" strokeWidth="4" strokeDasharray=".1 5" />
                      <circle className="led" cx="53" r="3" fill="#aaa" stroke="none" />
                    </g>
                  </g>
                </defs>
                <path
                  stroke="#c4c0ba"
                  strokeDasharray="3 6"
                  d="M0 237 242 355 559 202M21 298 353 136 552 232M44 180l311 151M253 54 550 192"
                />
                <g fill="#655343" opacity=".24" filter="url(#soft)">
                  <ellipse cx="136" cy="259" rx="104" ry="39" />
                  <ellipse cx="447" cy="242" rx="81" ry="32" />
                </g>
                <path
                  className="cable"
                  d="M200 257 274 220Q286 214 299 220L330 235Q343 241 356 235L417 205"
                  stroke="#b8b4ad"
                  strokeWidth="3"
                />
                <path
                  className="packets"
                  d="M200 257 274 220Q286 214 299 220L330 235Q343 241 356 235L417 205"
                  stroke="#ff7333"
                  strokeWidth="5"
                  strokeDasharray="12 96"
                />
                <g stroke="#95948f" strokeWidth="1.2">
                  <path
                    d="M30 239V247Q30 252 38 256L132 302Q144 308 154 303L258 253Q263 250 263 245V238"
                    fill="url(#side)"
                  />
                  <path
                    d="M33 235 143 183 260 234Q267 238 258 243L151 294Q142 299 132 294L34 247Q25 242 33 235Z"
                    fill="url(#alloy)"
                  />
                  <g transform="matrix(.92 -.44 1 .48 56 242)" fill="#8f8d89">
                    <path
                      d="M0 0h104M0 12h104M0 24h104M0 36h104M0 48h104"
                      strokeDasharray="9 3"
                      strokeWidth="8"
                    />
                    <rect x="30" y="59" width="44" height="25" rx="4" fill="#e2e1df" />
                  </g>
                  <g transform="matrix(.8 -.384 .12 .79 14 104)">
                    <rect x="3" y="-2" width="139" height="171" rx="9" fill="url(#side)" />
                    <rect width="138" height="170" rx="9" fill="#fdfdfa" />
                    <rect x="6" y="7" width="126" height="154" rx="5" fill="url(#glass)" />
                    <path d="M18 21h9m6 0h9m6 0h9" stroke="#a4a39d" strokeWidth="3" />
                    <path d="m21 41 6 5-6 5m13 0h9" stroke="#ff8647" strokeWidth="3" />
                    <path d="M20 68h68m-68 11h44m-44 11h80" stroke="#aaa8a2" strokeWidth="3" />
                    <g className="linked" stroke="#ff8647" strokeWidth="3">
                      <path d="m20 116 5 5 10-11m9 6h51" />
                    </g>
                  </g>
                </g>
                <use href="#rack" x="450" y="162" />
                <use href="#rack" x="450" y="120" />
                <use href="#rack" x="450" y="78" />
                <g className="server-cube" transform="translate(437 65)">
                  <use href="#cube" />
                </g>
                <text x="129" y="342">
                  Mac
                </text>
                <text x="450" y="282">
                  dev-01
                </text>
              </svg>
            </div>
          </div>
          <div className="story-controls">
            <button
              className="repeat-step"
              aria-label={messages.replay}
              title={messages.replay}
              onClick={replay}
            >
              <Icon name="ws-Refresh01" />
            </button>
            <span aria-live="polite">
              {number(step + 1)} / {number(icons.length)}
            </span>
            <button
              aria-label={messages.previous}
              onClick={() => choose((step + icons.length - 1) % icons.length)}
            >
              <Icon name="right" />
            </button>
            <button aria-label={messages.next} onClick={() => choose((step + 1) % icons.length)}>
              <Icon name="right" />
            </button>
          </div>
        </div>
      </div>
    </section>
  );
}
