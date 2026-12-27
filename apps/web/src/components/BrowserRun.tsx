import { useEffect, useRef, useState } from "react";
import { Lines, useMessages } from "../i18n";
import { useReducedMotion } from "../lib/motion";
import { Icon } from "./Icon";

/** The states of the page: how long each one stays, and the log entry it belongs to. */
const run = [
  { pause: 600, entry: 0 }, // Loading
  { pause: 1100, entry: 1 }, // The pointer moves to the form
  { pause: 2300, entry: 1 }, // Typing
  { pause: 1500, entry: 2 }, // The click
  { pause: 1300, entry: 3 }, // Signed in, taking the screenshot
];

/** An agent's run in the built-in browser, replayed whenever the window comes into view. */
export function BrowserRun() {
  const messages = useMessages().browser;
  const demo = useRef<HTMLDivElement>(null);
  const reduced = useReducedMotion();
  // Past the last state, the page stays and every entry of the log is done.
  const [step, setStep] = useState(run.length);
  const [playing, setPlaying] = useState(false);
  useEffect(() => {
    if (reduced) return;
    const observer = new IntersectionObserver(
      ([entry]) => {
        setPlaying(entry.isIntersecting);
        setStep(entry.isIntersecting ? 0 : run.length);
      },
      { threshold: 0.35 },
    );
    observer.observe(demo.current!);
    return () => {
      observer.disconnect();
      setPlaying(false);
      setStep(run.length);
    };
  }, [reduced]);
  useEffect(() => {
    if (!playing || step === run.length) return;
    const timer = setTimeout(() => setStep(step + 1), run[step].pause);
    return () => clearTimeout(timer);
  }, [playing, step]);
  const current = run[step]?.entry ?? messages.log.length;

  return (
    <section id="browser" className="wrap split" aria-labelledby="browser-title">
      <div className="pitch">
        <h2 id="browser-title">
          <Lines text={messages.title} />
        </h2>
        <p>{messages.text}</p>
        <ol className="browser-log">
          {messages.log.map((entry, index) => (
            <li key={entry} className={index < current ? undefined : index === current ? "now" : "later"}>
              {entry}
            </li>
          ))}
        </ol>
      </div>
      <div
        ref={demo}
        className={playing ? "sample warm browser-demo playing" : "sample warm browser-demo"}
        data-step={Math.min(step, run.length - 1)}
        aria-hidden="true"
      >
        <div className="browser-window">
          <div className="address">
            <Icon name="ws-Globe02" />
            localhost:5173<span>/login</span>
          </div>
          <div className="web-page">
            <div className="login">
              <strong>{messages.signInTitle}</strong>
              <div className="field">
                <span>jo@example.com</span>
              </div>
              <div className="field">
                <span>••••••••</span>
              </div>
              <div className="submit">{messages.signIn}</div>
            </div>
            <div className="welcome">
              <strong>{messages.welcome}</strong>
              <div>{messages.welcomeText}</div>
              <span />
              <span />
            </div>
            <svg className="cursor" viewBox="0 0 24 24">
              <path d="m5 3 14 8-6.5 1.6L9 19Z" />
            </svg>
          </div>
        </div>
      </div>
    </section>
  );
}
