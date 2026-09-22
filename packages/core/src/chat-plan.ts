export interface ProposedPlanFragment {
  plan: string;
  before: string;
  after: string;
  complete: boolean;
}

/** Extracts an explicit plan fragment while ignoring protocol tags inside fenced code examples. */
export function splitStreamingProposedPlan(content: string): ProposedPlanFragment | undefined {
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
      if (start >= 0 && closing >= 0) {
        end = offset + closing;
        break;
      }
    }
    offset += line.length + 1;
  }
  if (start < 0) return undefined;
  const complete = end >= start;
  return {
    plan: content.slice(start, complete ? end : content.length).trim(),
    before: content.slice(0, start - '<proposed_plan>'.length).trim(),
    after: complete ? content.slice(end + '</proposed_plan>'.length).trim() : '',
    complete,
  };
}

/** Extracts a complete explicit plan while rejecting unfinished or empty protocol blocks. */
export function splitProposedPlan(
  content: string,
): { plan: string; before: string; after: string } | undefined {
  const fragment = splitStreamingProposedPlan(content);
  return fragment?.complete && fragment.plan
    ? { plan: fragment.plan, before: fragment.before, after: fragment.after }
    : undefined;
}

/** Returns only the executable document from a complete explicit plan block. */
export function extractProposedPlan(content: string): string | undefined {
  return splitProposedPlan(content)?.plan;
}
