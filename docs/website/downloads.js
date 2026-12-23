// Keep the static DMGs usable while checking for a newer public release.
async function refreshInstallers() {
  const response = await fetch("https://api.github.com/repos/JonZhang3/hearth/releases/latest", {
    referrerPolicy: "no-referrer",
  });
  if (!response.ok) return;

  const { tag_name: tag, assets } = await response.json();
  if (!/^v\d+\.\d+\.\d+$/.test(tag) || !Array.isArray(assets)) return;

  for (const link of document.querySelectorAll(".installers a[data-arch]")) {
    const name = `hearth-${tag.slice(1)}-${link.dataset.arch}.dmg`;
    if (assets.some((asset) => asset.name === name && asset.state === "uploaded")) {
      link.href = `https://github.com/JonZhang3/hearth/releases/download/${tag}/${name}`;
    }
  }
}

refreshInstallers().catch(() => {
  // Offline and rate-limited visitors can still use the bundled links.
});
