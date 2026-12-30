import { reducedMotion } from "../lib/motion";
import {
  type ActionPose,
  hearthlingPoses,
  hearthlingStance,
  logoFlames,
  restingOutline,
} from "./hearthling-poses";

/** Where the feet stand, in the window. */
type Point = { x: number; y: number };
type Seat = Point & {
  /** The pose for this place. */
  name: string;
  /** Tells apart the places that share a pose. */
  id: string | Element;
  /** The height. */
  h: number;
  /** For a glide, the place it leads to. */
  via?: string;
  /** How far the companion slid down the side of the demo window, from 0 to 1. */
  slide?: number;
};
type Pose = Seat & {
  angle: number;
  sy: number;
  alpha: number;
  air: number;
  press: number;
  grip?: number;
  stride?: number;
  /** How far the companion has turned into the logo, from 0 to 1. */
  meld?: number;
};

/**
 * startHearthling moves the companion through the page. The sections provide the
 * ground: it measures them at every frame, so a section it should visit needs a
 * place in destination().
 */
export function startHearthling(signal: AbortSignal) {
  const $ = <T extends Element = HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
  const header = $("header");
  const layer = $("#hearthling");
  const art = Object.fromEntries([...layer.querySelectorAll<SVGElement>("[id]")].map((el) => [el.id, el]));
  const reduced = matchMedia(reducedMotion);
  const stage = $(".stage");
  const cap = $("#cap");
  const contact = $("#contact");
  const still = $<SVGElement>(".still-pet");
  const homeArt = stage.querySelector(".art")!;
  const shellElement = $(".shell");
  const workflowSheet = $(".flow-sheet");
  const routeButton = $(".route");
  const reviewStep = $(".review");
  const questions = $("#faq");
  const player = $(".demo-player");
  const bench = $(".workbench");
  const agents = $(".agents");
  const fork = [$(".branches .trace"), $(".branches .flow")];
  const nodes = [$(".node-left"), $(".node-right")];
  const originalFork = fork[0].getAttribute("d")!;
  const branches = $(".branches .art");
  const flow = $(".workflow-demo");
  const remote = $("#remote");
  const cable = $<SVGPathElement>(".cable");
  const hardware = $(".hardware .art");
  const handoff = $(".handoff");
  const browser = $(".browser-window");
  const hearthmates = $("#hearthmates .chat-window");
  const plugins = $("#plugins .chat-window");
  const tools = [...document.querySelectorAll<HTMLElement>("#tools .sample")];
  const faq = $(".pondering");
  const logo = $("#download img");
  const steps = ["compose", "run", "annotate", "review"];
  // Scale from the feet so the landing points stay on their surfaces.
  const tourScale = 1.2;
  const branchHeight = 77 * tourScale;
  const keyHeight = 660 * 0.45; // Match the reduced-motion figure on the key.
  /** Where the flames of the logo end, as a share of the height of its picture. */
  const logoFoot = (769 + 40) / 844.5;
  /** When the companion has arrived at the logo: the wave, the change into the logo, and the end, in ms. */
  const farewell = { wave: 1000, meld: 1050, melded: 1800, end: 1960 };
  const clamp = (n: number) => Math.max(0, Math.min(1, n));
  const mix = (a: number, b: number, t: number) => a + (b - a) * t;
  const smooth = (t: number) => clamp(t) ** 2 * (3 - 2 * clamp(t));
  const lift = (t: number) => 4 * clamp(t) * (1 - clamp(t));
  const rect = (el: Element) => el.getBoundingClientRect();
  const move = (el: Element, value: string) => el.setAttribute("transform", value);
  const show = (el: SVGElement, value: unknown) => {
    const display = value ? "" : "none";
    if (el.style.display !== display) el.style.display = display;
  };
  const anchors = (el: Element, x: number, y: number) => {
    const b = rect(el);
    return { x: b.left + b.width * x, y: b.top + b.height * y };
  };
  let eyeX = -16,
    eyeY = -5;
  let homeScale = 0;
  let aimX = -16,
    aimY = -5,
    jump = -5000,
    switched = -5000,
    question = -5000,
    tool = 0;
  let previous: Seat | undefined;
  let from: (Pose & { scroll: number }) | undefined;
  let position: Pose | undefined;
  // The figure in the page's HTML rests. Motion starts from the same pose.
  const born = performance.now();
  let started = 0,
    duration = 0,
    lastFrame = 0,
    lastScroll = 0,
    frame = 0;
  let stamped = false,
    stampTime = -5000;
  const seat = (
    name: string,
    point: Point & { via?: string },
    h: number,
    id: string | Element = name,
  ): Seat => ({
    name,
    id,
    ...point,
    h,
  });

  /** Where the page becomes visible. On its key, the companion may reach behind the header. */
  const ceiling = (name: string) => (name === "home" ? 0 : rect(header).bottom);

  // Measure live targets, including sticky positioning and the workbench zoom.
  function destination(now: number): Seat {
    const w = innerWidth,
      vh = innerHeight,
      compact = w <= 760;
    const size = tourScale * Math.min(74, Math.max(46, w * 0.057));
    const line = vh * 0.58;
    const end = rect(logo);
    const bottom = document.documentElement.scrollHeight - vh - scrollY;
    // The logo's place stays empty until the companion fills it, so it sets off early.
    if (end.bottom < vh * (previous?.name === "farewell" ? 0.9 : 0.82) || bottom < 75) {
      return seat("farewell", anchors(logo, 0.5, logoFoot), end.height * tourScale);
    }
    const faqTop = rect(questions).top;
    if (faqTop < line) {
      const b = rect(faq);
      return seat("think", anchors(faq, (294.6 - 120) / 365, 320.7 / 470), (b.width * keyHeight) / 365);
    }
    if (faqTop < vh * 0.76) return seat("rest", anchors(questions, 0.68, 0), size * 0.87);
    if (rect(tools[0]).top < vh * 0.68) {
      // Let the user guide the companion to an active tool, including the stacked phone layout.
      const active = rect(tools[tool]);
      if (
        active.bottom < vh * 0.25 ||
        (active.top > vh * 0.82 && (active.top > vh || performance.now() - switched > 1600))
      ) {
        tool = tools.reduce((best, el, i) => {
          const distance = (node: Element) => Math.abs(rect(node).top - vh * 0.39);
          return distance(el) < distance(tools[best]) ? i : best;
        }, 0);
      }
      const box = rect(tools[tool]);

      const h = Math.min(size, box.height * 0.27 * tourScale);
      return seat(
        "hide",
        { x: mix(box.left, box.right, tool === 1 ? 0.24 : 0.74), y: box.top + 1 },
        h,
        "hide" + tool,
      );
    }
    const service = rect(plugins);
    if (service.top < vh * 0.62)
      return seat("browse", { x: mix(service.left, service.right, 0.16), y: service.top + 1 }, size, plugins);
    const page = rect(browser);
    if (page.top < vh * 0.62)
      return seat("browse", { x: mix(page.left, page.right, 0.2), y: page.top + 1 }, size);
    const demo = rect(flow);
    if (!remote.inert && demo.top < line) {
      // Keep the connection and the companion on one clock while this step is active.
      const machine = rect(hardware);
      const elapsed = now - started - duration;
      const cableVisible = machine.top + machine.height * 0.7 < vh;
      const online =
        cableVisible &&
        (previous?.name === "server" ? elapsed < 1950 : previous?.name === "mac" && elapsed >= 1450);
      const h = machine.width * 0.136 * tourScale;
      return seat(
        online ? "server" : "mac",
        online ? anchors(hardware, 450 / 580, 81 / 390) : anchors(hardware, 83 / 580, 71 / 390),
        h,
      );
    }
    if (demo.top < vh * 0.52) {
      const name = steps[Number(flow.dataset.step)];
      const h = tourScale * Math.min(78, demo.width * 0.137);
      const sheet = rect(workflowSheet);
      if (name === "annotate") {
        const button = rect(routeButton);
        return seat(name, { x: button.left - h * 0.72, y: button.bottom - 1 }, h);
      }
      const point = { x: sheet.right - h * 0.68, y: sheet.top + 1 };

      if (name === "review") point.x = sheet.left + sheet.width * 0.72;
      return seat(name, point, h);
    }
    if (rect(branches).top < (compact ? vh * 0.77 : vh * 0.68))
      return seat("pull", anchors(branches, 0.5, 108 / 390), (rect(branches).width * branchHeight) / 500);
    const helpers = rect(hearthmates);
    if (helpers.top < vh * 0.62)
      return seat(
        "browse",
        { x: mix(helpers.left, helpers.right, 0.12), y: helpers.top + 1 },
        size,
        hearthmates,
      );
    const card = rect(handoff);
    if (card.top < vh * 0.42)
      return seat("hide", { x: mix(card.left, card.right, 0.8), y: card.top + 1 }, size, "hide-handoff");
    if (rect(agents).top < vh * 0.74) {
      const pad = agents.querySelector('[aria-pressed="true"] .keycap')!;
      const h = Math.min(size * 0.92, rect(pad).width * 0.56 * tourScale);
      return seat("keys", anchors(pad, 0.55, 0.06), h, pad);
    }
    const shell = rect(shellElement);
    const a = rect(homeArt);
    homeScale = a.width / 60;
    const home = seat(
      "home",
      { x: a.left + (a.width * 294.6) / 600, y: a.top + (a.width * 320.7) / 600 },
      (a.width * keyHeight) / 600,
    );
    if (scrollY < (previous?.name === "home" ? 70 : 32) || (shell.top > vh * 0.67 && home.y > vh * 0.32))
      return home;
    // Slide down the side once the top rim is about to leave the viewport.
    const slide = smooth((size * 1.7 + ceiling("peek") - shell.top) / Math.min(230, shell.height * 0.53));
    const x = mix(
      shell.left + shell.width * 0.79,
      Math.min(w - size * 0.34, shell.right + size * 0.22),
      slide,
    );
    const y = shell.top + slide * Math.min(shell.height - 0.12 * size, Math.max(0, vh * 0.49 - shell.top));
    return { ...seat("peek", { x, y }, size), slide };
  }

  // Some pairs of surfaces are farther apart than a short viewport. Glide along
  // the gutter until the next one is available, in either scroll direction.
  function visibleSeat(now: number) {
    const target = destination(now);
    const highest = ceiling(target.name) + target.h + 4;
    if (target.y >= highest && target.y < innerHeight - 3) return target;
    const h = Math.min(60, innerWidth * 0.092);
    const right = target.x > innerWidth / 2;
    const top = target.y < highest;
    return seat(
      "glide",
      {
        x: right ? innerWidth - h * 0.56 : h * 0.56,
        y:
          (top ? Math.max(0.21 * innerHeight, ceiling("glide") + h * 1.8) : 0.83 * innerHeight) +
          5 * Math.sin(now * 0.003),
        via: target.name,
      },
      h,
      "glide-" + target.name,
    );
  }

  function travelTime(a: string | undefined, b: string) {
    if (!a || reduced.matches) return 0;
    if (a === "home" || b === "home") return 820;
    if (a === "glide" || b === "glide") return 420;
    if ((a === "mac" && b === "server") || (a === "server" && b === "mac")) return 1370;
    if (b === "keys" && a === "keys") return 380;
    if (a === "pull" || b === "pull") return 710;
    if (a === "farewell" || b === "farewell") return 860;
    return 520;
  }
  function changeSeat(to: Seat, now: number) {
    const old = previous?.name;
    duration = travelTime(old, to.name);
    // A page jump skips all the intermediate choreography.
    if (position && Math.abs(scrollY - lastScroll) > innerHeight * 0.68) duration = 0;
    from = position && { ...position, scroll: lastScroll, name: old! };
    started = now;
    previous = to;
    layer.dataset.scene = to.name;
    faq.classList.toggle("curious", to.name === "think");
    branches.classList.toggle("pulling", to.name === "pull");
    if (old === "pull") resetFork();
    remote.classList.toggle("online", to.name === "server" || (old === "server" && to.name === "mac"));
    if (old === "home" && !duration) cap.removeAttribute("transform");
    if (to.name === "keys" && old && duration) {
      (to.id as Element).animate(
        [{ transform: "translateY(0)" }, { transform: "translateY(6px)" }, { transform: "translateY(0)" }],
        { duration: 240, delay: duration * 0.86, easing: "ease-out" },
      );
    }
  }

  function transit(to: Seat, t: number, now: number) {
    const old = from?.name,
      name = to.name;
    const elapsed = now - started;
    const home = old === "home" || name === "home";
    const signal = (old === "mac" && name === "server") || (old === "server" && name === "mac");
    const origin = from?.via || old,
      target = to.via || name;
    const swing = (origin === "pull" && target === "compose") || (origin === "compose" && target === "pull");
    const run = (origin === "keys" && target === "pull") || (origin === "pull" && target === "keys");
    const p: Pose = { ...to, angle: 0, sy: 1, alpha: 1, air: 0, press: 0 };
    show(art.tether, false);
    show(art.transit, false);
    show(art.trail, false);
    if (from && t < 1) {
      // Scroll past the previous surface without throwing the traveler off-screen.
      const startY = Math.max(
        from.h * 0.65,
        Math.min(innerHeight + from.h * 0.4, from.y + from.scroll - scrollY),
      );
      const u = home ? smooth((t - 0.14) / 0.78) : smooth(t);
      p.x = mix(from.x, to.x, u);
      p.y = mix(startY, to.y, u);
      p.h = mix(from.h, to.h, u);
      if (signal) {
        const progress = name === "server" ? t : 1 - t;
        const b = rect(hardware);
        const point = cable.getPointAtLength(clamp((progress - 0.22) / 0.56) * cable.getTotalLength());
        const screen = anchors(hardware, 79 / 580, 132 / 390);
        const rack = anchors(hardware, 450 / 580, 160 / 390);
        const side = progress < 0.5 ? screen : rack;
        const middle = smooth((Math.min(progress, 1 - progress) - 0.09) / 0.15);
        const x = mix(side.x, b.x + (point.x * b.width) / 580, middle);
        const y = mix(side.y, b.y + (point.y * b.height) / 390, middle);
        const fade = smooth(Math.min(t, 1 - t) / 0.16) * smooth((innerHeight - y) / 24);
        p.alpha = 1 - fade;
        p.h *= 1 - fade * 0.85;
        p.x = mix(p.x, x, fade);
        p.y = mix(p.y, y, fade);
        show(art.transit, true);
        move(art.transit, `translate(${x} ${y}) scale(${fade})`);
        [...art.transit.children].slice(1).forEach((dot, i) => {
          const angle = now * 0.008 + i * 1.6,
            r = 5 + i * 2;
          move(dot, `translate(${r * Math.cos(angle)} ${r * Math.sin(angle)})`);
        });
      } else if (home) {
        const arc = lift(u);
        p.press = lift(t / 0.24) + 0.45 * lift((t - 0.87) / 0.13);
        p.air = arc;
        p.y -= arc * Math.min(135, innerHeight * 0.14);
        if (innerWidth <= 760) {
          // Move around the hero copy before descending to the rim.
          const uHome = name === "home" ? 1 - u : u;
          p.h = mix(name === "home" ? to.h : from.h, name === "home" ? from.h : to.h, smooth(uHome * 2.8));
          p.x = mix(p.x, innerWidth - p.h * 0.43, smooth(uHome * 2.7) * smooth((1 - uHome) * 5));
        } else p.x += arc * 62;
        p.sy += arc * 0.09 - 0.14 * p.press;
        p.angle = -12 * arc;
      } else if (swing) {
        const x = mix(from.x, to.x, 0.5) + Math.min(100, innerWidth * 0.12);
        const y = Math.min(startY, to.y) - 55;
        p.x -= lift(t) * Math.min(100, innerWidth * 0.12);
        p.y += lift(t) * 62;
        p.angle = 22 * Math.sin(t * Math.PI * 2);
        p.grip = lift(t);
        show(art.tether, true);
        art.tether.setAttribute("d", `M${x} ${y}L${p.x + p.h * 0.32} ${p.y - p.h * 0.46}`);
        art.tether.style.opacity = String(lift(t));
      } else if (run) {
        p.y -= Math.abs(Math.sin(t * Math.PI * 4)) * 12;
        p.angle = 10 * Math.cos(t * 4 * Math.PI);
        p.stride = Math.sin(t * 4 * Math.PI);
        show(art.trail, true);
        art.trail.setAttribute("d", `M${from.x} ${startY}L${p.x} ${p.y}`);
        art.trail.style.opacity = String(lift(t));
      } else if (name === "keys") {
        p.air = lift(u);
        p.y -= p.air * (old === "keys" ? 40 : 25);
        p.angle = 7 * Math.sin(t * 2 * Math.PI);
      } else if (name === "farewell" || old === "farewell") {
        // One leap. On the way back, the logo turns into the companion as it takes off.
        p.air = lift(u);
        p.y -= p.air * Math.min(110, innerHeight * 0.13);
        p.angle = Math.sign(to.x - from.x) * 9 * Math.sin(u * Math.PI * 2);
        p.sy += p.air * 0.08;
        p.meld = (from.meld ?? 0) * (1 - smooth(t / 0.55));
      } else {
        p.y -= 18 * lift(t);
        p.angle = 5 * Math.sin(t * Math.PI * 2);
      }
    }
    if (signal && name === "mac" && t === 1) remote.classList.remove("online");
    if (name === "home" && t === 1) {
      const s = now - jump;
      p.air = lift((s - 120) / 650);
      p.press = lift(s / 220) + 0.65 * lift((s - 700) / 220);
      p.y -= p.air * p.h * 0.177;
      p.angle = -7 * p.air;
    }
    const press = p.press * homeScale;
    if (name === "home" || (old === "home" && t < 1)) {
      move(cap, `translate(0 ${p.press * 10})`);
      contact.style.opacity = String(1 - Math.max(p.air, name === "home" ? 1 - smooth(t) : smooth(t)));
      if (name === "home" || t < 0.3) p.y += press;
    } else contact.style.opacity = String(name === "think" ? smooth(t) : 0);
    if (name === "farewell" && t === 1) {
      const age = elapsed - duration;
      p.meld = smooth((age - farewell.meld) / (farewell.melded - farewell.meld));
      // Give way on landing, crouch before the change, and flare up with it.
      p.sy +=
        0.1 * lift((age - farewell.meld - 60) / 690) - 0.12 * (lift(age / 240) + lift((age - 890) / 260));
      // The picture takes over from the same shape, below it.
      p.alpha = 1 - smooth((age - farewell.melded) / (farewell.end - farewell.melded));
    }
    logo.style.opacity = name === "farewell" && t === 1 && elapsed - duration >= farewell.melded ? "1" : "0";
    // Limit even the apex of an interrupted jump, not only its two landing points.
    const edge = p.h * 0.45;
    p.x = Math.max(edge, Math.min(innerWidth - edge, p.x));
    const limit = mix(ceiling(old ?? name), ceiling(name), t);
    p.y = Math.max(limit + p.h * p.sy + 2, Math.min(innerHeight - 3, p.y));
    return p;
  }

  // Convert the smooth, closed contours of the desktop pose keys into cubic paths.
  function contour(points: number[]) {
    const at = (i: number) => points[(i + points.length) % points.length];
    const out: (string | number)[] = ["M", at(0), at(1), "C"];
    for (let i = 0; i < points.length; i += 2) {
      for (const j of [i, i + 1]) out.push(at(j) + (at(j + 2) - at(j - 2)) / 6);
      for (const j of [i, i + 1]) out.push(at(j + 2) - (at(j + 4) - at(j)) / 6);
      out.push(at(i + 2), at(i + 3));
    }
    return out.join(" ") + "Z";
  }
  const blend = (a: number[], b: number[], t: number) => a.map((v, i) => mix(v, b[i], t));
  const eyes = [...art.eyes.children] as SVGElement[],
    paws = [...art.paws.children] as SVGElement[];
  const standingOutline = restingOutline.slice(1).flat();
  function actionPose(a: ActionPose, b: ActionPose, t: number, typing: boolean, weight: number) {
    const native = blend(a.outline, b.outline, t);
    const outline = weight === 1 ? native : blend(standingOutline, native, weight);
    art.body.setAttribute("d", "M" + outline.slice(-2).join(" ") + " C" + outline.join(" ") + "Z");
    // Retract pose-specific limbs inside the silhouette as it stands. Fading
    // a full-sized limb leaves translucent paws outside the narrower feet.
    const tuck = (values: number[], cx: number, cy: number) =>
      values.map((v, i) => mix(i % 2 ? cy : cx, v, weight));
    const arms = tuck(blend(a.arms, b.arms, t), 0, -180);
    const gaze = blend(a.eyes, b.eyes, t);
    if (!typing) art.haunch.setAttribute("d", contour(tuck(blend(a.back!, b.back!, t), -65, -130)));
    eyes.forEach((el, i) => {
      const [x, y, k] = gaze.slice(i * 3);
      move(
        el,
        `translate(${mix(i ? 55 : -55, x, weight)} ${mix(-304, y, weight)}) rotate(${k * 57 * weight}) scale(.88 1)`,
      );
      art.arms.children[i].setAttribute("d", contour(arms.slice(i * 24, i * 24 + 24)));
      if (!typing) {
        const [x, y, rx, ry] = blend(a.paws!, b.paws!, t).slice(i * 4);
        move(
          paws[i],
          `translate(${x * weight} ${mix(-90, y, weight)}) scale(${(rx * weight) / 40} ${(ry * weight) / 31})`,
        );
      }
    });
  }

  type Curve = number[][];
  /** Spreads points evenly along a curve of cubic control points, so that two curves can be blended. */
  function trace(curve: Curve, count = 64): Curve {
    const dense: { point: number[]; at: number }[] = [{ point: curve[0], at: 0 }];
    for (let i = 0; i + 3 < curve.length; i += 3) {
      const [a, b, c, d] = curve.slice(i, i + 4);
      for (let step = 1; step <= 6; step++) {
        const t = step / 6,
          s = 1 - t;
        const point = [0, 1].map(
          (k) => s ** 3 * a[k] + 3 * s * s * t * b[k] + 3 * s * t * t * c[k] + t ** 3 * d[k],
        );
        const last = dense[dense.length - 1];
        dense.push({ point, at: last.at + Math.hypot(point[0] - last.point[0], point[1] - last.point[1]) });
      }
    }
    const length = dense[dense.length - 1].at;
    let next = 1;
    return Array.from({ length: count + 1 }, (_, i) => {
      const at = (length * i) / count;
      while (next < dense.length - 1 && dense[next].at < at) next++;
      const a = dense[next - 1],
        b = dense[next];
      return blend(a.point, b.point, clamp((at - a.at) / (b.at - a.at || 1)));
    });
  }

  // The logo in the units of the body, standing on the same point.
  const logoScale = 660 / (844.5 * tourScale);
  const inLogo = ([x, y]: number[]) => [(x - 307.5) * logoScale, (y - 769) * logoScale];
  const [large, small] = logoFlames.map(({ left, right }) => ({
    left: left.map(inLogo),
    right: right.map(inLogo),
  }));
  // The right side of both flames as one: past the two tips, and closed at the foot.
  const joined = trace([
    ...[
      [321, 3],
      [345, -2],
      [395, 80],
      [420, 140],
      [440, 185],
      [478, 205],
      [494, 245],
    ].map(inLogo),
    ...small.right.slice(1),
    ...[
      [360, 792],
      [295, 792],
      [237, 770],
    ].map(inLogo),
  ]);
  const largeLeft = trace(large.left),
    largeRight = trace(large.right);
  art.flames.children[0].setAttribute(
    "d",
    "M" + [...trace(small.left), ...trace(small.right).reverse()].join("L") + "Z",
  );
  // The gradients of the logo, from its tip to its foot.
  const inks = [
    [317.5, 3, 200, 771],
    [522, 245, 431, 764.5],
  ].map(([x1, y1, x2, y2], i) => {
    const gradient = art["ink-" + i];
    const stops = [...$("#ember").children].map((stop) => {
      const own = stop.cloneNode() as SVGStopElement;
      const from = own.getAttribute("stop-color")!;
      const to = `color-mix(in srgb, #ef4444 ${Number(own.getAttribute("offset")) * 100}%, #fdba74)`;
      return { own, from, to };
    });
    gradient.replaceChildren(...stops.map(({ own }) => own));
    return { gradient, stops, line: [...inLogo([x1, y1]), ...inLogo([x2, y2])] };
  });

  /**
   * meld draws the companion on its way into the logo. Its body becomes one large
   * flame. Then the right side of that flame draws back, and leaves the small one
   * that was behind it.
   */
  function meld(outline: Curve, t: number) {
    // The outline from the tip of the crest (9) to between the feet (48), on both sides.
    const right = trace(outline.slice(9, 49));
    const left = trace([...outline.slice(48), ...outline.slice(1, 10)].reverse());
    const join = smooth(t / 0.62),
      split = smooth((t - 0.42) / 0.58);
    const outer = left.map((point, i) => blend(point, largeLeft[i], join));
    const inner = right.map((point, i) => blend(blend(point, joined[i], join), largeRight[i], split));
    art.flames.children[1].setAttribute("d", "M" + [...outer, ...inner.reverse()].join("L") + "Z");
    show(art.flames.children[0] as SVGElement, split);
    for (const { gradient, stops, line } of inks) {
      blend([0, -660, 0, 0], line, t).forEach((value, i) =>
        gradient.setAttribute(["x1", "y1", "x2", "y2"][i], String(value)),
      );
      for (const { own, from, to } of stops)
        own.style.stopColor = `color-mix(in srgb, ${to} ${t * 100}%, ${from})`;
    }
  }

  function resetFork() {
    for (const path of fork) path.setAttribute("d", originalFork);
    for (const node of nodes) node.removeAttribute("transform");
  }

  // A slow reach, a quick tug, then a softer release. The chosen branch goes first.
  function tug(phase: number) {
    return smooth(phase / 450) - smooth((phase - 580) / 760);
  }

  function pullLines(points: number[][], force: number[]) {
    // The body uses a 660-unit frame. Attach each line to the actual moving
    // paw and keep the other end underneath the responding agent plate.
    const d = [63, 36]
      .map((index, i) => {
        const side = i ? 1 : -1;
        const [px, py] = points[index];
        const grip = px - side * 16;
        move(paws[i], `translate(${grip} ${py}) scale(.76 .88)`);
        const x = 250 + (grip * branchHeight) / 660;
        const y = 108 + (py * branchHeight) / 660;
        const tension = force[i];
        const dx = -side * tension * 5;
        const dy = -tension * 9;
        move(nodes[i], `translate(${dx} ${dy})`);
        return `M${x} ${y} Q${250 + side * (117 - tension * 28)} ${y + 25 + tension * 32} ${250 + side * 122 + dx} ${235 + dy}`;
      })
      .join(" ");
    for (const path of fork) path.setAttribute("d", d);
  }

  function standing(
    t: number,
    lean: number,
    rise: number,
    left: number,
    right: number,
    spread: number,
    curl: number,
    seated: number,
    force?: number[],
    melded = 0,
  ) {
    const swish = 28 * Math.sin(t * 3.25) + 10 * Math.sin(t * 5.25);
    const handWeights = [0, 0.24, 0.99, 1, 1, 0.83];
    const points = hearthlingStance.map(([u, v, k = 0], i) => {
      const side = Math.sign(u - 386);
      // Move the rounded tip and its handles together when a paw is raised.
      const joint = i >= 61 ? 66 - i : i - 33;
      const hand = handWeights[joint] || 0;
      const w = clamp((902 - v) / 300);
      const crest = k < 0 ? k * 18 * Math.sin(t * 3.9) : k * swish;
      const foot = seated * clamp((v - 887) / 60);
      // Curl the crest towards the little question mark while thinking.
      if (curl && i >= 6 && i <= 12) {
        const arc = [
          [333, 149],
          [430, 70],
          [565, 114],
          [540, 216],
          [513, 154],
          [490, 215],
          [461, 267],
        ][i - 6];
        u = mix(u, arc[0], curl);
        v = mix(v, arc[1], curl);
      }
      const dx = lean * w + crest + spread * hand * side + foot * 25 * Math.sin(t * 4);
      const dy =
        -rise * w +
        k * 11 * Math.sin(t * 4.1) -
        (side < 0 ? left : right) * hand +
        foot * (41 + side * 23 * Math.sin(t * 4));
      return [((u + dx - 385.5) * 660) / 887, ((v + dy - 963) * 660) / 887];
    });
    if (force) pullLines(points, force);
    art.body.setAttribute("d", "M" + points[0] + " C" + points.slice(1).join(" ") + "Z");
    if (melded) meld(points, melded);
    eyes.forEach((el, i) => move(el, `translate(${i === 0 ? -55 : 55} 0)`));
  }

  let leadBranch: number | undefined;
  let pullStart = 0;
  function pose(p: Pose, now: number, arrival: number) {
    const name = p.name,
      at = (state: string) => name === state && arrival > 0.65;
    const t = Math.max(0, now - born) / 1000;
    const age = Math.max(0, now - started - duration);
    const sway = Math.sin(t * 2.4);
    const typing = at("run"),
      watch = at("compose"),
      slide = p.slide ?? 0,
      peek = at("peek") && slide < 0.65;
    const weight = smooth((arrival - 0.65) / 0.35) * (peek ? 1 - smooth((slide - 0.12) / 0.53) : 1);
    const pull = at("pull"),
      thinking = at("think"),
      rest = at("rest");
    const nap = rest ? smooth((age - 3950) / 520) : 0;
    const waving = at("farewell");
    const inspect = at("annotate") || at("browse"),
      review = at("review");
    const hide = at("hide");
    const smiling = (p.air > 0.4 && !p.meld) || waving || (rest && nap < 0.2) || (review && stamped);
    let lean = sway * 8 + p.air * 24,
      rise = 13 * sway - 30 * p.press + 24 * p.air;
    let left = 10 * sway + 115 * p.air,
      right = left,
      spread = p.air * 23;
    let lookX = 0,
      lookY = 0;
    if (p.grip) right += 165 * p.grip;
    if (p.stride) {
      left += 87 * p.stride;
      right -= 87 * p.stride;
    }
    const blink = Math.min(1, Math.abs((t % 4.6) - 2.2) * 8, Math.abs((t % 7.1) - 5.54) * 8);
    if (from?.name === "home" && arrival < 0.25) lookY = 44 * lift(arrival / 0.25);
    if (name === "home") {
      eyeX = mix(eyeX, aimX, 0.2);
      eyeY = mix(eyeY, aimY, 0.2);
      lookX = eyeX;
      lookY = eyeY + 32 * p.press;
    }
    if (at("glide") || (at("peek") && !peek)) {
      const side = p.x > innerWidth / 2 ? -1 : 1;
      p.angle = side * (at("glide") ? 10 : 17);
      lookX = side * 37;
      lookY = 16;
      if (side < 0) left = 124;
      else right = 124;
    }
    if (at("keys")) {
      rise += lift(age / 280) * -54;
      lookY = 39;
      left = 70 * lift(age / 350);
    }
    let force: number[] | undefined;
    if (pull) {
      const selected = Number(branches.closest<HTMLElement>(".parallel-art")!.dataset.branch);
      if (leadBranch !== selected) {
        leadBranch = selected;
        pullStart = now;
      }
      const phase = (now - pullStart) % 4200;
      force = [tug(phase), tug(phase - 1760)];
      if (leadBranch === 1) force.reverse();
      const reach = force[1] - force[0];
      const effort = force[0] + force[1];
      lean = 95 * reach;
      rise += 51 * effort - 18 * Math.sin(phase * 0.006);
      left = 35 + 126 * force[0] - 44 * force[1];
      right = 35 + 126 * force[1] - 44 * force[0];
      spread = 95 - 32 * effort;
      lookX = reach * 57;
      lookY = 35 - 25 * effort;
    } else leadBranch = undefined;
    if (waving) {
      const wave = smooth(age / 260) * smooth((farewell.wave - age) / 240);
      right = mix(right, 190 + 30 * Math.sin(age * 0.014), wave);
      spread = mix(spread, 65 + 34 * Math.cos(age * 0.014), wave);
      p.angle = -6 * wave;
    }
    if (inspect) {
      lean = 28;
      lookX = 44;
      lookY = 8 * Math.sin(t * 3);
      move(art.lens, `rotate(${Math.sin(t * 2.7) * 12} 169 -166)`);
    }
    if (review) {
      if (!stamped && reviewStep.classList.contains("done")) {
        stamped = true;
        stampTime = now;
      }
      if (!reviewStep.classList.contains("done")) stamped = false;
      const down = stamped ? lift((now - stampTime) / 480) : 0;
      rise -= 85 * down;
      lookX = -40;
      lookY = 42;
      left = 108 - 70 * down;
      move(art.stamp, `translate(-172 ${-133 + 133 * down})`);
      move(art["check-mark"], `translate(-315 -40) scale(${smooth((now - stampTime - 210) / 210)})`);
    } else stamped = false;
    if (at("server")) {
      rise += lift(age / 570) * 69;
      lean += lift(age / 780) * 42;
      lookX = -39;
      lookY = 31;
    }
    if (at("mac")) {
      lookX = 38;
      lookY = 37;
      p.angle = 7;
    }
    if (hide) {
      const tap = lift((now - switched) / 510);
      const amount = 0.16 + 0.14 * Math.sin(t * 2) - 0.22 * tap;
      p.y += p.h * amount;
      art.traveler.setAttribute("clip-path", "url(#behind-edge)");
      art["edge-mask"].setAttribute("y", String(-1200 - 660 * amount));
      lookY = 31;
      right = 60 - 106 * tap;
      spread = 90 * tap;
    } else art.traveler.removeAttribute("clip-path");
    if (rest) {
      const stretch = lift((age - 850) / 1550);
      left = right = 210 * stretch;
      spread = 44 * stretch;
      p.angle = nap * 10 + stretch * 5;
      rise += 55 * stretch - 60 * nap;
      move(art.sleep, `translate(194 ${-461 - 28 * sway})`);
    }
    if (thinking) {
      const nod = lift((now - question) / 520);
      p.angle = -8 + 4 * Math.sin(t * 1.5) + nod * 16;
      lookX = 35;
      lookY = -22 + nod * 55;
      right = 96 + 40 * nod;
      lean = -22;
      move(paws[0], "translate(128 -202) rotate(-25)");
      show(paws[1], false);
    } else show(paws[1], true);
    show(art.sleep, nap > 0.75);
    show(art.lens, inspect);
    show(art.stamp, review);
    show(art["check-mark"], review && stamped);
    show(art.arms, typing || peek || watch);
    show(art.haunch, peek || watch);
    show(art.desk, typing);
    show(art.paws, peek || watch || thinking || pull);
    for (const prop of [art.arms, art.haunch, art.desk, art.paws]) prop.style.opacity = String(weight);
    show(art.eyes, !smiling);
    show(art.symbols, smiling);
    show(art.flames, p.meld);
    show(art.body, !p.meld);
    art.face.style.opacity = String(1 - smooth((p.meld ?? 0) / 0.3));
    if (typing || watch || peek) {
      const { brace, peer, raise, strike, rebound } = hearthlingPoses;
      if (typing) {
        const beat = (age % 3600) / 475;
        const phase = beat % 1;
        if (beat > 6) actionPose(rebound, raise, smooth((beat - 6.7) / 0.86), true, weight);
        else if (phase < 0.48) actionPose(raise, strike, smooth(phase / 0.48), true, weight);
        else if (phase < 0.75) actionPose(strike, rebound, smooth((phase - 0.48) / 0.27), true, weight);
        else actionPose(rebound, raise, smooth((phase - 0.75) / 0.25), true, weight);
      } else {
        const focus = watch ? 0.32 + 0.58 * smooth(age / 980) : 0.72 + 0.22 * Math.sin(t * 1.8);
        actionPose(brace, peer, focus, false, weight);
        lookX = watch ? mix(-16, 11, smooth(age / 1100)) : bench.dataset.tool === "none" ? -12 : 10;
      }
      move(art.face, `translate(${lookX} 0)`);
    } else {
      standing(
        t,
        lean,
        rise,
        left,
        right,
        spread,
        thinking ? smooth(age / 700) * (0.84 + 0.16 * sway) : 0,
        rest ? 1 : 0,
        force,
        p.meld,
      );
      move(art.face, `translate(${(lean + lookX - 9) * 0.745} ${(-408 - rise + lookY) * 0.745})`);
    }
    move(art.eyes, typing || watch || peek ? "" : `scale(1 ${Math.max(0.085, blink * (1 - nap))})`);
    move(art.key, `rotate(${p.angle}) scale(${1 / Math.sqrt(p.sy)} ${p.sy})`);
    show(
      art.landing,
      arrival === 1 &&
        !hide &&
        name !== "home" &&
        !thinking &&
        !rest &&
        name !== "farewell" &&
        name !== "glide" &&
        (name !== "peek" || p.slide === 0),
    );
    move(art.traveler, `translate(${p.x} ${p.y}) scale(${p.h / 660})`);
    art.traveler.style.opacity = String(p.alpha);
  }

  function tick(now: number) {
    frame = 0;
    if (reduced.matches || document.hidden) return;
    frame = requestAnimationFrame(tick);
    if (now - lastFrame < 30 && lastScroll === scrollY && now - started > duration) return;
    lastFrame = now;
    // No more painting after the farewell until the visitor moves again.
    if (
      previous?.name === "farewell" &&
      now - started > duration + farewell.end + 50 &&
      scrollY === lastScroll
    ) {
      cancelAnimationFrame(frame);
      frame = 0;
      return;
    }
    if (player.classList.contains("enlarged") || document.fullscreenElement) {
      layer.style.visibility = "hidden";
      return;
    }
    layer.style.visibility = "visible";
    show(still, false);
    const to = visibleSeat(now);
    if (previous?.id !== to.id) changeSeat(to, now);
    const arrival = duration ? clamp((now - started) / duration) : 1;
    const p = transit(to, arrival, now);
    position = p;
    lastScroll = scrollY;
    if ((p.y > 0 && p.y < innerHeight + p.h && p.alpha > 0) || arrival < 1) pose(p, now, arrival);
    else art.traveler.style.opacity = "0";
  }
  function sync() {
    cancelAnimationFrame(frame);
    previous = from = position = undefined;
    lastFrame = -100;
    if (reduced.matches) {
      layer.style.removeProperty("visibility");
      show(still, true);
      cap.removeAttribute("transform");
      contact.style.opacity = "1";
      logo.style.removeProperty("opacity");
      resetFork();
      // Show the connected state without playing the transfer.
      remote.classList.add("online");
      branches.classList.remove("pulling");
      aimX = -16;
      aimY = -5;
      const p: Pose = {
        name: "home",
        id: "home",
        h: 70,
        x: 0,
        y: 0,
        air: 0,
        press: 0,
        angle: 0,
        sy: 1,
        alpha: 1,
      };
      pose(p, 0, 1);
    } else tick(performance.now());
  }
  $(".repeat-step").addEventListener(
    "click",
    () => {
      if (!remote.inert && !reduced.matches) sync();
    },
    { signal },
  );
  const followPointer = (event: PointerEvent) => {
    if (reduced.matches) return;
    const b = rect(stage);
    const dx = event.clientX - b.left - b.width / 2,
      dy = event.clientY - b.top - b.height * 0.43;
    stage.style.setProperty("--grid-x", dx * 0.018 + "px");
    stage.style.setProperty("--grid-y", dy * 0.018 + "px");
    aimX = 43 * Math.tanh(dx / 210);
    aimY = 28 * Math.tanh(dy / 180);
  };
  const releasePointer = () => {
    stage.style.removeProperty("--grid-x");
    stage.style.removeProperty("--grid-y");
    aimX = -16;
    aimY = -5;
  };
  const greet = () => {
    if (reduced.matches) {
      const smile = art.eyes.style.display !== "none";
      show(art.eyes, !smile);
      show(art.symbols, smile);
    } else if (performance.now() - jump > 920) jump = performance.now();
  };
  const hero = $(".hero");
  hero.addEventListener("pointermove", followPointer, { signal });
  hero.addEventListener("pointerleave", releasePointer, { signal });
  stage.addEventListener("click", greet, { signal });
  tools.forEach((el, index) => {
    const choose = () => {
      tool = index;
      switched = performance.now();
    };
    el.addEventListener("click", choose, { signal });
  });
  // The toggle event does not bubble, so it is caught on its way down.
  questions.addEventListener("toggle", () => (question = performance.now()), { capture: true, signal });
  function wake() {
    if (!frame && !reduced.matches && !document.hidden) frame = requestAnimationFrame(tick);
  }
  addEventListener("scroll", wake, { passive: true, signal });
  addEventListener("resize", wake, { signal });
  reduced.addEventListener("change", sync, { signal });
  document.addEventListener("visibilitychange", sync, { signal });
  signal.addEventListener("abort", () => cancelAnimationFrame(frame));
  sync();
}
