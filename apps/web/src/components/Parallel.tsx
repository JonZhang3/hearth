import { useEffect, useRef, useState } from "react";
import logo from "../assets/logo.svg";
import { Lines, useMessages } from "../i18n";
import { agents } from "../lib/agents";
import { reveal } from "../lib/motion";
import { Icon } from "./Icon";

/** What each task is about is in the messages, in the same order. */
const tasks = [
  { agent: agents.codex, branch: "fix/search" },
  { agent: agents.claudeCode, branch: "feat/shortcuts" },
];

export function Parallel() {
  const messages = useMessages().parallel;
  const [selected, setSelected] = useState(0);
  const result = useRef<HTMLDivElement>(null);
  const shown = useRef(selected);
  useEffect(() => {
    if (shown.current !== selected) reveal(result.current);
    shown.current = selected;
  }, [selected]);

  return (
    <section className="wrap split parallel" id="features">
      <div className="pitch">
        <h2>
          <Lines text={messages.title} />
        </h2>
        <p>{messages.text}</p>
        <div className="tasks" role="group" aria-label={messages.choose}>
          {tasks.map(({ agent, branch }, index) => (
            <button key={branch} aria-pressed={index === selected} onClick={() => setSelected(index)}>
              <img src={agent.icon} alt="" className={agent.className} />
              {messages.tasks[index].title} <small>{messages.tasks[index].state}</small>
            </button>
          ))}
        </div>
      </div>
      <div className="parallel-art" data-branch={selected}>
        <div className="blueprint branches" aria-hidden="true">
          <svg className="art" viewBox="0 0 500 390">
            <defs>
              <linearGradient id="slab" x2="1" y2=".4">
                <stop stopColor="#f9f9f8" />
                <stop offset=".53" stopColor="#e5e4e1" />
                <stop offset=".58" stopColor="#d1d0cc" />
                <stop offset="1" stopColor="#ebebe8" />
              </linearGradient>
              <g id="plate" stroke="currentColor" strokeWidth="1.2" strokeLinejoin="round">
                <path fill="url(#slab)" d="m-83-4v13q0 5 9 9l66 29q8 4 16 0l66-29q9-4 9-9V-4Z" />
                <path fill="#fff" d="m-8-42q8-4 16 0l69 30q12 6 0 12L8 31q-8 4-16 0l-69-31q-12-6 0-12Z" />
              </g>
            </defs>
            <path
              d="M24 190 242 88l235 110M22 255l219 104 222-102M250 48v299"
              stroke="#c7c5c1"
              strokeDasharray="3 5"
              fill="none"
            />
            <g id="branches">
              <g transform="translate(250 104)">
                <use href="#plate" />
                <image href={logo} x="-18" y="-33" width="36" height="46" />
              </g>
              <path
                d="M250 151v22q0 10-12 16l-100 49m112-65q0 10 12 16l100 49"
                className="trace"
                pathLength="1"
                stroke="#ff6932"
                strokeWidth="2"
                fill="none"
              />
              <path
                d="M250 151v22q0 10-12 16l-100 49m112-65q0 10 12 16l100 49"
                stroke="#ffb587"
                strokeWidth="3"
                fill="none"
                strokeDasharray="8 100"
                className="flow"
              />
              <g className="node-left">
                <g transform="translate(128 250)">
                  <use href="#plate" />
                  <image href={agents.codex.icon} x="-27" y="-34" width="54" height="54" />
                </g>
              </g>
              <g className="node-right">
                <g transform="translate(372 250)">
                  <use href="#plate" />
                  <image href={agents.claudeCode.icon} x="-23" y="-30" width="46" height="46" />
                </g>
              </g>
              <text x="128" y="330">
                fix/search
              </text>
              <text x="372" y="330">
                feat/shortcuts
              </text>
            </g>
          </svg>
        </div>
        <div ref={result} className="task-result" aria-live="polite">
          <Icon name="branch" />
          <span>{tasks[selected].branch}</span>
          <span>{messages.tasks[selected].result}</span>
        </div>
      </div>
    </section>
  );
}
