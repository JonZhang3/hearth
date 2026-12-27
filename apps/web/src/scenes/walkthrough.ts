import { reducedMotion } from "../lib/motion";

export type WalkthroughState = {
  /** The part of the tour that is shown: the request, the report, or its revision. */
  chapter: number;
  tool: "none" | "files" | "report";
  /** Which of the two panes a narrow screen shows. */
  focus: "main" | "tool";
  /** The report has a tab once it was opened. */
  reportTab: boolean;
  /** How much of the first reply is typed, and how many of the parts below it are shown. */
  typed: number;
  conversation: number;
  /** How much of the follow-up is typed in the composer. */
  draft: number;
  playing: boolean;
};

export const initialState: WalkthroughState = {
  chapter: 0,
  tool: "none",
  focus: "main",
  reportTab: false,
  typed: 8,
  conversation: 0,
  draft: 0,
  playing: true,
};

export type Walkthrough = {
  togglePlay(): void;
  pause(): void;
  /** Starts a chapter, or shows its result while the tour is paused. */
  chapter(index: number): void;
  /** Shows a tab by its data-action. */
  show(action: string): void;
};

// The timeline, in seconds.
const conversationDoneAt = 5;
const reportAt = 8;
const followUpAt = reportAt + 5;
const revisedAt = followUpAt + 6.4;
const duration = revisedAt + 6;
/**
 * When each part of the chat appears: the files read, the report created and the summary,
 * then the follow-up as sent, its reply, the file changed and the closing words.
 */
const conversationTimes = [
  2.3,
  3.4,
  4.3,
  followUpAt + 2.8,
  followUpAt + 3.6,
  followUpAt + 4.7,
  followUpAt + 5.5,
];

const clamp = (value: number, max: number) => Math.max(0, Math.min(max, Math.floor(value)));
const ease = (value: number) => value * value * (3 - 2 * value);

/**
 * startWalkthrough plays the tour of the demo window while the window is in view.
 * It owns the clock and the pointer, and reports everything else as state.
 */
export function startWalkthrough(
  bench: HTMLElement,
  pointer: HTMLElement,
  texts: { reply: string; followUp: string },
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
  /** Where the pointer clicked to get to this step. */
  let clicked: number[] | undefined;

  function update(changes: Partial<WalkthroughState>) {
    const keys = Object.keys(changes) as (keyof WalkthroughState)[];
    if (keys.every((key) => state[key] === changes[key])) return;
    state = { ...state, ...changes };
    onChange(state);
  }

  const find = (selector: string) => bench.querySelector<HTMLElement>(selector)!;
  /** Each step of the tour, with the control that the pointer clicks to get there. */
  const steps: { start: number; enter(): void; control?(): HTMLElement }[] = [
    {
      start: 0,
      enter: () => update({ tool: "none", focus: "main", reportTab: false }),
    },
    {
      start: reportAt,
      enter: () => update({ tool: "report", focus: "tool", reportTab: true }),
      control: () => find(".ws-summary button"),
    },
    {
      start: followUpAt,
      enter: () => update({ tool: "report", focus: "main", reportTab: true }),
      // A narrow screen shows the report alone, so there the way leads over the chat's tab.
      control: () => (find(".ws-entry").offsetWidth ? find(".ws-entry") : find('[data-action="chat"]')),
    },
    {
      start: revisedAt,
      enter: () => update({ tool: "report", focus: "tool", reportTab: true }),
    },
  ];

  /** The middle of a control in the window, or nothing while it is hidden. */
  function center(node?: HTMLElement) {
    if (!node?.offsetWidth) return;
    const bounds = bench.getBoundingClientRect();
    const box = node.getBoundingClientRect();
    return [box.x - bounds.x + box.width * 0.55, box.y - bounds.y + box.height * 0.54];
  }

  /** The pointer follows the controls where they are now, including when the panes stack. */
  function movePointer() {
    const bounds = bench.getBoundingClientRect();
    // On the way it rests out of the way of what the step shows.
    const rest = [bounds.width * (step ? 0.95 : 0.52), bounds.height * (step ? 0.76 : 0.66)];
    const next = steps[step + 1];
    const since = time - steps[step].start;
    const start = clicked ?? rest;
    const end = center(next?.control?.()) ?? rest;
    const wait = (next ? next.start : duration) - time;
    const a = ease(Math.min(1, Math.max(0, (since - 0.2) / 0.78)));
    const b = ease(Math.min(1, Math.max(0, 1 - (wait - 0.15) / 0.85)));
    const [x, y] = rest.map((v, i) => (start[i] * (1 - a) + v * a) * (1 - b) + end[i] * b);
    // The window is scaled while it scrolls in, but its rectangle is in screen pixels.
    const scale = bounds.width / bench.offsetWidth;
    pointer.style.transform = `translate(${x / scale - 3}px, ${y / scale - 3}px)`;
    pointer.classList.toggle("hit", !!clicked && since < 0.46);
  }

  function render() {
    const index = steps.findLastIndex(({ start }) => time >= start);
    if (index !== step) {
      step = index;
      // Entering the step can hide the control, so its place is read before.
      clicked = center(steps[index].control?.());
      steps[index].enter();
    }
    const { reply, followUp } = texts;
    update({
      chapter: Math.min(step, 2),
      // Every language takes the same time to type, and a part is there from the start.
      typed: clamp(reply.length * (0.35 + time * 0.35), reply.length),
      conversation: conversationTimes.filter((start) => time >= start).length,
      draft: clamp((followUp.length * (time - followUpAt - 0.7)) / 1.6, followUp.length),
    });
    pointer.hidden = !enabled || reduced.matches || time < reportAt - 1.2;
    if (!pointer.hidden) movePointer();
  }

  function tick(now: number) {
    if (last !== undefined) time += Math.min(now - last, 100) / 1000;
    last = now;
    time %= duration;
    render();
    frame = requestAnimationFrame(tick);
  }

  function sync() {
    cancelAnimationFrame(frame);
    last = undefined;
    update({ playing: enabled });
    if (!enabled || reduced.matches) pointer.hidden = true;
    if (visible && enabled && !document.hidden) frame = requestAnimationFrame(tick);
  }

  function jump(seconds: number) {
    time = seconds;
    step = -1;
    render();
    sync();
  }

  function pause() {
    enabled = false;
    sync();
  }

  const observer = new IntersectionObserver(
    ([entry]) => {
      // Wait until the conversation is readable, including in low windows.
      const viewport = entry.rootBounds?.height ?? innerHeight;
      const threshold = visible ? 0.25 : 0.7;
      visible =
        entry.intersectionRect.height >= Math.min(entry.boundingClientRect.height, viewport) * threshold;
      if (!entry.isIntersecting && enabled) jump(0);
      else sync();
    },
    { threshold: [0, 0.25, 0.4, 0.5, 0.6, 0.7, 0.8, 1] },
  );
  observer.observe(bench);
  document.addEventListener("visibilitychange", sync, { signal });
  reduced.addEventListener(
    "change",
    () => {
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
      jump((enabled ? [0, reportAt, followUpAt] : [conversationDoneAt, reportAt, revisedAt])[index]);
    },
    show(name) {
      pause();
      // The files and the report are there once the first request is done.
      if (step === 0) jump(name === "report" ? reportAt : conversationDoneAt);
      if (name === "chat") update({ focus: "main" });
      if (name === "files") update({ tool: "files", focus: "tool" });
      if (name === "report") update({ tool: "report", focus: "tool" });
    },
  };
}
