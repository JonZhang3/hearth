import { HugeiconsIcon } from '@hugeicons/react';
import { BookOpen02Icon, PuzzleIcon } from '@hugeicons/core-free-icons';
import { useChatPluginPresentation } from './chat-plugin-presentation';

/** Shared Skill presentation for editable drafts and persisted user messages. */
export function ChatSkillChip({ invocation }: { invocation: string }) {
  const plugin = useChatPluginPresentation(invocation);
  return (
    <span
      data-chat-skill={invocation}
      title={`/${invocation}`}
      contentEditable={false}
      spellCheck={false}
      className="not-prose inline-flex max-w-full select-none items-baseline gap-1 rounded-md bg-skill-surface px-1.5 py-0.5 align-baseline text-[length:var(--ui-font-size)] leading-none text-skill-foreground"
    >
      {plugin?.icon ? (
        <img
          src={plugin.icon}
          alt=""
          draggable={false}
          className="m-0 size-[1em] shrink-0 self-center rounded-sm object-cover"
        />
      ) : (
        <HugeiconsIcon
          icon={plugin ? PuzzleIcon : BookOpen02Icon}
          className="size-[1em] shrink-0 self-center"
          strokeWidth={2}
          aria-hidden="true"
        />
      )}
      <span className="max-w-[30ch] truncate">
        {plugin ? (plugin.displayName ?? plugin.name) : invocation}
      </span>
    </span>
  );
}
