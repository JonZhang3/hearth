import type { BrowserAnnotation, ChatContext } from '@hearth/contracts';

/** Keeps page URLs useful for navigation without forwarding query credentials or fragments. */
export function browserAnnotationUrl(raw: string): string {
  try {
    const url = new URL(raw);
    if (url.protocol === 'about:') return url.href === 'about:blank' ? 'about:blank' : '';
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return '';
    url.username = '';
    url.password = '';
    url.search = '';
    url.hash = '';
    return url.toString();
  } catch {
    return '';
  }
}

function inline(value: string, limit = 512): string {
  return value
    .replace(/[\u0000-\u001f\u007f]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
    .slice(0, limit);
}

function pageHeading(url: string): string {
  try {
    return new URL(url).pathname || '/';
  } catch {
    return url || 'current page';
  }
}

function rectText(rect: { x: number; y: number; width: number; height: number }): string {
  return `x=${Math.round(rect.x)}, y=${Math.round(rect.y)}, ${Math.round(rect.width)}x${Math.round(rect.height)}`;
}

function markdownCode(value: string): string {
  const content = inline(value, 4_096);
  const longestRun = Math.max(0, ...[...content.matchAll(/`+/g)].map(([run]) => run.length));
  const marker = '`'.repeat(longestRun + 1);
  const padding = content.startsWith('`') || content.endsWith('`') ? ' ' : '';
  return `${marker}${padding}${content}${padding}${marker}`;
}

function annotationHeading(annotation: BrowserAnnotation): string {
  const first = annotation.elements[0];
  if (!first)
    return annotation.regions.length ? 'region' : annotation.strokes.length ? 'drawing' : 'page';
  const component = first.componentName ? `${inline(first.componentName, 120)} ` : '';
  const snippet = inline(first.text, 60);
  return `${component}${inline(first.tagName, 128)}${snippet ? ` "${snippet}"` : ''}`.replace(
    /([\\`*_{}\[\]<>#&])/g,
    '\\$1',
  );
}

const KEY_STYLE_PROPERTIES = new Set([
  'display',
  'position',
  'width',
  'height',
  'margin',
  'padding',
  'color',
  'background-color',
  'border',
  'border-radius',
  'font-family',
  'font-size',
  'font-weight',
  'line-height',
  'text-align',
  'z-index',
]);

function elementStyleLines(styles: string): string[] {
  const lines: string[] = [];
  for (const raw of styles.split(/\r?\n/)) {
    const match = raw.trim().match(/^([a-z-]+):\s*(.*?)\s*;?$/i);
    if (!match) continue;
    const property = match[1]!.toLowerCase();
    const value = inline(match[2]!.replace(/;$/, ''), 512).replace(
      /url\([^)]*\)/gi,
      'url([omitted])',
    );
    if (!KEY_STYLE_PROPERTIES.has(property) || !value || value === 'auto' || value === 'normal')
      continue;
    if (
      (property === 'position' && value === 'static') ||
      (property === 'display' && value === 'inline')
    )
      continue;
    if (property === 'background-color' && value === 'rgba(0, 0, 0, 0)') continue;
    lines.push(`- ${property}: ${value}`);
  }
  return lines;
}

function formatAnnotationForAgent(annotation: BrowserAnnotation, screenshot?: string): string[] {
  const lines: string[] = [];
  for (const [index, element] of annotation.elements.entries()) {
    if (index > 0) lines.push('');
    if (annotation.elements.length > 1)
      lines.push(`**Element ${index + 1}:** ${inline(element.tagName, 128)}`);
    lines.push(`**Selector:** ${markdownCode(element.selector)}`);
    if (element.domSelector && element.domSelector !== element.selector)
      lines.push(`**Location:** ${markdownCode(element.domSelector)}`);
    if (
      element.componentName &&
      (index > 0 || inline(element.componentName) !== inline(element.componentName, 120))
    )
      lines.push(`**Component:** ${inline(element.componentName)}`);
    if (element.source?.fileName)
      lines.push(
        `**Source:** ${inline(element.source.fileName, 1024)}${element.source.lineNumber ? `:${element.source.lineNumber}` : ''}`,
      );
    lines.push(`**Bounds:** ${rectText(element.rect)}`);
    const detailText = inline(element.text, 1_000);
    if (detailText && (index > 0 || detailText !== inline(element.text, 60)))
      lines.push(`**Text:** ${detailText}`);
    const classes = element.styles.match(/^className:\s*(.+)$/m)?.[1];
    if (classes) lines.push(`**Classes:** ${markdownCode(classes)}`);
    const styles = elementStyleLines(element.styles);
    if (styles.length) lines.push('**Computed styles:**', ...styles);
  }
  annotation.regions.forEach((region, index) =>
    lines.push(`**Region ${index + 1}:** ${rectText(region.rect)}`),
  );
  annotation.strokes.forEach((stroke, index) =>
    lines.push(`**Drawing ${index + 1}:** ${rectText(stroke.bounds)}`),
  );
  for (const change of annotation.styleChanges.slice(0, 50))
    lines.push(
      `**Style change:** ${inline(change.selector ?? change.targetId)} { ${inline(change.property, 128)}: ${inline(change.value, 512)} }`,
    );
  if (screenshot && annotation.screenshot) {
    if (lines.length) lines.push('');
    lines.push(`**Viewport:** ${annotation.screenshot.width}x${annotation.screenshot.height}`);
    lines.push(`**Screenshot:** ${screenshot}`);
  }
  const feedback = annotation.comment
    .replace(/[\u0000-\u0009\u000b-\u001f\u007f]/g, '')
    .trim()
    .slice(0, 16_384);
  if (feedback) {
    lines.push('', '**Feedback:**');
    lines.push(...feedback.split('\n').map((line) => (line ? `> ${line}  ` : '>')));
  }
  return lines;
}

/** Formats one Browser annotation without embedding screenshot bytes. */
export function formatBrowserAnnotationContext(annotation: BrowserAnnotation): {
  label: string;
  text: string;
} {
  const first = annotation.elements[0];
  const label =
    annotation.comment ||
    first?.componentName ||
    first?.selector ||
    annotation.pageTitle ||
    'Browser annotation';
  const lines: string[] = [];
  for (const [index, element] of annotation.elements.entries()) {
    lines.push(
      `Element ${index + 1}: ${inline(element.tagName, 128)} ${inline(element.selector, 1024)}`,
    );
    if (element.componentName) lines.push(`Component: ${inline(element.componentName)}`);
    if (element.source?.fileName)
      lines.push(
        `Source: ${inline(element.source.fileName, 1024)}${element.source.lineNumber ? `:${element.source.lineNumber}` : ''}`,
      );
    lines.push(`Bounds: ${rectText(element.rect)}`);
    if (element.text) lines.push(`Text: ${inline(element.text, 1000)}`);
    if (element.styles) {
      const styles = inline(element.styles, 1500).replace(/url\([^)]*\)/gi, 'url([omitted])');
      lines.push(`Styles: ${styles}`);
    }
  }
  annotation.regions.forEach((region, index) =>
    lines.push(`Region ${index + 1}: ${rectText(region.rect)}`),
  );
  annotation.strokes.forEach((stroke, index) =>
    lines.push(`Drawing ${index + 1}: ${rectText(stroke.bounds)}`),
  );
  for (const change of annotation.styleChanges.slice(0, 50))
    lines.push(
      `Style change: ${inline(change.selector ?? change.targetId)} { ${inline(change.property, 128)}: ${inline(change.value, 512)} }`,
    );
  return { label: inline(label, 512), text: lines.join('\n').slice(0, 60_000) };
}

/** Keeps the visible comment and provider context in sync after Composer edits. */
export function browserAnnotationText(baseText: string, comment: string): string {
  const feedback = comment
    .replace(/[\u0000-\u0009\u000b-\u001f\u007f]/g, '')
    .trim()
    .slice(0, 16_384);
  return [`Feedback: ${feedback}`, baseText].filter(Boolean).join('\n');
}

export function createBrowserAnnotationChatContext(annotation: BrowserAnnotation): ChatContext {
  const selection = {
    id: annotation.id,
    sourceTabId: annotation.sourceTabId,
    pageUrl: annotation.pageUrl,
    pageTitle: annotation.pageTitle,
    comment: annotation.comment,
    elements: annotation.elements,
    regions: annotation.regions,
    strokes: annotation.strokes,
    styleChanges: annotation.styleChanges,
    createdAt: annotation.createdAt,
  };
  const base = formatBrowserAnnotationContext(annotation);
  const targetLabel =
    annotation.elements[0]?.tagName ??
    (annotation.regions.length ? 'region' : annotation.strokes.length ? 'drawing' : 'page');
  const pageUrl = browserAnnotationUrl(annotation.pageUrl);
  return {
    id: crypto.randomUUID(),
    kind: 'browser',
    label: (annotation.comment || base.label).slice(0, 512),
    text: browserAnnotationText(base.text, annotation.comment),
    browserAnnotation: {
      comment: annotation.comment,
      targetLabel,
      baseText: base.text,
      ...(annotation.sourceTabId ? { sourceTabId: annotation.sourceTabId } : {}),
      selection,
      pageUrl,
      ...(annotation.pageTitle ? { pageTitle: inline(annotation.pageTitle, 2000) } : {}),
      ...(annotation.screenshot
        ? { viewport: { width: annotation.screenshot.width, height: annotation.screenshot.height } }
        : {}),
    },
  };
}

export function editBrowserAnnotationChatContext(
  context: ChatContext,
  comment: string,
): ChatContext {
  const annotation = context.browserAnnotation;
  if (!annotation) return context;
  return {
    ...context,
    label: (comment || annotation.targetLabel).slice(0, 512),
    text: browserAnnotationText(annotation.baseText, comment),
    browserAnnotation: {
      ...annotation,
      comment,
      ...(annotation.selection ? { selection: { ...annotation.selection, comment } } : {}),
    },
  };
}

/** Recovers element targets from drafts created before structured selections were stored. */
export function browserAnnotationSelectionForEdit(
  context: ChatContext,
  pageUrl: string,
): Omit<BrowserAnnotation, 'screenshot'> | null {
  const annotation = context.browserAnnotation;
  if (!annotation) return null;
  if (annotation.selection?.elements.length) return annotation.selection;
  if (!annotation.sourceTabId || browserAnnotationUrl(pageUrl) !== annotation.pageUrl) return null;
  const matches = [...annotation.baseText.matchAll(/^Element \d+: ([\w-]+) (.+)$/gm)];
  if (!matches.length) return null;
  const elements = matches.map((match, index) => {
    const following = annotation.baseText.slice(
      match.index! + match[0].length,
      matches[index + 1]?.index ?? annotation.baseText.length,
    );
    const bounds = following.match(/^Bounds: x=(-?\d+), y=(-?\d+), (\d+)x(\d+)$/m);
    return {
      id: crypto.randomUUID(),
      selector: match[2]!,
      tagName: match[1]!,
      htmlPreview: '',
      text: following.match(/^Text: (.*)$/m)?.[1] ?? '',
      componentName: null,
      source: null,
      styles: '',
      rect: bounds
        ? {
            x: Number(bounds[1]),
            y: Number(bounds[2]),
            width: Number(bounds[3]),
            height: Number(bounds[4]),
          }
        : { x: 0, y: 0, width: 0, height: 0 },
    };
  });
  return {
    id: crypto.randomUUID(),
    sourceTabId: annotation.sourceTabId,
    pageUrl,
    pageTitle: annotation.pageTitle ?? null,
    comment: annotation.comment,
    elements,
    regions: [],
    strokes: [],
    styleChanges: [],
    createdAt: new Date().toISOString(),
  };
}

/** Preserves annotation order while adding page headers and screenshot references. */
export function formatBrowserAnnotationsForAgent(
  annotations: readonly BrowserAnnotation[],
  screenshotReference: (index: number) => string | undefined = () => undefined,
): string {
  let lastPage = '';
  let number = 0;
  const lines: string[] = [];
  for (const [index, annotation] of annotations.entries()) {
    const url = browserAnnotationUrl(annotation.pageUrl);
    const pageKey = `${url}\0${annotation.pageTitle ?? ''}\0${annotation.sourceTabId ?? ''}`;
    if (pageKey !== lastPage) {
      lastPage = pageKey;
      number = 0;
      if (lines.length) lines.push('');
      lines.push(
        `## Browser feedback: ${pageHeading(url)}`,
        '',
        `**URL:** ${url || 'unavailable'}`,
      );
      if (annotation.sourceTabId)
        lines.push(`**Browser tab id:** ${inline(annotation.sourceTabId, 256)}`);
      if (annotation.pageTitle) lines.push(`**Title:** ${inline(annotation.pageTitle, 2000)}`);
      lines.push('');
    }
    number += 1;
    lines.push(`### ${number}. ${annotationHeading(annotation)}`);
    lines.push(...formatAnnotationForAgent(annotation, screenshotReference(index)));
    lines.push('');
  }
  return lines.join('\n').trim();
}
