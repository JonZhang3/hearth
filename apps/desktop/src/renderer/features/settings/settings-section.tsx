import { Search01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import type { ComponentProps, ReactNode } from 'react';
import { cn } from '@hearth/ui/lib/utils';

/** Shared page-level heading keeps primary actions separate from search and setting groups. */
export function SettingsPageHeader({
  title,
  description,
  actions,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <header className="flex flex-wrap items-center justify-between gap-4">
      <div className="min-w-0">
        <h1 className="settings-page-title text-[calc(var(--ui-font-size)*2)] leading-tight font-semibold tracking-tight text-foreground">
          {title}
        </h1>
        {description ? <p className="mt-2 max-w-2xl text-muted-foreground">{description}</p> : null}
      </div>
      {actions ? <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div> : null}
    </header>
  );
}

/** Search occupies its own full-width row on every Settings page that supports filtering. */
export function SettingsSearchInput(props: ComponentProps<typeof InputGroupInput>) {
  return (
    <InputGroup className="rounded-full bg-sunken">
      <InputGroupAddon className="pl-3">
        <HugeiconsIcon icon={Search01Icon} aria-hidden="true" />
      </InputGroupAddon>
      <InputGroupInput {...props} />
    </InputGroup>
  );
}

interface SettingsSectionProps {
  id?: string;
  title?: ReactNode;
  headerAction?: ReactNode;
  notice?: ReactNode;
  children: ReactNode;
}

/** Groups related settings into one visually bounded section. */
export function SettingsSectionPanel({
  id,
  title,
  headerAction,
  notice,
  children,
}: SettingsSectionProps) {
  return (
    <section
      id={id}
      tabIndex={id ? -1 : undefined}
      className="scroll-mt-24 flex flex-col gap-2.5 outline-none"
    >
      {title || headerAction ? (
        <div className="flex min-h-5 items-center justify-between gap-4 px-1">
          <h2 className="flex min-w-0 items-center gap-2 font-normal tracking-normal text-muted-foreground dark:text-faint-foreground">
            <span className="inline-block h-px w-3 shrink-0 bg-edge-strong" aria-hidden="true" />
            {title}
          </h2>
          {headerAction ? (
            <div className="flex shrink-0 items-center justify-end">{headerAction}</div>
          ) : null}
        </div>
      ) : null}
      {notice}
      <div className="relative overflow-visible rounded-card border border-edge bg-card text-card-foreground shadow-whisper">
        {children}
      </div>
    </section>
  );
}

interface SettingsRowProps {
  id: string;
  label: ReactNode;
  description?: ReactNode;
  stacked?: boolean;
  children: ReactNode;
}

/** Provides the shared label, description, and control alignment for one setting. */
export function SettingsRow({
  id,
  label,
  description,
  stacked = false,
  children,
}: SettingsRowProps) {
  return (
    <div
      id={id}
      tabIndex={-1}
      className="scroll-mt-24 border-t border-edge px-4 py-3.5 outline-none first:border-t-0 sm:px-5"
    >
      <div
        className={cn(
          'flex flex-col gap-3',
          !stacked && 'sm:flex-row sm:items-center sm:justify-between',
        )}
      >
        <div className="min-w-0 flex-1 space-y-1">
          <h3 id={`${id}-label`} className="font-normal tracking-normal text-foreground">
            {label}
          </h3>
          {description ? (
            <p className="settings-setting-description leading-5 text-muted-foreground">
              {description}
            </p>
          ) : null}
        </div>
        <div
          className={cn(
            'flex w-full shrink-0 items-center',
            !stacked && 'sm:w-auto sm:justify-end',
          )}
        >
          {children}
        </div>
      </div>
    </div>
  );
}
