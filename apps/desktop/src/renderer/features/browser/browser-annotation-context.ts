import type { BrowserAnnotation, ChatContext } from '@hearth/contracts';

/** Formats one Browser annotation for the agent without embedding its screenshot bytes. */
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
  const lines = ['Browser annotation:', `URL: ${annotation.pageUrl}`];
  if (annotation.pageTitle) lines.push(`Title: ${annotation.pageTitle}`);
  if (annotation.comment) lines.push(`Comment: ${annotation.comment}`);
  for (const [index, element] of annotation.elements.entries()) {
    lines.push(`Element ${index + 1}: ${element.selector}`, `Tag: ${element.tagName}`);
    if (element.componentName) lines.push(`Component: ${element.componentName}`);
    if (element.source?.fileName)
      lines.push(
        `Source: ${element.source.fileName}${element.source.lineNumber ? `:${element.source.lineNumber}` : ''}`,
      );
    if (element.text) lines.push(`Text: ${element.text}`);
    if (element.htmlPreview) lines.push(`HTML: ${element.htmlPreview}`);
  }
  if (annotation.regions.length) lines.push(`Regions: ${annotation.regions.length}`);
  if (annotation.strokes.length) lines.push(`Drawings: ${annotation.strokes.length}`);
  for (const change of annotation.styleChanges)
    lines.push(
      `Style: ${change.selector ?? change.targetId} { ${change.property}: ${change.value} }`,
    );
  return { label: label.slice(0, 512), text: lines.join('\n').slice(0, 64_000) };
}

/** Keeps the visible comment and the provider context in sync after Composer edits. */
export function browserAnnotationText(baseText: string, comment: string): string {
  if (!comment) return baseText;
  const firstLineEnd = baseText.indexOf('\n');
  return firstLineEnd < 0
    ? `${baseText}\nComment: ${comment}`
    : `${baseText.slice(0, firstLineEnd)}\nComment: ${comment}${baseText.slice(firstLineEnd)}`;
}

export function createBrowserAnnotationChatContext(annotation: BrowserAnnotation): ChatContext {
  const base = formatBrowserAnnotationContext({ ...annotation, comment: '' });
  const targetLabel =
    annotation.elements[0]?.tagName ??
    (annotation.regions.length ? 'region' : annotation.strokes.length ? 'drawing' : 'page');
  return {
    id: crypto.randomUUID(),
    kind: 'browser',
    label: (annotation.comment || base.label).slice(0, 512),
    text: browserAnnotationText(base.text, annotation.comment),
    browserAnnotation: { comment: annotation.comment, targetLabel, baseText: base.text },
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
    browserAnnotation: { ...annotation, comment },
  };
}
