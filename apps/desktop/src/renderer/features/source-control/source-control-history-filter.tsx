import { Cancel01Icon, FilterHorizontalIcon, Search01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { GitHistoryAuthor, GitHistoryFilter } from '@hearth/contracts';
import { Badge } from '@hearth/ui/components/badge';
import { Checkbox } from '@hearth/ui/components/checkbox';
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@hearth/ui/components/command';
import { Field, FieldError, FieldGroup, FieldLabel } from '@hearth/ui/components/field';
import { Input } from '@hearth/ui/components/input';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@hearth/ui/components/input-group';
import { Popover, PopoverContent, PopoverTrigger } from '@hearth/ui/components/popover';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { Spinner } from '@hearth/ui/components/spinner';
import { useTranslation } from 'react-i18next';

export type HistoryDatePreset = 'all' | 'today' | '7d' | '30d' | 'custom';

interface SourceControlHistoryFilterProps {
  query: string;
  onQueryChange: (query: string) => void;
  authors: readonly GitHistoryAuthor[];
  authorsLoading: boolean;
  selectedAuthorEmails: readonly string[];
  onSelectedAuthorEmailsChange: (emails: string[]) => void;
  datePreset: HistoryDatePreset;
  onDatePresetChange: (preset: HistoryDatePreset) => void;
  customAfter: string;
  customBefore: string;
  onCustomAfterChange: (value: string) => void;
  onCustomBeforeChange: (value: string) => void;
  onFilterOpen: () => void;
  onClear: () => void;
}

/** Converts local calendar dates into an inclusive date-range filter for Git commit timestamps. */
export function buildHistoryDateFilter(
  preset: HistoryDatePreset,
  customAfter: string,
  customBefore: string,
  now = new Date(),
): Pick<GitHistoryFilter, 'after' | 'before'> {
  if (preset === 'all') return {};
  let start: Date;
  let end: Date;
  if (preset === 'custom') {
    const customStart = customAfter ? new Date(`${customAfter}T00:00:00`) : undefined;
    const customEnd = customBefore ? new Date(`${customBefore}T00:00:00`) : undefined;
    if (customEnd) customEnd.setDate(customEnd.getDate() + 1);
    return {
      ...(customStart && Number.isFinite(customStart.getTime())
        ? { after: customStart.toISOString() }
        : {}),
      ...(customEnd && Number.isFinite(customEnd.getTime())
        ? { before: customEnd.toISOString() }
        : {}),
    };
  } else {
    start = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    if (preset === '7d') start.setDate(start.getDate() - 6);
    if (preset === '30d') start.setDate(start.getDate() - 29);
    end = new Date(now);
  }
  return {
    ...(Number.isFinite(start.getTime()) ? { after: start.toISOString() } : {}),
    ...(Number.isFinite(end.getTime()) ? { before: end.toISOString() } : {}),
  };
}

/** Composes the shadcn search and filtering controls for commit history. */
export function SourceControlHistoryFilter({
  query,
  onQueryChange,
  authors,
  authorsLoading,
  selectedAuthorEmails,
  onSelectedAuthorEmailsChange,
  datePreset,
  onDatePresetChange,
  customAfter,
  customBefore,
  onCustomAfterChange,
  onCustomBeforeChange,
  onFilterOpen,
  onClear,
}: SourceControlHistoryFilterProps) {
  const { t } = useTranslation();
  const invalidDateRange =
    datePreset === 'custom' && Boolean(customAfter && customBefore && customAfter > customBefore);
  const activeFilterCount = selectedAuthorEmails.length + (datePreset === 'all' ? 0 : 1);

  /** Toggles one canonical author email without mutating the current selection. */
  const toggleAuthor = (email: string): void => {
    onSelectedAuthorEmailsChange(
      selectedAuthorEmails.includes(email)
        ? selectedAuthorEmails.filter((candidate) => candidate !== email)
        : [...selectedAuthorEmails, email],
    );
  };

  return (
    <div className="flex shrink-0 flex-col gap-1.5 px-2 py-1.5">
      <InputGroup>
        <InputGroupAddon>
          <HugeiconsIcon icon={Search01Icon} aria-hidden="true" strokeWidth={1.75} />
        </InputGroupAddon>
        <InputGroupInput
          value={query}
          onChange={(event) => onQueryChange(event.target.value)}
          placeholder={t('sourceControl.historySearchPlaceholder')}
          aria-label={t('sourceControl.historySearchLabel')}
        />
        <InputGroupAddon align="inline-end">
          {query || activeFilterCount ? (
            <InputGroupButton
              size="icon-xs"
              aria-label={t('sourceControl.clearHistoryFilters')}
              onClick={onClear}
            >
              <HugeiconsIcon icon={Cancel01Icon} aria-hidden="true" strokeWidth={2} />
            </InputGroupButton>
          ) : null}
          <Popover
            onOpenChange={(open) => {
              if (open) onFilterOpen();
            }}
          >
            <PopoverTrigger asChild>
              <InputGroupButton
                size="icon-xs"
                className="relative"
                aria-label={t('sourceControl.historyFilters')}
              >
                <HugeiconsIcon icon={FilterHorizontalIcon} aria-hidden="true" strokeWidth={1.8} />
                {activeFilterCount ? (
                  <Badge
                    variant="secondary"
                    className="absolute -top-1 -right-1 h-4 min-w-4 px-1 text-[length:calc(var(--ui-font-size)-3px)]"
                  >
                    {activeFilterCount}
                  </Badge>
                ) : null}
              </InputGroupButton>
            </PopoverTrigger>
            <PopoverContent
              align="end"
              className="w-[min(22rem,var(--radix-popover-content-available-width))]"
            >
              <FieldGroup className="gap-3">
                <Field>
                  <FieldLabel>{t('sourceControl.historyAuthors')}</FieldLabel>
                  <Command className="h-44 border">
                    <CommandInput placeholder={t('sourceControl.historyAuthorSearch')} />
                    <CommandList>
                      {authorsLoading ? (
                        <div className="flex h-20 items-center justify-center">
                          <Spinner />
                        </div>
                      ) : null}
                      {!authorsLoading ? (
                        <CommandEmpty>{t('sourceControl.historyNoAuthors')}</CommandEmpty>
                      ) : null}
                      <CommandGroup>
                        {authors.map((author) => (
                          <CommandItem
                            key={author.email || author.name}
                            value={`${author.name} ${author.email}`}
                            onSelect={() => toggleAuthor(author.email)}
                          >
                            <Checkbox
                              checked={selectedAuthorEmails.includes(author.email)}
                              aria-label={author.name}
                              tabIndex={-1}
                              className="pointer-events-none"
                            />
                            <span className="min-w-0 flex-1 truncate">{author.name}</span>
                            <span className="max-w-36 truncate text-muted-foreground">
                              {author.email}
                            </span>
                          </CommandItem>
                        ))}
                      </CommandGroup>
                    </CommandList>
                  </Command>
                </Field>
                <Field data-invalid={invalidDateRange || undefined}>
                  <FieldLabel>{t('sourceControl.historyDate')}</FieldLabel>
                  <Select
                    value={datePreset}
                    onValueChange={(value) => onDatePresetChange(value as HistoryDatePreset)}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent className="w-full">
                      <SelectGroup>
                        <SelectItem value="all">{t('sourceControl.historyDateAll')}</SelectItem>
                        <SelectItem value="today">{t('sourceControl.historyDateToday')}</SelectItem>
                        <SelectItem value="7d">{t('sourceControl.historyDate7Days')}</SelectItem>
                        <SelectItem value="30d">{t('sourceControl.historyDate30Days')}</SelectItem>
                        <SelectItem value="custom">
                          {t('sourceControl.historyDateCustom')}
                        </SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  {datePreset === 'custom' ? (
                    <div className="grid grid-cols-2 gap-2">
                      <Input
                        type="date"
                        value={customAfter}
                        aria-invalid={invalidDateRange}
                        aria-label={t('sourceControl.historyDateFrom')}
                        onChange={(event) => onCustomAfterChange(event.target.value)}
                      />
                      <Input
                        type="date"
                        value={customBefore}
                        aria-invalid={invalidDateRange}
                        aria-label={t('sourceControl.historyDateTo')}
                        onChange={(event) => onCustomBeforeChange(event.target.value)}
                      />
                    </div>
                  ) : null}
                  {invalidDateRange ? (
                    <FieldError>{t('sourceControl.historyDateInvalid')}</FieldError>
                  ) : null}
                </Field>
              </FieldGroup>
            </PopoverContent>
          </Popover>
        </InputGroupAddon>
      </InputGroup>
    </div>
  );
}
