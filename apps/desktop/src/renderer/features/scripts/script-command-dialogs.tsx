import { ScriptDiscoveryPanel } from './script-discovery-panel';
import { ToggleGroup, ToggleGroupItem } from '@hearth/ui/components/toggle-group';
import { ScriptCreateInputSchema, type WorkspaceId } from '@hearth/contracts';
import { userErrorMessage } from '../../user-error-message';
import { Spinner } from '@hearth/ui/components/spinner';
import type { Project, ScriptDefinition } from '@hearth/contracts';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@hearth/ui/components/alert-dialog';
import { Button } from '@hearth/ui/components/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@hearth/ui/components/field';
import { Input } from '@hearth/ui/components/input';
import { Textarea } from '@hearth/ui/components/textarea';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';

export type ScriptEditorState =
  { mode: 'create' } | { mode: 'edit'; script: ScriptDefinition } | null;

export function ScriptCommandDialogs({
  project,
  workspaceId,
  editor,
  onEditorChange,
  deleting,
  onDeletingChange,
  onCloseAutoFocus,
}: {
  project: Project;
  workspaceId?: WorkspaceId;
  editor: ScriptEditorState;
  onEditorChange(editor: ScriptEditorState): void;
  deleting?: ScriptDefinition;
  onDeletingChange(script?: ScriptDefinition): void;
  /** Restores focus to the launcher when its command panel has already unmounted. */
  onCloseAutoFocus?(event: Event): void;
}) {
  const { t } = useTranslation();
  const createScript = useAppStore((state) => state.createScript);
  const updateScript = useAppStore((state) => state.updateScript);
  const deleteScript = useAppStore((state) => state.deleteScript);
  const [name, setName] = useState('');
  const [command, setCommand] = useState('');
  const [workingDirectory, setWorkingDirectory] = useState('');
  const [mode, setMode] = useState('discover');
  const [busy, setBusy] = useState(false);
  const [editorError, setEditorError] = useState<string>();
  const [deleteError, setDeleteError] = useState<string>();

  useEffect(() => {
    if (!editor) return;
    setMode(editor.mode === 'create' ? 'discover' : 'manual');
    const directory = editor.mode === 'edit' ? (editor.script.workingDirectory ?? '.') : '.';
    setWorkingDirectory(directory === '.' ? '' : directory);
    setName(editor.mode === 'edit' ? editor.script.name : '');
    setCommand(editor.mode === 'edit' ? editor.script.command : '');
    setEditorError(undefined);
  }, [editor]);

  useEffect(() => {
    if (deleting) setDeleteError(undefined);
  }, [deleting]);

  const validInput = ScriptCreateInputSchema.safeParse({
    projectId: project.id,
    name,
    command,
    workingDirectory,
  }).success;

  const save = async (): Promise<void> => {
    if (!editor || !validInput) return;
    setBusy(true);
    setEditorError(undefined);
    try {
      if (editor.mode === 'create') {
        await createScript({
          projectId: project.id,
          name,
          command,
          workingDirectory: workingDirectory || '.',
        });
      } else {
        await updateScript({
          scriptId: editor.script.id,
          name,
          command,
          workingDirectory: workingDirectory || '.',
        });
      }
      onEditorChange(null);
    } catch (reason) {
      setEditorError(userErrorMessage(reason, 'userErrors.scripts'));
    } finally {
      setBusy(false);
    }
  };

  const remove = async (): Promise<void> => {
    if (!deleting) return;
    setBusy(true);
    setDeleteError(undefined);
    try {
      await deleteScript(deleting.id, project.id);
      onDeletingChange(undefined);
    } catch (reason) {
      setDeleteError(userErrorMessage(reason, 'userErrors.scripts'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Dialog
        open={editor !== null}
        onOpenChange={(open) => !open && !busy && onEditorChange(null)}
      >
        <DialogContent
          className="sm:max-w-2xl max-h-[90vh] overflow-y-auto"
          onCloseAutoFocus={onCloseAutoFocus}
        >
          <DialogHeader>
            <DialogTitle>
              {editor?.mode === 'edit' ? t('scripts.edit') : t('scripts.add')}
            </DialogTitle>
            <DialogDescription>
              {t(
                editor?.mode === 'create' && mode === 'discover'
                  ? 'scripts.discoveryDescription'
                  : 'scripts.editorDescription',
              )}
            </DialogDescription>
          </DialogHeader>
          {editor?.mode === 'create' && (
            <>
              <ToggleGroup
                type="single"
                value={mode}
                onValueChange={(value) => value && setMode(value)}
                disabled={busy}
                aria-label={t('scripts.add')}
              >
                <ToggleGroupItem value="discover">{t('scripts.discover')}</ToggleGroupItem>
                <ToggleGroupItem value="manual">{t('scripts.manual')}</ToggleGroupItem>
              </ToggleGroup>
              <ScriptDiscoveryPanel
                key={project.id}
                project={project}
                workspaceId={workspaceId}
                active={mode === 'discover'}
                busy={busy}
                onBusyChange={setBusy}
                onClose={() => onEditorChange(null)}
              />
            </>
          )}
          <div className={mode === 'manual' ? 'flex flex-col gap-4' : 'hidden'}>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="script-name">{t('scripts.name')}</FieldLabel>
                <Input
                  id="script-name"
                  value={name}
                  maxLength={80}
                  autoFocus={editor?.mode === 'edit'}
                  onChange={(event) => setName(event.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="script-command">{t('scripts.command')}</FieldLabel>
                <Textarea
                  id="script-command"
                  className="min-h-28 font-mono [font-family:var(--code-font-family)] text-[length:var(--code-font-size)]"
                  value={command}
                  maxLength={4000}
                  onChange={(event) => setCommand(event.target.value)}
                />
              </Field>
              <Field>
                <div className="flex flex-col gap-1">
                  <FieldLabel htmlFor="script-directory">
                    {t('scripts.workingDirectory')}
                  </FieldLabel>
                  <FieldDescription
                    id="script-directory-description"
                    className="text-[length:calc(var(--ui-font-size)*0.857142857)]"
                  >
                    {t('scripts.workingDirectoryDescription')}
                  </FieldDescription>
                </div>
                <Input
                  id="script-directory"
                  aria-describedby="script-directory-description"
                  value={workingDirectory}
                  placeholder="."
                  maxLength={1024}
                  onChange={(event) => setWorkingDirectory(event.target.value)}
                />
              </Field>
            </FieldGroup>
            {editorError ? (
              <p role="alert" className="text-sm text-destructive">
                {editorError}
              </p>
            ) : null}
            <DialogFooter>
              <Button variant="outline" disabled={busy} onClick={() => onEditorChange(null)}>
                {t('scripts.cancel')}
              </Button>
              <Button disabled={busy || !validInput} onClick={() => void save()}>
                {busy ? <Spinner aria-hidden="true" data-icon="inline-start" /> : null}
                {t('scripts.save')}
              </Button>
            </DialogFooter>
          </div>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={Boolean(deleting)}
        onOpenChange={(open) => !open && !busy && onDeletingChange(undefined)}
      >
        <AlertDialogContent onCloseAutoFocus={onCloseAutoFocus}>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('scripts.deleteTitle', { name: deleting?.name })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {deleteError ? (
                <span className="text-destructive">{deleteError}</span>
              ) : (
                t('scripts.deleteDescription')
              )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>{t('scripts.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={busy}
              onClick={(event) => {
                event.preventDefault();
                void remove();
              }}
            >
              {busy ? <Spinner aria-hidden="true" /> : null}
              {t('scripts.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
