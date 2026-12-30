import { type CSSProperties, useEffect, useRef, useState } from "react";
import cloudflare from "../assets/plugins/cloudflare.svg";
import github from "../assets/plugins/github.svg";
import notion from "../assets/plugins/notion.svg";
import supabase from "../assets/plugins/supabase.svg";
import { Lines, useMessages } from "../i18n";
import { reveal } from "../lib/motion";
import { DocsLink } from "./DocsLink";

/** Icons without a color of their own take the color of the text. */
const plugins = {
  notion: { name: "Notion", icon: notion, color: undefined },
  github: { name: "GitHub", icon: github, color: undefined },
  cloudflare: { name: "Cloudflare", icon: cloudflare, color: "#f6821f" },
  supabase: { name: "Supabase", icon: supabase, color: "#2eb67d" },
};

type PluginID = keyof typeof plugins;

function Mark({ id }: { id: PluginID }) {
  const { icon, color } = plugins[id];
  return <i className="plugin-mark" style={{ "--mark": `url("${icon}")`, color } as CSSProperties} />;
}

/** The services Hearth connects to, each with a request and what comes back. */
export function Plugins() {
  const messages = useMessages().plugins;
  const [selected, setSelected] = useState<PluginID>("notion");
  const example = messages.examples[selected];
  const chat = useRef<HTMLDivElement>(null);
  const shown = useRef(selected);
  useEffect(() => {
    if (shown.current !== selected) reveal(chat.current);
    shown.current = selected;
  }, [selected]);

  return (
    <section id="plugins" className="wrap split demo-first" aria-labelledby="plugins-title">
      <div className="pitch">
        <h2 id="plugins-title">
          <Lines text={messages.title} />
        </h2>
        <p>{messages.text}</p>
        <div className="services" role="group" aria-label={messages.choose}>
          {(Object.keys(plugins) as PluginID[]).map((id) => (
            <button key={id} aria-pressed={id === selected} onClick={() => setSelected(id)}>
              <Mark id={id} />
              {plugins[id].name}
            </button>
          ))}
        </div>
        <p className="aside">{messages.extensions}</p>
        <DocsLink page="extend/plugins">{messages.more}</DocsLink>
      </div>
      <div className="sample chat-demo">
        <div ref={chat} className="paper-window chat-window" aria-live="polite">
          <div className="said">{example.request}</div>
          <div className="used">
            <Mark id={selected} />
            {example.action}
          </div>
          <div className="outcome">{example.reply}</div>
          <div className="found rows">
            {example.items.map(({ title, note }) => (
              <div key={title}>
                {title} <small>{note}</small>
              </div>
            ))}
          </div>
        </div>
      </div>
    </section>
  );
}
