import { useEffect, useState } from "react";
import { repository } from "./site";

/** The release the page was written for. A newer one replaces it in the browser. */
const bundledRelease = "0.12.0";

const targets = [
  { id: "mac-arm64", group: "macOS", name: "Apple", file: "hearth-VERSION-arm64.dmg" },
  { id: "mac-amd64", group: "macOS", name: "Intel", file: "hearth-VERSION-amd64.dmg" },
  { id: "windows-amd64", group: "Windows", name: "x64", file: "hearth-setup-VERSION-amd64.exe" },
  { id: "windows-arm64", group: "Windows", name: "ARM64", file: "hearth-setup-VERSION-arm64.exe" },
  { id: "deb-amd64", group: "Linux deb", name: "x64", file: "hearth_VERSION_amd64.deb" },
  { id: "deb-arm64", group: "Linux deb", name: "ARM64", file: "hearth_VERSION_arm64.deb" },
  { id: "rpm-amd64", group: "Linux rpm", name: "x64", file: "hearth-VERSION-1.x86_64.rpm" },
  { id: "rpm-arm64", group: "Linux rpm", name: "ARM64", file: "hearth-VERSION-1.aarch64.rpm" },
];

export type Installer = { id: string; group: string; name: string; url: string };
export type Installers = {
  list: Installer[];
  /** The visitor's system: undefined until it is known, null when there is no installer for it. */
  system: string | null | undefined;
  /** The installer that fits, when that is certain. */
  recommended?: Installer;
};

type Detected = { system: string | null; target?: string };

/** The client hints of Chromium, which TypeScript does not know. */
type NavigatorWithHints = Navigator & {
  userAgentData?: {
    platform: string;
    getHighEntropyValues(hints: string[]): Promise<{ architecture?: string }>;
  };
};

/**
 * detectSystem names the visitor's system, with the installer that fits when that
 * is certain. A phone or tablet has no system here.
 */
async function detectSystem(): Promise<Detected> {
  const hints = (navigator as NavigatorWithHints).userAgentData;
  const platform = hints?.platform || navigator.platform;
  const tablet = navigator.maxTouchPoints > 1 && /^mac/i.test(platform);
  if (/android/i.test(navigator.userAgent) || tablet) return { system: null };

  let architecture: string | undefined;
  try {
    architecture = (await hints?.getHighEntropyValues(["architecture"]))?.architecture;
  } catch {
    // The browser may withhold it.
  }

  if (/^mac/i.test(platform)) {
    // MacIntel and the legacy Intel user agent can also describe Apple silicon.
    const target = architecture === "arm" ? "mac-arm64" : architecture === "x86" ? "mac-amd64" : undefined;
    return { system: "macOS", target };
  }
  if (/^win/i.test(platform)) {
    // Windows on ARM also runs the x64 version, so it is the safe guess.
    return { system: "Windows", target: architecture === "arm" ? "windows-arm64" : "windows-amd64" };
  }
  // The browser does not tell which package format a distribution uses.
  return { system: /^linux/i.test(platform) ? "Linux" : null };
}

type Release = { version: string; files: Set<string> };

/** latestRelease asks GitHub for the newest public release and its finished files. */
async function latestRelease(signal: AbortSignal): Promise<Release | undefined> {
  const response = await fetch(
    repository.replace("github.com", "api.github.com/repos") + "/releases/latest",
    {
      referrerPolicy: "no-referrer",
      signal,
    },
  );
  if (!response.ok) return;
  const { tag_name: tag, assets } = (await response.json()) as {
    tag_name: string;
    assets: { name: string; state: string }[];
  };
  if (!/^v\d+\.\d+\.\d+$/.test(tag)) return;
  return {
    version: tag.slice(1),
    files: new Set(assets.filter((asset) => asset.state === "uploaded").map((asset) => asset.name)),
  };
}

function installerURL(file: string, release: Release | undefined) {
  const newest = release && file.replace("VERSION", release.version);
  const version = newest && release.files.has(newest) ? release.version : bundledRelease;
  return `${repository}/releases/download/v${version}/${file.replace("VERSION", version)}`;
}

/** useInstallers lists the installers of the newest release and picks the visitor's. */
export function useInstallers(): Installers {
  const [detected, setDetected] = useState<Detected>();
  const [release, setRelease] = useState<Release>();
  useEffect(() => {
    const controller = new AbortController();
    detectSystem().then((result) => {
      if (!controller.signal.aborted) setDetected(result);
    });
    latestRelease(controller.signal)
      .then(setRelease)
      .catch(() => {
        // Offline and rate-limited visitors can still use the bundled release.
      });
    return () => controller.abort();
  }, []);

  const list = targets.map(({ file, ...target }) => ({ ...target, url: installerURL(file, release) }));
  return {
    list,
    system: detected?.system,
    recommended: list.find(({ id }) => id === detected?.target),
  };
}
