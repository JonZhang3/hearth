import { useMessages } from "../i18n";
import { Icon } from "./Icon";

export function Tools() {
  const { title, resume, queue, side, branching, away, folders, command, plan, simulator } =
    useMessages().tools;
  return (
    <section id="tools" className="wrap">
      <h2>{title}</h2>
      <div className="cards">
        <article>
          <h3>{resume.title}</h3>
          <p>{resume.text}</p>
          <div className="sample warm">
            <div className="paper-window rows">
              {resume.sessions.map(({ title, when }) => (
                <div key={title}>
                  {title} <small>{when}</small>
                </div>
              ))}
              <div className="action">
                {resume.action} <Icon name="ws-ArrowRight01" />
              </div>
            </div>
          </div>
        </article>
        <article>
          <h3>{queue.title}</h3>
          <p>{queue.text}</p>
          <div className="sample">
            <div className="paper-window rows">
              <div className="faint">
                <i className="dot busy" />
                {queue.running}
              </div>
              {queue.messages.map((message, index) => (
                <div key={message}>
                  <span className="faint">{index + 1}</span>
                  {message}
                </div>
              ))}
            </div>
          </div>
        </article>
        <article>
          <h3>{side.title}</h3>
          <p>{side.text}</p>
          <div className="sample">
            <div className="paper-window rows">
              <div>{side.question}</div>
              <div className="faint">
                <i className="dot busy" />
                {side.running}
              </div>
            </div>
          </div>
        </article>
        <article>
          <h3>{branching.title}</h3>
          <p>{branching.text}</p>
          <div className="sample">
            <div className="paper-window rows">
              <div>
                <Icon name="branch" />
                {branching.fork}
              </div>
              <div>
                <Icon name="ws-Refresh01" />
                {branching.rewind}
              </div>
            </div>
          </div>
        </article>
        <article>
          <h3>{away.title}</h3>
          <p>{away.text}</p>
          <div className="sample">
            <div className="paper-window rows">
              <div>
                <i className="dot" />
                {away.waiting} <small>{resume.sessions[0].title}</small>
              </div>
              <div>
                <i className="dot done" />
                {away.done} <small>{resume.sessions[1].title}</small>
              </div>
              <div className="faint">{away.awake}</div>
            </div>
          </div>
        </article>
        <article>
          <h3>{folders.title}</h3>
          <p>{folders.text}</p>
          <div className="sample">
            <div className="paper-window rows">
              <div>{folders.project}</div>
              {folders.folders.map(({ name, changes }) => (
                <div key={name}>
                  <Icon name="ws-Folder01" />
                  {name} <small>{changes}</small>
                </div>
              ))}
            </div>
          </div>
        </article>
        <article>
          <h3>{command.title}</h3>
          <p>{command.text}</p>
          <div className="sample warm">
            <div className="paper-window rows">
              <div>
                <code>pnpm test</code>
                <small className="action">
                  <Icon name="ws-Play" /> {command.run}
                </small>
              </div>
              <div>
                <i className="dot done" />
                {command.done}
              </div>
              <div className="faint">{command.handed}</div>
            </div>
          </div>
        </article>
        <article>
          <h3>{plan.title}</h3>
          <p>{plan.text}</p>
          <div className="sample">
            <div className="paper-window rows plan">
              {plan.steps.map((step, index) => (
                <div key={step}>
                  <span className="faint">{index + 1}</span>
                  {step}
                </div>
              ))}
              <div className="action">
                {plan.accept} <Icon name="ws-ArrowRight01" />
              </div>
            </div>
          </div>
        </article>
        <article>
          <h3>{simulator.title}</h3>
          <p>{simulator.text}</p>
          <div className="sample warm">
            <div className="phone">
              <strong>{simulator.app}</strong>
              <span />
              <span />
              <span />
            </div>
          </div>
        </article>
      </div>
    </section>
  );
}
