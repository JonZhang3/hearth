import { type KeyboardEvent, useEffect, useId, useRef, useState } from "react";
import { useDismiss } from "../lib/dismiss";
import { Icon } from "./Icon";

/** An icon button with a menu of choices, one of which is current. */
export function Picker<Value extends string>(props: {
  icon: string;
  label: string;
  value: Value;
  options: { value: Value; name: string; icon?: string }[];
  onChange(value: Value): void;
}) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const menuID = useId();
  useDismiss(open, () => setOpen(false), root, toggle);

  // The keyboard starts at the current choice.
  useEffect(() => {
    if (open) menu.current!.querySelector<HTMLElement>('[aria-checked="true"]')?.focus();
  }, [open]);

  /** The arrow keys go around the choices. Home and End lead to the first and the last. */
  function move(event: KeyboardEvent) {
    const items = [...menu.current!.children] as HTMLElement[];
    const current = items.indexOf(document.activeElement as HTMLElement);
    const next = { ArrowDown: current + 1, ArrowUp: current - 1, Home: 0, End: -1 }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    items.at(next % items.length)!.focus();
  }

  return (
    <div className="picker" ref={root}>
      <button
        ref={toggle}
        type="button"
        className="picker-toggle"
        aria-label={props.label}
        title={props.label}
        aria-haspopup="menu"
        aria-controls={menuID}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        onKeyDown={(event) => {
          if (event.key !== "ArrowDown") return;
          event.preventDefault();
          setOpen(true);
        }}
      >
        <Icon name={props.icon} />
      </button>
      {open && (
        <div
          ref={menu}
          id={menuID}
          className="picker-menu"
          role="menu"
          aria-label={props.label}
          onKeyDown={move}
        >
          {props.options.map(({ value, name, icon }) => (
            <button
              key={value}
              type="button"
              role="menuitemradio"
              aria-checked={value === props.value}
              tabIndex={-1}
              onClick={() => {
                toggle.current!.focus();
                if (value !== props.value) props.onChange(value);
              }}
            >
              {icon && <Icon name={icon} />}
              <span>{name}</span>
              {value === props.value && <Icon name="check" className="picker-check" />}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
