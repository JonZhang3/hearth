import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { ChatActionResult, ChatMessage } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import { useAppStore } from '../../store/app-store';

/** Shows a fresh impact preview and requires an explicit confirmation before restoring files. */
export function ChatRevertButton({
  message,
  compact = false,
}: {
  message: ChatMessage;
  compact?: boolean;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [preview, setPreview] = useState<Extract<ChatActionResult, { action: 'revert.preview' }>>();
  const read = async () => {
    setOpen(true);
    setBusy(true);
    setError('');
    setPreview(undefined);
    try {
      await useAppStore.getState().flushAllChatDrafts();
      const result = await window.hearth.chat.action(message.threadId, {
        action: 'revert.preview',
        messageId: message.id,
      });
      if (result.action === 'revert.preview') setPreview(result);
    } catch (reason) {
      setError(String(reason));
    } finally {
      setBusy(false);
    }
  };
  const execute = async () => {
    if (!preview || busy) return;
    setBusy(true);
    setError('');
    try {
      const state = useAppStore.getState();
      const workspaceId = state.chatThreads[message.threadId]?.snapshot?.thread.workspaceId;
      if (
        Object.values(state.fileWorkingCopies).some(
          (copy) => copy.workspaceId === workspaceId && copy.content !== copy.savedContent,
        )
      )
        throw new Error(t('chatComposer.unsavedFiles'));
      await window.hearth.chat.action(message.threadId, {
        action: 'revert.execute',
        messageId: message.id,
        basedOnSequence: preview.basedOnSequence,
      });
      // Invalidate paginated rows so messages removed by Runtime cannot survive the normal merge.
      useAppStore.setState((current) => ({
        chatThreads: {
          ...current.chatThreads,
          [message.threadId]: { ...current.chatThreads[message.threadId]!, snapshot: undefined },
        },
      }));
      await useAppStore.getState().loadChatThread(message.threadId);
      setOpen(false);
    } catch (reason) {
      setError(String(reason));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <Button type="button" variant="ghost" size="sm" onClick={() => void read()}>
        {compact ? t('chatResponse.undo') : t('chatComposer.revert')}
      </Button>
      <Dialog
        open={open}
        onOpenChange={(value) => {
          if (!busy) setOpen(value);
        }}
      >
        <DialogContent closeLabel={t('chatComposer.close')}>
          <DialogTitle>{t('chatComposer.revert')}</DialogTitle>
          <DialogDescription>{t('chatComposer.revertDescription')}</DialogDescription>
          {preview ? (
            <div className="app-scrollbar max-h-64 overflow-auto">
              <ul>
                {preview.paths.map((path) => (
                  <li key={path}>{path}</li>
                ))}
              </ul>
              {preview.conflicts.length ? (
                <p role="alert" className="text-destructive">
                  {preview.conflicts.join(', ')}
                </p>
              ) : null}
            </div>
          ) : null}
          {error ? (
            <p role="alert" className="text-destructive">
              {error}
            </p>
          ) : null}
          <Button
            type="button"
            variant="destructive"
            disabled={busy || !preview || preview.conflicts.length > 0}
            onClick={() => void execute()}
          >
            {t('chatComposer.revert')}
          </Button>
        </DialogContent>
      </Dialog>
    </>
  );
}
