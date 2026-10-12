import { ipcRenderer } from 'electron';
import { getElementContext } from 'react-grab/primitives';
import type {
  BrowserAnnotation,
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
type StyleBaseline = { value: string; priority: string };
type Selected = {
  id: string;
  element: HTMLElement;
  box: HTMLDivElement;
  label: HTMLDivElement;
  baseline: Map<string, StyleBaseline>;
};
let activeSession: {
  id: string;
  setTheme: (theme: BrowserPickInput['theme']) => void;
  stop: (notify: boolean) => void;
  captured: (annotationId: string) => void;
  removeMarker: (annotationId: string) => void;
} | null = null;

/** Converts viewport geometry into the Browser annotation contract. */
function elementRect(element: Element): BrowserAnnotationRect {
  const rect = element.getBoundingClientRect();
  return { x: rect.left, y: rect.top, width: rect.width, height: rect.height };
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
    domSelector: selectorFor(element),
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
  const restoredElements = input.initialAnnotation?.elements.map((item) => {
    try {
      const element = document.querySelector(item.domSelector ?? item.selector);
      return element instanceof HTMLElement && element.tagName.toLowerCase() === item.tagName
        ? element
        : null;
    } catch {
      return null;
    }
  });
  if (
    input.initialAnnotation &&
    (input.initialAnnotation.pageUrl !== location.href || restoredElements?.some((item) => !item))
  )
    throw new Error('The selected elements are no longer available on this page.');
  const zh = input.locale === 'zh-CN';
  const copy = (english: string, chinese: string) => (zh ? chinese : english);
  let finished = false;
  let submitting = false;
  const selected = new Map<HTMLElement, Selected>();
  const styleChanges = new Map<string, BrowserAnnotation['styleChanges'][number]>();
  const savedMarkers = new Map<
    string,
    {
      elements: HTMLElement[];
      annotation: BrowserAnnotation;
      button: HTMLButtonElement;
    }
  >();
  const discardedMarkerIds = new Set<string>();
  let savedMarkerSequence = 0;
  let editingMarkerId: string | null = null;
  let pendingAnnotation: {
    id: string;
    annotation: BrowserAnnotation;
    elements: HTMLElement[];
  } | null = null;

  const host = document.createElement('div');
  host.setAttribute(MARKER, '');
  host.style.cssText = 'position:fixed;inset:0;z-index:2147483646;pointer-events:none';
  // Namespace copied Hearth values so the inspected page cannot supply or override annotation tokens.
  const setTheme = (theme: BrowserPickInput['theme']) => {
    // Hearth omits the optional hover token and uses the original translucent fallback.
    host.style.removeProperty('--hearth-browser-primary-hover');
    for (const [name, value] of Object.entries(theme))
      host.style.setProperty(`--hearth-browser-${name.slice(2)}`, value, 'important');
  };
  setTheme(input.theme);
  const shadow = host.attachShadow({ mode: 'closed' });
  const style = document.createElement('style');
  style.textContent = `
    .annotation-root { all: initial; font: var(--hearth-browser-ui-font-size, 14px) / 1.4 var(--hearth-browser-ui-font-family, system-ui, sans-serif); color: var(--hearth-browser-foreground); }
    * { box-sizing: border-box; }
    button, input, textarea { font: inherit; color: inherit; }
    .chrome { pointer-events: auto; position: fixed; border: 1px solid var(--hearth-browser-border); background: var(--hearth-browser-popover); color: var(--hearth-browser-popover-foreground); box-shadow: 0 14px 38px color-mix(in srgb, var(--hearth-browser-foreground) 20%, transparent); }
    .editor button:focus-visible, .saved-marker:focus-visible { outline: 2px solid var(--hearth-browser-ring); outline-offset: 2px; }
    .editor button { display: inline-flex; align-items: center; justify-content: center; height: 32px; flex: none; border: 0; background: transparent; cursor: pointer; }
    .editor button:hover { background: var(--hearth-browser-accent); color: var(--hearth-browser-accent-foreground); }
    button:disabled { opacity: .45; pointer-events: none; }
    .editor { display: none; width: min(440px, calc(100vw - 16px)); max-height: calc(100vh - 64px); flex-direction: column; overflow: hidden; border-radius: 20px; }
    .row { display: flex; flex: none; align-items: stretch; gap: 8px; padding: 8px; }
    .editor .adjust { width: 28px; height: 28px; align-self: flex-start; border-radius: 50%; color: var(--hearth-browser-muted-foreground); }
    .editor .adjust[aria-expanded=true] { background: var(--hearth-browser-accent); color: var(--hearth-browser-accent-foreground); }
    .editor .adjust svg, .editor .primary svg, .editor .delete svg { width: 16px; height: 16px; }
    .comment { min-height: calc(1lh + 18px); max-height: calc(4lh + 10px); min-width: 0; flex: 1; resize: none; overflow-y: hidden; border: 1px solid var(--hearth-browser-input); border-radius: 10px; background: transparent; padding: 8px 10px 0; outline: none; transition: border-color 150ms, box-shadow 150ms; }
    .comment:focus { border-color: var(--hearth-browser-ring); box-shadow: 0 0 0 3px color-mix(in srgb, var(--hearth-browser-ring) 50%, transparent); }
    .editor .primary { width: 28px; height: 28px; align-self: center; border-radius: 50%; background: var(--hearth-browser-primary); color: var(--hearth-browser-primary-foreground); }
    .editor .primary:hover { background: var(--hearth-browser-primary-hover, color-mix(in srgb, var(--hearth-browser-primary) 90%, transparent)); color: var(--hearth-browser-primary-foreground); }
    .row[data-multiline=true] > .primary { align-self: flex-end; }
    .editor .primary:not([hidden]) { animation: annotation-confirm-enter 160ms cubic-bezier(.2,.8,.2,1) both; }
    @keyframes annotation-confirm-enter { from { opacity: 0; transform: scale(.8); } to { opacity: 1; transform: scale(1); } }
    @media (prefers-reduced-motion: reduce) { .editor .primary:not([hidden]) { animation: none; } }
    .editor button[hidden] { display: none; }
    .editor[data-open=true] .row > .primary { display: none; }
    .styles { display: none; overflow: auto; border-top: 1px solid var(--hearth-browser-border); }
    .editor[data-open=true] .styles { display: block; flex: 0 1 auto; height: min(260px, 45vh); padding: 12px; }
    .style-header { display: flex; justify-content: space-between; color: var(--hearth-browser-muted-foreground); font-weight: 600; }
    .field { display: grid; grid-template-columns: 110px minmax(0, 1fr); align-items: center; gap: 8px; color: var(--hearth-browser-muted-foreground); }
    .field, .style-header { margin-bottom: 8px; }
    .field input { min-width: 0; height: 32px; border: 1px solid var(--hearth-browser-input); border-radius: 8px; background: transparent; padding: 0 10px; outline: none; transition: border-color 150ms, box-shadow 150ms; }
    .field input:focus { border-color: var(--hearth-browser-ring); box-shadow: 0 0 0 3px color-mix(in srgb, var(--hearth-browser-ring) 50%, transparent); }
    .footer { display: none; flex: none; align-items: center; justify-content: space-between; border-top: 1px solid var(--hearth-browser-border); padding: 8px 12px; }
    .editor[data-open=true] .footer, .editor[data-editing=true] .footer { display: flex; }
    .editor[data-editing=true] .row > .primary { display: none; }
    .footer .cancel { border: 1px solid var(--hearth-browser-border); border-radius: 20px; padding: 0 12px; }
    .footer .delete { width: 28px; height: 28px; border-radius: 50%; color: var(--hearth-browser-muted-foreground); }
    .footer .delete:hover { color: var(--hearth-browser-foreground); }
    .footer .actions { display: flex; gap: 8px; margin-left: auto; }
    .footer .save-label { display: none; }
    .editor[data-editing=true] .footer .primary { width: auto; min-width: 64px; padding: 0 14px; border-radius: 20px; }
    .editor[data-editing=true] .footer .primary svg { display: none; }
    .editor[data-editing=true] .footer .save-label { display: inline; font-weight: 600; }
    .label { position: fixed; max-width: min(400px, 80vw); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; border-radius: 5px; background: var(--hearth-browser-primary); color: var(--hearth-browser-primary-foreground); padding: 2px 6px; font-weight: 600; pointer-events: none; z-index: 2; }
    .saved-marker { position: fixed; width: 26px; height: 26px; border: 1px solid var(--hearth-browser-primary-foreground); border-radius: 50%; background: var(--hearth-browser-primary); color: var(--hearth-browser-primary-foreground); box-shadow: 0 2px 8px color-mix(in srgb, var(--hearth-browser-foreground) 25%, transparent); cursor: pointer; pointer-events: auto; z-index: 3; }
    .saved-marker[hidden] { display: none; }
    .saved-review { display: none; position: fixed; max-width: min(320px, calc(100vw - 16px)); max-height: min(40vh, 280px); overflow: auto; border-radius: 10px; padding: 8px 12px; white-space: pre-wrap; overflow-wrap: anywhere; pointer-events: none; z-index: 4; }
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
  canvas.appendChild(hoverBox);
  const markerLayer = document.createElement('div');
  root.appendChild(markerLayer);
  const review = document.createElement('div');
  review.className = 'chrome saved-review';
  root.appendChild(review);

  const editor = document.createElement('div');
  editor.className = 'chrome editor';
  root.appendChild(editor);
  const row = document.createElement('div');
  row.className = 'row';
  editor.appendChild(row);
  const adjust = document.createElement('button');
  adjust.className = 'adjust';
  adjust.title = copy('Adjust styles', '调整样式');
  adjust.setAttribute('aria-label', adjust.title);
  adjust.setAttribute('aria-expanded', 'false');
  adjust.innerHTML =
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="M3 7h18M3 17h18"/><circle cx="8" cy="7" r="2.5" fill="var(--hearth-browser-popover)"/><circle cx="16" cy="17" r="2.5" fill="var(--hearth-browser-popover)"/></svg>';
  row.appendChild(adjust);
  const comment = document.createElement('textarea');
  comment.className = 'comment';
  comment.rows = 1;
  comment.placeholder = copy('Describe the change…', '描述需要修改的内容…');
  comment.maxLength = 16_384;
  row.appendChild(comment);
  const submit = document.createElement('button');
  submit.className = 'primary';
  submit.title = copy('Keep annotation', '保留注释');
  submit.setAttribute('aria-label', submit.title);
  submit.innerHTML =
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m5 12 4 4L19 6"/></svg>';
  submit.hidden = true;
  row.appendChild(submit);
  const stylePanel = document.createElement('div');
  stylePanel.className = 'styles';
  editor.appendChild(stylePanel);
  const styleHeader = document.createElement('div');
  styleHeader.className = 'style-header';
  stylePanel.appendChild(styleHeader);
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
  const footer = document.createElement('div');
  footer.className = 'footer';
  editor.appendChild(footer);
  const deleteAnnotation = document.createElement('button');
  deleteAnnotation.className = 'delete';
  deleteAnnotation.title = copy('Delete annotation', '删除注释');
  deleteAnnotation.setAttribute('aria-label', deleteAnnotation.title);
  deleteAnnotation.innerHTML =
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 6h18M8 6V4h8v2m3 0-1 14H6L5 6m5 4v7m4-7v7"/></svg>';
  deleteAnnotation.hidden = true;
  footer.appendChild(deleteAnnotation);
  const footerActions = document.createElement('div');
  footerActions.className = 'actions';
  footer.appendChild(footerActions);
  const cancel = document.createElement('button');
  cancel.className = 'cancel';
  cancel.textContent = copy('Cancel', '取消');
  footerActions.appendChild(cancel);
  const footerSubmit = document.createElement('button');
  footerSubmit.className = 'primary';
  footerSubmit.title = submit.title;
  footerSubmit.setAttribute('aria-label', submit.title);
  footerSubmit.innerHTML = submit.innerHTML;
  const saveLabel = document.createElement('span');
  saveLabel.className = 'save-label';
  saveLabel.textContent = copy('Save', '保存');
  footerSubmit.appendChild(saveLabel);
  footerSubmit.hidden = true;
  footerActions.appendChild(footerSubmit);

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
    for (const [id, { elements, button }] of savedMarkers) {
      const element = elements[0];
      if (!element) continue;
      const rect = element.getBoundingClientRect();
      button.hidden =
        id === editingMarkerId || !element.isConnected || rect.width === 0 || rect.height === 0;
      if (!button.hidden) {
        button.style.left = `${Math.max(4, Math.min(rect.left, innerWidth - 30))}px`;
        button.style.top = `${Math.max(4, Math.min(rect.top, innerHeight - 30))}px`;
      }
    }
  };
  const updateEditor = (): void => {
    editor.style.display = selected.size && !submitting ? 'flex' : 'none';
    adjust.disabled = selected.size === 0;
    if (!selected.size) return;
    const first = selected.values().next().value as Selected | undefined;
    styleHeader.textContent = first
      ? `<${first.element.tagName.toLowerCase()}>${selected.size > 1 ? ` +${selected.size - 1}` : ''}`
      : '';
    const bounds = unionRects(Array.from(selected.keys(), elementRect));
    if (!bounds) return;
    const margin = 8;
    const width = Math.min(440, innerWidth - margin * 2);
    const height = editor.offsetHeight;
    editor.style.left = `${Math.max(margin, Math.min(bounds.x + bounds.width - width, innerWidth - width - margin))}px`;
    const below = bounds.y + bounds.height + margin;
    const preferredTop =
      below + height <= innerHeight - margin ? below : bounds.y - height - margin;
    editor.style.top = `${Math.max(52, Math.min(preferredTop, innerHeight - height - margin))}px`;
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
  const addSelected = (element: HTMLElement, id: string = crypto.randomUUID()): void => {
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
    selected.set(element, { id, element, box, label, baseline: new Map() });
    canvas.append(box, label);
    repaint();
    updateEditor();
  };
  const clearSelection = (): void => {
    for (const target of selected.values()) {
      restore(target);
      target.box.remove();
      target.label.remove();
    }
    selected.clear();
    styleChanges.clear();
  };
  const cancelMarkerEdit = (): void => {
    clearSelection();
    editingMarkerId = null;
    editor.dataset.editing = 'false';
    editor.dataset.open = 'false';
    adjust.setAttribute('aria-expanded', 'false');
    deleteAnnotation.hidden = true;
    footerSubmit.setAttribute('aria-label', submit.title);
    footerSubmit.title = submit.title;
    comment.value = '';
    comment.style.height = '';
    comment.style.overflowY = 'hidden';
    submit.hidden = true;
    footerSubmit.hidden = true;
    row.dataset.multiline = 'false';
    review.style.display = 'none';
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
  const suppress = (event: Event): void => {
    event.preventDefault();
    event.stopImmediatePropagation();
  };
  const suppressPageClick = (event: Event): void => {
    if (!isOverlayTarget(event.target)) suppress(event);
  };
  const pointerMove = (event: PointerEvent): void => {
    if (submitting || editingMarkerId || isOverlayTarget(event.target)) {
      hoverBox.style.display = 'none';
      return;
    }
    const element = hit(event.clientX, event.clientY);
    if (element) positionBox(hoverBox, elementRect(element));
    else hoverBox.style.display = 'none';
  };
  const pointerDown = (event: PointerEvent): void => {
    if (event.button !== 0 || isOverlayTarget(event.target) || submitting) return;
    suppress(event);
    if (editingMarkerId) return;
    review.style.display = 'none';
    const element = hit(event.clientX, event.clientY);
    if (!element) return;
    const existing = selected.get(element);
    if (existing) removeSelected(existing);
    else {
      if (!event.shiftKey) for (const target of [...selected.values()]) removeSelected(target);
      addSelected(element);
      comment.focus({ preventScroll: true });
    }
  };
  const keyDown = (event: KeyboardEvent): void => {
    if (event.key === 'Escape') {
      suppress(event);
      stop(true);
    }
  };
  function stop(notify: boolean): void {
    if (finished) return;
    finished = true;
    for (const target of selected.values()) restore(target);
    removeEventListener('pointermove', pointerMove, true);
    removeEventListener('pointerdown', pointerDown, true);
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
    if (submitting || !comment.value.trim() || selected.size === 0) return;
    submitting = true;
    editor.style.display = 'none';
    hoverBox.style.display = 'none';
    markerLayer.style.display = 'none';
    review.style.display = 'none';
    const elements = await Promise.all(Array.from(selected.values(), captureElement));
    if (finished) return;
    const annotationId = editingMarkerId ?? input.initialAnnotation?.id ?? crypto.randomUUID();
    const annotation: BrowserAnnotation = {
      id: annotationId,
      sourceTabId: input.tabId,
      pageUrl: location.href.slice(0, 16_384),
      pageTitle: document.title.trim().slice(0, 2_000) || null,
      comment: comment.value.trim(),
      elements,
      regions: [],
      strokes: [],
      styleChanges: [...styleChanges.values()],
      screenshot: null,
      createdAt: new Date().toISOString(),
    };
    pendingAnnotation = {
      id: annotationId,
      annotation,
      elements: [...selected.keys()],
    };
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        if (!finished)
          ipcRenderer.send(BROWSER_ANNOTATION_CHANNELS.submit, {
            sessionId: input.sessionId,
            annotation,
            viewportRect: { x: 0, y: 0, width: innerWidth, height: innerHeight },
          });
      }),
    );
  }
  adjust.onclick = () => {
    const open = editor.dataset.open !== 'true';
    editor.dataset.open = String(open);
    adjust.setAttribute('aria-expanded', String(open));
    const first = selected.values().next().value as Selected | undefined;
    if (open && first)
      for (const [property, field] of inputs)
        field.value = getComputedStyle(first.element).getPropertyValue(property).trim();
    updateEditor();
  };
  submit.onclick = () => void submitAnnotation();
  footerSubmit.onclick = submit.onclick;
  cancel.onclick = () => (editingMarkerId ? cancelMarkerEdit() : stop(true));
  deleteAnnotation.onclick = () => {
    const id = editingMarkerId;
    if (!id || !savedMarkers.has(id)) return;
    savedMarkers.get(id)?.button.remove();
    savedMarkers.delete(id);
    cancelMarkerEdit();
    ipcRenderer.send(BROWSER_ANNOTATION_CHANNELS.deleted, {
      sessionId: input.sessionId,
      annotationId: id,
    });
  };
  const resizeComment = (): void => {
    comment.style.height = 'auto';
    const computed = getComputedStyle(comment);
    const lineHeight = Number.parseFloat(computed.lineHeight);
    const chrome =
      Number.parseFloat(computed.paddingTop) +
      Number.parseFloat(computed.paddingBottom) +
      Number.parseFloat(computed.borderTopWidth) +
      Number.parseFloat(computed.borderBottomWidth);
    const maxHeight = lineHeight * 4 + chrome;
    row.dataset.multiline = String(comment.scrollHeight > lineHeight + chrome + 2);
    comment.style.height = `${Math.min(comment.scrollHeight + 2, maxHeight)}px`;
    comment.style.overflowY = comment.scrollHeight + 2 > maxHeight ? 'auto' : 'hidden';
    updateEditor();
  };
  const showSavedReview = (id: string): void => {
    const saved = savedMarkers.get(id);
    if (!saved || editingMarkerId) return;
    const rect = saved.button.getBoundingClientRect();
    review.dataset.annotationId = id;
    review.textContent = saved.annotation.comment;
    review.style.left = `${Math.max(8, Math.min(rect.left, innerWidth - 328))}px`;
    review.style.display = 'block';
    const below = rect.bottom + 6;
    review.style.top = `${below + review.offsetHeight <= innerHeight - 8 ? below : Math.max(8, rect.top - review.offsetHeight - 6)}px`;
  };
  const openSavedMarker = (id: string): void => {
    const saved = savedMarkers.get(id);
    if (
      !saved ||
      submitting ||
      saved.elements.length !== saved.annotation.elements.length ||
      saved.elements.some((element) => !element.isConnected)
    )
      return;
    clearSelection();
    editingMarkerId = id;
    editor.dataset.editing = 'true';
    editor.dataset.open = 'false';
    adjust.setAttribute('aria-expanded', 'false');
    deleteAnnotation.hidden = false;
    footerSubmit.setAttribute('aria-label', saveLabel.textContent ?? submit.title);
    footerSubmit.title = saveLabel.textContent ?? submit.title;
    review.style.display = 'none';
    saved.elements.forEach((element, index) => {
      if (element.isConnected) addSelected(element, saved.annotation.elements[index]?.id);
    });
    if (!selected.size) {
      cancelMarkerEdit();
      return;
    }
    for (const change of saved.annotation.styleChanges) {
      const target = [...selected.values()].find(
        ({ id: targetId }) => targetId === change.targetId,
      );
      if (!target || !CSS.supports(change.property, change.value)) continue;
      target.baseline.set(change.property, {
        value: target.element.style.getPropertyValue(change.property),
        priority: target.element.style.getPropertyPriority(change.property),
      });
      target.element.style.setProperty(change.property, change.value, 'important');
      styleChanges.set(`${change.targetId}:${change.property}`, change);
    }
    comment.value = saved.annotation.comment;
    submit.hidden = !comment.value.trim();
    footerSubmit.hidden = submit.hidden;
    resizeComment();
    repaint();
    updateEditor();
    comment.focus({ preventScroll: true });
  };
  comment.addEventListener('input', () => {
    const empty = !comment.value.trim();
    submit.hidden = empty;
    footerSubmit.hidden = empty;
    resizeComment();
  });
  comment.addEventListener('keydown', (event) => {
    event.stopPropagation();
    if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
      event.preventDefault();
      void submitAnnotation();
    }
  });
  addEventListener('pointermove', pointerMove, { capture: true, passive: false });
  addEventListener('pointerdown', pointerDown, { capture: true, passive: false });
  addEventListener('click', suppressPageClick, { capture: true, passive: false });
  addEventListener('keydown', keyDown, true);
  addEventListener('scroll', repaint, { capture: true, passive: true });
  addEventListener('resize', repaint, { passive: true });
  document.documentElement.appendChild(host);
  if (input.initialAnnotation) {
    comment.value = input.initialAnnotation.comment;
    submit.hidden = !comment.value.trim();
    footerSubmit.hidden = submit.hidden;
    input.initialAnnotation.elements.forEach((item, index) => {
      const element = restoredElements?.[index];
      if (element) addSelected(element, item.id);
    });
    for (const change of input.initialAnnotation.styleChanges) {
      const target = [...selected.values()].find(({ id }) => id === change.targetId);
      if (!target || !CSS.supports(change.property, change.value)) continue;
      target.baseline.set(change.property, {
        value: target.element.style.getPropertyValue(change.property),
        priority: target.element.style.getPropertyPriority(change.property),
      });
      target.element.style.setProperty(change.property, change.value, 'important');
      styleChanges.set(`${change.targetId}:${change.property}`, change);
    }
    resizeComment();
    repaint();
    updateEditor();
    comment.focus();
  }
  activeSession = {
    setTheme,
    id: input.sessionId,
    stop,
    captured: (annotationId) => {
      if (!submitting || pendingAnnotation?.id !== annotationId) return;
      const saved = pendingAnnotation;
      if (!discardedMarkerIds.delete(saved.id)) {
        const existing = savedMarkers.get(saved.id);
        const button = existing?.button ?? document.createElement('button');
        button.className = 'saved-marker';
        if (!existing) button.textContent = String(++savedMarkerSequence);
        button.setAttribute(
          'aria-label',
          `${copy('Annotation', '注释')} ${button.textContent}: ${saved.annotation.comment}`,
        );
        button.onpointerenter = () => showSavedReview(saved.id);
        button.onpointerleave = () => (review.style.display = 'none');
        button.onfocus = () => showSavedReview(saved.id);
        button.onblur = () => (review.style.display = 'none');
        button.onclick = () => openSavedMarker(saved.id);
        savedMarkers.set(saved.id, {
          elements: saved.elements,
          annotation: saved.annotation,
          button,
        });
        if (!existing) markerLayer.appendChild(button);
      }
      clearSelection();
      editingMarkerId = null;
      editor.dataset.editing = 'false';
      deleteAnnotation.hidden = true;
      footerSubmit.setAttribute('aria-label', submit.title);
      footerSubmit.title = submit.title;
      pendingAnnotation = null;
      comment.value = '';
      comment.style.height = '';
      comment.style.overflowY = 'hidden';
      submit.hidden = true;
      footerSubmit.hidden = true;
      editor.dataset.open = 'false';
      adjust.setAttribute('aria-expanded', 'false');
      row.dataset.multiline = 'false';
      markerLayer.style.display = '';
      submitting = false;
      repaint();
      updateEditor();
    },
    removeMarker: (annotationId) => {
      if (pendingAnnotation?.id === annotationId) discardedMarkerIds.add(annotationId);
      if (editingMarkerId === annotationId) cancelMarkerEdit();
      savedMarkers.get(annotationId)?.button.remove();
      savedMarkers.delete(annotationId);
      if (review.dataset.annotationId === annotationId) review.style.display = 'none';
    },
  };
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
ipcRenderer.on(
  BROWSER_ANNOTATION_CHANNELS.theme,
  (_event, message: { sessionId?: string; theme: BrowserPickInput['theme'] }) => {
    const session = activeSession;
    if (session && session.id === message.sessionId) session.setTheme(message.theme);
  },
);
ipcRenderer.on(BROWSER_ANNOTATION_CHANNELS.stop, (_event, message: { sessionId?: unknown }) => {
  const session = activeSession;
  if (session && session.id === message?.sessionId) session.stop(false);
});
ipcRenderer.on(
  BROWSER_ANNOTATION_CHANNELS.captured,
  (_event, message: { sessionId?: unknown; annotationId?: unknown }) => {
    const session = activeSession;
    if (session && session.id === message?.sessionId && typeof message.annotationId === 'string')
      session.captured(message.annotationId);
  },
);
ipcRenderer.on(
  BROWSER_ANNOTATION_CHANNELS.removeMarker,
  (_event, message: { sessionId?: unknown; annotationId?: unknown }) => {
    const session = activeSession;
    if (session && session.id === message?.sessionId && typeof message.annotationId === 'string')
      session.removeMarker(message.annotationId);
  },
);
