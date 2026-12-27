import { useEffect, useRef } from "react";
import logo from "../assets/logo.svg";
import { useMessages } from "../i18n";
import type { Installers } from "../lib/installers";
import { startFlames } from "../scenes/flames";
import { DownloadPicker } from "./DownloadPicker";
import { Footer } from "./Footer";
import { InstallCommand } from "./InstallCommand";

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
        <InstallCommand system={installers.system} />
      </div>
      {/* Inside the section, so that its flames reach the end of the page. */}
      <Footer />
    </section>
  );
}
