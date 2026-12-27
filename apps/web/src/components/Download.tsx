import { useEffect, useRef } from "react";
import logo from "../assets/logo.svg";
import { useMessages } from "../i18n";
import type { Installers } from "../lib/installers";
import { startFlames } from "../scenes/flames";
import { DownloadPicker } from "./DownloadPicker";

export function Download({ installers }: { installers: Installers }) {
  const { download } = useMessages();
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(() => startFlames(canvas.current!), []);

  return (
    <section id="download">
      <canvas ref={canvas} aria-hidden="true" />
      <div className="wrap">
        <img src={logo} alt="" />
        <h2>{download.title}</h2>
        <DownloadPicker installers={installers} />
        <div className="install">
          <p>{download.commands}</p>
          <div>
            <span>{download.unix}</span>
            <code>
              curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
            </code>
          </div>
          <div>
            <span>Windows</span>
            <code>irm https://github.com/JonZhang3/hearth/releases/latest/download/install.ps1 | iex</code>
          </div>
        </div>
      </div>
    </section>
  );
}
