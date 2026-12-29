import { type KeyboardEvent as ReactKeyboardEvent, useEffect, useRef, useState } from "react";
import { type DocsLocale, pagePath } from "../../docs/contents";
import { type Hit, loadIndex, search, searchWords } from "../../docs/search";
import { texts } from "../../docs/texts";
import { Icon } from "../Icon";

/** The button for the search and its dialog, which Command-K or Control-K also opens. */
export function DocsSearch({ locale }: { locale: DocsLocale }) {
  const { search: label, noResults, close } = texts[locale];
  const dialog = useRef<HTMLDialogElement>(null);
  const [entries, setEntries] = useState<Awaited<ReturnType<typeof loadIndex>>>();
  const [query, setQuery] = useState("");
  const [chosen, setChosen] = useState(0);
  const [apple, setApple] = useState(true);
  const hits = entries ? search(entries, query) : [];

  function open() {
    dialog.current!.showModal();
    dialog.current!.querySelector("input")!.select();
    if (!entries) loadIndex(locale).then(setEntries);
  }
  useEffect(() => {
    setApple(/mac|iphone|ipad/i.test(navigator.platform));
    const toggle = (event: KeyboardEvent) => {
      if (event.key.toLowerCase() !== "k" || !(event.metaKey || event.ctrlKey) || event.shiftKey || event.altKey) return;
      event.preventDefault();
      if (dialog.current!.open) dialog.current!.close();
      else open();
    };
    document.addEventListener("keydown", toggle);
    return () => document.removeEventListener("keydown", toggle);
  });

  /** The arrow keys choose a result, and Return opens it. An input method keeps these keys while it composes. */
  function choose(event: ReactKeyboardEvent) {
    if (event.nativeEvent.isComposing || !hits.length) return;
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step) setChosen((chosen + step + hits.length) % hits.length);
    else if (event.key === "Enter") dialog.current!.querySelector<HTMLElement>('[aria-selected="true"]')!.click();
    else return;
    event.preventDefault();
  }

  return (
    <>
      <button type="button" className="docs-search" aria-label={label} onClick={open}>
        <Icon name="ws-Search01" />
        <span>{label}</span>
        <kbd>{apple ? "⌘K" : "Ctrl K"}</kbd>
      </button>
      {/* A click that reaches the dialog itself is one beside its content, or on a result. */}
      <dialog
        ref={dialog}
        className="docs-find"
        aria-label={label}
        onClick={(event) => {
          if (event.target === event.currentTarget || (event.target as Element).closest("a")) dialog.current!.close();
        }}
      >
        <div>
          <label>
            <Icon name="ws-Search01" />
            <input
              type="text"
              role="combobox"
              aria-expanded={hits.length > 0}
              aria-controls="docs-hits"
              aria-activedescendant={hits.length ? `docs-hit-${chosen}` : undefined}
              placeholder={label}
              value={query}
              onChange={(event) => {
                setQuery(event.target.value);
                setChosen(0);
              }}
              onKeyDown={choose}
            />
            <button type="button" aria-label={close} onClick={() => dialog.current!.close()}>
              <kbd>esc</kbd>
            </button>
          </label>
          {hits.length > 0 && (
            <div id="docs-hits" role="listbox" aria-label={label}>
              {hits.map((hit, place) => (
                <Result
                  key={`${hit.page}#${hit.id ?? ""}`}
                  hit={hit}
                  locale={locale}
                  words={searchWords(query)}
                  id={`docs-hit-${place}`}
                  selected={place === chosen}
                  onPoint={() => setChosen(place)}
                />
              ))}
            </div>
          )}
          {entries && searchWords(query).length > 0 && !hits.length && <p role="status">{noResults}</p>}
        </div>
      </dialog>
    </>
  );
}

function Result(props: {
  hit: Hit;
  locale: DocsLocale;
  words: string[];
  id: string;
  selected: boolean;
  onPoint(): void;
}) {
  const { hit, locale, words, id, selected, onPoint } = props;
  const row = useRef<HTMLAnchorElement>(null);
  useEffect(() => {
    if (selected) row.current!.scrollIntoView({ block: "nearest" });
  }, [selected]);
  return (
    <a
      ref={row}
      id={id}
      role="option"
      aria-selected={selected}
      tabIndex={-1}
      href={`/${locale}${pagePath(hit.page)}${hit.id ? `#${hit.id}` : ""}`}
      onMouseMove={onPoint}
    >
      <b>
        <Marked text={hit.title} words={words} />
        {hit.heading && (
          <>
            <Icon name="ws-ArrowRight01" />
            <Marked text={hit.heading} words={words} />
          </>
        )}
      </b>
      <span>
        <Marked text={hit.excerpt} words={words} />
      </span>
    </a>
  );
}

/** The text with the words of the query marked. */
function Marked({ text, words }: { text: string; words: string[] }) {
  const pattern = new RegExp(`(${words.map((word) => word.replace(/[^\p{L}\p{N}]/gu, "\\$&")).join("|")})`, "i");
  // The split leaves the words at the odd places.
  return text.split(pattern).map((part, place) => (place % 2 ? <mark key={place}>{part}</mark> : part));
}
