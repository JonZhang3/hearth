import { type CSSProperties, useEffect, useRef, useState } from "react";
import { fill, Lines, useMessages } from "../i18n";
import { type AgentID, agents } from "../lib/agents";
import { reveal } from "../lib/motion";

/** The filled part of the bar is what is left of the quota. */
function Quota({ account, left, low }: { account: string; left: string; low?: boolean }) {
  const messages = useMessages().agents;
  return (
    <div>
      <img src={agents.claudeCode.icon} alt="" />
      {account} <span className={low ? "meter low" : "meter"} style={{ "--left": left } as CSSProperties} />
      <small>{fill(messages.left, { amount: left })}</small>
    </div>
  );
}

export function Agents() {
  const messages = useMessages().agents;
  // The handoff card always goes from the previously selected agent to the new one.
  const [handoff, setHandoff] = useState<{ from: AgentID; to: AgentID }>({ from: "codex", to: "claudeCode" });
  const from = agents[handoff.from];
  const to = agents[handoff.to];
  const card = useRef<HTMLDivElement>(null);
  const shown = useRef(handoff);
  useEffect(() => {
    if (shown.current !== handoff) reveal(card.current);
    shown.current = handoff;
  }, [handoff]);

  return (
    <section className="providers" aria-labelledby="provider-title">
      <div className="provider-bar">
        <h2 id="provider-title">
          <Lines text={messages.title} />
        </h2>
        <div className="agents" role="group" aria-label={messages.choose}>
          {(Object.keys(agents) as AgentID[]).map((id) => (
            <button
              key={id}
              aria-pressed={id === handoff.to}
              onClick={() => id !== handoff.to && setHandoff({ from: handoff.to, to: id })}
            >
              <span className="keycap" aria-hidden="true">
                <i />
                <img src={agents[id].icon} alt="" className={agents[id].className} />
              </span>
              {agents[id].name}
            </button>
          ))}
        </div>
      </div>
      <div className="cards pair">
        <article>
          <h3>{messages.handoffTitle}</h3>
          <p>{messages.handoffText}</p>
          <div className="sample warm">
            <div ref={card} className="paper-window handoff" aria-live="polite">
              <strong>
                <img src={from.icon} alt="" />
                {from.name}
              </strong>
              <p>{messages.before}</p>
              <div className="divider">{fill(messages.switched, { from: from.name, to: to.name })}</div>
              <strong>
                <img src={to.icon} alt="" />
                {to.name}
              </strong>
              <p>{messages.after}</p>
            </div>
          </div>
        </article>
        <article>
          <h3>{messages.quotaTitle}</h3>
          <p>{messages.quotaText}</p>
          <div className="sample">
            <div className="paper-window quota">
              <Quota account={messages.work} left="12%" low />
              <Quota account={messages.personal} left="64%" />
              <div className="divider">{messages.limit}</div>
              <div className="faint">{messages.reset}</div>
            </div>
          </div>
        </article>
      </div>
      <p className="extensions-note">{messages.extensions}</p>
    </section>
  );
}
