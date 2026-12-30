import { useEffect, useRef, useState } from "react";
import leaf from "../assets/hearthmates/leaf.webp";
import stone from "../assets/hearthmates/stone.webp";
import wind from "../assets/hearthmates/wind.webp";
import { Lines, useMessages } from "../i18n";
import { useReducedMotion } from "../lib/motion";
import { DocsLink } from "./DocsLink";
import { Icon } from "./Icon";

/** The avatars, in the order of the Hearthmates in the messages. */
const avatars = [stone, wind, leaf];

/** How long each state of the chat stays: the request, both at work, one done, both done. */
const pauses = [900, 1900, 1500, 900];

/** A chat that gives work to two Hearthmates, replayed whenever it comes into view. */
export function Hearthmates() {
  const messages = useMessages().hearthmates;
  const demo = useRef<HTMLDivElement>(null);
  const reduced = useReducedMotion();
  // Past the last state, the result stays.
  const [step, setStep] = useState(pauses.length);
  const [playing, setPlaying] = useState(false);
  useEffect(() => {
    if (reduced) return;
    const observer = new IntersectionObserver(
      ([entry]) => {
        setPlaying(entry.isIntersecting);
        setStep(entry.isIntersecting ? 0 : pauses.length);
      },
      { threshold: 0.35 },
    );
    observer.observe(demo.current!);
    return () => {
      observer.disconnect();
      setPlaying(false);
      setStep(pauses.length);
    };
  }, [reduced]);
  useEffect(() => {
    if (!playing || step === pauses.length) return;
    const timer = setTimeout(() => setStep(step + 1), pauses[step]);
    return () => clearTimeout(timer);
  }, [playing, step]);

  return (
    <section id="hearthmates" className="wrap split demo-first" aria-labelledby="hearthmates-title">
      <div className="pitch">
        <h2 id="hearthmates-title">
          <Lines text={messages.title} />
        </h2>
        <p>{messages.text}</p>
        <ul className="mates">
          {messages.mates.map(({ name, use }, index) => (
            <li key={name}>
              <img src={avatars[index]} alt="" />
              <strong>{name}</strong>
              <span>{use}</span>
            </li>
          ))}
        </ul>
        <DocsLink page="chat/hearthmates">{messages.more}</DocsLink>
      </div>
      <div ref={demo} className="sample warm chat-demo" aria-hidden="true">
        <div className="paper-window chat-window">
          <div className="said">
            {messages.request.map((part, index) => (
              <span key={part}>
                <b>@{messages.mates[index].name}</b> {part}
              </span>
            ))}
          </div>
          {messages.work.map(({ doing, done }, index) => {
            const finished = step >= 2 + index;
            return (
              <div key={doing} className={step > 0 ? "mate" : "mate later"}>
                <img src={avatars[index]} alt="" />
                <strong>{messages.mates[index].name}</strong>
                <small>{finished ? done : doing}</small>
                <i className={finished ? "dot done" : "dot busy"} />
              </div>
            );
          })}
          <div className={step >= pauses.length ? "outcome" : "outcome later"}>
            {messages.result}
            <span className="file">
              <Icon name="ws-File01" />
              {messages.file}
            </span>
          </div>
        </div>
      </div>
    </section>
  );
}
