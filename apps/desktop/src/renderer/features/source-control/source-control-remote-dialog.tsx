import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type {
  GitBranchActionInput,
  GitRemote,
  GitRemoteActionInput,
  WorkspaceId,
} from '@hearth/contracts';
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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@hearth/ui/components/dropdown-menu';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@hearth/ui/components/field';
import { Input } from '@hearth/ui/components/input';

export type RemoteDialogState =
  | { kind: 'add' }
  | { kind: 'edit' | 'rename' | 'remove'; remote: GitRemote }
  | { kind: 'delete-branch' | 'checkout'; remote: GitRemote; branch: string }
  | { kind: 'upstream'; branch: string }
  | { kind: 'push-to'; branch: string; hasUpstream: boolean };

interface Props {
  dialog: RemoteDialogState;
  workspaceId: WorkspaceId;
  remotes: readonly GitRemote[];
  busy: boolean;
  validated: boolean;
  onClose: () => void;
  runRemote: (input: GitRemoteActionInput) => Promise<boolean>;
  runBranch: (input: GitBranchActionInput) => Promise<boolean>;
}

/** Keeps user-entered URLs separate from masked display values and retains failed submissions. */
export function SourceControlRemoteDialog({
  dialog,
  workspaceId,
  remotes,
  busy,
  validated,
  onClose,
  runRemote,
  runBranch,
}: Props) {
  const { t } = useTranslation();
  const [name, setName] = useState('remote' in dialog ? dialog.remote.name : '');
  const [url, setUrl] = useState('');
  const [pushUrl, setPushUrl] = useState('');
  const [resetPushUrl, setResetPushUrl] = useState(false);
  const [fetchAfter, setFetchAfter] = useState(true);
  const [remoteName, setRemoteName] = useState(remotes.length === 1 ? remotes[0]!.name : '');
  const [branch, setBranch] = useState('branch' in dialog ? dialog.branch : '');
  const [upstream, setUpstream] = useState('');
  const [setTracking, setSetTracking] = useState(dialog.kind === 'push-to' && !dialog.hasUpstream);
  const destructive = dialog.kind === 'remove' || dialog.kind === 'delete-branch';
  const titles = {
    add: 'addRemote',
    edit: 'editRemote',
    rename: 'renameRemote',
    remove: 'removeRemote',
    'delete-branch': 'deleteRemoteBranch',
    checkout: 'checkoutTracking',
    upstream: 'setUpstream',
    'push-to': 'pushTo',
  } as const;
  const selectedRemote = remotes.find((remote) => remote.name === remoteName);
  const disabled =
    busy ||
    !validated ||
    ((dialog.kind === 'add' || dialog.kind === 'rename') && !name.trim()) ||
    (dialog.kind === 'add' && !url.trim()) ||
    (dialog.kind === 'edit' && !url.trim() && !pushUrl.trim() && !resetPushUrl) ||
    ((dialog.kind === 'checkout' || dialog.kind === 'push-to') && !branch.trim()) ||
    ((dialog.kind === 'push-to' || dialog.kind === 'upstream') && !selectedRemote) ||
    (dialog.kind === 'upstream' && !selectedRemote?.branches.includes(upstream));
  const submit = async () => {
    if (disabled) return;
    let success = false;
    switch (dialog.kind) {
      case 'add':
        success = await runRemote({
          workspaceId,
          action: 'add',
          remote: name.trim(),
          url: url.trim(),
          fetch: fetchAfter,
        });
        break;
      case 'edit':
        success = await runRemote({
          workspaceId,
          action: 'edit',
          remote: dialog.remote.name,
          ...(url.trim() ? { url: url.trim() } : {}),
          ...(resetPushUrl ? { pushUrl: null } : pushUrl.trim() ? { pushUrl: pushUrl.trim() } : {}),
        });
        break;
      case 'rename':
        success = await runRemote({
          workspaceId,
          action: 'rename',
          remote: dialog.remote.name,
          newName: name.trim(),
        });
        break;
      case 'remove':
        success = await runRemote({ workspaceId, action: 'remove', remote: dialog.remote.name });
        break;
      case 'delete-branch':
        success = await runRemote({
          workspaceId,
          action: 'delete-branch',
          remote: dialog.remote.name,
          branch: dialog.branch,
        });
        break;
      case 'push-to':
        success = await runRemote({
          workspaceId,
          action: 'push-to',
          remote: remoteName,
          branch: branch.trim(),
          setUpstream: setTracking,
        });
        break;
      case 'upstream':
        success = await runBranch({
          workspaceId,
          action: 'set-upstream',
          branch: dialog.branch,
          upstream: `refs/remotes/${remoteName}/${upstream}`,
        });
        break;
      case 'checkout':
        success = await runBranch({
          workspaceId,
          action: 'checkout-tracking',
          branch: branch.trim(),
          upstream: `refs/remotes/${dialog.remote.name}/${dialog.branch}`,
        });
        break;
    }
    if (success) onClose();
  };
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent>
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle>{t(`sourceControl.${titles[dialog.kind]}`)}</DialogTitle>
            <DialogDescription>
              {dialog.kind === 'remove'
                ? t('sourceControl.removeRemoteDescription', { remote: dialog.remote.name })
                : dialog.kind === 'delete-branch'
                  ? t('sourceControl.deleteRemoteBranchDescription', {
                      branch: `${dialog.remote.name}/${dialog.branch}`,
                    })
                  : dialog.kind === 'checkout'
                    ? t('sourceControl.checkoutTrackingDescription', {
                        branch: `${dialog.remote.name}/${dialog.branch}`,
                      })
                    : dialog.kind === 'upstream'
                      ? t('sourceControl.setUpstreamDescription', { branch: dialog.branch })
                      : dialog.kind === 'push-to'
                        ? t('sourceControl.pushToDescription')
                        : t('sourceControl.remoteFormDescription')}
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            {dialog.kind === 'add' || dialog.kind === 'rename' ? (
              <Field>
                <FieldLabel htmlFor="scm-remote-name">{t('sourceControl.remoteName')}</FieldLabel>
                <Input
                  id="scm-remote-name"
                  autoFocus
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                  disabled={busy}
                />
              </Field>
            ) : null}
            {dialog.kind === 'add' || dialog.kind === 'edit' ? (
              <Field>
                <FieldLabel htmlFor="scm-remote-url">{t('sourceControl.remoteUrl')}</FieldLabel>
                <Input
                  id="scm-remote-url"
                  value={url}
                  placeholder={dialog.kind === 'edit' ? dialog.remote.fetchUrl : undefined}
                  onChange={(event) => setUrl(event.target.value)}
                  disabled={busy}
                />
                {dialog.kind === 'edit' ? (
                  <FieldDescription>{t('sourceControl.leaveUrlUnchanged')}</FieldDescription>
                ) : null}
              </Field>
            ) : null}
            {dialog.kind === 'edit' ? (
              <>
                <Field>
                  <FieldLabel htmlFor="scm-push-url">{t('sourceControl.remotePushUrl')}</FieldLabel>
                  <Input
                    id="scm-push-url"
                    value={pushUrl}
                    placeholder={dialog.remote.pushUrl}
                    onChange={(event) => setPushUrl(event.target.value)}
                    disabled={busy || resetPushUrl}
                  />
                </Field>
                <Field orientation="horizontal">
                  <Checkbox
                    id="scm-reset-push"
                    checked={resetPushUrl}
                    onCheckedChange={(value) => setResetPushUrl(value === true)}
                    disabled={busy}
                  />
                  <FieldLabel htmlFor="scm-reset-push">{t('sourceControl.useFetchUrl')}</FieldLabel>
                </Field>
              </>
            ) : null}
            {dialog.kind === 'add' ? (
              <Field orientation="horizontal">
                <Checkbox
                  id="scm-fetch-after"
                  checked={fetchAfter}
                  onCheckedChange={(value) => setFetchAfter(value === true)}
                  disabled={busy}
                />
                <FieldLabel htmlFor="scm-fetch-after">
                  {t('sourceControl.fetchAfterAdd')}
                </FieldLabel>
              </Field>
            ) : null}
            {dialog.kind === 'upstream' || dialog.kind === 'push-to' ? (
              <Field>
                <FieldLabel htmlFor="scm-target-remote">
                  {t('sourceControl.publishRemote')}
                </FieldLabel>
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button type="button" id="scm-target-remote" variant="outline" disabled={busy}>
                      {remoteName || t('sourceControl.selectPublishRemote')}
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent>
                    <DropdownMenuRadioGroup
                      value={remoteName}
                      onValueChange={(value) => {
                        setRemoteName(value);
                        setUpstream('');
                      }}
                    >
                      {remotes.map((remote) => (
                        <DropdownMenuRadioItem key={remote.name} value={remote.name}>
                          {remote.name}
                        </DropdownMenuRadioItem>
                      ))}
                    </DropdownMenuRadioGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              </Field>
            ) : null}
            {dialog.kind === 'upstream' ? (
              <Field>
                <FieldLabel htmlFor="scm-upstream">{t('sourceControl.remoteBranch')}</FieldLabel>
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button
                      type="button"
                      id="scm-upstream"
                      variant="outline"
                      disabled={busy || !validated || !selectedRemote}
                    >
                      {upstream || t('sourceControl.selectRemoteBranch')}
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent>
                    <DropdownMenuRadioGroup value={upstream} onValueChange={setUpstream}>
                      {selectedRemote?.branches
                        .filter((value) => value !== 'HEAD')
                        .map((value) => (
                          <DropdownMenuRadioItem key={value} value={value}>
                            {value}
                          </DropdownMenuRadioItem>
                        ))}
                    </DropdownMenuRadioGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
                <Button
                  type="button"
                  variant="outline"
                  disabled={busy || !validated || !selectedRemote}
                  onClick={() =>
                    void runRemote({ workspaceId, action: 'fetch', remote: remoteName })
                  }
                >
                  {t('sourceControl.fetch')}
                </Button>
              </Field>
            ) : null}
            {dialog.kind === 'checkout' || dialog.kind === 'push-to' ? (
              <Field>
                <FieldLabel htmlFor="scm-target-branch">
                  {t(
                    dialog.kind === 'checkout'
                      ? 'sourceControl.localBranchName'
                      : 'sourceControl.remoteBranch',
                  )}
                </FieldLabel>
                <Input
                  id="scm-target-branch"
                  value={branch}
                  onChange={(event) => setBranch(event.target.value)}
                  disabled={busy}
                />
              </Field>
            ) : null}
            {dialog.kind === 'push-to' ? (
              <Field orientation="horizontal">
                <Checkbox
                  id="scm-set-upstream"
                  checked={setTracking}
                  onCheckedChange={(value) => setSetTracking(value === true)}
                  disabled={busy}
                />
                <FieldLabel htmlFor="scm-set-upstream">{t('sourceControl.setUpstream')}</FieldLabel>
              </Field>
            ) : null}
          </FieldGroup>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <Button
              type="submit"
              variant={destructive ? 'destructive' : 'default'}
              disabled={disabled}
            >
              {t(`sourceControl.${titles[dialog.kind]}`)}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
