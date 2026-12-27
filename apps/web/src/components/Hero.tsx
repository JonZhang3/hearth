import { Lines, useMessages } from "../i18n";
import type { Installers } from "../lib/installers";
import { repository } from "../lib/site";
import { DownloadPicker } from "./DownloadPicker";
import { Icon } from "./Icon";

export function Hero({ installers }: { installers: Installers }) {
  const { hero, download } = useMessages();
  return (
    <section className="hero">
      <div className="wrap intro">
        <div className="copy">
          <h1>Hearth</h1>
          <h2>{hero.tagline}</h2>
          <p>
            <Lines text={hero.text} />
          </p>
          <div className="actions">
            {/* Until the visitor's system is known, the button leads to the list of installers. */}
            {installers.system === undefined ? (
              <a className="btn dark" href="#download">
                <Icon name="ws-Download01" />
                {download.button}
              </a>
            ) : (
              <DownloadPicker installers={installers} />
            )}
            <a className="btn secondary" href={repository} target="_blank" rel="noopener">
              {hero.repository} <Icon name="external" />
            </a>
          </div>
          <p className="terms">{hero.terms}</p>
        </div>
        <button className="stage" aria-label={hero.greet}>
          <svg className="art" viewBox="0 0 600 510" fill="none" aria-hidden="true">
            <defs>
              <linearGradient id="plastic" x2=".1" y2="1">
                <stop stopColor="#f3f3f2" />
                <stop offset=".7" stopColor="#f9f9f8" />
                <stop offset="1" stopColor="white" />
              </linearGradient>
              <linearGradient id="base" x1="0" x2="1">
                <stop stopColor="#cdcecb" />
                <stop offset=".035" stopColor="#e5e5e3" />
                <stop offset=".52" stopColor="#f6f6f4" />
                <stop offset=".64" stopColor="#eaeae9" />
                <stop offset=".72" stopColor="#c9c9c7" />
                <stop offset=".94" stopColor="#b8b8b6" />
                <stop offset="1" stopColor="#cececb" />
              </linearGradient>
              <linearGradient id="rim" x2="0" y2="1">
                <stop stopColor="#fff" />
                <stop offset="1" stopColor="#999995" />
              </linearGradient>
              <radialGradient id="shade">
                <stop stopColor="#372016" stopOpacity=".6" />
                <stop offset="1" stopColor="#6c3728" stopOpacity="0" />
              </radialGradient>
              <radialGradient id="bounce">
                <stop stopColor="#ff652b" stopOpacity=".68" />
                <stop offset="1" stopColor="#ff7d33" stopOpacity="0" />
              </radialGradient>
              <filter id="soft" x="-60%" y="-100%" width="220%" height="300%">
                <feGaussianBlur stdDeviation="13" />
              </filter>
              <filter id="smallBlur" x="-40%" y="-80%" width="180%" height="260%">
                <feGaussianBlur stdDeviation="3" />
              </filter>
              {/* Match hearthlingGradient and the eye fill in apps/desktop/internal/assets/hearthling.go. */}
              <linearGradient id="ember" x2="0" y2="1">
                <stop offset="0" stopColor="#ffc62b" />
                <stop offset=".15" stopColor="#ffa01f" />
                <stop offset=".305" stopColor="#ff6f2a" />
                <stop offset=".407" stopColor="#fc4a38" />
                <stop offset=".5" stopColor="#e5403a" />
                <stop offset=".61" stopColor="#cb3a37" />
                <stop offset=".76" stopColor="#b03534" />
                <stop offset="1" stopColor="#963030" />
              </linearGradient>
              <linearGradient id="pixel" x2=".5" y2="1">
                <stop stopColor="#ffc144" />
                <stop offset="1" stopColor="#ff5421" />
              </linearGradient>
              <g id="cube" strokeLinejoin="round" strokeWidth="2">
                <path fill="#ffac40" stroke="#ffac40" d="M0 0 10-6 25-2 15 5Z" />
                <path fill="#ff581a" stroke="#ff581a" d="M15 5 25-2V15L15 22Z" />
                <path fill="url(#pixel)" stroke="#ff862b" d="M0 0 15 5V22L0 17Z" />
              </g>
            </defs>
            <g className="guides" stroke="#b1aca6" strokeWidth=".8">
              <path d="m34 318 522 98M63 275l510 95M104 456l422-167M28 426l391-157" strokeDasharray="3 5" />
              <path d="M81 177h12m-6-6v12m408 215h12m-6-6v12M162 415h12m-6-6v12M443 61h12m-6-6v12" />
            </g>
            <g className="pixels">
              <g transform="translate(152 187) rotate(-12) scale(.78)">
                <use href="#cube" />
              </g>
              <g transform="translate(396 117) rotate(23) scale(.52)">
                <use href="#cube" />
              </g>
              <g transform="translate(460 237) rotate(12) scale(.95)">
                <use href="#cube" />
              </g>
              <g transform="translate(212 94) rotate(3) scale(.38)">
                <use href="#cube" />
              </g>
              <g transform="translate(128 249) rotate(-7) scale(.33)">
                <use href="#cube" />
              </g>
            </g>
            <g transform="translate(0 2)">
              <path d="M142 384 282 328 481 381 351 456Z" fill="#775d4b" opacity=".29" filter="url(#soft)" />
              <path
                d="M161 392 282 328 455 381 351 441Z"
                fill="#403b39"
                opacity=".47"
                filter="url(#smallBlur)"
              />
              <path
                d="M160 377V387Q160 394 175 398L328 433Q346 437 361 430L437 392Q445 388 445 380V371Z"
                fill="#373837"
              />
            </g>
            <g id="cap">
              <path
                d="M147 371V382Q147 394 166 398L324 435Q345 440 363 432L443 391Q453 386 453 376V363Z"
                fill="#aaa9a7"
                stroke="#999996"
                strokeWidth=".7"
              />
              <path
                d="M169 322Q162 326 160 335L147 373Q144 389 165 394L325 431Q345 436 362 428L442 388Q456 381 452 369L437 329Q434 319 422 317L289 295Z"
                fill="url(#base)"
                stroke="url(#rim)"
                strokeWidth=".8"
              />
              <path
                d="M176 317 257 286Q272 280 290 284L416 308Q445 315 426 325L352 359Q339 365 318 360L177 331Q156 326 176 317Z"
                fill="url(#plastic)"
                stroke="#fff"
                strokeWidth="4"
              />
              <path
                d="M160 335Q161 320 177 316L257 285Q272 279 290 283L416 307Q432 310 437 328"
                stroke="#e3e1df"
              />
              <path
                d="M226 360l10 12-10 7m15 4 14 3"
                stroke="#fff"
                strokeWidth="4"
                transform="translate(0 1.2)"
                strokeLinecap="round"
              />
              <path
                d="M226 360l10 12-10 7m15 4 14 3"
                stroke="#434446"
                strokeWidth="4"
                strokeLinejoin="round"
                strokeLinecap="round"
              />
              <g id="contact">
                <ellipse cx="294" cy="318" rx="124" ry="34" fill="url(#bounce)" />
                <ellipse cx="307" cy="319" rx="95" ry="19" fill="url(#shade)" />
                <ellipse cx="268" cy="320" rx="31" ry="5" fill="#b8491c" filter="url(#smallBlur)" />
                <ellipse cx="323" cy="320" rx="31" ry="5" fill="#b8491c" filter="url(#smallBlur)" />
              </g>
              <use className="still-pet" href="#key" transform="translate(294.6 320.7) scale(.45)" />
            </g>
          </svg>
        </button>
      </div>
    </section>
  );
}
