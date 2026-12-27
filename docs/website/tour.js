// Local, deterministic examples. The preview never opens a network or shell session.
(() => {
  const one = (selector) => document.querySelector(selector);
  const all = (selector) => [...document.querySelectorAll(selector)];
  const reduced = matchMedia("(prefers-reduced-motion: reduce)");
  const narrow = matchMedia("(max-width: 760px)");
  const steps = all(".walk-steps button");
  const captions = one(".walk-steps");
  const [repeat, back, next] = all(".story-controls button");
  function group(selector, onSelect) {
    const buttons = all(selector);
    buttons.forEach(
      (button, index) =>
        (button.onclick = () => {
          for (const item of buttons) item.setAttribute("aria-pressed", String(item === button));
          onSelect?.(index, button);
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
  // The handoff card always goes from the previously selected agent to the new one.
  let agent = one(".agents [aria-pressed=true]");
  group(".agents button", (_, next) => {
    if (next === agent) return;
    for (const [role, button] of Object.entries({ from: agent, to: next })) {
      one(`.handoff strong.${role} img`).src = button.querySelector("img").src;
      for (const name of all(`.handoff span.${role}, .handoff strong.${role} span`))
        name.textContent = button.textContent.trim();
    }
    agent = next;
    reveal(one(".handoff"));
  });
  group(".tasks button", (i) => {
    one(".parallel-art").dataset.branch = i;
    const [branch, result] = all(".task-result span");
    branch.textContent = i ? "feat/shortcuts" : "fix/search";
    result.textContent = i ? "2 个文件待审查" : "8 项测试通过";
    reveal(one(".task-result"));
  });

  const flow = one(".workflow-demo");
  const moments = all(".workflow-demo .moment");
  const count = steps.length;
  const stepNumber = (value) => String(value).padStart(2, "0");
  const annotation = one(".annotate");
  const send = one(".annotate .flow-action");
  const change = one(".review input");
  const submit = one(".submit-row button");
  let current = -1;
  let visible = false;
  let timer;

  function alignButton(fixed) {
    annotation.classList.toggle("fixed", fixed);
    one(".pin").textContent = fixed ? "✓" : "1";
    one(".comment").textContent = fixed ? "图标和文字已居中对齐。" : "让图标和文字垂直居中。";
    send.setAttribute("aria-label", fixed ? "查看改动" : "发送标注");
  }
  function updateReview(done) {
    one(".review").classList.toggle("done", done);
    change.disabled = done;
    submit.disabled = done || !change.checked;
    submit.textContent = done ? "✓ 已提交" : "提交更改";
  }
  // A click or keyboard action takes over from the scripted demo until the step changes.
  function stopDemo() {
    clearTimeout(timer);
    flow.classList.remove("entering");
    moments[current]?.classList.remove("playing");
  }
  function playStep() {
    if (!visible || reduced.matches) return;
    moments[current].classList.add("playing");
    if (current === 2) {
      timer = setTimeout(() => alignButton(true), 3050);
    } else if (current === 3) {
      timer = setTimeout(() => {
        change.checked = true;
        updateReview(false);
        timer = setTimeout(() => updateReview(true), 1450);
      }, 1550);
    }
  }
  function setStep(index, replay = false) {
    if (current === index && !replay) return;
    stopDemo();
    current = index;
    flow.dataset.step = index;
    steps.forEach((button, i) => {
      button.setAttribute("aria-pressed", String(index === i));
      moments[i].inert = index !== i;
    });
    one(".story-controls span").textContent = `${stepNumber(index + 1)} / ${stepNumber(count)}`;
    if (index === 2) alignButton(false);
    if (index === 3) {
      change.checked = false;
      updateReview(false);
    }
    playStep();
  }
  repeat.onclick = () => {
    setStep(current, true);
    for (const animation of flow.getAnimations({ subtree: true })) {
      if (animation instanceof CSSAnimation) animation.currentTime = 0;
    }
  };
  new IntersectionObserver(
    ([entry]) => {
      visible = entry.isIntersecting;
      if (visible) {
        setStep(current, true);
        if (current === 0) flow.classList.add("entering");
      } else stopDemo();
    },
    { threshold: 0 },
  ).observe(flow);
  reduced.addEventListener("change", stopDemo);
  flow.addEventListener("pointerdown", stopDemo);
  flow.addEventListener("focusin", stopDemo);
  one(".route").onclick = () => alignButton(false);
  send.onclick = () => {
    if (annotation.classList.contains("fixed")) choose(3);
    else alignButton(true);
  };
  change.onchange = () => updateReview(false);
  submit.onclick = () => updateReview(true);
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
  back.onclick = () => choose((current + count - 1) % count);
  next.onclick = () => choose((current + 1) % count);
  for (const button of all("[data-next]")) button.onclick = () => choose(Number(button.dataset.next));
  setStep(0);

  // The agent's run in the browser, replayed whenever the window comes into view.
  const browser = one(".browser-demo");
  const log = all(".browser-log li");
  // The states of the page: how long each one stays, and the log entry it belongs to.
  const run = [
    { pause: 600, entry: 0 }, // Loading
    { pause: 1100, entry: 1 }, // The pointer moves to the form
    { pause: 2300, entry: 1 }, // Typing
    { pause: 1500, entry: 2 }, // The click
    { pause: 1300, entry: 3 }, // Signed in, taking the screenshot
  ];
  let browserTimer;
  function browse(step) {
    // Past the last state, the page stays and every entry is done.
    const entry = run[step]?.entry ?? log.length;
    browser.dataset.step = Math.min(step, run.length - 1);
    log.forEach((item, i) => (item.className = i < entry ? "" : i === entry ? "now" : "later"));
    if (run[step]) browserTimer = setTimeout(browse, run[step].pause, step + 1);
  }
  new IntersectionObserver(
    ([entry]) => {
      clearTimeout(browserTimer);
      const play = entry.isIntersecting && !reduced.matches;
      browser.classList.toggle("playing", play);
      browse(play ? 0 : run.length);
    },
    { threshold: 0.35 },
  ).observe(browser);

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
  all(".agents,.cards article,.browser-demo").forEach((node) => appear.observe(node));

  // Interpolate only artwork, leaving the scrollbar, trackpad and nested scrollers native.
  const heroArea = one(".hero");
  const workspace = one("#workspace");
  const branches = one(".parallel-art");
  const clamp = (x) => Math.min(1, Math.max(0, x));
  const ease = (x) => x * x * (3 - 2 * x);
  function chapter() {
    const rect = captions.getBoundingClientRect();
    return Math.min(count - 1, Math.floor(count * clamp((innerHeight * 0.5 - rect.top) / rect.height)));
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
