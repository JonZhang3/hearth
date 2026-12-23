// The walkthrough uses local example data. No commands are sent to a shell.
(() => {
  const player = document.querySelector(".demo-player");
  const select = (selector) => player.querySelector(selector);
  const bench = select(".workbench");
  const controls = select(".playback");
  const play = select(".play");
  const expand = select(".expand");
  const pointer = select(".ws-pointer");
  const chapters = [...player.querySelectorAll(".chapters button")];
  const reduced = matchMedia("(prefers-reduced-motion: reduce)");

  const patches = [
    [
      '-import { openPalette } from "./palette"',
      '+import { openPalette } from "./palette.ts"',
      " ",
      " export function onKeyDown(event: KeyboardEvent) {",
      "-  if (event.metaKey) {",
      "+  const target = event.target",
      "+  if (target instanceof HTMLElement) {",
      "+    if (target.isContentEditable) return",
      '+    if (target.matches("input, textarea")) return',
      "+  }",
      "+",
      "+  const key = event.key.toLowerCase()",
      '+  if (event.metaKey && key === "k") {',
      "     event.preventDefault()",
      "     openPalette()",
      "   }",
      " }",
    ],
    [
      ' import { onKeyDown } from "../src/shortcuts.ts"',
      '+import test from "node:test"',
      '+import assert from "node:assert/strict"',
      "+",
      "+globalThis.HTMLElement = class {",
      "+  constructor(tag) { this.tag = tag }",
      '+  matches(tags) { return tags.split(", ").includes(this.tag) }',
      "+}",
      "+let opened = false",
      "+globalThis.document = {",
      "+  querySelector: () => ({ showModal() { opened = true } }),",
      "+}",
      "+",
      '+function shortcut(key, tag = "body", metaKey = true) {',
      "+  opened = false",
      "+  onKeyDown({ key, metaKey, target: new HTMLElement(tag), preventDefault() {} })",
      "+  return opened",
      "+}",
      "+",
      '+test("Command + K opens the palette", () => assert.ok(shortcut("k")))',
      '+test("Other shortcuts stay available", () => assert.ok(!shortcut("p")))',
      '+test("Typing in an input stays local", () => assert.ok(!shortcut("k", "input")))',
      '+test("Text areas keep focus", () => assert.ok(!shortcut("k", "textarea")))',
      '+test("K alone is ignored", () => assert.ok(!shortcut("k", "body", false)))',
    ],
  ];
  patches.forEach((lines, index) => {
    const block = select("#patch-" + index);
    let oldLine = 0,
      newLine = 0;
    for (const line of lines) {
      const row = document.createElement("div");
      const mark = line[0];
      const num = document.createElement("span");
      if (mark !== "+") oldLine++;
      if (mark !== "-") newLine++;
      num.textContent = mark === "-" ? oldLine : newLine;
      row.className = mark === "-" ? "removed" : mark === "+" ? "added" : "";
      row.append(num);
      for (const token of line
        .slice(1)
        .split(
          /("[^"]*"|\b(?:import|from|export|function|const|let|if|return|instanceof|new|class)\b)/g,
        )) {
        if (!token) continue;
        if (
          token.startsWith('"') ||
          /^(import|from|export|function|const|let|if|return|instanceof|new|class)$/.test(token)
        ) {
          const color = document.createElement(token.startsWith('"') ? "u" : "b");
          color.textContent = token;
          row.append(color);
        } else row.append(token);
      }
      block.append(row);
    }
  });

  const reply = select(".ws-reply");
  const sentence = reply.textContent;
  const activity = select(".ws-activity");
  const conversation = [
    [2.3, activity],
    [3.4, activity.lastElementChild],
    [4.3, select(".ws-summary")],
    [5.1, select(".ws-tests")],
    [5.1, select(".ws-snippet")],
  ];
  function showConversation(elapsed) {
    const length = Math.min(sentence.length, 8 + Math.floor(elapsed * 8));
    const text = sentence.slice(0, length);
    if (reply.textContent !== text) reply.textContent = text;
    reply.toggleAttribute("data-typing", length < sentence.length);
    for (const [start, element] of conversation) {
      if (element.hidden !== elapsed < start) element.hidden = elapsed < start;
    }
  }

  const command = "node --test";
  const results = [
    "✔ Command + K opens the palette (0.580125ms)",
    "✔ Other shortcuts stay available (0.077125ms)",
    "✔ Typing in an input stays local (0.101208ms)",
    "✔ Text areas keep focus (0.065345ms)",
    "✔ K alone is ignored (0.066041ms)",
    "ℹ tests 5",
    "ℹ suites 0",
    "ℹ pass 5",
    "ℹ fail 0",
    "ℹ cancelled 0",
    "ℹ skipped 0",
    "ℹ todo 0",
    "ℹ duration_ms 99.830917",
  ];
  const prompt = select(".ws-terminal code");
  const output = select(".ws-terminal pre");
  const testPrompt = output.nextElementSibling;
  const replay = select(".ws-terminal button");
  function typeCommand(time) {
    const length = Math.max(0, Math.min(command.length, Math.floor((time - 0.94) * 10)));
    const count = Math.max(0, Math.min(results.length, Math.floor((time - 2.34) * 32)));
    const text = command.slice(0, length);
    if (prompt.textContent !== text) prompt.textContent = text;
    if (output.childElementCount > count) output.replaceChildren();
    for (let i = output.childElementCount; i < count; i++) {
      const row = document.createElement(i < 5 ? "div" : "span");
      row.textContent = results[i];
      row.style.display = "block";
      output.append(row);
    }
    prompt.nextElementSibling.hidden = count > 0;
    testPrompt.hidden = replay.hidden = count < results.length;
  }

  const action = (name) => select('[data-action="' + name + '"]');
  const main = select(".ws-diff");
  const resourceLabel = select(".status span");
  const sampleUsage = {
    none: resourceLabel.textContent,
    files: "2.8% · 288.1 MiB",
    changes: "4.7% · 291.5 MiB",
    diff: "5.1% · 294.6 MiB",
    terminal: "8.6% · 308.2 MiB",
  };
  function show(view, tool, focus) {
    bench.dataset.view = view;
    bench.dataset.tool = tool;
    bench.dataset.focus = focus;
    resourceLabel.textContent = sampleUsage[view === "diff" ? view : tool];
    if (view === "diff") action("diff").hidden = false;
    main.hidden = view !== "diff";
    select(".ws-chat").hidden = !main.hidden;
    for (const name of ["files", "changes", "terminal"]) select(".ws-" + name).hidden = name !== tool;
    for (const tab of player.querySelectorAll(".ws-head button")) {
      const name = tab.dataset.action;
      tab.setAttribute("aria-pressed", String(name === view || name === tool));
    }
    const chapter =
      tool === "terminal" ? 2 : view === "diff" || (tool === "changes" && focus === "tool") ? 1 : 0;
    chapters.forEach((item, i) => {
      if (i === chapter) item.setAttribute("aria-current", "step");
      else item.removeAttribute("aria-current");
    });
  }
  function disclose(button, open) {
    button.setAttribute("aria-expanded", String(open));
    document.getElementById(button.getAttribute("aria-controls")).hidden = !open;
  }
  function review(file = 0) {
    show("diff", "changes", "main");
    const target = select('[aria-controls="patch-' + file + '"]');
    for (const button of main.querySelectorAll("button")) disclose(button, button === target);
    main.scrollTop = 0;
    if (file) main.scrollTop = target.getBoundingClientRect().top - main.getBoundingClientRect().top;
  }

  // The cursor follows live control geometry, including when the panes stack.
  const conversationDoneAt = 5.5;
  const changesAt = 8.6;
  const diffAt = changesAt + 1.8;
  const terminalAt = diffAt + 5;
  const testsDoneAt = terminalAt + 3.1;
  const duration = terminalAt + 6;
  const steps = [
    [
      0,
      () => {
        action("diff").hidden = true;
        show("chat", "none", "main");
        select(".ws-transcript").scrollTop = 0;
      },
    ],
    [changesAt, () => show("chat", "changes", "tool"), action("changes")],
    [diffAt, () => review(), select('.ws-changes [data-file="0"]')],
    [diffAt + 3.6, () => show("chat", "changes", "main"), action("chat")],
    [terminalAt, () => show("chat", "terminal", "tool"), action("terminal")],
  ];
  let time = 0,
    step = -1,
    frame,
    last,
    visible = false,
    enabled = !reduced.matches,
    runOnce = false;
  const ease = (v) => v * v * (3 - 2 * v);
  function moveCursor() {
    const bounds = bench.getBoundingClientRect();
    const center = (node) => {
      const box = node.getBoundingClientRect();
      return [box.x - bounds.x + box.width * 0.55, box.y - bounds.y + box.height * 0.54];
    };
    const rest = [bounds.width * 0.52, bounds.height * 0.66];
    const target = steps[step + 1];
    const origin = steps[step][2];
    const since = time - steps[step][0];
    const start = origin && origin.offsetWidth ? center(origin) : rest;
    const end = target ? center(target[2]) : rest;
    const wait = target ? target[0] - time : duration - time;
    const mid =
      step === 3
        ? center(action("chat"))
        : step === 4
          ? [bounds.width * 0.87, bounds.height * 0.68]
          : rest;
    const a = ease(Math.min(1, Math.max(0, (since - 0.2) / 0.78)));
    const b = ease(Math.min(1, Math.max(0, 1 - (wait - 0.15) / 0.85)));
    const [x, y] = mid.map((v, i) => (start[i] * (1 - a) + v * a) * (1 - b) + end[i] * b);
    // The hero transition scales the window while DOMRect stays in screen pixels.
    const scale = bounds.width / bench.offsetWidth;
    pointer.style.transform = "translate(" + (x / scale - 3) + "px," + (y / scale - 3) + "px)";
    pointer.classList.toggle("hit", !!origin && since < 0.46);
  }
  function render() {
    const index = steps.findLastIndex(([start]) => time >= start);
    if (index !== step) {
      step = index;
      steps[index][1]();
      if (step !== 0) showConversation(changesAt);
    }
    if (step === 0) showConversation(time);
    if (step === 4) typeCommand(time - terminalAt);
    pointer.hidden = !enabled || reduced.matches || runOnce || time < changesAt - 1.2;
    if (!pointer.hidden) moveCursor();
  }
  function tick(now) {
    if (last !== undefined) time += Math.min(now - last, 100) / 1000;
    last = now;
    if (runOnce && time >= testsDoneAt) {
      enabled = runOnce = false;
      sync();
      return;
    }
    time %= duration;
    render();
    frame = requestAnimationFrame(tick);
  }
  function sync() {
    cancelAnimationFrame(frame);
    last = undefined;
    controls.classList.toggle("playing", enabled);
    play.setAttribute("aria-label", enabled ? "暂停演示" : "播放演示");
    if (!enabled || reduced.matches || runOnce) pointer.hidden = true;
    if ((visible || runOnce) && enabled && !document.hidden) frame = requestAnimationFrame(tick);
  }
  function jump(seconds) {
    time = seconds;
    step = -1;
    render();
    sync();
  }
  play.onclick = () => {
    enabled = !enabled;
    sync();
  };
  chapters.forEach(
    (button, i) =>
      (button.onclick = () => {
        runOnce = false;
        jump(enabled ? [0, changesAt, terminalAt][i] : [conversationDoneAt, diffAt, testsDoneAt][i]);
      }),
  );

  // Manual inspection pauses the tour. Resume from the matching chapter.
  bench.addEventListener("click", (event) => {
    const button = event.target.closest("button");
    if (!button) {
      if (enabled) {
        enabled = false;
        sync();
      }
      return;
    }
    enabled = runOnce = false;
    sync();
    if (button.hasAttribute("aria-controls")) {
      disclose(button, button.getAttribute("aria-expanded") !== "true");
      return;
    }
    if (button.hasAttribute("data-file")) {
      time = diffAt;
      step = 2;
      review(Number(button.dataset.file));
      return;
    }
    switch (button.dataset.action) {
      case "chat":
        jump(conversationDoneAt);
        break;
      case "diff":
        jump(diffAt);
        break;
      case "changes":
        jump(changesAt);
        break;
      case "files":
        jump(conversationDoneAt);
        show("chat", "files", "tool");
        break;
      case "terminal":
      case "run":
        enabled = runOnce = !reduced.matches;
        jump(enabled ? terminalAt + 0.74 : testsDoneAt);
        break;
    }
  });
  function updateSize() {
    const large = document.fullscreenElement === player || player.classList.contains("enlarged");
    expand.setAttribute("aria-label", large ? "退出全屏" : "全屏观看");
    expand.setAttribute("aria-pressed", String(large));
  }
  expand.onclick = async () => {
    if (document.fullscreenElement === player) await document.exitFullscreen();
    else if (document.fullscreenEnabled && !player.classList.contains("enlarged")) {
      try {
        await player.requestFullscreen();
      } catch {
        player.classList.add("enlarged");
      }
    } else player.classList.toggle("enlarged");
    updateSize();
  };
  document.addEventListener("fullscreenchange", updateSize);
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && player.classList.contains("enlarged")) {
      player.classList.remove("enlarged");
      updateSize();
    }
  });
  reduced.addEventListener("change", () => {
    runOnce = false;
    enabled = !reduced.matches;
    if (reduced.matches && step === 0) jump(conversationDoneAt);
    else sync();
  });
  document.addEventListener("visibilitychange", sync);
  new IntersectionObserver(
    ([entry]) => {
      // Wait until the conversation is readable, including on short viewports.
      const viewport = entry.rootBounds?.height ?? innerHeight;
      const threshold = visible ? 0.25 : 0.7;
      visible =
        entry.intersectionRect.height >= Math.min(entry.boundingClientRect.height, viewport) * threshold;
      if (!entry.isIntersecting && enabled && !runOnce) jump(0);
      else sync();
    },
    { threshold: [0, 0.25, 0.4, 0.5, 0.6, 0.7, 0.8, 1] },
  ).observe(bench);
  controls.hidden = false;
  jump(enabled ? 0 : conversationDoneAt);
})();
