import { useRef, useState, type MouseEvent as ReactMouseEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon, Download01Icon, EllipsisIcon, FolderDownloadIcon } from '@hugeicons/core-free-icons';
import type { ChatActivity, ChatMessage, WorkspaceId } from '@hearth/contracts';
import { Badge } from '@hearth/ui/components/badge';
import { Button } from '@hearth/ui/components/button';
import { ContextMenu, ContextMenuContent, ContextMenuGroup, ContextMenuItem, ContextMenuTrigger } from '@hearth/ui/components/context-menu';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@hearth/ui/components/dialog';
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
export function ChatPlanCard({ message, content, workspaceId, workspacePath, onOpenFile, onExpandedChange }: {
  message: ChatMessage | ChatActivity; content: string; workspaceId: WorkspaceId; workspacePath?: string;
  onOpenFile(relativePath: string, line?: number, column?: number): void;
  onExpandedChange?(expanded: boolean, anchor: HTMLElement): void;
}) {
  const { t } = useTranslation();
  const [expandedIds, updateExpanded] = useChatDisclosureIds(message.threadId);
  const expanded = expandedIds.has(message.id);
  const rootRef = useRef<HTMLElement>(null);
  /** Delegates disclosure changes to the Timeline so the Plan header remains visually anchored. */
  const setExpanded = (open: boolean) => {
    if (onExpandedChange && rootRef.current) onExpandedChange(open, rootRef.current);
    else updateExpanded((ids) => { const next = new Set(ids); if (open) next.add(message.id); else next.delete(message.id); return next; });
  };
  const filename = chatPlanFilename(content);
  const [saving, setSaving] = useState(false);
  const [actionsOpen, setActionsOpen] = useState(false);
  const [path, setPath] = useState(filename);
  const [busy, setBusy] = useState(false);
  const [feedback, setFeedback] = useState('');
  const complete = message.status === 'done' && !('interrupted' in message && message.interrupted);
  const body = chatPlanBody(content);
  const long = body.length > 900 || body.split('\n').length > 20;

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

  /** Opens the shared Context Menu below the actions button on ordinary click. */
  const toggleActions = (event: ReactMouseEvent<HTMLButtonElement>) => {
    if (actionsOpen) {
      setActionsOpen(false);
      return;
    }
    const rect = event.currentTarget.getBoundingClientRect();
    event.currentTarget.dispatchEvent(new MouseEvent('contextmenu', {
      bubbles: true,
      cancelable: true,
      clientX: rect.right - 4,
      clientY: rect.bottom + 4,
    }));
  };

  return <section ref={rootRef} data-chat-plan className="rounded-[24px] border border-border/80 bg-card/70 p-4 sm:p-5">
    <div className="flex items-center justify-between gap-3">
      <div className="flex min-w-0 items-center gap-2">
        <Badge variant="secondary">{t('planUi.label')}</Badge>
        <h3 className="truncate text-sm font-medium text-foreground">{chatPlanTitle(content) ?? t('planUi.label')}</h3>
        {message.status === 'streaming' ? <span className="shrink-0 text-xs text-muted-foreground">{t('chatResponse.running')}</span> : null}
      </div>
      <ContextMenu open={actionsOpen} onOpenChange={setActionsOpen}>
        <ContextMenuTrigger asChild>
          <Button type="button" size="icon-xs" variant="outline" aria-label={t('chatResponse.planActions')} aria-haspopup="menu" aria-expanded={actionsOpen} onClick={toggleActions}>
            <HugeiconsIcon icon={EllipsisIcon} className="size-4" aria-hidden="true" />
          </Button>
        </ContextMenuTrigger>
        <ContextMenuContent style={{ translate: 'calc(-100% + 4px) 0' }}>
          <ContextMenuGroup>
            <ContextMenuItem disabled={!complete || busy} onSelect={() => void perform(() => window.hearth.clipboard.writeText(`${content.trimEnd()}\n`))}>
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={1.75} aria-hidden="true" />
              {t('chatResponse.copy')}
            </ContextMenuItem>
            <ContextMenuItem disabled={!complete} onSelect={download}>
              <HugeiconsIcon icon={Download01Icon} strokeWidth={1.75} aria-hidden="true" />
              {t('chatResponse.download')}
            </ContextMenuItem>
            <ContextMenuItem disabled={!complete || busy} onSelect={() => setSaving(true)}>
              <HugeiconsIcon icon={FolderDownloadIcon} strokeWidth={1.75} aria-hidden="true" />
              {t('chatResponse.save')}
            </ContextMenuItem>
          </ContextMenuGroup>
        </ContextMenuContent>
      </ContextMenu>
    </div>
    {body || message.status !== 'streaming' ? <div className="mt-4">
      <div className={cn('relative', long && !expanded && 'max-h-104 overflow-hidden')}>
        <ChatMarkdown content={body} streaming={message.status === 'streaming'} threadId={message.threadId} codeBlockStateKey={`${message.id}:plan`} workspaceId={workspaceId} workspacePath={workspacePath} onOpenFile={onOpenFile} />
        {long && !expanded ? <div className="pointer-events-none absolute inset-x-0 bottom-0 h-24 bg-gradient-to-t from-card/95 via-card/80 to-transparent" /> : null}
      </div>
    </div> : null}
    {long ? <div className="mt-4 flex justify-center"><Button type="button" variant="outline" size="sm" onClick={() => setExpanded(!expanded)}>{t(expanded ? 'chatResponse.collapsePlan' : 'chatResponse.expandPlan')}</Button></div> : null}
    {feedback ? <p role="status" className="mt-2 text-sm text-muted-foreground">{feedback}</p> : null}
    <Dialog open={saving} onOpenChange={(open) => { if (!busy) setSaving(open); }}>
      <DialogContent closeLabel={t('chatComposer.close')} className="sm:max-w-xl">
        <DialogHeader><DialogTitle>{t('chatResponse.save')}</DialogTitle><DialogDescription>{workspacePath ?? t('chatResponse.savePath')}</DialogDescription></DialogHeader>
        <label className="grid gap-1.5"><span className="text-xs font-medium text-foreground">{t('chatResponse.savePath')}</span><Input value={path} onChange={(event) => setPath(event.target.value)} placeholder={filename} spellCheck={false} disabled={busy} /></label>
        <DialogFooter>
          <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => setSaving(false)}>{t('chatResponse.cancel')}</Button>
          <Button type="button" size="sm" disabled={busy || !path.trim()} onClick={() => void perform(async () => {
            const result = await window.hearth.files.writeTextConditional(workspaceId, path.trim(), `${content.trimEnd()}\n`, { kind: 'missing' });
            if (result.status !== 'saved') throw new Error(t('chatResponse.fileExists'));
            setFeedback(t('chatResponse.saved')); setSaving(false);
          })}>{busy ? t('chatResponse.running') : t('chatResponse.save')}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </section>;
}
