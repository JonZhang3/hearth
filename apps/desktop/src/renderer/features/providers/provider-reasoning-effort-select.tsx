import type { ModelSelection, ProviderSettingsEntry } from '@hearth/contracts';
import {
  getReasoningEffort,
  normalizeModelSelection,
  REASONING_EFFORT_OPTION_ID,
} from '@hearth/core';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { cn } from '@hearth/ui/lib/utils';
import { useTranslation } from 'react-i18next';

interface ProviderReasoningEffortSelectProps {
  entries: readonly ProviderSettingsEntry[];
  value: ModelSelection | null;
  ariaLabel: string;
  disabled?: boolean;
  presentation?: 'settings' | 'composer';
  onChange(value: ModelSelection): void;
}

/** Selects an effort advertised by the active model using the shared Select surface. */
export function ProviderReasoningEffortSelect({
  entries,
  value,
  ariaLabel,
  disabled,
  presentation = 'settings',
  onChange,
}: ProviderReasoningEffortSelectProps) {
  const { t } = useTranslation();
  const entry = value
    ? entries.find((candidate) => candidate.config.instanceId === value.instanceId)
    : undefined;
  const model = entry?.snapshot?.models.find(
    (candidate) => candidate.id === value?.model && candidate.availability !== 'unavailable',
  );
  if (!value || !model || model.reasoningEfforts.length === 0) return null;

  const normalized = normalizeModelSelection(value, model);
  const effort = getReasoningEffort(normalized);
  if (!effort) return null;

  return (
    <Select
      value={effort}
      disabled={disabled}
      className={presentation === 'settings' ? 'w-full sm:w-36' : undefined}
      onValueChange={(nextEffort) =>
        onChange(
          normalizeModelSelection(
            {
              ...normalized,
              options: { ...(normalized.options ?? {}), [REASONING_EFFORT_OPTION_ID]: nextEffort },
            },
            model,
          ),
        )
      }
    >
      <SelectTrigger
        className={cn(
          presentation === 'composer' &&
            'h-8 w-auto max-w-32 rounded-lg border-0 bg-transparent px-2 py-0 text-muted-foreground shadow-none hover:bg-muted hover:text-foreground aria-expanded:bg-muted focus-visible:ring-2 focus-visible:ring-foreground/20 dark:bg-transparent dark:hover:bg-muted dark:aria-expanded:bg-muted [&>span:last-child_svg]:size-3.5',
        )}
        aria-label={ariaLabel}
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent className="settings-ui-font-size min-w-32">
        <SelectGroup>
          {model.reasoningEfforts.map((option) => {
            const label = t(`settings.reasoningEffortLevels.${option}`, { defaultValue: option });
            return (
              <SelectItem key={option} value={option} textValue={label}>
                {label}
              </SelectItem>
            );
          })}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}
