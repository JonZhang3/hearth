import sprite from "../assets/icons.svg?no-inline";

/** Icon draws a symbol of assets/icons.svg in the color of the text. */
export function Icon({ name, className }: { name: string; className?: string }) {
  return (
    <svg className={className} aria-hidden="true">
      <use href={`${sprite}#${name}`} />
    </svg>
  );
}

/** The mouse pointer of the illustrations. */
export function PointerArrow({ className }: { className?: string }) {
  return (
    <svg className={className} viewBox="-3 -3 26 34" aria-hidden="true">
      <path
        d="M0 0L1.8 23L7.3 17.8L12 27L16.7 24.5L12 15.9L20 15Z"
        fill="#151513"
        stroke="white"
        strokeWidth="2"
      />
    </svg>
  );
}
