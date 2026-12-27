import { Fragment, useEffect, useId, useRef, useState } from "react";
import { fill, useMessages } from "../i18n";
import type { Installers } from "../lib/installers";
import { Icon } from "./Icon";

/**
 * DownloadPicker is a button with a menu of all installers. The button downloads
 * the visitor's installer, or opens the menu when that one is not certain. Without
 * JavaScript, and until the system is known, the installers are a plain list.
 */
export function DownloadPicker({ installers }: { installers: Installers }) {
  const { download } = useMessages();
  const { list, system, recommended } = installers;
  const ready = system !== undefined;
  const [open, setOpen] = useState(false);
  const [above, setAbove] = useState(false);
  const picker = useRef<HTMLDivElement>(null);
  const bar = useRef<HTMLDivElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const menuID = useId();

  function expand() {
    const bounds = bar.current!.getBoundingClientRect();
    const height = menu.current!.offsetHeight + 4;
    setAbove(innerHeight - bounds.bottom < height && bounds.top >= height);
    setOpen(true);
  }

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    const { signal } = controller;
    // A click on an installer closes the menu too, as the download has started.
    const closeOnClick = (event: Event) => {
      if (!toggle.current?.contains(event.target as Node)) setOpen(false);
    };
    const closeOnFocus = (event: Event) => {
      if (!picker.current?.contains(event.target as Node)) setOpen(false);
    };
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setOpen(false);
      toggle.current?.focus();
    };
    document.addEventListener("click", closeOnClick, { signal });
    document.addEventListener("focusin", closeOnFocus, { signal });
    document.addEventListener("keydown", closeOnEscape, { signal });
    return () => controller.abort();
  }, [open]);

  const title = (
    <>
      <Icon name="ws-Download01" />
      <span>{system ? fill(download.buttonFor, { system }) : download.button}</span>
    </>
  );
  return (
    <div className="download-picker" ref={picker}>
      {ready && (
        <div className="download-bar btn dark" ref={bar}>
          {recommended && (
            <a href={recommended.url} download>
              {title}
            </a>
          )}
          <button
            ref={toggle}
            type="button"
            aria-label={recommended && download.others}
            aria-controls={menuID}
            aria-expanded={open}
            onClick={() => (open ? setOpen(false) : expand())}
          >
            {!recommended && title}
            <Icon name="ws-ArrowDown01" className="download-chevron" />
          </button>
        </div>
      )}
      <div
        ref={menu}
        id={menuID}
        className={above ? "installers above" : "installers"}
        inert={ready && !open}
      >
        {list.map(({ id, group, name, url }, index) => (
          <Fragment key={id}>
            {group !== list[index - 1]?.group && <span>{group}</span>}
            <a href={url} aria-label={fill(download.installer, { system: group, name })} download>
              {name}
            </a>
          </Fragment>
        ))}
      </div>
    </div>
  );
}
