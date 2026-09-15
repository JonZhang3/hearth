import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { EllipsisIcon } from '@hugeicons/core-free-icons';
import type { ChatMessage, WorkspaceId } from '@hearth/contracts';
import { Badge } from '@hearth/ui/components/badge';
import { Button } from '@hearth/ui/components/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@hearth/ui/components/dropdown-menu';
import { Input } from '@hearth/ui/components/input';
import { cn } from '@hearth/ui/lib/utils';
import { useChatDisclosureIds } from './chat-disclosure';
import { ChatMarkdown } from './chat-markdown';

const PLAN_HEADING_PATTERN = /^\s{0,3}#{1,6}\s+(.+)$/m;

/** Returns the first Markdown heading as the concise Plan title. */
export function chatPlanTitle(content: string): string | undefined {
  return PLAN_HEADING_PATTERN.exec(content)?.[1]?.trim();
}

/** Removes the heading promoted into the card header without changing the remaining Markdown. */
export function chatPlanBody(content: string): string {
  const match = PLAN_HEADING_PATTERN.exec(content);
  if (!match) return content.trim();
  return [content.slice(0, match.index).trimEnd(), content.slice(match.index + match[0].length).trimStart()].filter(Boolean).join('\n\n');
}

/** Builds a portable filename from the Plan title and falls back to a stable default. */
export function chatPlanFilename(content: string): string {
  const title = chatPlanTitle(content)?.normalize('NFKC').replace(/[\\/:*?"<>|\u0000-\u001f]/g, '-').replace(/\s+/g, '-').replace(/-+/g, '-').replace(/^-|-$/g, '').slice(0, 80);
  return `${title || 'plan'}.md`;
}

/** Presents a Plan as a dedicated document with progressive disclosure and safe export actions. */
export function ChatPlanCard({ message, content, workspaceId, workspacePath, onOpenFile }: {
  message: ChatMessage; content: string; workspaceId: WorkspaceId; workspacePath?: string;
  onOpenFile(relativePath: string, line?: number, column?: number): void;
}) {
  const { t } = useTranslation();
  const [expandedIds, updateExpanded] = useChatDisclosureIds(message.threadId);
  const expanded = expandedIds.has(message.id);
  const setExpanded = (open: boolean) => updateExpanded((ids) => { const next = new Set(ids); if (open) next.add(message.id); else next.delete(message.id); return next; });
  const filename = chatPlanFilename(content);
  const [saving, setSaving] = useState(false);
  const [path, setPath] = useState(filename);
  const [busy, setBusy] = useState(false);
  const [feedback, setFeedback] = useState('');
  const complete = message.status === 'done' && !message.interrupted;
  const body = chatPlanBody(content);
  const long = body.length > 900 || body.split('\n').length > 20;
  const preview = long && !expanded ? body.split('\n').slice(0, 10).join('\n') : body;

  /** Reports export failures locally without changing conversation state. */
  const perform = async (action: () => Promise<unknown>) => {
    setBusy(true); setFeedback('');
    try { await action(); } catch (error) { setFeedback(error instanceof Error ? error.message : String(error)); }
    finally { setBusy(false); }
  };

  /** Downloads the complete Plan with a title-derived filename. */
  const download = () => {
    const url = URL.createObjectURL(new Blob([`${content.trimEnd()}\n`], { type: 'text/markdown;charset=utf-8' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1_000);
  };

  return <section data-chat-plan className="rounded-2xl border border-border/80 bg-card/70 p-4">
    <div className="flex items-center justify-between gap-3">
      <div className="flex min-w-0 items-center gap-2">
        <Badge variant="secondary">{t('chatResponse.plan')}</Badge>
        <h3 className="truncate text-sm font-medium text-foreground">{chatPlanTitle(content) ?? t('chatResponse.plan')}</h3>
        {message.status === 'streaming' ? <span className="shrink-0 text-xs text-muted-foreground">{t('chatResponse.running')}</span> : null}
      </div>
      <DropdownMenu>
        <DropdownMenuTrigger asChild><Button type="button" size="icon-xs" variant="outline" aria-label={t('chatResponse.planActions')}><HugeiconsIcon icon={EllipsisIcon} className="size-4" aria-hidden="true" /></Button></DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem disabled={!complete || busy} onSelect={() => void perform(() => window.hearth.clipboard.writeText(`${content.trimEnd()}\n`))}>{t('chatResponse.copy')}</DropdownMenuItem>
          <DropdownMenuItem disabled={!complete} onSelect={download}>{t('chatResponse.download')}</DropdownMenuItem>
          <DropdownMenuItem disabled={!complete || busy} onSelect={() => setSaving(true)}>{t('chatResponse.save')}</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
    <div className={cn('mt-4 overflow-hidden', long && !expanded && 'max-h-104')}>
      <ChatMarkdown content={preview} streaming={message.status === 'streaming'} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} />
    </div>
    {long ? <div className="mt-3 flex justify-center"><Button type="button" variant="outline" size="sm" onClick={() => setExpanded(!expanded)}>{t(expanded ? 'chatResponse.collapsePlan' : 'chatResponse.expandPlan')}</Button></div> : null}
    {saving ? <div className="mt-3 flex gap-2"><Input aria-label={t('chatResponse.savePath')} value={path} onChange={(event) => setPath(event.target.value)} disabled={busy} /><Button type="button" size="sm" disabled={busy || !path.trim()} onClick={() => void perform(async () => {
      const result = await window.hearth.files.writeTextConditional(workspaceId, path.trim(), `${content.trimEnd()}\n`, { kind: 'missing' });
      if (result.status !== 'saved') throw new Error(t('chatResponse.fileExists'));
      setFeedback(t('chatResponse.saved')); setSaving(false);
    })}>{t('chatResponse.save')}</Button><Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => setSaving(false)}>{t('chatResponse.cancel')}</Button></div> : null}
    {feedback ? <p role="status" className="mt-2 text-sm text-muted-foreground">{feedback}</p> : null}
  </section>;
}
