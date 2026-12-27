import { restingOutline } from "../scenes/hearthling-poses";

const [start, ...curves] = restingOutline;
const outline = `M${start} C${curves.join(" ")}Z`;
/** Parts that only some poses show. */
const hidden = { display: "none" };

/**
 * The companion, at rest. The hero shows this figure on its key until
 * scenes/hearthling.ts draws and moves it, so React must not change it after the
 * first render.
 */
export function Hearthling() {
  return (
    <svg id="hearthling" className="art" fill="none" aria-hidden="true">
      <defs>
        <linearGradient id="paw" x2="0" y2="1">
          <stop stopColor="#bb3e38" />
          <stop offset="1" stopColor="#8a2b2c" />
        </linearGradient>
        <linearGradient id="laptop" x2=".3" y2="1">
          <stop stopColor="#6a80b3" />
          <stop offset="1" stopColor="#43557f" />
        </linearGradient>
        <clipPath id="behind-edge">
          <rect id="edge-mask" x="-660" y="-1200" width="1320" height="1200" />
        </clipPath>
        <g id="sleeve" fill="url(#paw)" stroke="#ea7a68" strokeWidth="4">
          <ellipse rx="40" ry="31" />
        </g>
        <radialGradient id="signal">
          <stop stopColor="#fff3c5" />
          <stop offset=".32" stopColor="#ff7822" />
          <stop offset="1" stopColor="#ff7025" stopOpacity="0" />
        </radialGradient>
        {/* The script fills in the stops, see meld() there. */}
        <linearGradient id="ink-0" gradientUnits="userSpaceOnUse" />
        <linearGradient id="ink-1" gradientUnits="userSpaceOnUse" />
      </defs>
      <path id="tether" fill="none" stroke="#ff8a55" strokeLinecap="round" strokeWidth="1.6" />
      <path id="trail" stroke="#ff905b" strokeWidth="1.5" strokeDasharray="2 6" strokeLinecap="round" />
      <g id="traveler">
        <ellipse id="landing" rx="200" ry="22" fill="#6e2819" opacity=".13" />
        <g id="key">
          <path id="haunch" style={hidden} fill="url(#paw)" />
          <path id="body" d={outline} fill="url(#ember)" />
          <g id="flames" style={hidden}>
            <path fill="url(#ink-1)" />
            <path fill="url(#ink-0)" />
          </g>
          <g id="face" transform="translate(-18.6 -307.7)" color="#fef3ea" fill="currentColor">
            <g id="eyes">
              <ellipse rx="19" ry="30" transform="translate(-55 0)" />
              <ellipse rx="19" ry="30" transform="translate(55 0)" />
            </g>
            <path
              id="symbols"
              style={hidden}
              d="M-78 5q22-34 44 0m68 0q22-34 44 0"
              stroke="currentColor"
              strokeWidth="16"
              strokeLinecap="round"
              fill="none"
            />
          </g>
          {/* The keyboard and lid use the native desk drawing's 309 × 208 coordinates. */}
          <g id="desk" style={hidden}>
            <path d="M-1-26V-15Q0-2 17-2L172 0 205-30 180-60Z" fill="#677daf" />
            <path d="M8-35Q-7-22 14-21L170-20Q178-20 182-30L200-79H86Q79-79 72-75Z" fill="#dfe8f7" />
            <path
              d="M32-32h132M51-43h132M70-54h117M88-65h106"
              stroke="#8195c6"
              strokeWidth="6"
              strokeDasharray="26 6"
            />
            <path
              d="M169-22 219-150Q222-157 229-161L290-203Q300-211 307-203L245-150 187-16Z"
              fill="#94b2e0"
            />
            <path
              d="M170-20Q179-21 183-31L231-146Q234-154 243-159L300-199 250-140 200-8 172 0Z"
              fill="#d5e6ff"
            />
            <path
              d="M172 0Q187-4 191-17L240-145Q243-155 252-161L305-203Q311-204 308-194L259-62Q254-48 243-40L205-12Q188 0 172 0Z"
              fill="url(#laptop)"
            />
          </g>
          <g id="arms" style={hidden} fill="url(#paw)" stroke="#e67563" strokeWidth="4">
            <path />
            <path />
          </g>
          <g id="paws" style={hidden}>
            <use href="#sleeve" />
            <use href="#sleeve" />
          </g>
          <g id="lens" style={hidden}>
            <path d="M165-172 270-268" stroke="#373534" strokeWidth="44" strokeLinecap="round" />
            <circle
              cx="315"
              cy="-319"
              r="95"
              fill="#fff"
              fillOpacity=".32"
              stroke="#353637"
              strokeWidth="23"
            />
            <path d="M253-331q8-44 51-51" stroke="white" strokeWidth="13" strokeLinecap="round" />
            <use href="#sleeve" x="169" y="-166" />
          </g>
          <g id="stamp" style={hidden}>
            <path d="M-63-45V-94Q-63-121-89-138A47 47 0 1 1-14-138Q-40-121-40-94V-45Z" fill="#ff9850" />
            <rect x="-142" y="-52" width="182" height="52" rx="16" fill="#433835" />
            <use href="#sleeve" x="-46" y="-92" />
          </g>
          <g
            id="check-mark"
            style={hidden}
            stroke="#20935b"
            strokeWidth="16"
            strokeLinejoin="round"
            strokeLinecap="round"
          >
            <circle r="82" fill="#effdf3" />
            <path d="M-35 1-8 27 38-27" />
          </g>
          <g id="sleep" style={hidden} fill="#82786d" fontFamily="ui-monospace,monospace">
            <text fontSize="98">z</text>
            <text x="63" y="-68" fontSize="134">
              Z
            </text>
          </g>
        </g>
      </g>
      <g id="transit" fill="#ff7433">
        <circle r="16" fill="url(#signal)" />
        <circle r="2.8" />
        <circle r="2.2" />
        <circle r="1.6" />
        <circle r="1.3" />
      </g>
    </svg>
  );
}
