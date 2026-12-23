// MacIntel and the legacy Intel user agent can also describe Apple silicon.
async function macArchitecture() {
  const hints = navigator.userAgentData;
  if (hints?.platform === "macOS" && hints.getHighEntropyValues) {
    try {
      const { architecture } = await hints.getHighEntropyValues(["architecture"]);
      if (architecture === "arm") return "arm64";
      if (architecture === "x86") return "amd64";
    } catch {
      // The browser may withhold client hints.
    }
  }
  if (navigator.maxTouchPoints <= 1 && /^MacARM64$/i.test(navigator.platform)) return "arm64";
}

function setupPicker(picker, preferred) {
  const bar = picker.querySelector(".download-bar");
  const toggle = bar.querySelector("button");
  const list = picker.querySelector(".installers");
  const match = preferred && list.querySelector(`[data-arch="${preferred}"]`);
  if (match) {
    match.replaceChildren(match.querySelector("svg"), toggle.querySelector("span"));
    bar.prepend(match);
    toggle.replaceChildren(toggle.querySelector(".download-chevron"));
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
macArchitecture().then((preferred) => {
  const heroPicker = footerPicker.cloneNode(true);
  heroPicker.querySelector(".installers").id = "hero-installers";
  setupPicker(footerPicker, preferred);
  setupPicker(heroPicker, preferred);
  document.querySelector('.actions a[href="#download"]').replaceWith(heroPicker);
});

// Keep the static DMGs usable while checking for a newer public release.
async function refreshInstallers() {
  const response = await fetch("https://api.github.com/repos/JonZhang3/hearth/releases/latest", {
    referrerPolicy: "no-referrer",
  });
  if (!response.ok) return;

  const { tag_name: tag, assets } = await response.json();
  if (!/^v\d+\.\d+\.\d+$/.test(tag) || !Array.isArray(assets)) return;

  for (const link of document.querySelectorAll(".download-picker a[data-arch]")) {
    const name = `hearth-${tag.slice(1)}-${link.dataset.arch}.dmg`;
    if (assets.some((asset) => asset.name === name && asset.state === "uploaded")) {
      link.href = `https://github.com/JonZhang3/hearth/releases/download/${tag}/${name}`;
    }
  }
}

refreshInstallers().catch(() => {
  // Offline and rate-limited visitors can still use the bundled links.
});
