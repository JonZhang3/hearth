// detectSystem names the visitor's system, with the installer that fits when
// that is certain. A phone or tablet has no system here.
async function detectSystem() {
  const hints = navigator.userAgentData;
  const platform = hints?.platform || navigator.platform;
  if (/android/i.test(navigator.userAgent) || navigator.maxTouchPoints > 1 && /^mac/i.test(platform)) return {};
  let architecture;
  try {
    ({ architecture } = await hints.getHighEntropyValues(["architecture"]));
  } catch {
    // Only Chromium has client hints, and it may withhold them.
  }

  if (/^mac/i.test(platform)) {
    // MacIntel and the legacy Intel user agent can also describe Apple silicon.
    const target = { arm: "mac-arm64", x86: "mac-amd64" }[architecture];
    return { system: "Mac", target };
  }
  if (/^win/i.test(platform)) {
    // Windows on ARM also runs the x64 version, so it is the safe guess.
    return { system: "Windows", target: architecture === "arm" ? "windows-arm64" : "windows-amd64" };
  }
  // The browser does not tell which package format a distribution uses.
  if (/^linux/i.test(platform)) return { system: "Linux" };
  return {};
}

// setupPicker turns the plain list of installers into a menu below a button.
// The button downloads the target, or opens the menu when there is none.
function setupPicker(picker, { system, target }) {
  const bar = picker.querySelector(".download-bar");
  const toggle = bar.querySelector("button");
  const list = picker.querySelector(".installers");
  if (system) toggle.querySelector("span").textContent = `Download for ${system}`;
  if (target) {
    const link = list.querySelector(`[data-target="${target}"]`).cloneNode();
    link.removeAttribute("aria-label");
    const chevron = toggle.querySelector(".download-chevron");
    link.append(...[...toggle.children].filter((child) => child !== chevron));
    bar.prepend(link);
    toggle.setAttribute("aria-label", "选择其他版本");
  }

  toggle.setAttribute("aria-controls", list.id);
  bar.hidden = false;
  list.inert = true;
  function expand(open) {
    list.inert = !open;
    toggle.setAttribute("aria-expanded", open);
    if (open) {
      const bounds = bar.getBoundingClientRect();
      const height = list.offsetHeight + 4;
      list.classList.toggle("above", innerHeight - bounds.bottom < height && bounds.top >= height);
    }
  }
  toggle.addEventListener("click", () => expand(list.inert));
  picker.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !list.inert) {
      expand(false);
      toggle.focus();
    }
  });
  document.addEventListener("click", (event) => {
    if (!list.inert && !toggle.contains(event.target)) expand(false);
  });
  document.addEventListener("focusin", (event) => {
    if (!list.inert && !picker.contains(event.target)) expand(false);
  });
}

const footerPicker = document.querySelector("#download .download-picker");
detectSystem().then((detected) => {
  const heroPicker = footerPicker.cloneNode(true);
  heroPicker.querySelector(".installers").id = "hero-installers";
  setupPicker(footerPicker, detected);
  setupPicker(heroPicker, detected);
  document.querySelector('.actions a[href="#download"]').replaceWith(heroPicker);
});

// Keep the static links usable while checking for a newer public release.
async function refreshInstallers() {
  const response = await fetch("https://api.github.com/repos/JonZhang3/hearth/releases/latest", {
    referrerPolicy: "no-referrer",
  });
  if (!response.ok) return;

  const { tag_name: tag, assets } = await response.json();
  if (!/^v\d+\.\d+\.\d+$/.test(tag) || !Array.isArray(assets)) return;

  for (const link of document.querySelectorAll(".download-picker a")) {
    const name = link.pathname.split("/").pop().replace(/\d+\.\d+\.\d+/, tag.slice(1));
    if (assets.some((asset) => asset.name === name && asset.state === "uploaded")) {
      link.href = `https://github.com/JonZhang3/hearth/releases/download/${tag}/${name}`;
    }
  }
}

refreshInstallers().catch(() => {
  // Offline and rate-limited visitors can still use the bundled links.
});
