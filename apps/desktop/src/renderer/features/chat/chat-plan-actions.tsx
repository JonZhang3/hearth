import { extractProposedPlan } from '@hearth/core';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { ChatMessageId, ThreadId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { useAppStore } from '../../store/app-store';
import { chatPlanTitle } from './chat-plan-card';

/** Extracts only an explicit completed plan from ordinary assistant content. */
export function proposedChatPlan(content: string): string {
  return extractProposedPlan(content) ?? '';
}

/** Offers explicit refinement and execution actions for a completed plan response. */
export function ChatPlanActions({ threadId, messageId, content }: { threadId: ThreadId; messageId: ChatMessageId; content: string }) {
  const { t } = useTranslation();
  const state = useAppStore((store) => store.chatThreads[threadId]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const run = async (newChat: boolean) => {
    if (busy) return;
    setBusy(true); setError('');
    try { await useAppStore.getState().implementChatPlan(threadId, messageId, content, newChat); }
    catch (reason) { setError(String(reason)); }
    finally { setBusy(false); }
  };
  const disabled = busy || Boolean(state?.mutation) || state?.status === 'running';
  return <section aria-label={t('chatResponse.planFollowUp')} className="mb-2 flex flex-wrap items-center gap-2 rounded-2xl border border-border/70 bg-card px-3 py-2 shadow-sm">
    <div className="mr-auto min-w-0"><p className="text-xs text-muted-foreground">{t('chatResponse.planReady')}</p><p className="truncate text-sm font-medium">{chatPlanTitle(content) ?? t('chatResponse.plan')}</p></div>
    {state?.draft.trim() ? <Button type="button" size="sm" disabled={disabled} onClick={() => {
      void (async () => {
        await useAppStore.getState().configureChatThread(threadId, { field: 'interactionMode', value: 'plan' });
        if (useAppStore.getState().chatThreads[threadId]?.snapshot?.thread.interactionMode === 'plan') await useAppStore.getState().sendChatMessage(threadId);
      })();
    }}>{t('chatComposer.refine')}</Button> : <Button type="button" size="sm" disabled={disabled} onClick={() => void run(false)}>{t('chatComposer.implement')}</Button>}
    {!state?.draft.trim() ? <Button type="button" size="sm" variant="outline" disabled={disabled} onClick={() => void run(true)}>{t('chatComposer.implementNew')}</Button> : null}
    {error ? <p role="alert" className="basis-full text-sm text-destructive">{error}</p> : null}
  </section>;
}
