import {
  SettingsPageHeader,
  SettingsSectionPanel,
  SettingsRow,
  SettingsSearchInput,
} from '../settings/settings-section';
import { Edit02Icon, ReloadIcon, Unlink02Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@hearth/ui/components/button';
import { Kbd } from '@hearth/ui/components/kbd';
import { Field, FieldGroup, FieldLabel, FieldDescription } from '@hearth/ui/components/field';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@hearth/ui/components/dialog';
import { Alert, AlertDescription } from '@hearth/ui/components/alert';
import { toast } from '@hearth/ui/components/sonner';
import {
  SHORTCUT_COMMANDS,
  bindingFromEvent,
  formatBinding,
  formatShortcut,
  getShortcutChord,
  shortcutConflicts,
  isIndexShortcut,
  validCommandChord,
  normalizeCommandChord,
  type ShortcutCommandId,
  type ShortcutChord,
  type ShortcutOverrides,
} from './shortcut-registry';
import {
  setShortcutRecording,
  useShortcutPreferences,
  writeShortcutPreferences,
} from './shortcut-preferences';

/** Recording accepts one keyboard combination, matching persisted preferences. */
export function validRecordedChord(chord: ShortcutChord): boolean {
  return (
    chord.length === 1 &&
    chord.every(
      (binding) =>
        binding.key.length > 0 &&
        !['Meta', 'Control', 'Alt', 'Shift', 'Process'].includes(binding.key),
    )
  );
}

export function ShortcutSettings() {
  const { t } = useTranslation();
  const overrides = useShortcutPreferences();
  const platform = window.hearth.getPlatform();
  const [query, setQuery] = useState('');
  const [editing, setEditing] = useState<ShortcutCommandId>();
  const [recorded, setRecorded] = useState<ShortcutChord>([]);
  const commandLabels = t('shortcuts.commands', { returnObjects: true });
  const label = (id: ShortcutCommandId) =>
    commandLabels[id.replaceAll('.', '_') as keyof typeof commandLabels] ?? id;
  const conflicts =
    editing && validCommandChord(editing, recorded)
      ? shortcutConflicts(editing, normalizeCommandChord(editing, recorded), platform, overrides)
      : [];
  const invalid =
    recorded.length > 0 &&
    (!validRecordedChord(recorded) || (!!editing && !validCommandChord(editing, recorded)));
  const save = (next: ShortcutOverrides) => {
    try {
      writeShortcutPreferences(next);
      return true;
    } catch {
      toast.error(t('shortcuts.failed'));
      return false;
    }
  };
  const reset = (id: ShortcutCommandId) => {
    const next = { ...overrides };
    delete next[id];
    const conflicts = shortcutConflicts(
      id,
      getShortcutChord(id, platform, {}) ?? [],
      platform,
      next,
    );
    if (conflicts.length) {
      toast.error(`${t('shortcuts.conflict')} ${conflicts.map(label).join(', ')}`);
      return;
    }
    save(next);
  };
  useEffect(() => {
    if (!editing) return;
    setShortcutRecording(true);
    const capture = (event: KeyboardEvent) => {
      if (
        event.isComposing ||
        event.key === 'Process' ||
        event.repeat ||
        ['Meta', 'Control', 'Alt', 'Shift'].includes(event.key)
      )
        return;
      if (event.key === 'Escape') {
        event.preventDefault();
        setEditing(undefined);
        return;
      }
      event.preventDefault();
      event.stopImmediatePropagation();
      const binding = bindingFromEvent(event);
      if (isIndexShortcut(editing) && /^Digit[1-9]$/.test(event.code))
        binding.key = event.code.slice(-1);
      setRecorded([binding]);
    };
    window.addEventListener('keydown', capture, true);
    return () => {
      window.removeEventListener('keydown', capture, true);
      setShortcutRecording(false);
    };
  }, [editing]);
  const filtered = SHORTCUT_COMMANDS.filter((command) =>
    `${label(command.id)} ${formatShortcut(command.id, platform)}`
      .toLowerCase()
      .includes(query.toLowerCase()),
  );
  return (
    <div className="flex flex-col gap-8">
      <SettingsPageHeader
        title={t('settings.sections.shortcuts')}
        actions={
          <Button
            variant="secondary"
            size="sm"
            disabled={!Object.keys(overrides).length}
            onClick={() => save({})}
          >
            {t('shortcuts.resetAll')}
          </Button>
        }
      />
      <SettingsSearchInput
        id="shortcut-search"
        placeholder={t('shortcuts.search')}
        aria-label={t('shortcuts.search')}
        value={query}
        onChange={(event) => setQuery(event.target.value)}
      />
      <p className="settings-setting-description text-muted-foreground">
        {t('shortcuts.description')}
      </p>
      {(['app', 'workbench', 'editor', 'chat', 'terminal', 'browser'] as const).map((scope) => {
        const commands = filtered.filter((command) => command.scope === scope);
        return commands.length ? (
          <SettingsSectionPanel key={scope} title={t(`shortcuts.scopes.${scope}`)}>
            {commands.map((command) => (
              <SettingsRow
                key={command.id}
                id={`shortcut-${command.id.replaceAll('.', '-')}`}
                label={label(command.id)}
                description={`${t(`shortcuts.scopes.${command.scope}`)}${!command.editable ? ` · ${t('shortcuts.readOnly')}` : ''}`}
              >
                <div className="flex shrink-0 flex-wrap items-center justify-end gap-2">
                  <Kbd>{formatShortcut(command.id, platform) || t('shortcuts.unassigned')}</Kbd>
                  {command.editable ? (
                    <>
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            aria-label={t('shortcuts.edit')}
                            onClick={() => {
                              setRecorded([]);
                              setEditing(command.id);
                            }}
                          >
                            <HugeiconsIcon
                              icon={Edit02Icon}
                              className="size-3.5"
                              aria-hidden="true"
                            />
                          </Button>
                        </TooltipTrigger>
                        <TooltipContent className="settings-ui-font-size">
                          {t('shortcuts.edit')}
                        </TooltipContent>
                      </Tooltip>
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <span className="inline-flex">
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              aria-label={t('shortcuts.reset')}
                              disabled={!(command.id in overrides)}
                              onClick={() => reset(command.id)}
                            >
                              <HugeiconsIcon
                                icon={ReloadIcon}
                                className="size-3.5"
                                aria-hidden="true"
                              />
                            </Button>
                          </span>
                        </TooltipTrigger>
                        <TooltipContent className="settings-ui-font-size">
                          {t('shortcuts.reset')}
                        </TooltipContent>
                      </Tooltip>
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <span className="inline-flex">
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              aria-label={t('shortcuts.unassign')}
                              disabled={!getShortcutChord(command.id, platform)?.length}
                              onClick={() => save({ ...overrides, [command.id]: null })}
                            >
                              <HugeiconsIcon
                                icon={Unlink02Icon}
                                className="size-3.5"
                                aria-hidden="true"
                              />
                            </Button>
                          </span>
                        </TooltipTrigger>
                        <TooltipContent className="settings-ui-font-size">
                          {t('shortcuts.unassign')}
                        </TooltipContent>
                      </Tooltip>
                    </>
                  ) : null}
                </div>
              </SettingsRow>
            ))}
          </SettingsSectionPanel>
        ) : null;
      })}
      {!filtered.length ? <p className="text-muted-foreground">{t('shortcuts.empty')}</p> : null}
      <Dialog
        open={!!editing}
        onOpenChange={(open) => {
          if (!open) setEditing(undefined);
        }}
      >
        <DialogContent className="settings-ui-font-size">
          <DialogHeader>
            <DialogTitle>
              {t('shortcuts.record')}
              {editing ? ` · ${label(editing)}` : ''}
            </DialogTitle>
            <DialogDescription>
              {t('shortcuts.instruction')}
              {editing && isIndexShortcut(editing) ? ` ${t('shortcuts.indexInvalid')}` : ''}
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel>{t('shortcuts.record')}</FieldLabel>
              <FieldDescription>
                <Kbd>
                  {(editing && recorded.length === 1 && validCommandChord(editing, recorded)
                    ? normalizeCommandChord(editing, recorded)
                    : recorded
                  )
                    .map((binding) => formatBinding(binding, platform))
                    .join(' → ') || '…'}
                </Kbd>
              </FieldDescription>
            </Field>
          </FieldGroup>
          {invalid || conflicts.length ? (
            <Alert variant="destructive">
              <AlertDescription>
                {invalid
                  ? t(
                      editing && isIndexShortcut(editing)
                        ? 'shortcuts.indexInvalid'
                        : 'shortcuts.invalid',
                    )
                  : `${t('shortcuts.conflict')} ${conflicts.map(label).join(', ')}`}
              </AlertDescription>
            </Alert>
          ) : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setEditing(undefined)}>
              {t('shortcuts.cancel')}
            </Button>
            <Button
              disabled={recorded.length !== 1 || invalid || !!conflicts.length}
              onClick={() => {
                if (
                  editing &&
                  save({ ...overrides, [editing]: normalizeCommandChord(editing, recorded) })
                )
                  setEditing(undefined);
              }}
            >
              {t('shortcuts.save')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
