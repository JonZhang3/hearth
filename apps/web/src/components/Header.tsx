import { useParams } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import logo from "../assets/logo.svg";
import { docsLocaleFor } from "../docs/contents";
import { useMessages } from "../i18n";
import { type Locale, localeCookie, locales } from "../i18n/locales";
import { useDismiss } from "../lib/dismiss";
import { repository } from "../lib/site";
import { type Theme, themes, useTheme } from "../lib/theme";
import { Icon } from "./Icon";
import { Picker } from "./Picker";

const themeIcons: Record<Theme, string> = { system: "computer", light: "sun", dark: "moon" };

/** openLocale leads to the same page in another language, which the root address remembers for a year. */
function openLocale(locale: Locale) {
  document.cookie = `${localeCookie}=${locale}; path=/; max-age=31536000; samesite=lax`;
  location.assign(location.pathname.replace(/^\/[^/]+/, `/${locale}`));
}

/** The menus for the language and the theme. The languages are those the page is written in. */
export function HeaderPickers({ languages }: { languages: Locale[] }) {
  const { header } = useMessages();
  const { locale } = useParams({ from: "/$locale" });
  const [theme, setTheme] = useTheme();
  return (
    <>
      <Picker
        icon="ws-Globe02"
        label={header.language}
        value={locale as Locale}
        options={languages.map((value) => ({ value, name: locales[value] }))}
        onChange={openLocale}
      />
      <Picker
        icon={themeIcons[theme]}
        label={header.theme}
        value={theme}
        options={themes.map((value) => ({ value, name: header.themes[value], icon: themeIcons[value] }))}
        onChange={setTheme}
      />
    </>
  );
}

export function Header() {
  const { header } = useMessages();
  const { locale } = useParams({ from: "/$locale" });
  const home = `/${locale}`;
  const [open, setOpen] = useState(false);
  const [scrolled, setScrolled] = useState(false);
  useEffect(() => {
    const update = () => setScrolled(scrollY > 8);
    update();
    addEventListener("scroll", update, { passive: true });
    return () => removeEventListener("scroll", update);
  }, []);
  const bar = useRef<HTMLDivElement>(null);
  const menu = useRef<HTMLButtonElement>(null);
  useDismiss(open, () => setOpen(false), bar, menu);

  return (
    <header className={scrolled ? "scrolled" : undefined}>
      <div ref={bar} className={open ? "wrap bar open" : "wrap bar"}>
        <a className="brand" href={`${home}#top`}>
          <img alt="" src={logo} />
          Hearth
        </a>
        <nav id="links">
          <a href={`${home}#workspace`}>{header.workspace}</a>
          <a href={`${home}#features`}>{header.parallel}</a>
          <a href={`${home}#workflow`}>{header.workflow}</a>
          <a href={`${home}#faq`}>{header.faq}</a>
          <a href={`/${docsLocaleFor(locale as Locale)}/docs`}>{header.docs}</a>
          <a href={repository} target="_blank" rel="noopener">
            GitHub <Icon name="external" />
          </a>
        </nav>
        <div className="controls">
          <HeaderPickers languages={Object.keys(locales) as Locale[]} />
          <a href={`${home}#download`} className="small dark">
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
