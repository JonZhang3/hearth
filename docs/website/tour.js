// Local, deterministic examples. The preview never opens a network or shell session.
(() => {
  const one = (selector) => document.querySelector(selector);
  const all = (selector) => [...document.querySelectorAll(selector)];
  const reduced = matchMedia("(prefers-reduced-motion: reduce)");
  const narrow = matchMedia("(max-width: 760px)");
  const steps = all(".walk-steps button");
  const track = one(".track");
  const preview = one(".browser");
  const [back, next] = all(".story-controls button");
  const annotation = one(".annotation");
  const commit = one(".commit");
  const commitAction = one(".commit button");
  function group(selector, onSelect) {
    const buttons = all(selector);
    buttons.forEach(
      (button, index) =>
        (button.onclick = () => {
          for (const item of buttons) item.setAttribute("aria-pressed", String(item === button));
          onSelect(index, button);
        }),
    );
  }
  function reveal(node) {
    if (!reduced.matches)
      node.animate(
        [
          { opacity: 0, translate: "0 6px" },
          { opacity: 1, translate: "0 0" },
        ],
        { duration: 260, easing: "ease-out" },
      );
  }
  group(".agents button", (_, button) => {
    if (!reduced.matches) {
      button
        .querySelector(".keycap")
        .animate(
          [
            { transform: "translateY(0)" },
            { transform: "translateY(6px)" },
            { transform: "translateY(0)" },
          ],
          { duration: 260, easing: "ease-out" },
        );
    }
  });
  group(".tasks button", (i) => {
    one(".parallel-art").dataset.branch = i;
    const [branch, result] = all(".task-result span");
    branch.textContent = i ? "feat/shortcuts" : "fix/search";
    result.textContent = i ? "2 个文件待审查" : "8 项测试通过";
    reveal(one(".task-result"));
  });

  let current = -1;
  function mark(state) {
    const [message, action] = {
      select: ["选中「探索路线」按钮，添加标注。", "选中按钮"],
      marked: ["让图标和文字垂直居中。", "发送标注"],
      fixed: ["已对齐图标与文字。", "查看改动"],
    }[state];
    preview.dataset.state = state;
    one(".annotation span").textContent = message;
    one(".annotation button").textContent = action;
    reveal(annotation);
  }
  function setStep(index) {
    if (index === current) return;
    current = index;
    steps.forEach((button, i) => button.setAttribute("aria-pressed", String(index === i)));
    one(".story-controls span").textContent = "0" + (index + 1) + " / 04";
    one(".compose").hidden = index !== 0;
    preview.hidden = index !== 1 && index !== 2;
    commit.hidden = index !== 3;
    one(".console").hidden = index !== 1;
    annotation.hidden = index !== 2;
    if (index === 1) preview.dataset.state = "preview";
    if (index === 2) mark("select");
    if (index === 3) stageChanges(0);
  }
  let staged = 0;
  function stageChanges(state) {
    staged = state;
    commitAction.textContent = ["暂存更改", "提交更改", "重新演示"][state];
    one(".changes-title span").textContent = ["1 个文件", "已暂存 1 个文件", "已提交"][state];
    one(".commit-note").textContent = state === 2 ? "✓ 已提交到 feat/home" : "调整探索路线按钮的图标对齐";
    reveal(one(".commit-note"));
  }
  commitAction.onclick = () => (staged === 2 ? choose(0) : stageChanges(staged + 1));
  // Keep the selected preview stable while its caption scrolls into place.
  let seeking = false;
  function choose(i) {
    setStep(i);
    if (narrow.matches || reduced.matches || (!seeking && chapter() === i)) return;
    seeking = true;
    steps[i].scrollIntoView({ block: "center", behavior: "smooth" });
  }
  function releaseScroll() {
    seeking = false;
    schedule();
  }
  document.addEventListener("scrollend", releaseScroll);
  addEventListener("wheel", releaseScroll, { passive: true });
  addEventListener("touchstart", releaseScroll, { passive: true });
  steps.forEach((button, i) => (button.onclick = () => choose(i)));
  back.onclick = () => choose((current + 3) % 4);
  next.onclick = () => choose((current + 1) % 4);
  for (const button of all("[data-next]")) button.onclick = () => choose(Number(button.dataset.next));
  one(".route").onclick = () => {
    if (current === 1) choose(2);
    mark("marked");
  };
  one(".annotation button").onclick = () => {
    if (preview.dataset.state === "fixed") choose(3);
    else mark(preview.dataset.state === "select" ? "marked" : "fixed");
  };
  setStep(0);
  const connect = one(".connect");
  connect.onclick = () => {
    const online = one("#remote").classList.toggle("online");
    connect.setAttribute("aria-pressed", String(online));
    connect.querySelector("span").textContent = online ? "已连接 dev-01 · 断开" : "演示 SSH 连接";
  };
  group(".file-tabs button", (i) => {
    one(".files-demo .note").hidden = i !== 0;
    one(".files-demo pre").hidden = i === 0;
  });
  const scripts = all(".commands button");
  const commands = scripts.map((b) => b.querySelector("span").textContent);
  scripts.forEach(
    (button) =>
      (button.onclick = () => {
        const run = button.getAttribute("aria-pressed") !== "true";
        scripts.forEach((item, i) => {
          const active = item === button && run;
          item.setAttribute("aria-pressed", String(active));
          item.querySelector("span").textContent = active ? "✓ " + item.dataset.log : commands[i];
        });
      }),
  );
  const resources = one(".resources button");
  resources.onclick = () => {
    const open = resources.getAttribute("aria-expanded") === "true";
    resources.setAttribute("aria-expanded", String(!open));
    one("#usage").setAttribute("aria-hidden", String(open));
  };
  for (const button of all(".extensions button"))
    button.onclick = () => {
      button.setAttribute("aria-checked", String(button.getAttribute("aria-checked") !== "true"));
    };

  // Stage small entrances only once, without hiding content before JavaScript loads.
  const appear = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        appear.unobserve(entry.target);
        if (reduced.matches) continue;
        const nodes = entry.target.matches(".agents") ? entry.target.children : [entry.target];
        Array.from(nodes).forEach((node, index) => {
          node.animate([{ opacity: 0, translate: "0 24px" }, {}], {
            duration: 580,
            delay: index * 85,
            easing: "cubic-bezier(.19,.72,.22,1)",
            fill: "backwards",
          });
        });
      }
    },
    { threshold: 0.15 },
  );
  all(".agents,.tool-grid article,.hardware,.open-source h2").forEach((node) => appear.observe(node));

  // Interpolate only artwork, leaving the scrollbar, trackpad and nested scrollers native.
  const heroArea = one(".hero");
  const workspace = one("#workspace");
  const branches = one(".parallel-art");
  const clamp = (x) => Math.min(1, Math.max(0, x));
  const ease = (x) => x * x * (3 - 2 * x);
  function chapter() {
    const rect = track.getBoundingClientRect();
    return Math.min(3, Math.floor(4 * clamp((innerHeight * 0.5 - rect.top) / rect.height)));
  }
  let frame = 0;
  let lastY = scrollY;
  function paint() {
    frame = 0;
    const story = chapter();
    if (story === current) seeking = false;
    if (!seeking && !narrow.matches && !reduced.matches) {
      setStep(story);
    }
    const desktop = !reduced.matches && !narrow.matches;
    const dy = scrollY - lastY;
    lastY += Math.abs(dy) < 0.5 ? dy : dy * 0.19;
    const y = Math.max(0, lastY);
    const depth = desktop ? 90 * clamp(y / 650) : 0;
    const lead = workspace.getBoundingClientRect().top + scrollY;
    const zoom = desktop ? 0.855 + 0.145 * ease(clamp(y / Math.max(1, lead - 120))) : 1;
    const top = branches.getBoundingClientRect().top + scrollY - y;
    const progress = reduced.matches
      ? 1
      : clamp((innerHeight - top) / Math.min(innerHeight * 0.8, branches.offsetHeight * 0.94));
    heroArea.style.setProperty("--depth", depth.toFixed(2) + "px");
    workspace.style.setProperty("--zoom", zoom.toFixed(4));
    branches.style.setProperty("--draw", ease(clamp((progress - 0.12) * 1.85)));
    branches.style.setProperty("--nodes", ease(clamp((progress - 0.42) * 2.6)));
    if (Math.abs(dy) >= 0.5) schedule();
  }
  function schedule() {
    if (!frame) frame = requestAnimationFrame(paint);
  }
  addEventListener("scroll", schedule, { passive: true });
  addEventListener("resize", schedule);
  reduced.addEventListener("change", schedule);
  new ResizeObserver(schedule).observe(document.body);
  paint();
})();
