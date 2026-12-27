import { reducedMotion } from "../lib/motion";
import { testCommand, testResults } from "../lib/sample-project";

export type WalkthroughState = {
  view: "chat" | "diff";
  tool: "none" | "files" | "changes" | "terminal";
  /** Which of the two panes a narrow screen shows. */
  focus: "main" | "tool";
  /** The diff has a tab once it was opened. */
  diffTab: boolean;
  /** The files whose changes are unfolded. */
  open: [boolean, boolean];
  /** A new object each time a file is opened from the list of changes. */
  review?: { file: number };
  /** How much of the reply is typed, and how many of the parts below it are shown. */
  typed: number;
  conversation: number;
  /** How much of the test command is typed, and how many lines it has printed. */
  command: number;
  results: number;
  playing: boolean;
};

export const initialState: WalkthroughState = {
  view: "chat",
  tool: "none",
  focus: "main",
  diffTab: false,
  open: [true, false],
  typed: 8,
  conversation: 0,
  command: 0,
  results: 0,
  playing: true,
};

export type Walkthrough = {
  togglePlay(): void;
  pause(): void;
  /** Starts a chapter, or shows its result while the tour is paused. */
  chapter(index: number): void;
  /** Shows a tab by its data-action, or runs the tests. */
  show(action: string): void;
  review(file: number): void;
  toggleFile(file: number): void;
};

// The timeline, in seconds.
const conversationTimes = [2.3, 3.4, 4.3, 5.1];
const conversationDoneAt = 5.5;
const changesAt = 8.6;
const diffAt = changesAt + 1.8;
const backToChatAt = diffAt + 3.6;
const terminalAt = diffAt + 5;
const testsDoneAt = terminalAt + 3.1;
const duration = terminalAt + 6;

const clamp = (value: number, max: number) => Math.max(0, Math.min(max, Math.floor(value)));
const ease = (value: number) => value * value * (3 - 2 * value);

/**
 * startWalkthrough plays the tour of the demo window while the window is in view.
 * It owns the clock and the pointer, and reports everything else as state.
 */
export function startWalkthrough(
  bench: HTMLElement,
  pointer: HTMLElement,
  reply: string,
  onChange: (state: WalkthroughState) => void,
  signal: AbortSignal,
): Walkthrough {
  const reduced = matchMedia(reducedMotion);
  let state = initialState;
  let time = 0;
  let step = -1;
  let frame = 0;
  let last: number | undefined;
  let visible = false;
  let enabled = !reduced.matches;
  // The tests started by hand run to their end, then the tour stays paused.
  let runOnce = false;

  function update(changes: Partial<WalkthroughState>) {
    const keys = Object.keys(changes) as (keyof WalkthroughState)[];
    if (keys.every((key) => state[key] === changes[key])) return;
    state = { ...state, ...changes };
    onChange(state);
  }

  const find = (selector: string) => bench.querySelector<HTMLElement>(selector)!;
  const action = (name: string) => find(`[data-action="${name}"]`);
  function review(file: number) {
    update({
      view: "diff",
      tool: "changes",
      focus: "main",
      diffTab: true,
      open: [file === 0, file === 1],
      review: { file },
    });
  }

  /** Each step of the tour, with the control that the pointer clicks to get there. */
  const steps: { start: number; enter(): void; control?: HTMLElement }[] = [
    {
      start: 0,
      enter() {
        update({ view: "chat", tool: "none", focus: "main", diffTab: false });
        find(".ws-transcript").scrollTop = 0;
      },
    },
    {
      start: changesAt,
      enter: () => update({ view: "chat", tool: "changes", focus: "tool" }),
      control: action("changes"),
    },
    { start: diffAt, enter: () => review(0), control: find('.ws-changes [data-file="0"]') },
    {
      start: backToChatAt,
      enter: () => update({ view: "chat", tool: "changes", focus: "main" }),
      control: action("chat"),
    },
    {
      start: terminalAt,
      enter: () => update({ view: "chat", tool: "terminal", focus: "tool" }),
      control: action("terminal"),
    },
  ];

  /** The pointer follows the controls where they are now, including when the panes stack. */
  function movePointer() {
    const bounds = bench.getBoundingClientRect();
    const center = (node: HTMLElement) => {
      const box = node.getBoundingClientRect();
      return [box.x - bounds.x + box.width * 0.55, box.y - bounds.y + box.height * 0.54];
    };
    const rest = [bounds.width * 0.52, bounds.height * 0.66];
    const { start: startedAt, control } = steps[step];
    const next = steps[step + 1];
    const since = time - startedAt;
    const start = control?.offsetWidth ? center(control) : rest;
    const end = next ? center(next.control!) : rest;
    const wait = (next ? next.start : duration) - time;
    // On the way it rests out of the way of what the step shows.
    let middle = rest;
    if (step === 3) middle = center(action("chat"));
    if (step === 4) middle = [bounds.width * 0.87, bounds.height * 0.68];
    const a = ease(Math.min(1, Math.max(0, (since - 0.2) / 0.78)));
    const b = ease(Math.min(1, Math.max(0, 1 - (wait - 0.15) / 0.85)));
    const [x, y] = middle.map((v, i) => (start[i] * (1 - a) + v * a) * (1 - b) + end[i] * b);
    // The window is scaled while it scrolls in, but its rectangle is in screen pixels.
    const scale = bounds.width / bench.offsetWidth;
    pointer.style.transform = `translate(${x / scale - 3}px, ${y / scale - 3}px)`;
    pointer.classList.toggle("hit", !!control && since < 0.46);
  }

  function render() {
    const index = steps.findLastIndex(({ start }) => time >= start);
    if (index !== step) {
      step = index;
      steps[index].enter();
    }
    // Every later step finds the conversation complete.
    const talked = step === 0 ? time : changesAt;
    update({
      // Every language takes the same time to type, and a part is there from the start.
      typed: Math.min(reply.length, Math.floor(reply.length * (0.35 + talked * 0.35))),
      conversation: conversationTimes.filter((start) => talked >= start).length,
    });
    if (step === 4) {
      const running = time - terminalAt;
      update({
        command: clamp((running - 0.94) * 10, testCommand.length),
        results: clamp((running - 2.34) * 32, testResults.length),
      });
    }
    pointer.hidden = !enabled || reduced.matches || runOnce || time < changesAt - 1.2;
    if (!pointer.hidden) movePointer();
  }

  function tick(now: number) {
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
    update({ playing: enabled });
    if (!enabled || reduced.matches || runOnce) pointer.hidden = true;
    if ((visible || runOnce) && enabled && !document.hidden) frame = requestAnimationFrame(tick);
  }

  function jump(seconds: number) {
    time = seconds;
    step = -1;
    render();
    sync();
  }

  function pause() {
    enabled = runOnce = false;
    sync();
  }

  const observer = new IntersectionObserver(
    ([entry]) => {
      // Wait until the conversation is readable, including in low windows.
      const viewport = entry.rootBounds?.height ?? innerHeight;
      const threshold = visible ? 0.25 : 0.7;
      visible =
        entry.intersectionRect.height >= Math.min(entry.boundingClientRect.height, viewport) * threshold;
      if (!entry.isIntersecting && enabled && !runOnce) jump(0);
      else sync();
    },
    { threshold: [0, 0.25, 0.4, 0.5, 0.6, 0.7, 0.8, 1] },
  );
  observer.observe(bench);
  document.addEventListener("visibilitychange", sync, { signal });
  reduced.addEventListener(
    "change",
    () => {
      runOnce = false;
      enabled = !reduced.matches;
      if (reduced.matches && step === 0) jump(conversationDoneAt);
      else sync();
    },
    { signal },
  );
  signal.addEventListener("abort", () => {
    observer.disconnect();
    cancelAnimationFrame(frame);
  });
  jump(enabled ? 0 : conversationDoneAt);

  return {
    togglePlay() {
      enabled = !enabled;
      sync();
    },
    pause,
    chapter(index) {
      runOnce = false;
      jump((enabled ? [0, changesAt, terminalAt] : [conversationDoneAt, diffAt, testsDoneAt])[index]);
    },
    show(name) {
      pause();
      if (name === "chat") jump(conversationDoneAt);
      if (name === "diff") jump(diffAt);
      if (name === "changes") jump(changesAt);
      if (name === "files") {
        jump(conversationDoneAt);
        update({ tool: "files", focus: "tool" });
      }
      if (name === "terminal" || name === "run") {
        enabled = runOnce = !reduced.matches;
        jump(enabled ? terminalAt + 0.74 : testsDoneAt);
      }
    },
    review(file) {
      pause();
      time = diffAt;
      step = 2;
      review(file);
    },
    toggleFile(file) {
      pause();
      update({ open: file ? [state.open[0], !state.open[1]] : [!state.open[0], state.open[1]] });
    },
  };
}
