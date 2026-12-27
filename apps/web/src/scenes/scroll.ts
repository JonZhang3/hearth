import { narrowScreen, reducedMotion } from "../lib/motion";

const clamp = (value: number) => Math.min(1, Math.max(0, value));
const ease = (value: number) => value * value * (3 - 2 * value);

/**
 * startScrollMotion ties the artwork to the scroll position and brings the cards in.
 * It only moves artwork: the scroll bar, trackpad and nested scrollers stay native.
 */
export function startScrollMotion(signal: AbortSignal) {
  const reduced = matchMedia(reducedMotion);
  const narrow = matchMedia(narrowScreen);
  const find = (selector: string) => document.querySelector<HTMLElement>(selector)!;
  const hero = find(".hero");
  const workspace = find("#workspace");
  const branches = find(".parallel-art");

  let frame = 0;
  let lastY = scrollY;
  function paint() {
    frame = 0;
    const desktop = !reduced.matches && !narrow.matches;
    // The artwork trails the page a little, then settles.
    const distance = scrollY - lastY;
    const settled = Math.abs(distance) < 0.5;
    lastY += settled ? distance : distance * 0.19;
    const y = Math.max(0, lastY);

    // The hero recedes while the window below grows to its full size.
    const depth = desktop ? 90 * clamp(y / 650) : 0;
    const lead = workspace.getBoundingClientRect().top + scrollY;
    const zoom = desktop ? 0.855 + 0.145 * ease(clamp(y / Math.max(1, lead - 120))) : 1;
    hero.style.setProperty("--depth", `${depth.toFixed(2)}px`);
    workspace.style.setProperty("--zoom", zoom.toFixed(4));

    const top = branches.getBoundingClientRect().top + scrollY - y;
    const progress = reduced.matches
      ? 1
      : clamp((innerHeight - top) / Math.min(innerHeight * 0.8, branches.offsetHeight * 0.94));
    branches.style.setProperty("--draw", String(ease(clamp((progress - 0.12) * 1.85))));
    branches.style.setProperty("--nodes", String(ease(clamp((progress - 0.42) * 2.6))));
    if (!settled) schedule();
  }
  function schedule() {
    frame ||= requestAnimationFrame(paint);
  }

  // Each entrance plays once.
  const entrances = new IntersectionObserver(
    (entries) => {
      for (const { isIntersecting, target } of entries) {
        if (!isIntersecting) continue;
        entrances.unobserve(target);
        if (reduced.matches) continue;
        const nodes = target.matches(".agents") ? [...target.children] : [target];
        nodes.forEach((node, index) =>
          node.animate([{ opacity: 0, translate: "0 24px" }, {}], {
            duration: 580,
            delay: index * 85,
            easing: "cubic-bezier(.19,.72,.22,1)",
            fill: "backwards",
          }),
        );
      }
    },
    { threshold: 0.15 },
  );
  for (const node of document.querySelectorAll(".agents, .cards article, .browser-demo"))
    entrances.observe(node);

  const size = new ResizeObserver(schedule);
  size.observe(document.body);
  addEventListener("scroll", schedule, { passive: true, signal });
  addEventListener("resize", schedule, { signal });
  reduced.addEventListener("change", schedule, { signal });
  signal.addEventListener("abort", () => {
    entrances.disconnect();
    size.disconnect();
    cancelAnimationFrame(frame);
  });
  paint();
}
