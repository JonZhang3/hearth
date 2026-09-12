/** Extracts a complete explicit plan while ignoring tags inside fenced code examples. */
export function splitProposedPlan(content: string): { plan: string; before: string; after: string } | undefined {
  const lines = content.split('\n');
  let fence: string | undefined;
  let start = -1;
  let end = -1;
  let offset = 0;
  for (const line of lines) {
    const marker = /^\s{0,3}(`{3,}|~{3,})/.exec(line)?.[1];
    if (marker) {
      if (!fence) fence = marker;
      else if (marker[0] === fence[0] && marker.length >= fence.length) fence = undefined;
    } else if (!fence) {
      const opening = line.indexOf('<proposed_plan>');
      if (start < 0 && opening >= 0) start = offset + opening + '<proposed_plan>'.length;
      const closing = line.indexOf('</proposed_plan>');
      if (start >= 0 && closing >= 0) { end = offset + closing; break; }
    }
    offset += line.length + 1;
  }
  const plan = start >= 0 && end >= start ? content.slice(start, end).trim() : '';
  return plan ? { plan, before: content.slice(0, start - '<proposed_plan>'.length).trim(), after: content.slice(end + '</proposed_plan>'.length).trim() } : undefined;
}

/** Returns only the executable document from a complete explicit plan block. */
export function extractProposedPlan(content: string): string | undefined {
  return splitProposedPlan(content)?.plan;
}
