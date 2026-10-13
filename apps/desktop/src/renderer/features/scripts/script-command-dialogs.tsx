import { userErrorMessage } from '../../user-error-message';
import { Loading03Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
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
import { Field, FieldGroup, FieldLabel } from '@hearth/ui/components/field';
import { Input } from '@hearth/ui/components/input';
import { Textarea } from '@hearth/ui/components/textarea';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';

export type ScriptEditorState =
  { mode: 'create' } | { mode: 'edit'; script: ScriptDefinition } | null;

export function ScriptCommandDialogs({
  project,
  editor,
  onEditorChange,
  deleting,
  onDeletingChange,
}: {
  project: Project;
  editor: ScriptEditorState;
  onEditorChange(editor: ScriptEditorState): void;
  deleting?: ScriptDefinition;
  onDeletingChange(script?: ScriptDefinition): void;
}) {
  const { t } = useTranslation();
  const createScript = useAppStore((state) => state.createScript);
  const updateScript = useAppStore((state) => state.updateScript);
  const deleteScript = useAppStore((state) => state.deleteScript);
  const [name, setName] = useState('');
  const [command, setCommand] = useState('');
  const [busy, setBusy] = useState(false);
  const [editorError, setEditorError] = useState<string>();
  const [deleteError, setDeleteError] = useState<string>();

  useEffect(() => {
    if (!editor) return;
    setName(editor.mode === 'edit' ? editor.script.name : '');
    setCommand(editor.mode === 'edit' ? editor.script.command : '');
    setEditorError(undefined);
  }, [editor]);

  useEffect(() => {
    if (deleting) setDeleteError(undefined);
  }, [deleting]);

  const save = async (): Promise<void> => {
    if (!editor || !name.trim() || !command.trim()) return;
    setBusy(true);
    setEditorError(undefined);
    try {
      if (editor.mode === 'create') {
        await createScript({ projectId: project.id, name, command });
      } else {
        await updateScript({ scriptId: editor.script.id, name, command });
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
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>
              {editor?.mode === 'edit' ? t('scripts.edit') : t('scripts.add')}
            </DialogTitle>
            <DialogDescription>{t('scripts.editorDescription')}</DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="script-name">{t('scripts.name')}</FieldLabel>
              <Input
                id="script-name"
                value={name}
                maxLength={80}
                autoFocus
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
            <Button disabled={busy || !name.trim() || !command.trim()} onClick={() => void save()}>
              {busy ? (
                <HugeiconsIcon
                  icon={Loading03Icon}
                  className="animate-spin"
                  data-icon="inline-start"
                />
              ) : null}
              {t('scripts.save')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={Boolean(deleting)}
        onOpenChange={(open) => !open && !busy && onDeletingChange(undefined)}
      >
        <AlertDialogContent>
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
              disabled={busy}
              onClick={(event) => {
                event.preventDefault();
                void remove();
              }}
            >
              {busy ? <HugeiconsIcon icon={Loading03Icon} className="animate-spin" /> : null}
              {t('scripts.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
