import { Field, FieldError, FieldLabel } from '@hearth/ui/components/field';
import { Input } from '@hearth/ui/components/input';
import { Textarea } from '@hearth/ui/components/textarea';
import { cn } from '@hearth/ui/lib/utils';
import { useEffect, useState, type KeyboardEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { SettingsRow } from './settings-section';

export function AutoSaveInputRow({
  id,
  label,
  description,
  value,
  placeholder,
  required,
  stacked = false,
  validate,
  onCommit,
}: {
  id: string;
  label: ReactNode;
  description?: ReactNode;
  value: string;
  placeholder?: string;
  required?: boolean;
  stacked?: boolean;
  validate?(value: string): boolean;
  onCommit(value: string): Promise<void>;
}) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState(value);
  const valid = (!required || Boolean(draft.trim())) && (validate?.(draft.trim()) ?? true);
  useEffect(() => setDraft(value), [value]);
  const save = () => {
    const next = draft.trim();
    if (valid && next !== value) void onCommit(next).catch(() => undefined);
  };
  const keyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      save();
      event.currentTarget.blur();
    }
    if (event.key === 'Escape') {
      event.preventDefault();
      setDraft(value);
      event.currentTarget.blur();
    }
  };
  return (
    <SettingsRow id={id} label={label} description={description} stacked={stacked}>
      <Field className={cn('w-full', !stacked && 'sm:w-72')} data-invalid={!valid || undefined}>
        <FieldLabel className="sr-only" htmlFor={`${id}-input`}>
          {label}
        </FieldLabel>
        <Input
          id={`${id}-input`}
          value={draft}
          placeholder={placeholder}
          aria-invalid={!valid || undefined}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={save}
          onKeyDown={keyDown}
        />
        {!valid ? <FieldError>{t('settings.providers.invalidValue')}</FieldError> : null}
      </Field>
    </SettingsRow>
  );
}

export function AutoSaveTextareaRow({
  id,
  label,
  description,
  value,
  placeholder,
  maxLength,
  rows,
  stacked = false,
  className,
  onCommit,
}: {
  id: string;
  label: ReactNode;
  description?: ReactNode;
  value: string;
  placeholder?: string;
  maxLength?: number;
  rows?: number;
  stacked?: boolean;
  className?: string;
  onCommit(value: string): Promise<void>;
}) {
  const [draft, setDraft] = useState(value);
  useEffect(() => setDraft(value), [value]);
  return (
    <SettingsRow id={id} label={label} description={description} stacked={stacked}>
      <Textarea
        className={cn('min-h-20 w-full resize-y sm:w-72', className)}
        value={draft}
        placeholder={placeholder}
        maxLength={maxLength}
        rows={rows}
        aria-labelledby={`${id}-label`}
        onChange={(event) => setDraft(event.target.value)}
        onBlur={() => {
          if (draft !== value) void onCommit(draft).catch(() => undefined);
        }}
        onKeyDown={(event) => {
          if (event.key === 'Escape') {
            setDraft(value);
            event.currentTarget.blur();
          }
        }}
      />
    </SettingsRow>
  );
}
