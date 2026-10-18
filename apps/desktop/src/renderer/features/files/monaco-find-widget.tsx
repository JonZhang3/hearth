import { useShortcutHandler } from '../shortcuts/shortcut-dispatch';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  ArrowUp01Icon,
  Cancel01Icon,
  ReplaceAllIcon,
  ReplaceIcon,
  TextSelectionIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import { Toggle } from '@hearth/ui/components/toggle';
import { ToggleGroup, ToggleGroupItem } from '@hearth/ui/components/toggle-group';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import type { ReactElement } from 'react';
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { editor } from 'monaco-editor';

import {
  getMonacoFindController,
  isValidMonacoFindRegex,
  readMonacoFindSnapshot,
  type MonacoFindSnapshot,
} from './monaco-find-controller';

const EMPTY_FIND_SNAPSHOT: MonacoFindSnapshot = {
  isRegex: false,
  isReplaceRevealed: false,
  isRevealed: false,
  matchCase: false,
  matchesCount: 0,
  matchesPosition: 0,
  preserveCase: false,
  replaceString: '',
  searchInSelection: false,
  searchString: '',
  wholeWord: false,
};

// Keep Find option items compact without changing the shared ToggleGroup component.
const FIND_TOGGLE_ITEM_CLASS = '!px-1.5 h-6';

/** Renders a non-interactive tooltip around one accessible Find control. */
function FindControlTooltip({ children, label }: { children: ReactElement; label: string }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>{children}</TooltipTrigger>
      <TooltipContent className="pointer-events-none" side="bottom" sideOffset={6}>
        {label}
      </TooltipContent>
    </Tooltip>
  );
}

/** Renders Hearth controls while delegating all search and replacement operations to Monaco. */
export function MonacoFindWidget({
  editorGeneration,
  getEditor,
  readOnly,
}: {
  editorGeneration: number;
  getEditor: () => editor.IStandaloneCodeEditor | null;
  readOnly: boolean;
}) {
  const { t } = useTranslation();
  const instance = getEditor();
  const controller = instance ? getMonacoFindController(instance) : null;
  const [snapshot, setSnapshot] = useState(() =>
    controller ? readMonacoFindSnapshot(controller) : EMPTY_FIND_SNAPSHOT,
  );
  const findInputRef = useRef<HTMLInputElement>(null);
  const replaceInputRef = useRef<HTMLInputElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const snapshotRef = useRef(snapshot);
  snapshotRef.current = snapshot;

  const focusInput = useCallback((target: 'find' | 'replace', select = true): void => {
    window.requestAnimationFrame(() => {
      const input = target === 'replace' ? replaceInputRef.current : findInputRef.current;
      input?.focus();
      if (select) input?.select();
    });
  }, []);

  useShortcutHandler('editor.find', (context) => {
    if (
      !instance ||
      !controller ||
      !context.target ||
      !instance.getContainerDomNode().closest('.file-monaco-editor-host')?.contains(context.target)
    )
      return false;
    void instance
      .getAction('actions.find')
      ?.run()
      .then(() => focusInput('find'));
    return true;
  });
  useShortcutHandler('editor.replace', (context) => {
    if (
      !instance ||
      !controller ||
      !context.target ||
      !instance.getContainerDomNode().closest('.file-monaco-editor-host')?.contains(context.target)
    )
      return false;
    void instance
      .getAction('editor.action.startFindReplaceAction')
      ?.run()
      .then(() => focusInput('replace'));
    return true;
  });
  useEffect(() => {
    if (!controller) return;
    setSnapshot(readMonacoFindSnapshot(controller));
    const subscription = controller.getState().onFindReplaceStateChange(() => {
      setSnapshot(readMonacoFindSnapshot(controller));
    });
    return () => subscription.dispose();
  }, [controller, editorGeneration]);

  useLayoutEffect(() => {
    if (!snapshot.isRevealed) return;
    focusInput(snapshot.isReplaceRevealed && snapshot.searchString ? 'replace' : 'find');
  }, [focusInput, snapshot.isReplaceRevealed, snapshot.isRevealed]);

  useEffect(() => {
    if (!controller || !instance) return;
    const host = instance.getContainerDomNode().closest('.file-monaco-editor-host');
    if (!(host instanceof HTMLElement)) return;
    const platform = window.hearth.getPlatform();

    /** Keeps native editor shortcuts active while routing focus into the custom inputs. */
    const onKeyDown = (event: KeyboardEvent): void => {
      const current = snapshotRef.current;
      if (!current.isRevealed || !panelRef.current?.contains(event.target as Node)) return;
      const targetIsFind = event.target === findInputRef.current;
      const targetIsReplace = event.target === replaceInputRef.current;
      const isMac = platform === 'darwin';

      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        controller.closeFindWidget();
      } else if (event.key === 'F3') {
        event.preventDefault();
        event.stopPropagation();
        if (event.shiftKey) controller.moveToPrevMatch();
        else controller.moveToNextMatch();
      } else if (
        targetIsFind &&
        event.key === 'Enter' &&
        event.altKey &&
        !event.ctrlKey &&
        !event.metaKey
      ) {
        event.preventDefault();
        event.stopPropagation();
        controller.selectAllMatches();
      } else if (
        targetIsFind &&
        event.key === 'Enter' &&
        !event.altKey &&
        !event.ctrlKey &&
        !event.metaKey
      ) {
        event.preventDefault();
        event.stopPropagation();
        if (event.shiftKey) controller.moveToPrevMatch();
        else controller.moveToNextMatch();
      } else if (targetIsReplace && event.key === 'Enter') {
        const replaceAll = isMac
          ? event.metaKey && !event.altKey && !event.ctrlKey
          : event.ctrlKey && event.altKey && !event.metaKey;
        const replaceOne = !event.altKey && !event.ctrlKey && !event.metaKey;
        if (!replaceAll && !replaceOne) return;
        event.preventDefault();
        event.stopPropagation();
        if (replaceAll) controller.replaceAll();
        else controller.replace();
      }
    };

    host.addEventListener('keydown', onKeyDown, true);
    return () => host.removeEventListener('keydown', onKeyDown, true);
  }, [controller, editorGeneration, focusInput, instance]);

  if (!controller || !snapshot.isRevealed) return null;

  const queryPresent = snapshot.searchString.length > 0;
  const hasMatches = snapshot.matchesCount > 0;
  const regexInvalid = snapshot.isRegex && !isValidMonacoFindRegex(snapshot.searchString);
  const resultLabel = !queryPresent
    ? ''
    : hasMatches
      ? t('editor.matches', { current: snapshot.matchesPosition, total: snapshot.matchesCount })
      : t('editor.noResults');
  const findOptionValues = [
    snapshot.matchCase ? 'case' : '',
    snapshot.wholeWord ? 'word' : '',
    snapshot.isRegex ? 'regex' : '',
  ].filter(Boolean);

  return (
    <div
      ref={panelRef}
      className="absolute top-2 right-2 z-20 grid w-[min(28rem,calc(100%-1rem))] grid-cols-[auto_minmax(0,1fr)_auto] items-start gap-1 rounded-lg border bg-popover p-1.5 text-popover-foreground shadow-overlay @3xl/find-editor:w-[min(32rem,calc(100%-1rem))] @3xl/find-editor:grid-cols-[auto_minmax(0,1fr)_auto_auto_auto]"
      role="search"
      aria-label={t('editor.find')}
    >
      <FindControlTooltip
        label={snapshot.isReplaceRevealed ? t('editor.hideReplace') : t('editor.showReplace')}
      >
        <Button
          variant="ghost"
          size="icon-sm"
          className="col-start-1 row-start-1 mt-0.5"
          aria-label={
            snapshot.isReplaceRevealed ? t('editor.hideReplace') : t('editor.showReplace')
          }
          aria-expanded={snapshot.isReplaceRevealed}
          disabled={readOnly}
          onClick={() =>
            controller.getState().change({ isReplaceRevealed: !snapshot.isReplaceRevealed }, false)
          }
        >
          <HugeiconsIcon icon={snapshot.isReplaceRevealed ? ArrowDown01Icon : ArrowRight01Icon} />
        </Button>
      </FindControlTooltip>

      <div className="col-start-2 row-start-1 flex min-w-0 flex-col gap-1">
        <InputGroup className="min-w-28" data-invalid={regexInvalid || undefined}>
          <InputGroupInput
            ref={findInputRef}
            value={snapshot.searchString}
            aria-invalid={regexInvalid || undefined}
            aria-label={t('editor.find')}
            placeholder={t('editor.find')}
            onChange={(event) =>
              controller.getState().change({ searchString: event.target.value }, true)
            }
          />
          <InputGroupAddon align="inline-end" className="pr-2">
            <ToggleGroup
              type="multiple"
              size="sm"
              spacing={1}
              value={findOptionValues}
              aria-label={t('editor.findOptions')}
              onValueChange={(values) => {
                if (values.includes('case') !== snapshot.matchCase)
                  controller.toggleCaseSensitive();
                if (values.includes('word') !== snapshot.wholeWord) controller.toggleWholeWords();
                if (values.includes('regex') !== snapshot.isRegex) controller.toggleRegex();
                focusInput('find', false);
              }}
            >
              <FindControlTooltip label={t('editor.matchCase')}>
                <ToggleGroupItem
                  className={FIND_TOGGLE_ITEM_CLASS}
                  value="case"
                  aria-label={t('editor.matchCase')}
                >
                  Aa
                </ToggleGroupItem>
              </FindControlTooltip>
              <FindControlTooltip label={t('editor.wholeWord')}>
                <ToggleGroupItem
                  className={FIND_TOGGLE_ITEM_CLASS}
                  value="word"
                  aria-label={t('editor.wholeWord')}
                >
                  <span className="underline underline-offset-2">ab</span>
                </ToggleGroupItem>
              </FindControlTooltip>
              <FindControlTooltip label={t('editor.regex')}>
                <ToggleGroupItem
                  className={FIND_TOGGLE_ITEM_CLASS}
                  value="regex"
                  aria-label={t('editor.regex')}
                >
                  .*
                </ToggleGroupItem>
              </FindControlTooltip>
            </ToggleGroup>
          </InputGroupAddon>
        </InputGroup>

        {snapshot.isReplaceRevealed ? (
          <div className="flex min-w-0 items-center gap-1">
            <InputGroup className="min-w-32 flex-1">
              <InputGroupInput
                ref={replaceInputRef}
                value={snapshot.replaceString}
                aria-label={t('editor.replace')}
                placeholder={t('editor.replace')}
                onChange={(event) =>
                  controller.getState().change({ replaceString: event.target.value }, false)
                }
              />
              <InputGroupAddon align="inline-end" className="pr-2">
                <ToggleGroup
                  type="multiple"
                  size="sm"
                  spacing={1}
                  value={snapshot.preserveCase ? ['preserve'] : []}
                  aria-label={t('editor.preserveCase')}
                  onValueChange={(values) => {
                    if (values.includes('preserve') !== snapshot.preserveCase)
                      controller.togglePreserveCase();
                    focusInput('replace', false);
                  }}
                >
                  <FindControlTooltip label={t('editor.preserveCase')}>
                    <ToggleGroupItem
                      className={FIND_TOGGLE_ITEM_CLASS}
                      value="preserve"
                      aria-label={t('editor.preserveCase')}
                      disabled={readOnly}
                    >
                      AB
                    </ToggleGroupItem>
                  </FindControlTooltip>
                </ToggleGroup>
              </InputGroupAddon>
            </InputGroup>
            <FindControlTooltip label={t('editor.replaceOne')}>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('editor.replaceOne')}
                disabled={!queryPresent || !hasMatches || readOnly}
                onClick={() => {
                  controller.replace();
                  focusInput('replace', false);
                }}
              >
                <HugeiconsIcon icon={ReplaceIcon} />
              </Button>
            </FindControlTooltip>
            <FindControlTooltip label={t('editor.replaceAll')}>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('editor.replaceAll')}
                disabled={!queryPresent || !hasMatches || readOnly}
                onClick={() => {
                  controller.replaceAll();
                  focusInput('replace', false);
                }}
              >
                <HugeiconsIcon icon={ReplaceAllIcon} />
              </Button>
            </FindControlTooltip>
          </div>
        ) : null}
      </div>

      <span
        className="col-start-2 row-start-2 flex h-8 min-w-0 items-center whitespace-nowrap text-xs text-muted-foreground tabular-nums @3xl/find-editor:col-start-3 @3xl/find-editor:row-start-1 @3xl/find-editor:justify-center"
        aria-live="polite"
      >
        {resultLabel}
      </span>

      <div className="col-start-3 row-start-2 flex shrink-0 items-center gap-0.5 @3xl/find-editor:col-start-4 @3xl/find-editor:row-start-1">
        <FindControlTooltip label={t('editor.previousMatch')}>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={t('editor.previousMatch')}
            disabled={!queryPresent || !hasMatches}
            onClick={() => {
              controller.moveToPrevMatch();
              focusInput('find', false);
            }}
          >
            <HugeiconsIcon icon={ArrowUp01Icon} />
          </Button>
        </FindControlTooltip>
        <FindControlTooltip label={t('editor.nextMatch')}>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={t('editor.nextMatch')}
            disabled={!queryPresent || !hasMatches}
            onClick={() => {
              controller.moveToNextMatch();
              focusInput('find', false);
            }}
          >
            <HugeiconsIcon icon={ArrowDown01Icon} />
          </Button>
        </FindControlTooltip>
        <FindControlTooltip label={t('editor.findInSelection')}>
          <Toggle
            size="sm"
            pressed={snapshot.searchInSelection}
            aria-label={t('editor.findInSelection')}
            onPressedChange={() => {
              controller.toggleSearchScope();
              focusInput('find', false);
            }}
          >
            <HugeiconsIcon icon={TextSelectionIcon} />
          </Toggle>
        </FindControlTooltip>
      </div>

      <FindControlTooltip label={`${t('editor.closeFind')} (Escape)`}>
        <Button
          className="col-start-3 row-start-1 @3xl/find-editor:col-start-5"
          variant="ghost"
          size="icon-sm"
          aria-label={t('editor.closeFind')}
          onClick={() => controller.closeFindWidget()}
        >
          <HugeiconsIcon icon={Cancel01Icon} />
        </Button>
      </FindControlTooltip>
    </div>
  );
}
