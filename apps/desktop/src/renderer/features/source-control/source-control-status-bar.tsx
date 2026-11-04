import { userErrorMessage } from '../../user-error-message';
import {
  CloudUploadIcon,
  GitBranchIcon,
  GitCommitHorizontalIcon,
  PlusMinusSquare01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { GitFileChange, WorkspaceId, WorkspaceSession } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Checkbox } from '@hearth/ui/components/checkbox';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@hearth/ui/components/field';
import { Separator } from '@hearth/ui/components/separator';
import { toast } from '@hearth/ui/components/toast';
import { Spinner } from '@hearth/ui/components/spinner';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useCallback, useEffect, useId, useMemo, useState, useSyncExternalStore } from 'react';
import { useTranslation } from 'react-i18next';

import { hasOperationalCommitMessageModel, useAppStore } from '../../store/app-store';
import {
  commitSourceControlChanges,
  SourceControlRemoteActionError,
} from './source-control-actions';
import { getSourceControlData } from './source-control-data';
import {
  getSourceControlOperationBusy,
  runSourceControlOperation,
  subscribeSourceControlOperation,
} from './source-control-operation-state';
import { createSourceControlSelection } from './source-control-selection';
import {
  cancelSourceControlCommitMessage,
  consumeSourceControlComposerError,
  generateSourceControlCommitMessage,
  getSourceControlComposerState,
  subscribeSourceControlComposer,
} from './source-control-session-state';
import { getSourceControlStatusBarPolicy } from './source-control-status-bar-policy';
import { SourceControlCommitMessageInput } from './source-control-commit-message-input';
import { formatSourceControlNumber } from './source-control-number-format';

const STATUS_BAR_REFRESH_MAX_AGE_MS = 30_000;

interface SourceControlStatusBarProps {
  workspaceId: WorkspaceId;
  preferences: WorkspaceSession['sidebar']['sourceControl'];
  onOpenSourceControl(): void;
  layout?: 'status-bar' | 'panel';
}

function errorMessage(reason: unknown): string {
  return userErrorMessage(reason, 'userErrors.git');
}

function sumLineStats(entries: readonly GitFileChange[]): { additions: number; deletions: number } {
  return entries.reduce(
    (total, entry) => ({
      additions: total.additions + (entry.additions ?? 0),
      deletions: total.deletions + (entry.deletions ?? 0),
    }),
    { additions: 0, deletions: 0 },
  );
}

/** Exposes explicit commit and push choices for the active Workspace. */
export function SourceControlStatusBar({
  workspaceId,
  preferences,
  onOpenSourceControl,
  layout = 'status-bar',
}: SourceControlStatusBarProps) {
  const { i18n, t } = useTranslation();
  const fieldId = useId();
  const locale = i18n.resolvedLanguage || i18n.language;
  const commitMessageModelAvailable = useAppStore(hasOperationalCommitMessageModel);
  const data = useMemo(() => getSourceControlData(workspaceId, window.hearth.git), [workspaceId]);
  const selection = useMemo(() => createSourceControlSelection(preferences), [preferences]);
  const snapshot = useSyncExternalStore(data.subscribe, data.getSnapshot);
  const composerState = useSyncExternalStore(
    useCallback((listener) => subscribeSourceControlComposer(workspaceId, listener), [workspaceId]),
    useCallback(() => getSourceControlComposerState(workspaceId), [workspaceId]),
  );
  const busy = useSyncExternalStore(
    useCallback(
      (listener) => subscribeSourceControlOperation(workspaceId, listener),
      [workspaceId],
    ),
    useCallback(() => getSourceControlOperationBusy(workspaceId), [workspaceId]),
  );
  const [dialogOpen, setDialogOpen] = useState(false);
  const [includeUnstaged, setIncludeUnstaged] = useState(true);
  const [message, setMessage] = useState('');

  useEffect(() => {
    void data.refreshIfNeeded(selection, 'refs', STATUS_BAR_REFRESH_MAX_AGE_MS);
  }, [data, selection]);

  useEffect(() => {
    const kind = snapshot.stale.has('refs')
      ? 'refs'
      : snapshot.stale.has('files')
        ? 'files'
        : undefined;
    if (kind) void data.refreshIfNeeded(selection, kind);
  }, [data, selection, snapshot.stale]);

  const status = snapshot.status;
  const policy = status
    ? getSourceControlStatusBarPolicy({
        entries: status.entries,
        ahead: status.ahead,
        behind: status.behind,
        hasUpstream: Boolean(status.upstream),
        busy,
        generating: composerState.generating,
        operation: status.operation,
        validated: snapshot.validated,
      })
    : undefined;

  const closeDialog = useCallback(() => {
    setDialogOpen(false);
    setMessage('');
    setIncludeUnstaged(true);
  }, []);

  const refresh = useCallback(async () => {
    await data.refresh(selection, 'refs');
  }, [data, selection]);

  const generateDialogCommitMessage = useCallback(async () => {
    if (!policy) return;
    const generated = await generateSourceControlCommitMessage(workspaceId, {
      replaceDraft: 'always',
      scope: policy.hasUnstaged && includeUnstaged ? 'working-tree' : 'staged',
    });
    if (generated) {
      setMessage(generated);
      return;
    }
    const generationError = consumeSourceControlComposerError(workspaceId);
    if (generationError)
      toast.error(
        userErrorMessage(generationError, 'sourceControl.generateCommitMessageFailed', t),
      );
  }, [includeUnstaged, policy, t, workspaceId]);

  const cancelDialogCommitMessageGeneration = useCallback(async () => {
    try {
      await cancelSourceControlCommitMessage(workspaceId);
    } catch (reason) {
      toast.error(userErrorMessage(reason, 'sourceControl.cancelCommitMessageGenerationFailed', t));
    }
  }, [t, workspaceId]);

  const push = useCallback(() => {
    if (!status?.upstream || !policy || policy.primary.action !== 'push' || policy.primary.disabled)
      return;
    void runSourceControlOperation(workspaceId, async () => {
      try {
        await window.hearth.git.remote({ workspaceId, action: 'push' });
      } catch (reason) {
        toast.error(errorMessage(reason));
      } finally {
        await refresh();
      }
    });
  }, [policy, refresh, status?.upstream, workspaceId]);

  const submit = useCallback(
    (pushAfterCommit: boolean) => {
      if (!status || !policy || busy || composerState.generating) return;
      const includeWorkingTree = policy.hasUnstaged && includeUnstaged;
      const hasCommitScope = includeWorkingTree ? policy.changeCount > 0 : policy.hasStaged;
      if (!hasCommitScope || (pushAfterCommit && (!status.upstream || status.behind > 0))) return;

      void runSourceControlOperation(workspaceId, async () => {
        let commitCompleted = false;
        try {
          let resolvedMessage = message.trim();
          if (!resolvedMessage) {
            resolvedMessage =
              (await generateSourceControlCommitMessage(workspaceId, {
                replaceDraft: 'always',
                scope: includeWorkingTree ? 'working-tree' : 'staged',
              })) ?? '';
            if (!resolvedMessage) {
              const generationError = consumeSourceControlComposerError(workspaceId);
              if (generationError)
                toast.error(
                  userErrorMessage(generationError, 'sourceControl.generateCommitMessageFailed', t),
                );
              return;
            }
          }
          await commitSourceControlChanges(window.hearth.git, {
            workspaceId,
            message: resolvedMessage,
            all: includeWorkingTree,
            amend: false,
            signoff: false,
            remoteAction: pushAfterCommit ? 'push' : undefined,
          });
          commitCompleted = true;
          closeDialog();
        } catch (reason) {
          if (reason instanceof SourceControlRemoteActionError) {
            commitCompleted = true;
            closeDialog();
            toast.error(
              t('sourceControl.commitSucceededPushFailed', {
                error: userErrorMessage(reason, 'userErrors.git', t),
              }),
            );
          } else {
            toast.error(errorMessage(reason));
          }
        } finally {
          await refresh();
          if (commitCompleted) setMessage('');
        }
      });
    },
    [
      busy,
      closeDialog,
      composerState.generating,
      includeUnstaged,
      message,
      policy,
      refresh,
      status,
      t,
      workspaceId,
    ],
  );

  if (!status || !policy)
    return layout === 'panel' ? (
      <p role="status" className="px-2.5 py-2 text-muted-foreground">
        {snapshot.errors.status ? errorMessage(snapshot.errors.status) : t('chat.loading')}
      </p>
    ) : null;

  const includeWorkingTree = policy.hasUnstaged && includeUnstaged;
  const selectedEntries = includeWorkingTree
    ? status.entries
    : status.entries.filter((entry) => entry.area === 'staged');
  const lineStats = sumLineStats(selectedEntries);
  const selectedCount = new Set(selectedEntries.map((entry) => entry.path)).size;
  const requiresGeneratedMessage = !message.trim();
  const hasCommitScope = includeWorkingTree ? policy.changeCount > 0 : policy.hasStaged;
  const commitDisabled =
    busy ||
    composerState.generating ||
    !hasCommitScope ||
    (requiresGeneratedMessage && !commitMessageModelAvailable);
  const commitPushDisabled = commitDisabled || !status.upstream || status.behind > 0;
  const primaryIsPush = policy.primary.action === 'push';
  const primaryLabel =
    layout === 'panel'
      ? t(primaryIsPush ? 'sourceControl.push' : 'sourceControl.commit')
      : t('sourceControl.commitOrPush');
  const totals = sumLineStats(status.entries);
  const primaryTooltip =
    status.operation !== 'none'
      ? t('sourceControl.operationActive', { operation: status.operation })
      : primaryLabel;

  const primaryButton = (
    <Button
      type="button"
      variant={layout === 'panel' ? 'ghost' : 'outline'}
      size={layout === 'panel' ? 'default' : 'xs'}
      className={
        layout === 'panel'
          ? 'h-9 w-full justify-start gap-2.5 rounded-lg px-2.5 font-normal'
          : undefined
      }
      disabled={policy.primary.disabled}
      aria-busy={busy || composerState.generating}
      title={layout === 'status-bar' || status.operation !== 'none' ? primaryTooltip : undefined}
      onClick={() => (primaryIsPush ? push() : setDialogOpen(true))}
    >
      {busy || composerState.generating ? (
        <Spinner data-icon="inline-start" />
      ) : (
        <HugeiconsIcon
          icon={primaryIsPush ? CloudUploadIcon : GitCommitHorizontalIcon}
          data-icon="inline-start"
          aria-hidden="true"
        />
      )}
      {primaryLabel}
    </Button>
  );

  return (
    <div
      className={
        layout === 'panel'
          ? 'flex min-w-0 flex-col'
          : 'flex h-full min-w-0 items-center justify-end gap-1 px-2'
      }
    >
      {layout === 'panel' ? (
        <Button
          variant="ghost"
          className="h-9 w-full justify-start gap-2.5 rounded-lg px-2.5 font-normal"
          onClick={onOpenSourceControl}
        >
          <HugeiconsIcon icon={GitBranchIcon} className="size-4 shrink-0" />
          <span className="min-w-0 flex-1 truncate text-left">
            {status.branch ?? status.head?.slice(0, 8) ?? t('sourceControl.detachedHead')}
          </span>
          <span className="shrink-0 text-muted-foreground tabular-nums">
            {status.ahead > 0 ? `↑${status.ahead}` : ''}{' '}
            {status.behind > 0 ? `↓${status.behind}` : ''}
          </span>
        </Button>
      ) : null}
      {layout === 'status-bar' && policy.changeCount > 0 ? (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="text-warning-foreground hover:text-warning-foreground"
          onClick={onOpenSourceControl}
        >
          {t('sourceControl.uncommittedChanges', { count: policy.changeCount })}
        </Button>
      ) : null}
      {layout === 'panel' ? (
        primaryButton
      ) : (
        <Tooltip>
          <TooltipTrigger asChild>{primaryButton}</TooltipTrigger>
          <TooltipContent side="top">{primaryTooltip}</TooltipContent>
        </Tooltip>
      )}

      {layout === 'panel' ? (
        <Button
          variant="ghost"
          className="mt-1 h-10 w-full justify-start gap-2.5 rounded-lg px-2.5 font-normal"
          onClick={onOpenSourceControl}
        >
          <HugeiconsIcon icon={PlusMinusSquare01Icon} className="size-4 shrink-0" />
          <span className="min-w-0 flex-1 truncate text-left">
            {t('chatDetails.changes')}
            {policy.changeCount > 0 ? (
              <>
                {' '}
                <span className="text-muted-foreground tabular-nums">{policy.changeCount}</span>
              </>
            ) : null}
          </span>
          {snapshot.errors.status ? (
            <span className="text-muted-foreground">{t('chatDetails.unavailable')}</span>
          ) : policy.changeCount > 0 ? (
            <span className="flex gap-1.5 tabular-nums">
              <span className="text-git-added">
                +{formatSourceControlNumber(totals.additions, locale)}
              </span>
              <span className="text-git-deleted">
                −{formatSourceControlNumber(totals.deletions, locale)}
              </span>
            </span>
          ) : null}
        </Button>
      ) : null}
      <Dialog
        open={dialogOpen}
        onOpenChange={(open) => (open ? setDialogOpen(true) : closeDialog())}
      >
        <DialogContent className="sm:max-w-md" closeLabel={t('common.close')}>
          <DialogHeader>
            <DialogTitle>{t('sourceControl.commitDialogTitle')}</DialogTitle>
            <DialogDescription>{t('sourceControl.commitDialogDescription')}</DialogDescription>
          </DialogHeader>
          <div className="flex items-center gap-2 text-sm font-medium">
            <HugeiconsIcon icon={GitBranchIcon} className="size-4 shrink-0" aria-hidden="true" />
            <span className="truncate">{status.branch ?? t('sourceControl.detachedHead')}</span>
          </div>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor={`${fieldId}-message`}>
                {t('sourceControl.commitMessageOptional')}
              </FieldLabel>
              <SourceControlCommitMessageInput
                id={`${fieldId}-message`}
                value={message}
                disabled={busy || composerState.generating}
                placeholder={t('sourceControl.commitMessageAutoPlaceholder')}
                generating={composerState.generating}
                canGenerate={
                  commitMessageModelAvailable && hasCommitScope && !message.trim() && !busy
                }
                generateLabel={t('sourceControl.generateCommitMessage')}
                cancelGenerationLabel={t('sourceControl.cancelCommitMessageGeneration')}
                generationUnavailableLabel={t('sourceControl.generateCommitMessageUnavailable')}
                onChange={setMessage}
                onGenerate={() => void generateDialogCommitMessage()}
                onCancelGeneration={() => void cancelDialogCommitMessageGeneration()}
              />
              {!commitMessageModelAvailable && !message.trim() ? (
                <FieldDescription>
                  {t('sourceControl.manualCommitMessageRequired')}
                </FieldDescription>
              ) : null}
            </Field>
            {policy.hasUnstaged ? (
              <Field orientation="horizontal">
                <Checkbox
                  id={`${fieldId}-unstaged`}
                  checked={includeUnstaged}
                  disabled={busy || composerState.generating}
                  onCheckedChange={(checked) => setIncludeUnstaged(checked === true)}
                />
                <FieldLabel htmlFor={`${fieldId}-unstaged`}>
                  {t('sourceControl.includeUnstagedChanges')}
                </FieldLabel>
              </Field>
            ) : null}
          </FieldGroup>
          <Separator />
          <div className="flex items-center justify-between gap-3 text-sm">
            <span>{t('sourceControl.selectedChanges', { count: selectedCount })}</span>
            <span className="flex items-center gap-2 font-mono tabular-nums">
              <span className="text-git-added">
                +{formatSourceControlNumber(lineStats.additions, locale)}
              </span>
              <span className="text-git-deleted">
                -{formatSourceControlNumber(lineStats.deletions, locale)}
              </span>
            </span>
          </div>
          <DialogFooter>
            <Button
              variant="outline"
              disabled={busy || composerState.generating}
              onClick={closeDialog}
            >
              {t('common.cancel')}
            </Button>
            <Button disabled={commitDisabled} onClick={() => submit(false)}>
              {composerState.generating ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon
                  icon={GitCommitHorizontalIcon}
                  data-icon="inline-start"
                  aria-hidden="true"
                />
              )}
              {t('sourceControl.commit')}
            </Button>
            {status.upstream ? (
              <Button disabled={commitPushDisabled} onClick={() => submit(true)}>
                {composerState.generating ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon
                    icon={CloudUploadIcon}
                    data-icon="inline-start"
                    aria-hidden="true"
                  />
                )}
                {t('sourceControl.commitPush')}
              </Button>
            ) : null}
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
