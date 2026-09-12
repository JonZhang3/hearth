import { useChatDisclosureIds } from './chat-disclosure';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { ChatMessage, WorkspaceId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { ChatMarkdown } from './chat-markdown';

/** Presents a plan as one document, with explicit export actions that never overwrite a file. */
export function ChatPlanCard({ message, content, workspaceId, workspacePath, onOpenFile }: {
  message: ChatMessage; content: string; workspaceId: WorkspaceId; workspacePath?: string;
  onOpenFile(relativePath: string, line?: number, column?: number): void;
}) {
  const { t } = useTranslation();
  const [expandedIds, updateExpanded] = useChatDisclosureIds(message.threadId);
  const expanded = expandedIds.has(message.id);
  const setExpanded = (open: boolean) => updateExpanded((ids) => { const next = new Set(ids); if (open) next.add(message.id); else next.delete(message.id); return next; });
  const [saving, setSaving] = useState(false);
  const [path, setPath] = useState('plan.md');
  const [busy, setBusy] = useState(false);
  const [feedback, setFeedback] = useState('');
  const complete = message.status === 'done' && !message.interrupted;
  const long = content.length > 900 || content.split('\n').length > 20;
  const preview = long && !expanded ? content.split('\n').slice(0, 10).join('\n') : content;
  /** Reports export failures locally without affecting the conversation state. */
  const perform = async (action: () => Promise<unknown>) => {
    setBusy(true); setFeedback('');
    try { await action(); } catch (error) { setFeedback(error instanceof Error ? error.message : String(error)); }
    finally { setBusy(false); }
  };
  return <section data-chat-plan className="rounded-xl border bg-card p-3">
    <div className="mb-2 flex items-center justify-between gap-2"><span className="font-medium">{t('chatResponse.plan')}</span><span className="text-muted-foreground">{message.status === 'streaming' ? t('chatResponse.running') : null}</span></div>
    <ChatMarkdown content={preview} streaming={message.status === 'streaming'} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} />
    {long ? <Button type="button" variant="ghost" size="sm" onClick={() => setExpanded(!expanded)}>{t(expanded ? 'chat.showLess' : 'chat.showFullMessage')}</Button> : null}
    <div className="mt-2 flex flex-wrap gap-1">
      <Button type="button" size="sm" variant="ghost" disabled={!complete || busy} onClick={() => void perform(() => window.hearth.clipboard.writeText(content))}>{t('chatResponse.copy')}</Button>
      <Button type="button" size="sm" variant="ghost" disabled={!complete} onClick={() => {
        const url = URL.createObjectURL(new Blob([`${content}\n`], { type: 'text/markdown;charset=utf-8' }));
        const link = document.createElement('a'); link.href = url; link.download = 'plan.md'; link.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
      }}>{t('chatResponse.download')}</Button>
      <Button type="button" size="sm" variant="ghost" disabled={!complete || busy} onClick={() => setSaving(!saving)}>{t('chatResponse.save')}</Button>
    </div>
    {saving ? <div className="mt-2 flex gap-2"><input aria-label={t('chatResponse.savePath')} value={path} onChange={(event) => setPath(event.target.value)} className="min-w-0 flex-1 rounded-md border bg-transparent px-2" /><Button type="button" size="sm" disabled={busy || !path.trim()} onClick={() => void perform(async () => {
      const result = await window.hearth.files.writeTextConditional(workspaceId, path.trim(), `${content}\n`, { kind: 'missing' });
      if (result.status !== 'saved') throw new Error(t('chatResponse.fileExists'));
      setFeedback(t('chatResponse.saved')); setSaving(false);
    })}>{t('chatResponse.save')}</Button></div> : null}
    {feedback ? <p role="status" className="mt-2 text-muted-foreground">{feedback}</p> : null}
  </section>;
}
