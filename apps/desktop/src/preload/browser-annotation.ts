import { ipcRenderer } from 'electron';
import { getElementContext } from 'react-grab/primitives';
import type {
  BrowserAnnotation,
  BrowserAnnotationPoint,
  BrowserAnnotationRect,
  BrowserPickedElement,
  BrowserPickInput,
} from '@hearth/contracts';
import {
  BROWSER_ANNOTATION_CHANNELS,
  BROWSER_ANNOTATION_PROTOCOL_VERSION,
} from './browser-annotation-protocol';

const MARKER = 'data-hearth-browser-annotation';
const MAX_CONTEXT_WAIT_MS = 3_000;
const ANNOTATION_UI_FONT_SIZE = 12;
type Tool = 'select' | 'marquee' | 'draw' | 'erase';
type StyleBaseline = { value: string; priority: string };
type Selected = {
  id: string;
  element: HTMLElement;
  box: HTMLDivElement;
  label: HTMLDivElement;
  baseline: Map<string, StyleBaseline>;
};
let activeSession: { id: string; stop: (notify: boolean) => void } | null = null;

/** Converts viewport geometry into the Browser annotation contract. */
function elementRect(element: Element): BrowserAnnotationRect {
  const rect = element.getBoundingClientRect();
  return { x: rect.left, y: rect.top, width: rect.width, height: rect.height };
}

/** Normalizes pointer dragging in every direction. */
function dragRect(
  start: BrowserAnnotationPoint,
  end: BrowserAnnotationPoint,
): BrowserAnnotationRect {
  return {
    x: Math.min(start.x, end.x),
    y: Math.min(start.y, end.y),
    width: Math.abs(end.x - start.x),
    height: Math.abs(end.y - start.y),
  };
}

/** Returns a padded viewport crop enclosing every submitted target. */
function unionRects(rects: readonly BrowserAnnotationRect[]): BrowserAnnotationRect | null {
  if (!rects.length) return null;
  const padding = 20;
  const x = Math.max(0, Math.min(...rects.map((rect) => rect.x)) - padding);
  const y = Math.max(0, Math.min(...rects.map((rect) => rect.y)) - padding);
  const right = Math.min(
    innerWidth,
    Math.max(...rects.map((rect) => rect.x + rect.width)) + padding,
  );
  const bottom = Math.min(
    innerHeight,
    Math.max(...rects.map((rect) => rect.y + rect.height)) + padding,
  );
  return { x, y, width: Math.max(1, right - x), height: Math.max(1, bottom - y) };
}

/** Produces a stable selector without relying on inspected-product attributes. */
function selectorFor(element: Element): string {
  const parts: string[] = [];
  let current: Element | null = element;
  while (current && parts.length < 12) {
    if (current.id) {
      parts.unshift(`#${CSS.escape(current.id)}`);
      break;
    }
    const parent: Element | null = current.parentElement;
    const siblings = parent
      ? Array.from(parent.children).filter((candidate) => candidate.tagName === current!.tagName)
      : [];
    parts.unshift(
      `${current.tagName.toLowerCase()}${siblings.length > 1 ? `:nth-of-type(${siblings.indexOf(current) + 1})` : ''}`,
    );
    current = parent;
  }
  return parts.join(' > ');
}

/** Prevents React ownership inspection from blocking annotation submission. */
async function bounded<T>(promise: Promise<T>): Promise<T | null> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return Promise.race([
    promise,
    new Promise<null>((resolve) => {
      timer = setTimeout(() => resolve(null), MAX_CONTEXT_WAIT_MS);
    }),
  ]).finally(() => clearTimeout(timer));
}

/** Captures React source metadata when available and always retains a DOM fallback. */
async function captureElement(target: Selected): Promise<BrowserPickedElement> {
  const element = target.element;
  const fallback: BrowserPickedElement = {
    id: target.id,
    selector: selectorFor(element),
    tagName: element.tagName.toLowerCase(),
    htmlPreview: element.outerHTML.slice(0, 4_096),
    text: (element.innerText || element.textContent || '').trim().slice(0, 2_000),
    componentName: null,
    source: null,
    styles: '',
    rect: elementRect(element),
  };
  try {
    const context = await bounded(Promise.resolve(getElementContext(element)));
    const source = context?.stack?.[0];
    if (!context) return fallback;
    return {
      ...fallback,
      selector: context.selector || fallback.selector,
      htmlPreview: (context.htmlPreview || fallback.htmlPreview).slice(0, 4_096),
      componentName: context.componentName?.slice(0, 512) ?? null,
      source: source
        ? {
            fileName: source.fileName?.slice(0, 4_096) ?? null,
            lineNumber: source.lineNumber ?? null,
            columnNumber: source.columnNumber ?? null,
          }
        : null,
      styles: (context.styles || '').slice(0, 16_384),
    };
  } catch {
    return fallback;
  }
}

function isOverlayTarget(target: EventTarget | null): boolean {
  return target instanceof Element && target.closest(`[${MARKER}]`) !== null;
}

/** Builds one non-interactive highlight box whose chrome remains application-sized. */
function makeBox(): HTMLDivElement {
  const box = document.createElement('div');
  box.style.cssText = `position:fixed;display:none;pointer-events:none;box-sizing:border-box;border:2px solid var(--hearth-browser-primary);background:color-mix(in srgb,var(--hearth-browser-primary) 10%,transparent);border-radius:3px;z-index:1`;
  return box;
}

function positionBox(box: HTMLElement, rect: BrowserAnnotationRect): void {
  box.style.display = 'block';
  box.style.transform = `translate3d(${rect.x}px,${rect.y}px,0)`;
  box.style.width = `${rect.width}px`;
  box.style.height = `${rect.height}px`;
}

/** Mounts the complete annotation interaction without exposing its controls to the page. */
function startAnnotation(input: BrowserPickInput & { sessionId: string }): void {
  activeSession?.stop(false);
  const zh = input.locale === 'zh-CN';
  const copy = (english: string, chinese: string) => (zh ? chinese : english);
  let finished = false;
  let submitting = false;
  let tool: Tool = 'select';
  let start: BrowserAnnotationPoint | null = null;
  let drawing: { stroke: BrowserAnnotation['strokes'][number]; node: SVGPolylineElement } | null =
    null;
  const selected = new Map<HTMLElement, Selected>();
  const regions: BrowserAnnotation['regions'] = [];
  const strokes: BrowserAnnotation['strokes'] = [];
  const styleChanges = new Map<string, BrowserAnnotation['styleChanges'][number]>();

  const host = document.createElement('div');
  host.setAttribute(MARKER, '');
  host.style.cssText = 'position:fixed;inset:0;z-index:2147483646;pointer-events:none';
  // Namespace copied Hearth values so the inspected page cannot supply or override annotation tokens.
  for (const [name, value] of Object.entries(input.theme))
    host.style.setProperty(`--hearth-browser-${name.slice(2)}`, value, 'important');
  const shadow = host.attachShadow({ mode: 'closed' });
  const style = document.createElement('style');
  style.textContent = `
    .annotation-root { all: initial; font: ${ANNOTATION_UI_FONT_SIZE}px / 1.4 system-ui, sans-serif; color: var(--hearth-browser-foreground); }
    * { box-sizing: border-box; }
    button, input, textarea { font: inherit; color: inherit; }
    .chrome { pointer-events: auto; position: fixed; border: 1px solid var(--hearth-browser-border); background: var(--hearth-browser-popover); color: var(--hearth-browser-popover-foreground); box-shadow: 0 14px 38px color-mix(in srgb, var(--hearth-browser-foreground) 20%, transparent); }
    .toolbar { top: 10px; left: 50%; display: flex; max-width: calc(100vw - 16px); transform: translateX(-50%); gap: 2px; overflow-x: auto; padding: 4px; border-radius: 10px; white-space: nowrap; }
    .toolbar button { display: inline-flex; height: 32px; flex: none; align-items: center; gap: 6px; border: 0; border-radius: 6px; background: transparent; padding: 0 10px; cursor: pointer; }
    .toolbar button:hover { background: var(--hearth-browser-accent); color: var(--hearth-browser-accent-foreground); }
    .toolbar button[data-active=true] { background: color-mix(in srgb, var(--hearth-browser-primary) 10%, transparent); color: var(--hearth-browser-primary); }
    .toolbar kbd { color: var(--hearth-browser-muted-foreground); font: inherit; }
    .toolbar button[data-active=true] kbd { color: currentColor; }
    .editor button { height: 32px; flex: none; border: 0; border-radius: 6px; background: transparent; padding: 0 10px; cursor: pointer; }
    .editor button:hover { background: var(--hearth-browser-accent); color: var(--hearth-browser-accent-foreground); }
    button:disabled { opacity: .45; pointer-events: none; }
    .editor { display: none; width: min(380px, calc(100vw - 16px)); max-height: calc(100vh - 16px); overflow: hidden; border-radius: 12px; }
    .row { display: flex; align-items: flex-start; gap: 8px; padding: 8px; }
    .comment { min-height: 32px; max-height: 96px; min-width: 0; flex: 1; resize: none; border: 1px solid var(--hearth-browser-input); border-radius: 8px; background: transparent; padding: 6px 10px; outline: none; transition: border-color 150ms, box-shadow 150ms; }
    .comment:focus { border-color: var(--hearth-browser-ring); box-shadow: 0 0 0 3px color-mix(in srgb, var(--hearth-browser-ring) 50%, transparent); }
    .editor .primary { background: var(--hearth-browser-primary); color: var(--hearth-browser-primary-foreground); }
    .editor .primary:hover { background: color-mix(in srgb, var(--hearth-browser-primary) 90%, transparent); color: var(--hearth-browser-primary-foreground); }
    .styles { display: none; max-height: 210px; overflow: auto; border-top: 1px solid var(--hearth-browser-border); padding: 8px; }
    .styles[data-open=true] { display: grid; gap: 6px; }
    .field { display: grid; grid-template-columns: 90px minmax(0, 1fr); align-items: center; gap: 8px; color: var(--hearth-browser-muted-foreground); }
    .field input { min-width: 0; height: 32px; border: 1px solid var(--hearth-browser-input); border-radius: 8px; background: transparent; padding: 0 10px; outline: none; transition: border-color 150ms, box-shadow 150ms; }
    .field input:focus { border-color: var(--hearth-browser-ring); box-shadow: 0 0 0 3px color-mix(in srgb, var(--hearth-browser-ring) 50%, transparent); }
    .label { position: fixed; max-width: min(400px, 80vw); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; border-radius: 5px; background: var(--hearth-browser-primary); color: var(--hearth-browser-primary-foreground); padding: 2px 6px; font-weight: 600; pointer-events: none; z-index: 2; }
  `;
  shadow.appendChild(style);
  // Page rules can override :host; keep the typography reset inside the protected shadow tree.
  const root = document.createElement('div');
  root.className = 'annotation-root';
  shadow.appendChild(root);
  const canvas = document.createElement('div');
  canvas.style.cssText = 'position:fixed;inset:0;pointer-events:none';
  root.appendChild(canvas);
  const hoverBox = makeBox();
  const marqueeBox = makeBox();
  canvas.append(hoverBox, marqueeBox);
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.style.cssText =
    'position:fixed;inset:0;width:100%;height:100%;overflow:visible;pointer-events:none;z-index:1';
  canvas.appendChild(svg);

  const toolbar = document.createElement('div');
  toolbar.className = 'chrome toolbar';
  root.appendChild(toolbar);
  const buttons = new Map<Tool, HTMLButtonElement>();
  for (const [value, english, chinese, shortcut] of [
    ['select', 'Select', '选择', 'V'],
    ['marquee', 'Region', '区域', 'R'],
    ['draw', 'Draw', '绘制', 'D'],
    ['erase', 'Erase', '擦除', 'E'],
  ] as const) {
    const button = document.createElement('button');
    const label = document.createElement('span');
    label.textContent = copy(english, chinese);
    const key = document.createElement('kbd');
    key.textContent = shortcut;
    button.append(label, key);
    button.title = `${copy(english, chinese)} (${shortcut})`;
    button.onclick = () => {
      tool = value;
      refreshTools();
    };
    toolbar.appendChild(button);
    buttons.set(value, button);
  }

  const editor = document.createElement('div');
  editor.className = 'chrome editor';
  root.appendChild(editor);
  const row = document.createElement('div');
  row.className = 'row';
  editor.appendChild(row);
  const adjust = document.createElement('button');
  adjust.textContent = copy('Adjust', '调整');
  row.appendChild(adjust);
  const comment = document.createElement('textarea');
  comment.className = 'comment';
  comment.placeholder = copy('Describe the change…', '描述需要修改的内容…');
  comment.maxLength = 16_384;
  row.appendChild(comment);
  const submit = document.createElement('button');
  submit.className = 'primary';
  submit.textContent = copy('Keep', '保留');
  row.appendChild(submit);
  const stylePanel = document.createElement('div');
  stylePanel.className = 'styles';
  editor.appendChild(stylePanel);
  const inputs = new Map<string, HTMLInputElement>();
  for (const [property, english, chinese] of [
    ['font-family', 'Font', '字体'],
    ['font-size', 'Font size', '字号'],
    ['font-weight', 'Font weight', '字重'],
    ['line-height', 'Line height', '行高'],
    ['color', 'Text color', '文字颜色'],
    ['background-color', 'Background', '背景'],
    ['opacity', 'Opacity', '透明度'],
    ['border-radius', 'Radius', '圆角'],
    ['border-color', 'Border color', '边框颜色'],
    ['border-width', 'Border width', '边框宽度'],
    ['width', 'Width', '宽度'],
    ['height', 'Height', '高度'],
    ['padding', 'Padding', '内边距'],
    ['margin', 'Margin', '外边距'],
    ['gap', 'Gap', '间距'],
  ] as const) {
    const label = document.createElement('label');
    label.className = 'field';
    const caption = document.createElement('span');
    caption.textContent = copy(english, chinese);
    const field = document.createElement('input');
    field.addEventListener('change', () => applyStyle(property, field.value.trim()));
    label.append(caption, field);
    stylePanel.appendChild(label);
    inputs.set(property, field);
  }

  const restore = (target: Selected): void => {
    for (const [property, baseline] of target.baseline) {
      if (baseline.value)
        target.element.style.setProperty(property, baseline.value, baseline.priority);
      else target.element.style.removeProperty(property);
    }
  };
  const repaint = (): void => {
    for (const target of selected.values()) {
      if (!target.element.isConnected) {
        target.box.style.display = 'none';
        target.label.style.display = 'none';
        continue;
      }
      const rect = elementRect(target.element);
      positionBox(target.box, rect);
      target.label.style.display = 'block';
      target.label.style.transform = `translate3d(${Math.max(4, rect.x)}px,${Math.max(4, rect.y - 22)}px,0)`;
    }
  };
  const refreshTools = (): void => {
    for (const [candidate, button] of buttons) button.dataset.active = String(candidate === tool);
    if (tool !== 'select') hoverBox.style.display = 'none';
    if (tool !== 'marquee') marqueeBox.style.display = 'none';
  };
  const updateEditor = (): void => {
    const count = selected.size + regions.length + strokes.length;
    editor.style.display = count && !submitting ? 'block' : 'none';
    adjust.disabled = selected.size === 0;
    if (!count) return;
    const bounds = unionRects([
      ...Array.from(selected.keys(), elementRect),
      ...regions.map((region) => region.rect),
      ...strokes.map((stroke) => stroke.bounds),
    ]);
    if (!bounds) return;
    const margin = 8;
    const width = Math.min(380, innerWidth - margin * 2);
    editor.style.left = `${Math.max(margin, Math.min(bounds.x + bounds.width - width, innerWidth - width - margin))}px`;
    editor.style.top = `${Math.max(52, Math.min(bounds.y + bounds.height + margin, innerHeight - 180))}px`;
  };
  function applyStyle(property: string, value: string): void {
    if (!value || !CSS.supports(property, value)) return;
    for (const target of selected.values()) {
      if (!target.baseline.has(property))
        target.baseline.set(property, {
          value: target.element.style.getPropertyValue(property),
          priority: target.element.style.getPropertyPriority(property),
        });
      const key = `${target.id}:${property}`;
      styleChanges.set(key, {
        targetId: target.id,
        selector: selectorFor(target.element),
        property,
        previousValue:
          styleChanges.get(key)?.previousValue ??
          getComputedStyle(target.element).getPropertyValue(property).trim(),
        value,
      });
      target.element.style.setProperty(property, value, 'important');
    }
    repaint();
    updateEditor();
  }
  const removeSelected = (target: Selected): void => {
    restore(target);
    selected.delete(target.element);
    target.box.remove();
    target.label.remove();
    for (const [key, change] of styleChanges)
      if (change.targetId === target.id) styleChanges.delete(key);
    updateEditor();
  };
  const addSelected = (element: HTMLElement): void => {
    if (selected.has(element) || selected.size >= 100) return;
    const box = makeBox();
    const label = document.createElement('div');
    label.className = 'label';
    label.textContent = `${element.tagName.toLowerCase()}${
      element.id
        ? `#${element.id}`
        : Array.from(element.classList)
            .slice(0, 2)
            .map((name) => `.${name}`)
            .join('')
    }`;
    selected.set(element, { id: crypto.randomUUID(), element, box, label, baseline: new Map() });
    canvas.append(box, label);
    repaint();
    updateEditor();
  };
  const hit = (x: number, y: number): HTMLElement | null => {
    for (const candidate of document.elementsFromPoint(x, y))
      if (
        candidate instanceof HTMLElement &&
        !isOverlayTarget(candidate) &&
        candidate !== document.body &&
        candidate !== document.documentElement
      )
        return candidate;
    return null;
  };
  const inside = (rect: BrowserAnnotationRect, x: number, y: number) =>
    x >= rect.x && x <= rect.x + rect.width && y >= rect.y && y <= rect.y + rect.height;
  const eraseAt = (x: number, y: number): void => {
    const element = Array.from(selected.values())
      .reverse()
      .find((target) => inside(elementRect(target.element), x, y));
    if (element) return removeSelected(element);
    const region = regions.find((target) => inside(target.rect, x, y));
    if (region) regions.splice(regions.indexOf(region), 1);
    else {
      const stroke = strokes.find((target) => inside(target.bounds, x, y));
      if (stroke) {
        strokes.splice(strokes.indexOf(stroke), 1);
        svg.querySelector(`[data-stroke-id="${CSS.escape(stroke.id)}"]`)?.remove();
      }
    }
    updateEditor();
  };
  const selectRegion = (rect: BrowserAnnotationRect): number => {
    const candidates = Array.from(document.querySelectorAll<HTMLElement>('body *'))
      .filter((element) => {
        if (isOverlayTarget(element)) return false;
        const bounds = element.getBoundingClientRect();
        return (
          bounds.width >= 2 &&
          bounds.height >= 2 &&
          inside(rect, bounds.left + bounds.width / 2, bounds.top + bounds.height / 2) &&
          (!element.children.length || element.matches('button,a,[role="button"]'))
        );
      })
      .sort((left, right) => {
        const a = left.getBoundingClientRect();
        const b = right.getBoundingClientRect();
        return a.width * a.height - b.width * b.height;
      })
      .slice(0, 20);
    for (const element of candidates) addSelected(element);
    return candidates.length;
  };
  const suppress = (event: Event): void => {
    event.preventDefault();
    event.stopImmediatePropagation();
  };
  const suppressPageClick = (event: Event): void => {
    if (!isOverlayTarget(event.target)) suppress(event);
  };
  const pointerMove = (event: PointerEvent): void => {
    if (isOverlayTarget(event.target)) {
      hoverBox.style.display = 'none';
      return;
    }
    if (tool === 'select' && !start) {
      const element = hit(event.clientX, event.clientY);
      if (element) positionBox(hoverBox, elementRect(element));
      else hoverBox.style.display = 'none';
      return;
    }
    hoverBox.style.display = 'none';
    if (tool === 'marquee' && start)
      positionBox(marqueeBox, dragRect(start, { x: event.clientX, y: event.clientY }));
    if (tool === 'draw' && drawing && drawing.stroke.points.length < 10_000) {
      drawing.stroke.points.push({ x: event.clientX, y: event.clientY });
      drawing.stroke.bounds = unionRects(
        drawing.stroke.points.map((point) => ({
          x: point.x,
          y: point.y,
          width: drawing!.stroke.width,
          height: drawing!.stroke.width,
        })),
      )!;
      drawing.node.setAttribute(
        'points',
        drawing.stroke.points.map((point) => `${point.x},${point.y}`).join(' '),
      );
    }
  };
  const pointerDown = (event: PointerEvent): void => {
    if (event.button !== 0 || isOverlayTarget(event.target)) return;
    suppress(event);
    if (tool === 'select') {
      const element = hit(event.clientX, event.clientY);
      if (!element) return;
      const existing = selected.get(element);
      if (existing) removeSelected(existing);
      else {
        if (!event.shiftKey) for (const target of [...selected.values()]) removeSelected(target);
        addSelected(element);
      }
      return;
    }
    if (tool === 'erase') return eraseAt(event.clientX, event.clientY);
    start = { x: event.clientX, y: event.clientY };
    if (tool === 'draw' && strokes.length < 100) {
      const strokeWidth = 4;
      const stroke: BrowserAnnotation['strokes'][number] = {
        id: crypto.randomUUID(),
        color: input.theme['--primary'] || 'currentColor',
        width: strokeWidth,
        points: [start],
        bounds: { x: start.x, y: start.y, width: strokeWidth, height: strokeWidth },
      };
      const node = document.createElementNS('http://www.w3.org/2000/svg', 'polyline');
      node.dataset.strokeId = stroke.id;
      node.setAttribute('fill', 'none');
      node.setAttribute('stroke', stroke.color);
      node.setAttribute('stroke-width', String(strokeWidth));
      node.setAttribute('stroke-linecap', 'round');
      node.setAttribute('stroke-linejoin', 'round');
      svg.appendChild(node);
      strokes.push(stroke);
      drawing = { stroke, node };
    }
  };
  const pointerUp = (event: PointerEvent): void => {
    if (!start) return;
    suppress(event);
    if (tool === 'marquee') {
      const rect = dragRect(start, { x: event.clientX, y: event.clientY });
      marqueeBox.style.display = 'none';
      if (rect.width >= 3 && rect.height >= 3 && selectRegion(rect) === 0 && regions.length < 100)
        regions.push({ id: crypto.randomUUID(), rect });
    } else if (tool === 'draw' && drawing && drawing.stroke.points.length < 2) {
      strokes.splice(strokes.indexOf(drawing.stroke), 1);
      drawing.node.remove();
    }
    start = null;
    drawing = null;
    updateEditor();
  };
  const keyDown = (event: KeyboardEvent): void => {
    if (event.key === 'Escape') {
      suppress(event);
      stop(true);
      return;
    }
    if (
      isOverlayTarget(event.target) ||
      event.metaKey ||
      event.ctrlKey ||
      event.altKey ||
      event.isComposing
    )
      return;
    const next = ({ v: 'select', r: 'marquee', d: 'draw', e: 'erase' } as const)[
      event.key.toLowerCase() as 'v'
    ];
    if (next) {
      suppress(event);
      tool = next;
      refreshTools();
    }
  };
  function stop(notify: boolean): void {
    if (finished) return;
    finished = true;
    for (const target of selected.values()) restore(target);
    removeEventListener('pointermove', pointerMove, true);
    removeEventListener('pointerdown', pointerDown, true);
    removeEventListener('pointerup', pointerUp, true);
    removeEventListener('click', suppressPageClick, true);
    removeEventListener('keydown', keyDown, true);
    removeEventListener('scroll', repaint, true);
    removeEventListener('resize', repaint);
    host.remove();
    if (activeSession?.id === input.sessionId) activeSession = null;
    if (notify)
      ipcRenderer.send(BROWSER_ANNOTATION_CHANNELS.cancelled, { sessionId: input.sessionId });
  }
  async function submitAnnotation(): Promise<void> {
    if (submitting || selected.size + regions.length + strokes.length === 0) return;
    submitting = true;
    toolbar.style.display = 'none';
    editor.style.display = 'none';
    hoverBox.style.display = 'none';
    const elements = await Promise.all(Array.from(selected.values(), captureElement));
    if (finished) return;
    const cropRect = unionRects([
      ...elements.map((element) => element.rect),
      ...regions.map((region) => region.rect),
      ...strokes.map((stroke) => stroke.bounds),
    ]);
    const annotation: BrowserAnnotation = {
      id: crypto.randomUUID(),
      pageUrl: location.href.slice(0, 16_384),
      pageTitle: document.title.trim().slice(0, 2_000) || null,
      comment: comment.value.trim(),
      elements,
      regions: [...regions],
      strokes: [...strokes],
      styleChanges: [...styleChanges.values()],
      screenshot: null,
      createdAt: new Date().toISOString(),
    };
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        if (!finished)
          ipcRenderer.send(BROWSER_ANNOTATION_CHANNELS.submit, {
            sessionId: input.sessionId,
            annotation,
            cropRect,
          });
      }),
    );
  }
  adjust.onclick = () => {
    stylePanel.dataset.open = String(stylePanel.dataset.open !== 'true');
    const first = selected.values().next().value as Selected | undefined;
    if (first)
      for (const [property, field] of inputs)
        field.value = getComputedStyle(first.element).getPropertyValue(property).trim();
    updateEditor();
  };
  submit.onclick = () => void submitAnnotation();
  comment.addEventListener('keydown', (event) => {
    event.stopPropagation();
    if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
      event.preventDefault();
      void submitAnnotation();
    }
  });
  addEventListener('pointermove', pointerMove, { capture: true, passive: false });
  addEventListener('pointerdown', pointerDown, { capture: true, passive: false });
  addEventListener('pointerup', pointerUp, { capture: true, passive: false });
  addEventListener('click', suppressPageClick, { capture: true, passive: false });
  addEventListener('keydown', keyDown, true);
  addEventListener('scroll', repaint, { capture: true, passive: true });
  addEventListener('resize', repaint, { passive: true });
  document.documentElement.appendChild(host);
  refreshTools();
  activeSession = { id: input.sessionId, stop };
  ipcRenderer.send(BROWSER_ANNOTATION_CHANNELS.ready, { sessionId: input.sessionId });
}

ipcRenderer.on(
  BROWSER_ANNOTATION_CHANNELS.bootstrap,
  (_event, message: { sessionId?: unknown }) => {
    if (typeof message?.sessionId === 'string')
      ipcRenderer.send(BROWSER_ANNOTATION_CHANNELS.bootstrapReady, {
        sessionId: message.sessionId,
        version: BROWSER_ANNOTATION_PROTOCOL_VERSION,
      });
  },
);
ipcRenderer.on(
  BROWSER_ANNOTATION_CHANNELS.start,
  (_event, input: BrowserPickInput & { sessionId: string }) => {
    try {
      startAnnotation(input);
    } catch (error) {
      ipcRenderer.send(BROWSER_ANNOTATION_CHANNELS.failed, {
        sessionId: input.sessionId,
        message: error instanceof Error ? error.message : String(error),
      });
    }
  },
);
ipcRenderer.on(BROWSER_ANNOTATION_CHANNELS.stop, (_event, message: { sessionId?: unknown }) => {
  const session = activeSession;
  if (session && session.id === message?.sessionId) session.stop(false);
});
ipcRenderer.on(BROWSER_ANNOTATION_CHANNELS.captured, (_event, message: { sessionId?: unknown }) => {
  const session = activeSession;
  if (session && session.id === message?.sessionId) session.stop(false);
});
