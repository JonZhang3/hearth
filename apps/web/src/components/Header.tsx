import { useParams } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import logo from "../assets/logo.svg";
import { useMessages } from "../i18n";
import { localeCookie, locales } from "../i18n/locales";
import { repository } from "../lib/site";
import { type Theme, themes, useTheme } from "../lib/theme";
import { Icon } from "./Icon";

const themeIcons: Record<Theme, string> = { system: "computer", light: "sun", dark: "moon" };

/** An icon with the system's own list of choices, which also works well on phones. */
function Picker(props: {
  icon: string;
  label: string;
  value: string;
  options: [value: string, name: string][];
  onChange(value: string): void;
}) {
  return (
    <span className="picker">
      <Icon name={props.icon} />
      <select
        aria-label={props.label}
        title={props.label}
        value={props.value}
        onChange={(event) => props.onChange(event.target.value)}
      >
        {props.options.map(([value, name]) => (
          <option key={value} value={value}>
            {name}
          </option>
        ))}
      </select>
    </span>
  );
}

/** openLocale leads to the page in another language, which the root address remembers for a year. */
function openLocale(locale: string) {
  document.cookie = `${localeCookie}=${locale}; path=/; max-age=31536000; samesite=lax`;
  location.assign(`/${locale}`);
}

export function Header() {
  const { header } = useMessages();
  const { locale } = useParams({ from: "/$locale" });
  const [theme, setTheme] = useTheme();
  const [open, setOpen] = useState(false);
  const [scrolled, setScrolled] = useState(false);
  useEffect(() => {
    const update = () => setScrolled(scrollY > 8);
    update();
    addEventListener("scroll", update, { passive: true });
    return () => removeEventListener("scroll", update);
  }, []);
  const menu = useRef<HTMLButtonElement>(null);
  // Any click elsewhere closes the menu of a narrow screen, including one on its links.
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    const { signal } = controller;
    document.addEventListener(
      "click",
      (event) => {
        if (!menu.current?.contains(event.target as Node)) setOpen(false);
      },
      { signal },
    );
    document.addEventListener(
      "keydown",
      (event) => {
        if (event.key !== "Escape") return;
        setOpen(false);
        menu.current?.focus();
      },
      { signal },
    );
    return () => controller.abort();
  }, [open]);

  return (
    <header className={scrolled ? "scrolled" : undefined}>
      <div className={open ? "wrap bar open" : "wrap bar"}>
        <a className="brand" href="#top">
          <img alt="" src={logo} />
          Hearth
        </a>
        <nav id="links">
          <a href="#workspace">{header.workspace}</a>
          <a href="#features">{header.parallel}</a>
          <a href="#workflow">{header.workflow}</a>
          <a href="#faq">{header.faq}</a>
          <a href={repository} target="_blank" rel="noopener">
            GitHub <Icon name="external" />
          </a>
        </nav>
        <div className="controls">
          <Picker
            icon="ws-Globe02"
            label={header.language}
            value={locale}
            options={Object.entries(locales)}
            onChange={openLocale}
          />
          <Picker
            icon={themeIcons[theme]}
            label={header.theme}
            value={theme}
            options={themes.map((name) => [name, header.themes[name]])}
            onChange={(name) => setTheme(name as Theme)}
          />
          <a href="#download" className="small dark">
            {header.download}
          </a>
          <button
            ref={menu}
            className="menu"
            aria-label={header.menu}
            aria-controls="links"
            aria-expanded={open}
            onClick={() => setOpen(!open)}
          >
            <Icon name="menu" />
          </button>
        </div>
      </div>
    </header>
  );
}
