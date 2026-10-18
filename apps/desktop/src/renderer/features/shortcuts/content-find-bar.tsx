import { ArrowDown01Icon, ArrowUp01Icon, Cancel01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { InputGroup, InputGroupInput } from '@hearth/ui/components/input-group';
import { useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { cn } from '@hearth/ui/lib/utils';

interface ContentFindBarProps {
  open: boolean;
  query: string;
  current: number;
  total: number;
  onQueryChange(value: string): void;
  onNext(): void;
  onPrevious(): void;
  onClose(): void;
  className?: string;
}

/** Shared controls for content search; each surface owns its search engine. */
export function ContentFindBar({
  open,
  query,
  current,
  total,
  onQueryChange,
  onNext,
  onPrevious,
  onClose,
  className,
}: ContentFindBarProps) {
  const { t } = useTranslation();
  const inputRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (!open) return;
    inputRef.current?.focus();
    inputRef.current?.select();
  }, [open]);
  if (!open) return null;
  return (
    <div
      role="search"
      aria-label={t('editor.find')}
      className={cn(
        'absolute top-2 right-2 z-30 flex w-[min(28rem,calc(100%-1rem))] items-center gap-1 rounded-lg border bg-popover p-1.5 text-popover-foreground shadow-overlay',
        className,
      )}
      onKeyDown={(event) => {
        if (event.key === 'Escape') {
          event.preventDefault();
          onClose();
        } else if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
          event.preventDefault();
          if (event.shiftKey) onPrevious();
          else onNext();
        }
        event.stopPropagation();
      }}
    >
      <InputGroup className="min-w-0 flex-1">
        <InputGroupInput
          ref={inputRef}
          value={query}
          maxLength={2_048}
          onChange={(event) => onQueryChange(event.target.value)}
          placeholder={t('editor.find')}
          aria-label={t('editor.find')}
        />
      </InputGroup>
      <span className="min-w-14 text-center text-xs tabular-nums text-muted-foreground">
        {query ? `${current}/${total}` : ''}
      </span>
      <Button
        variant="ghost"
        size="icon-sm"
        disabled={!query || !total}
        aria-label={t('editor.previousMatch', { defaultValue: 'Previous match' })}
        onClick={onPrevious}
      >
        <HugeiconsIcon icon={ArrowUp01Icon} />
      </Button>
      <Button
        variant="ghost"
        size="icon-sm"
        disabled={!query || !total}
        aria-label={t('editor.nextMatch', { defaultValue: 'Next match' })}
        onClick={onNext}
      >
        <HugeiconsIcon icon={ArrowDown01Icon} />
      </Button>
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={t('common.close', { defaultValue: 'Close' })}
        onClick={onClose}
      >
        <HugeiconsIcon icon={Cancel01Icon} />
      </Button>
    </div>
  );
}
