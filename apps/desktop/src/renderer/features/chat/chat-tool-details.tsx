import { useEffect, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { ChatActivity } from '@hearth/contracts';
import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon } from '@hugeicons/core-free-icons';
import { Button } from '@hearth/ui/components/button';
import { AgentCode, type AgentCodeLanguage } from '@hearth/ui/components/agents/agent-code';
import { cn } from '@hearth/ui/lib/utils';
import { resolveChatFileLink } from './chat-file-links';
import { ChatMarkdown } from './chat-markdown';
import { useAppStore } from '../../store/app-store';
import { resolveChatToolPresentation } from './chat-tool-presentation';
import {
  parseChatDiffLines,
  resolveChatToolFileChanges,
  summarizeChatDiff,
  type ChatToolFileChange,
} from './chat-tool-diff';

/** Renders result blocks without treating tool output as assistant Markdown or executable HTML. */
export function ChatToolDetails({
  activity,
  detail,
  active = true,
}: {
  activity: ChatActivity;
  detail: string;
  active?: boolean;
}) {
  const { t } = useTranslation();
  const tool = resolveChatToolPresentation(activity);
  const thread = useAppStore((state) => state.chatThreads[activity.threadId]?.snapshot?.thread);
  const projects = useAppStore((state) => state.projects);
  const openFile = useAppStore((state) => state.openFile);
  const workspace = projects
    .flatMap((project) => project.workspaces)
    .find((workspace) => workspace.id === thread?.workspaceId);
  const [preview, setPreview] = useState<string>();
  const [error, setError] = useState('');
  const [nativeImage, setNativeImage] = useState<string>();
  const imagePath =
    tool?.itemType === 'image-view' && tool.target && workspace?.path
      ? resolveChatFileLink(tool.target, workspace.path)?.relativePath
      : undefined;
  useEffect(() => {
    let mounted = true;
    setNativeImage(undefined);
    if (active && thread?.workspaceId && imagePath)
      void window.hearth.files
        .read(thread.workspaceId, imagePath)
        .then((file) => {
          if (
            mounted &&
            file.kind === 'binary-preview' &&
            /^image\/(png|jpeg|gif|webp)$/.test(file.mimeType)
          )
            setNativeImage(`data:${file.mimeType};base64,${file.contentBase64}`);
        })
        .catch(() => {
          if (mounted) setError(t('chatResponse.imageUnavailable'));
        });
    return () => {
      mounted = false;
    };
  }, [active, thread?.workspaceId, imagePath, t]);
  if (tool?.itemType === 'command') {
    const output = tool.detail ?? activity.detail ?? tool.outputDelta ?? '';
    return (
      <CommandToolDetails command={tool.target ?? ''} output={output} exitCode={tool.exitCode} />
    );
  }
  if (tool?.itemType === 'file-change') {
    const changes = resolveChatToolFileChanges(activity, tool);
    return (
      <FileChangeToolDetails
        changes={changes}
        onOpenFile={(path) => {
          const relativePath = workspace?.path
            ? (resolveChatFileLink(path, workspace.path)?.relativePath ?? path)
            : path;
          void openFile(relativePath, relativePath.split('/').at(-1) ?? relativePath);
        }}
      />
    );
  }
  const input =
    tool?.input !== undefined ? JSON.stringify(tool.input, null, 2).slice(0, 131072) : '';
  const output = [
    detail,
    tool?.outputDelta && tool.outputDelta !== detail ? tool.outputDelta : undefined,
  ]
    .filter(Boolean)
    .join('\n');
  const structured =
    tool?.result?.structured !== undefined
      ? JSON.stringify(tool.result.structured, null, 2).slice(0, 131072)
      : '';
  return (
    <div className="ml-7 mt-2 min-w-0 space-y-3 pb-1">
      {tool?.target && tool.action === 'run' && tool.target !== detail ? (
        <ToolCodeSection label={t('toolDetails.command')} code={tool.target} language="bash" />
      ) : null}
      {input ? (
        <ToolCodeSection label={t('toolDetails.input')} code={input} language="json" />
      ) : null}
      {activity.payload.detailTruncated ? (
        <p className="text-muted-foreground">{t('chatResponse.truncated')}</p>
      ) : null}
      {output ? (
        <ToolCodeSection
          label={t('toolDetails.output')}
          code={output}
          language={commandOutputLanguage(tool?.target ?? '', output)}
          copy
        />
      ) : null}
      {nativeImage ? (
        <button
          type="button"
          onClick={() => setPreview(preview ? undefined : nativeImage)}
          aria-label={t('chatResponse.previewImage')}
        >
          <img
            src={nativeImage}
            alt={t('chatResponse.previewImage')}
            className="max-h-32 max-w-48 rounded-md object-contain"
          />
        </button>
      ) : null}
      {structured ? (
        <ToolCodeSection label={t('toolDetails.result')} code={structured} language="json" copy />
      ) : null}
      {tool?.changedFiles?.map((path) => (
        <ChatMarkdown
          key={path}
          content={`[${path.replace(/[\[\]]/g, '')}](<${path.replace(/[<>]/g, '')}>)`}
          streaming={false}
          workspaceId={thread?.workspaceId}
          workspacePath={workspace?.path}
          onOpenFile={(relativePath) =>
            void openFile(relativePath, relativePath.split('/').at(-1) ?? relativePath)
          }
        />
      ))}
      {tool?.result?.links?.map((link) => (
        <Button
          key={link.url}
          type="button"
          size="sm"
          variant="link"
          onClick={() => void window.hearth.openExternal(link.url)}
        >
          {link.label}
        </Button>
      ))}
      <div className="flex flex-wrap gap-2">
        {tool?.result?.images?.map((image, index) => {
          const url = `data:${image.mimeType};base64,${image.data}`;
          return (
            <button
              key={index}
              type="button"
              onClick={() => setPreview(preview === url ? undefined : url)}
              aria-label={t('chatResponse.previewImage')}
            >
              <img
                src={url}
                alt={t('chatResponse.previewImage')}
                className="max-h-32 max-w-48 rounded-md object-contain"
                onError={() => setError(t('chatResponse.imageUnavailable'))}
              />
            </button>
          );
        })}
      </div>
      {preview ? (
        <button
          type="button"
          onClick={() => setPreview(undefined)}
          aria-label={t('chatComposer.close')}
          className="block w-full"
        >
          <img
            src={preview}
            alt={t('chatResponse.previewImage')}
            className="max-h-96 max-w-full rounded-md object-contain"
          />
        </button>
      ) : null}
      {error ? <p className="text-muted-foreground">{error}</p> : null}
    </div>
  );
}

/** Reuses the same readable shell surface for Provider-neutral tool payloads. */
function ToolCodeSection({
  label,
  code,
  language,
  copy = false,
}: {
  label: string;
  code: string;
  language: AgentCodeLanguage;
  copy?: boolean;
}) {
  const { t } = useTranslation();
  return (
    <ToolOutputSection
      label={label}
      actions={
        copy ? (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={t('chatResponse.copy')}
            onClick={() => void window.hearth.clipboard.writeText(code)}
          >
            <HugeiconsIcon icon={Copy01Icon} className="size-3.5" aria-hidden="true" />
          </Button>
        ) : undefined
      }
    >
      <div className="app-scrollbar max-h-96 min-h-0 overflow-auto overscroll-contain rounded-lg border border-border/70 bg-muted/45 px-3 py-2.5 [scrollbar-gutter:stable]">
        <AgentCode
          code={code}
          language={language}
          className="min-w-full w-max text-foreground/85"
        />
      </div>
    </ToolOutputSection>
  );
}

/** Displays a shell invocation and its output as one inspectable console surface. */
function CommandToolDetails({
  command,
  output,
  exitCode,
}: {
  command: string;
  output: string;
  exitCode?: number;
}) {
  const { t } = useTranslation();
  const copyValue = [`$ ${command}`, output].filter(Boolean).join('\n');
  const outputLanguage = commandOutputLanguage(command, output);
  return (
    <div className="ml-7 mt-2 min-w-0 space-y-3 pb-1">
      <ToolOutputSection label={t('toolDetails.command')}>
        <div className="app-scrollbar overflow-x-auto rounded-lg border border-border/70 bg-muted/45 px-3 py-2.5 [scrollbar-gutter:stable]">
          <AgentCode code={command} language="bash" className="min-w-max text-foreground/90" />
        </div>
      </ToolOutputSection>
      {output || typeof exitCode === 'number' ? (
        <ToolOutputSection
          label={t('toolDetails.output')}
          actions={
            <>
              {typeof exitCode === 'number' && exitCode !== 0 ? (
                <span className="rounded-md bg-destructive/10 px-1.5 py-0.5 font-mono code-font-size tabular-nums text-destructive">
                  {t('chatResponse.exitCode')}: {exitCode}
                </span>
              ) : null}
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t('chatResponse.copy')}
                onClick={() => void window.hearth.clipboard.writeText(copyValue)}
              >
                <HugeiconsIcon icon={Copy01Icon} className="size-3.5" aria-hidden="true" />
              </Button>
            </>
          }
        >
          <div className="app-scrollbar max-h-96 min-h-0 overflow-auto overscroll-contain rounded-lg border border-border/70 bg-muted/45 px-3 py-2.5 [scrollbar-gutter:stable]">
            {output ? (
              <AgentCode
                code={output}
                language={outputLanguage}
                className="min-w-full w-max text-foreground/85"
              />
            ) : (
              <span className="text-muted-foreground">{t('chatResponse.done')}</span>
            )}
          </div>
        </ToolOutputSection>
      ) : null}
    </div>
  );
}

/** Gives command details a stable hierarchy without nesting decorative cards. */
function ToolOutputSection({
  label,
  actions,
  children,
}: {
  label: string;
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="min-w-0">
      <div className="mb-1.5 flex min-h-6 items-center gap-2 px-0.5 text-sm text-muted-foreground">
        <span className="font-medium">{label}</span>
        <span className="ml-auto flex items-center gap-1">{actions}</span>
      </div>
      {children}
    </section>
  );
}

/** Highlights common file-read output while leaving arbitrary process output literal. */
export function commandOutputLanguage(command: string, output: string): AgentCodeLanguage {
  if (
    /\.(?:md|mdx)(?:[\s'";|]|$)/i.test(command) ||
    /^\s{0,3}(?:#{1,6}\s|[-*+]\s|```|\|.+\|)/m.test(output)
  )
    return 'markdown';
  if (/\.(?:json|jsonc)(?:[\s'";|]|$)/i.test(command) && /^\s*[\[{]/.test(output)) return 'json';
  return 'text';
}

/** Displays each changed file as an inline, line-numbered unified diff. */
function FileChangeToolDetails({
  changes,
  onOpenFile,
}: {
  changes: ChatToolFileChange[];
  onOpenFile: (path: string) => void;
}) {
  const { t } = useTranslation();
  if (changes.length === 0) return null;
  return (
    <div className="ml-7 mt-1 space-y-2">
      {changes.map((change, index) => {
        const stats = summarizeChatDiff(change.diff);
        return (
          <div
            key={`${change.path}:${index}`}
            className="overflow-hidden rounded-xl border border-border/80 bg-card/45"
          >
            <div className="flex h-9 items-center gap-2 border-b border-border/70 px-3 text-sm">
              <button
                type="button"
                className="min-w-0 flex-1 truncate text-left text-muted-foreground hover:text-foreground"
                title={change.path}
                onClick={() => onOpenFile(change.path)}
              >
                {change.path}
              </button>
              <DiffStats additions={stats.additions} deletions={stats.deletions} />
              {change.diff ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t('chatResponse.copy')}
                  onClick={() => void window.hearth.clipboard.writeText(change.diff)}
                >
                  <HugeiconsIcon icon={Copy01Icon} className="size-4" aria-hidden="true" />
                </Button>
              ) : null}
            </div>
            {change.diff ? (
              <div className="app-scrollbar code-font-size max-h-96 min-h-0 overscroll-contain overflow-auto font-mono [scrollbar-gutter:stable]">
                {parseChatDiffLines(change.diff).map((line, lineIndex) => (
                  <div
                    key={lineIndex}
                    className={cn(
                      'grid w-max min-w-full grid-cols-[3rem_3rem_minmax(max-content,1fr)] leading-5',
                      line.kind === 'addition' && 'bg-emerald-500/12',
                      line.kind === 'deletion' && 'bg-destructive/15',
                      line.kind === 'meta' && 'text-muted-foreground',
                    )}
                  >
                    <span className="select-none border-r border-border/40 px-2 text-right text-muted-foreground/55">
                      {line.oldLine ?? ''}
                    </span>
                    <span className="select-none border-r border-border/40 px-2 text-right text-muted-foreground/55">
                      {line.newLine ?? ''}
                    </span>
                    <code
                      className={cn(
                        'whitespace-pre px-3',
                        line.kind === 'addition' && 'text-emerald-400',
                        line.kind === 'deletion' && 'text-red-400',
                      )}
                    >
                      {line.content || ' '}
                    </code>
                  </div>
                ))}
              </div>
            ) : null}
          </div>
        );
      })}
    </div>
  );
}

/** Keeps additions and deletions aligned across compact and expanded file rows. */
export function DiffStats({ additions, deletions }: { additions: number; deletions: number }) {
  if (additions === 0 && deletions === 0) return null;
  return (
    <span className="flex shrink-0 gap-1 font-mono code-font-size tabular-nums">
      <span className="text-emerald-400">+{additions}</span>
      <span className="text-red-400">-{deletions}</span>
    </span>
  );
}
