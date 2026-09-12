import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ProviderToolActivityPayloadSchema, type ChatActivity } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { resolveChatFileLink } from './chat-file-links';
import { ChatMarkdown } from './chat-markdown';
import { useAppStore } from '../../store/app-store';

/** Renders result blocks without treating tool output as assistant Markdown or executable HTML. */
export function ChatToolDetails({ activity, detail }: { activity: ChatActivity; detail: string }) {
  const { t } = useTranslation();
  const parsed = ProviderToolActivityPayloadSchema.safeParse(activity.payload);
  const tool = parsed.success ? parsed.data : undefined;
  const thread = useAppStore((state) => state.chatThreads[activity.threadId]?.snapshot?.thread);
  const projects = useAppStore((state) => state.projects);
  const openFile = useAppStore((state) => state.openFile);
  const workspace = projects.flatMap((project) => project.workspaces).find((workspace) => workspace.id === thread?.workspaceId);
  const [preview, setPreview] = useState<string>();
  const [error, setError] = useState('');
  const [nativeImage, setNativeImage] = useState<string>();
  const imagePath = tool?.itemType === 'image-view' && tool.target && workspace?.path ? resolveChatFileLink(tool.target, workspace.path)?.relativePath : undefined;
  useEffect(() => {
    let active = true;
    setNativeImage(undefined);
    if (thread?.workspaceId && imagePath) void window.hearth.files.read(thread.workspaceId, imagePath).then((file) => {
      if (active && file.kind === 'binary-preview' && /^image\/(png|jpeg|gif|webp)$/.test(file.mimeType)) setNativeImage(`data:${file.mimeType};base64,${file.contentBase64}`);
    }).catch(() => { if (active) setError(t('chatResponse.imageUnavailable')); });
    return () => { active = false; };
  }, [thread?.workspaceId, imagePath, t]);
  const pre = 'app-scrollbar code-font-size max-h-64 overflow-auto whitespace-pre-wrap break-words py-2 font-mono text-muted-foreground';
  return <div className="min-w-0 space-y-1 pl-6">
    {tool?.target && tool.action === 'run' && tool.target !== detail ? <pre className={pre}>{tool.target}</pre> : null}
    {tool?.itemType === 'mcp' && tool.input !== undefined ? <pre className={pre}>{JSON.stringify(tool.input, null, 2).slice(0, 131072)}</pre> : null}
    {activity.payload.detailTruncated ? <p className="text-muted-foreground">{t('chatResponse.truncated')}</p> : null}
    {detail ? <pre className={pre}>{detail}</pre> : null}
    {nativeImage ? <button type="button" onClick={() => setPreview(preview ? undefined : nativeImage)} aria-label={t('chatResponse.previewImage')}><img src={nativeImage} alt={t('chatResponse.previewImage')} className="max-h-32 max-w-48 rounded-md object-contain" /></button> : null}
    {tool?.result?.structured !== undefined ? <pre className={pre}>{JSON.stringify(tool.result.structured, null, 2).slice(0, 131072)}</pre> : null}
    {tool?.changedFiles?.map((path) => <ChatMarkdown key={path} content={`[${path.replace(/[\[\]]/g, '')}](<${path.replace(/[<>]/g, '')}>)`} streaming={false} workspaceId={thread?.workspaceId} workspacePath={workspace?.path} onOpenFile={(relativePath) => void openFile(relativePath, relativePath.split('/').at(-1) ?? relativePath)} />)}
    {tool?.result?.links?.map((link) => <Button key={link.url} type="button" size="sm" variant="link" onClick={() => void window.hearth.openExternal(link.url)}>{link.label}</Button>)}
    <div className="flex flex-wrap gap-2">{tool?.result?.images?.map((image, index) => {
      const url = `data:${image.mimeType};base64,${image.data}`;
      return <button key={index} type="button" onClick={() => setPreview(preview === url ? undefined : url)} aria-label={t('chatResponse.previewImage')}><img src={url} alt={t('chatResponse.previewImage')} className="max-h-32 max-w-48 rounded-md object-contain" onError={() => setError(t('chatResponse.imageUnavailable'))} /></button>;
    })}</div>
    {preview ? <button type="button" onClick={() => setPreview(undefined)} aria-label={t('chatComposer.close')} className="block w-full"><img src={preview} alt={t('chatResponse.previewImage')} className="max-h-96 max-w-full rounded-md object-contain" /></button> : null}
    {error ? <p className="text-muted-foreground">{error}</p> : null}
  </div>;
}
