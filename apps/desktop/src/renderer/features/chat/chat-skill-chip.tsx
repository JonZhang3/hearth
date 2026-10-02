import { HugeiconsIcon } from '@hugeicons/react';
import { BookOpen02Icon } from '@hugeicons/core-free-icons';

/** Shared Skill presentation for editable drafts and persisted user messages. */
export function ChatSkillChip({ invocation }: { invocation: string }) {
  return (
    <span
      title={`/${invocation}`}
      contentEditable={false}
      spellCheck={false}
      className="inline-flex max-w-full select-none items-center gap-1 rounded-md bg-primary px-1.5 py-0.5 align-[-0.125em] text-[length:var(--ui-font-size)] leading-none text-primary-foreground"
    >
      <HugeiconsIcon
        icon={BookOpen02Icon}
        className="size-[1em] shrink-0"
        strokeWidth={2}
        aria-hidden="true"
      />
      <span className="max-w-[30ch] truncate">{invocation}</span>
    </span>
  );
}
