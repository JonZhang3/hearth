/** Canvas particle dissolve for removed Sidebar rows; the particle model is pure so it can reverse. */

export interface DissolveBounds {
  /** CSS pixels the particle field extends beyond the row on each side. */
  left: number;
  top: number;
  right: number;
  bottom: number;
}

export const DISSOLVE_BOUNDS: DissolveBounds = { left: 8, top: 72, right: 132, bottom: 12 };
export const DISSOLVE_DURATION = 900;
/** Normalized time the launch front takes to cross the row from left to right. */
export const DISSOLVE_SWEEP = 0.42;

/**
 * Returns the source-relative x (device pixels) left of which particles may have launched.
 * Everything at or beyond it is still intact and can be drawn from the crisp row snapshot.
 */
export function dissolveFront(t: number, sourceWidth: number): number {
  return Math.max(0, Math.min(1, t / DISSOLVE_SWEEP)) * sourceWidth;
}

export interface DissolveParticles {
  count: number;
  /** Origin in device pixels relative to the particle field. */
  x: Float32Array;
  y: Float32Array;
  /** Packed source color as 0xAABBGGRR for little-endian ImageData writes. */
  rgba: Uint32Array;
  delay: Float32Array;
  flight: Float32Array;
  driftX: Float32Array;
  driftY: Float32Array;
  phase: Float32Array;
  /** Particle edge length in device pixels. */
  size: number;
  /** Gray the particles turn into while they drift away. */
  ash: [number, number, number];
}

export interface DissolveSource {
  width: number;
  height: number;
  data: Uint8ClampedArray;
}

/** Deterministic PRNG keeps the dissolve reversible and testable. */
export function mulberry32(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let value = Math.imul(state ^ (state >>> 15), 1 | state);
    value = (value + Math.imul(value ^ (value >>> 7), 61 | value)) ^ value;
    return ((value ^ (value >>> 14)) >>> 0) / 4294967296;
  };
}

/** Samples visible source pixels into particles whose launch sweeps from left to right. */
export function createDissolveParticles(
  source: DissolveSource,
  options: {
    step: number;
    offsetX: number;
    offsetY: number;
    scale: number;
    ash: [number, number, number];
    seed?: number;
    maxParticles?: number;
  },
): DissolveParticles {
  const random = mulberry32(options.seed ?? 0x5eed);
  const step = Math.max(1, Math.round(options.step));
  const columns = Math.ceil(source.width / step);
  const rows = Math.ceil(source.height / step);
  const maximum = options.maxParticles ?? 4000;
  // Coarsen sampling for wide rows instead of letting particle count grow unbounded.
  const stride = Math.max(1, Math.ceil(Math.sqrt((columns * rows) / maximum)));
  const cell = step * stride;
  const capacity = Math.ceil(source.width / cell) * Math.ceil(source.height / cell);
  const x = new Float32Array(capacity);
  const y = new Float32Array(capacity);
  const rgba = new Uint32Array(capacity);
  const delay = new Float32Array(capacity);
  const flight = new Float32Array(capacity);
  const driftX = new Float32Array(capacity);
  const driftY = new Float32Array(capacity);
  const phase = new Float32Array(capacity);
  let count = 0;
  for (let sy = 0; sy < source.height; sy += cell) {
    for (let sx = 0; sx < source.width; sx += cell) {
      const index =
        (Math.min(sy + (cell >> 1), source.height - 1) * source.width +
          Math.min(sx + (cell >> 1), source.width - 1)) *
        4;
      const alpha = source.data[index + 3]!;
      if (alpha < 24) continue;
      x[count] = options.offsetX + sx;
      y[count] = options.offsetY + sy;
      rgba[count] =
        ((alpha << 24) |
          (source.data[index + 2]! << 16) |
          (source.data[index + 1]! << 8) |
          source.data[index]!) >>>
        0;
      const progress = sx / Math.max(1, source.width);
      delay[count] = progress * DISSOLVE_SWEEP + random() * 0.14;
      flight[count] = 0.34 + random() * 0.1;
      driftX[count] = (36 + random() * 92) * options.scale;
      driftY[count] = -(18 + random() * 58) * options.scale;
      phase[count] = random() * Math.PI * 2;
      count++;
    }
  }
  return {
    count,
    x,
    y,
    rgba,
    delay,
    flight,
    driftX,
    driftY,
    phase,
    size: cell,
    ash: options.ash,
  };
}

export interface ParticleFrame {
  x: number;
  y: number;
  alpha: number;
  /** 0 keeps the source color, 1 is fully ash. */
  ash: number;
  size: number;
}

/** Resolves one particle at normalized time `t` in [0, 1] without any accumulated state. */
export function particleAt(
  particles: DissolveParticles,
  index: number,
  t: number,
  out: ParticleFrame,
): ParticleFrame {
  const progress = Math.min(
    1,
    Math.max(0, (t - particles.delay[index]!) / particles.flight[index]!),
  );
  const eased = progress * progress * (3 - 2 * progress) * 0.35 + progress * progress * 0.65;
  const wobble = Math.sin(particles.phase[index]! + progress * Math.PI * 3) * 3 * progress;
  out.x = particles.x[index]! + particles.driftX[index]! * eased;
  out.y = particles.y[index]! + particles.driftY[index]! * eased + wobble;
  out.alpha = Math.pow(1 - progress, 1.3);
  out.ash = Math.min(1, progress * 2.2);
  out.size = Math.max(1, Math.round(particles.size * (1 - progress * 0.45)));
  return out;
}

/** Writes one frame into a reused ImageData buffer, which is much cheaper than per-particle fills. */
export function paintDissolveFrame(
  particles: DissolveParticles,
  t: number,
  target: { width: number; height: number; data: Uint8ClampedArray },
  pixels: Uint32Array = new Uint32Array(target.data.buffer),
  /** Field x (device pixels) from which unlaunched particles are left to a crisp snapshot. */
  crispFrom = Number.POSITIVE_INFINITY,
): void {
  pixels.fill(0);
  const frame: ParticleFrame = { x: 0, y: 0, alpha: 0, ash: 0, size: 0 };
  const [ashR, ashG, ashB] = particles.ash;
  for (let index = 0; index < particles.count; index++) {
    if (particles.x[index]! >= crispFrom && t <= particles.delay[index]!) continue;
    particleAt(particles, index, t, frame);
    if (frame.alpha <= 0.01) continue;
    const color = particles.rgba[index]!;
    const sourceAlpha = (color >>> 24) / 255;
    const red = (color & 0xff) * (1 - frame.ash) + ashR * frame.ash;
    const green = ((color >>> 8) & 0xff) * (1 - frame.ash) + ashG * frame.ash;
    const blue = ((color >>> 16) & 0xff) * (1 - frame.ash) + ashB * frame.ash;
    const alpha = Math.round(sourceAlpha * frame.alpha * 255);
    const packed =
      ((alpha << 24) | (Math.round(blue) << 16) | (Math.round(green) << 8) | Math.round(red)) >>> 0;
    const left = Math.round(frame.x);
    const top = Math.round(frame.y);
    for (let dy = 0; dy < frame.size; dy++) {
      const row = top + dy;
      if (row < 0 || row >= target.height) continue;
      const base = row * target.width;
      for (let dx = 0; dx < frame.size; dx++) {
        const column = left + dx;
        if (column >= 0 && column < target.width) pixels[base + column] = packed;
      }
    }
  }
}

/** Resolves any CSS color (including oklch) to sRGB bytes through the canvas color parser. */
export function resolveCssColor(color: string): [number, number, number, number] {
  const canvas = document.createElement('canvas');
  canvas.width = 1;
  canvas.height = 1;
  const context = canvas.getContext('2d', { willReadFrequently: true })!;
  context.fillStyle = color;
  context.fillRect(0, 0, 1, 1);
  const [red, green, blue, alpha] = context.getImageData(0, 0, 1, 1).data;
  return [red!, green!, blue!, alpha!];
}

/** Serializes a canvas font; `font` is empty when longhands such as tabular numerals lack a shorthand. */
export function cssFont(style: CSSStyleDeclaration): string {
  return `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
}

function isTransparent(color: string): boolean {
  return color === 'transparent' || /rgba?\([^)]*,\s*0\)$/.test(color) || color.endsWith(' / 0)');
}

type RasterOperation = (context: CanvasRenderingContext2D) => void;

/** Painting properties an SVG may receive from application CSS rather than its own attributes. */
const SVG_PAINT_PROPERTIES = [
  'display',
  'visibility',
  'opacity',
  'color',
  'fill',
  'fill-opacity',
  'fill-rule',
  'stroke',
  'stroke-width',
  'stroke-opacity',
  'stroke-linecap',
  'stroke-linejoin',
  'stop-color',
  'stop-opacity',
] as const;

/**
 * Copies an SVG with its computed paint inlined, because a standalone SVG image cannot see the
 * application's stylesheets (brand fills from utility classes, `dark:` variants, `currentColor`).
 */
function standaloneSvg(source: SVGSVGElement, width: number, height: number): SVGSVGElement {
  const copy = source.cloneNode(true) as SVGSVGElement;
  // A deep clone preserves document order, so both lists pair each element with its source.
  const sources = [source, ...source.querySelectorAll('*')];
  const copies = [copy, ...copy.querySelectorAll('*')];
  sources.forEach((element, index) => {
    const computed = getComputedStyle(element);
    copies[index]!.setAttribute(
      'style',
      SVG_PAINT_PROPERTIES.map((name) => `${name}:${computed.getPropertyValue(name)}`).join(';'),
    );
  });
  copy.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
  copy.setAttribute('width', String(width));
  copy.setAttribute('height', String(height));
  return copy;
}

/** Truncates text with an ellipsis so clipped labels keep their on-screen appearance. */
function fitText(context: CanvasRenderingContext2D, text: string, width: number): string {
  if (context.measureText(text).width <= width) return text;
  let low = 0;
  let high = text.length;
  while (low < high) {
    const middle = Math.ceil((low + high) / 2);
    if (context.measureText(`${text.slice(0, middle)}…`).width <= width) low = middle;
    else high = middle - 1;
  }
  return `${text.slice(0, low).trimEnd()}…`;
}

/**
 * Captures a laid-out row synchronously, then paints it into a canvas once SVG and image sources decode.
 * The row is redrawn from computed styles instead of serializing foreign HTML, so the canvas stays readable.
 */
export function rasterizeElement(element: HTMLElement, scale: number): Promise<HTMLCanvasElement> {
  const origin = element.getBoundingClientRect();
  const operations: RasterOperation[] = [];
  const pending: Promise<unknown>[] = [];
  const visit = (node: Node, clip: DOMRect, opacity: number): void => {
    if (node.nodeType === Node.TEXT_NODE) {
      const text = node.textContent?.replace(/\s+/g, ' ').trim();
      const parent = node.parentElement;
      if (!text || !parent) return;
      const range = document.createRange();
      range.selectNodeContents(node);
      const rect = range.getBoundingClientRect();
      if (!rect.width || !rect.height) return;
      const style = getComputedStyle(parent);
      const left = rect.left - origin.left;
      const middle = rect.top + rect.height / 2 - origin.top;
      const available = Math.min(rect.right, clip.right) - rect.left;
      // Canvas glyph metrics differ slightly from layout; only re-ellipsize text the DOM clipped.
      const clipped = rect.right > clip.right + 0.5;
      const font = cssFont(style);
      operations.push((context) => {
        context.save();
        context.globalAlpha = opacity;
        context.font = font;
        context.fillStyle = style.color;
        context.textBaseline = 'middle';
        context.fillText(clipped ? fitText(context, text, available) : text, left, middle);
        context.restore();
      });
      return;
    }
    if (!(node instanceof Element)) return;
    const style = getComputedStyle(node);
    if (style.display === 'none' || style.visibility === 'hidden') return;
    const alpha = opacity * Number(style.opacity || 1);
    if (alpha <= 0.02) return;
    const rect = node.getBoundingClientRect();
    const box = {
      x: rect.left - origin.left,
      y: rect.top - origin.top,
      width: rect.width,
      height: rect.height,
    };
    if (!isTransparent(style.backgroundColor) && rect.width && rect.height) {
      const radius = Number.parseFloat(style.borderTopLeftRadius) || 0;
      operations.push((context) => {
        context.save();
        context.globalAlpha = alpha;
        context.fillStyle = style.backgroundColor;
        context.beginPath();
        context.roundRect(box.x, box.y, box.width, box.height, radius);
        context.fill();
        context.restore();
      });
    }
    if (node instanceof SVGSVGElement) {
      const copy = standaloneSvg(node, rect.width, rect.height);
      const image = new Image();
      image.decoding = 'async';
      const loaded = new Promise<void>((resolve) => {
        image.onload = () => resolve();
        image.onerror = () => resolve();
      });
      image.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(new XMLSerializer().serializeToString(copy))}`;
      pending.push(loaded);
      operations.push((context) => {
        if (!image.naturalWidth && !image.width) return;
        context.save();
        context.globalAlpha = alpha;
        context.drawImage(image, box.x, box.y, box.width, box.height);
        context.restore();
      });
      return;
    }
    if (node instanceof HTMLImageElement) {
      operations.push((context) => {
        if (!node.complete || !node.naturalWidth) return;
        context.save();
        context.globalAlpha = alpha;
        try {
          context.drawImage(node, box.x, box.y, box.width, box.height);
        } catch {
          // Cross-origin images would taint the field; their absence only thins the dissolve.
        }
        context.restore();
      });
      return;
    }
    const clipped =
      style.overflowX !== 'visible'
        ? new DOMRect(
            Math.max(clip.left, rect.left),
            clip.top,
            Math.max(0, Math.min(clip.right, rect.right) - Math.max(clip.left, rect.left)),
            clip.height,
          )
        : clip;
    for (const child of node.childNodes) visit(child, clipped, alpha);
  };
  visit(element, origin, 1);
  return Promise.race([
    Promise.all(pending),
    new Promise((resolve) => setTimeout(resolve, 120)),
  ]).then(() => {
    const canvas = document.createElement('canvas');
    canvas.width = Math.max(1, Math.round(origin.width * scale));
    canvas.height = Math.max(1, Math.round(origin.height * scale));
    const context = canvas.getContext('2d', { willReadFrequently: true })!;
    context.scale(scale, scale);
    for (const operation of operations) operation(context);
    return canvas;
  });
}
