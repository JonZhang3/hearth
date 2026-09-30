import { useShortcutHandler } from '../shortcuts/shortcut-dispatch';
import { requestChatContext } from '../chat/chat-context-target';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { DiffEditor, type DiffOnMount } from '@monaco-editor/react';
import {
  ArrowDown01Icon,
  ArrowUp01Icon,
  File01Icon,
  LayoutTwoRowIcon,
  LayoutTwoColumnIcon,
  TextWrapIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { cn } from '@hearth/ui/lib/utils';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from 'react';
import { useTranslation } from 'react-i18next';
import type { editor } from 'monaco-editor';
import { useAppStore } from '../../store/app-store';
import { SCROLLBAR_THUMB_SIZE, SCROLLBAR_TRACK_SIZE } from '../../theme/scrollbar-state';
import { useTheme } from '../../theme/theme-provider';
import {
  gitDiffEditorViewOptions,
  readGitDiffToolbarState,
  writeGitDiffToolbarState,
  type DiffLayoutPreference,
  type GitDiffToolbarState,
} from './git-diff-preferences';
import { ensureMonacoLanguage, MONACO_DARK_THEME, MONACO_LIGHT_THEME } from './monaco-setup';
import type { SyntaxLanguageId } from './language';
import { installMonacoScrollbarActivity } from './monaco-scrollbar-activity';
import { readDiffViewState, writeDiffViewState } from './diff-view-state';
import { parseUnifiedDiffLines } from './unified-diff';

const MAX_DIFF_LINES_PER_SIDE = 120_000;
const MAX_DIFF_CODE_UNITS = 6_000_000;

/** Renders an immutable historical patch without inventing missing file contents. */
export function UnifiedPatchViewer({ patch }: { patch: string }) {
  return (
    <div className="app-scrollbar code-font-size h-full min-h-0 overflow-auto overscroll-contain font-mono [scrollbar-gutter:stable]">
      {parseUnifiedDiffLines(patch).map((line, index) => (
        <div
          key={index}
          className={cn(
            'grid w-max min-w-full grid-cols-[3.5rem_3.5rem_minmax(max-content,1fr)] leading-5',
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
  );
}

function lineCount(value: string): number {
  let lines = 1;
  for (let index = 0; index < value.length; index += 1)
    if (value.charCodeAt(index) === 10) lines += 1;
  return lines;
}

export interface GitDiffToolbarConfig {
  defaultLayout: DiffLayoutPreference;
  sourceLabel: string;
  tabId: string;
  viewStateKey?: string;
  onOpenFile(): void;
}

/** Gives every compact Diff action the same accessible Tooltip behavior. */
function DiffToolbarButton({
  label,
  children,
  ...props
}: {
  label: string;
  children: ReactNode;
} & Omit<ComponentProps<typeof Button>, 'children' | 'size' | 'variant'>) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span className="inline-flex">
          <Button {...props} variant="ghost" size="icon-sm" aria-label={label}>
            {children}
          </Button>
        </span>
      </TooltipTrigger>
      <TooltipContent className="pointer-events-none" side="bottom" sideOffset={6}>
        {label}
      </TooltipContent>
    </Tooltip>
  );
}

export interface TurnDiffPresentation {
  layout: DiffLayoutPreference;
  wordWrap: boolean;
  onHeightChange(height: number): void;
}

/** Compares immutable disk content with the current editable draft. */
export function FileDiffViewer({
  original,
  modified,
  language,
  modelPath,
  toolbar,
  review,
  editable = false,
  onContentChange,
  onBlur,
}: {
  original: string;
  modified: string;
  language: SyntaxLanguageId;
  modelPath: string;
  toolbar?: GitDiffToolbarConfig;
  review?: TurnDiffPresentation;
  editable?: boolean;
  onContentChange?(content: string): void;
  onBlur?(): void;
}) {
  const { t } = useTranslation();
  const { resolvedTheme } = useTheme();
  const codeFontSize = useAppStore((state) => state.codeFontSize);
  const [ready, setReady] = useState(language === 'text');
  const [editorReady, setEditorReady] = useState(false);
  const [hasChanges, setHasChanges] = useState(false);
  const [toolbarState, setToolbarState] = useState<GitDiffToolbarState>(() =>
    toolbar
      ? readGitDiffToolbarState(toolbar.tabId, toolbar.defaultLayout)
      : { layout: 'side-by-side', wordWrap: false },
  );
  const hostRef = useRef<HTMLDivElement>(null);
  const editorRef = useRef<editor.IStandaloneDiffEditor | null>(null);
  useShortcutHandler('editor.find', (context) => {
    if (!context.target || !hostRef.current?.contains(context.target)) return false;
    const target =
      focusedSideRef.current === 'original'
        ? editorRef.current?.getOriginalEditor()
        : editorRef.current?.getModifiedEditor();
    void target?.getAction('actions.find')?.run();
    return !!target;
  });
  useShortcutHandler('editor.replace', (context) => {
    if (!context.target || !hostRef.current?.contains(context.target) || !editable) return false;
    void editorRef.current
      ?.getModifiedEditor()
      .getAction('editor.action.startFindReplaceAction')
      ?.run();
    return !!editorRef.current;
  });
  const focusedSideRef = useRef<'original' | 'modified'>('modified');
  const onContentChangeRef = useRef(onContentChange);
  const onBlurRef = useRef(onBlur);
  const reviewRef = useRef(review);
  reviewRef.current = review;
  const scrollbarCleanupRef = useRef<(() => void) | undefined>(undefined);
  onContentChangeRef.current = onContentChange;
  onBlurRef.current = onBlur;
  const oversized =
    original.length + modified.length > MAX_DIFF_CODE_UNITS ||
    lineCount(original) > MAX_DIFF_LINES_PER_SIDE ||
    lineCount(modified) > MAX_DIFF_LINES_PER_SIDE;
  useEffect(() => {
    let active = true;
    void ensureMonacoLanguage(language).then(() => {
      if (active) setReady(true);
    });
    return () => {
      active = false;
    };
  }, [language]);
  useEffect(() => () => scrollbarCleanupRef.current?.(), []);
  useEffect(() => {
    if (!toolbar) return;
    setToolbarState(readGitDiffToolbarState(toolbar.tabId, toolbar.defaultLayout));
  }, [toolbar?.defaultLayout, toolbar?.tabId]);
  useEffect(() => {
    if (!oversized && ready) return;
    scrollbarCleanupRef.current?.();
    scrollbarCleanupRef.current = undefined;
    editorRef.current = null;
    setEditorReady(false);
    setHasChanges(false);
  }, [oversized, ready]);
  const handleMount = useCallback<DiffOnMount>(
    (instance, monaco) => {
      for (const editor of [instance.getOriginalEditor(), instance.getModifiedEditor()]) {
        for (const key of [
          monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyF,
          monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyH,
          monaco.KeyMod.CtrlCmd | monaco.KeyMod.Alt | monaco.KeyCode.KeyF,
          monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS,
        ])
          editor.addCommand(key, () => undefined);
      }
      scrollbarCleanupRef.current?.();
      const host = hostRef.current;
      if (!host) return;
      editorRef.current = instance;
      setEditorReady(true);
      const viewStateKey = toolbar?.viewStateKey ?? toolbar?.tabId;
      const savedViewState = viewStateKey ? readDiffViewState(viewStateKey) : undefined;
      if (savedViewState) requestAnimationFrame(() => instance.restoreViewState(savedViewState));
      const syncHeight = () => {
        if (!reviewRef.current) return;
        const height = Math.max(
          instance.getOriginalEditor().getContentHeight(),
          instance.getModifiedEditor().getContentHeight(),
        );
        reviewRef.current.onHeightChange(Math.max(60, height));
      };
      const syncChanges = (): void => {
        setHasChanges(Boolean(instance.getLineChanges()?.length));
        syncHeight();
      };
      const modifiedEditor = instance.getModifiedEditor();
      const originalFocus = instance.getOriginalEditor().onDidFocusEditorText(() => {
        focusedSideRef.current = 'original';
      });
      const modifiedFocus = modifiedEditor.onDidFocusEditorText(() => {
        focusedSideRef.current = 'modified';
      });
      const disposeScrollbarActivity = installMonacoScrollbarActivity(
        [instance.getOriginalEditor(), modifiedEditor],
        host,
      );
      const disposeDiffUpdate = instance.onDidUpdateDiff(syncChanges);
      const originalSize = instance.getOriginalEditor().onDidContentSizeChange(syncHeight);
      const modifiedSize = modifiedEditor.onDidContentSizeChange(syncHeight);
      const disposeContentChange = editable
        ? modifiedEditor.onDidChangeModelContent(() =>
            onContentChangeRef.current?.(modifiedEditor.getValue()),
          )
        : undefined;
      const disposeBlur = editable
        ? modifiedEditor.onDidBlurEditorWidget(() => onBlurRef.current?.())
        : undefined;
      syncChanges();
      scrollbarCleanupRef.current = () => {
        if (viewStateKey) writeDiffViewState(viewStateKey, instance.saveViewState());
        disposeScrollbarActivity();
        originalFocus.dispose();
        modifiedFocus.dispose();
        disposeDiffUpdate.dispose();
        originalSize.dispose();
        modifiedSize.dispose();
        disposeContentChange?.dispose();
        disposeBlur?.dispose();
        if (editorRef.current === instance) editorRef.current = null;
      };
    },
    [editable, toolbar?.tabId, toolbar?.viewStateKey],
  );

  useEffect(() => {
    const instance = editorRef.current;
    if (!review || !instance) return;
    instance.updateOptions({ ...gitDiffEditorViewOptions(review), fontSize: codeFontSize });
    const frame = requestAnimationFrame(() =>
      review.onHeightChange(
        Math.max(
          60,
          instance.getOriginalEditor().getContentHeight(),
          instance.getModifiedEditor().getContentHeight(),
        ),
      ),
    );
    return () => cancelAnimationFrame(frame);
  }, [review?.layout, review?.wordWrap, codeFontSize, editorReady]);

  /** Applies a tab-local view override without recreating either Monaco model. */
  const applyToolbarState = useCallback(
    (next: GitDiffToolbarState): void => {
      if (!toolbar) return;
      writeGitDiffToolbarState(toolbar.tabId, next);
      setToolbarState(next);
      editorRef.current?.updateOptions(gitDiffEditorViewOptions(next));
    },
    [toolbar],
  );

  const layoutLabel = t(
    toolbarState.layout === 'side-by-side'
      ? 'sourceControl.diffToolbar.switchInline'
      : 'sourceControl.diffToolbar.switchSideBySide',
  );
  const wrapLabel = t(
    toolbarState.wordWrap
      ? 'sourceControl.diffToolbar.disableWordWrap'
      : 'sourceControl.diffToolbar.enableWordWrap',
  );
  const viewOptions = review
    ? gitDiffEditorViewOptions(review)
    : toolbar
      ? gitDiffEditorViewOptions(toolbarState)
      : {};

  const editorContent = oversized ? (
    <div className="grid h-full min-h-0 grid-cols-2 divide-x">
      <pre className="code-font-size file-scroll-surface overflow-auto whitespace-pre p-3">
        {original}
      </pre>
      <pre className="code-font-size file-scroll-surface overflow-auto whitespace-pre p-3">
        {modified}
      </pre>
    </div>
  ) : !ready ? (
    <div className="h-full animate-pulse bg-muted/20" />
  ) : (
    <div
      ref={hostRef}
      className="file-monaco-diff-host min-h-0 min-w-0 w-full flex-1 overflow-hidden"
    >
      <DiffEditor
        width="100%"
        height="100%"
        onMount={handleMount}
        theme={resolvedTheme === 'dark' ? MONACO_DARK_THEME : MONACO_LIGHT_THEME}
        original={original}
        modified={modified}
        language={language}
        originalModelPath={`${modelPath}?disk`}
        modifiedModelPath={`${modelPath}?draft`}
        keepCurrentOriginalModel={false}
        keepCurrentModifiedModel={false}
        options={{
          automaticLayout: true,
          readOnly: !editable,
          originalEditable: false,
          renderOverviewRuler: !review,
          renderMarginRevertIcon: editable,
          fontSize: codeFontSize,
          minimap: { enabled: false },
          scrollBeyondLastLine: false,
          scrollbar: {
            // Keep both sides on the host's shared visibility clock without a second auto-hide timer.
            vertical: review ? 'hidden' : 'visible',
            handleMouseWheel: !review,
            horizontal: 'visible',
            verticalScrollbarSize: SCROLLBAR_TRACK_SIZE,
            verticalSliderSize: SCROLLBAR_THUMB_SIZE,
            horizontalScrollbarSize: SCROLLBAR_TRACK_SIZE,
            horizontalSliderSize: SCROLLBAR_THUMB_SIZE,
          },
          ...viewOptions,
        }}
      />
    </div>
  );

  return (
    <div className="flex h-full min-h-0 min-w-0 w-full flex-col overflow-hidden">
      {toolbar && !review ? (
        <header className="flex h-10 shrink-0 items-center gap-3 border-b border-border/60 px-2">
          <span
            className="min-w-0 flex-1 truncate px-1 text-xs text-muted-foreground"
            title={toolbar.sourceLabel}
          >
            {toolbar.sourceLabel}
          </span>
          <div className="flex shrink-0 items-center gap-0.5">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={!editorReady}
              onClick={() => {
                const instance = editorRef.current;
                if (!instance) return;
                const selectedEditor =
                  focusedSideRef.current === 'original'
                    ? instance.getOriginalEditor()
                    : instance.getModifiedEditor();
                const selection = selectedEditor.getSelection();
                const url = new URL(modelPath);
                if (!selection || url.protocol !== 'hearth-git-diff:') return;
                const path = decodeURIComponent(url.pathname.split('/')[1] ?? '');
                const text = selectedEditor.getModel()?.getValueInRange(selection) ?? '';
                requestChatContext(WorkspaceIdSchema.parse(url.hostname), {
                  kind: 'review',
                  label: `${path}:${selection.startLineNumber}`,
                  text: `Diff: ${toolbar.sourceLabel}\nFile: ${path}:${selection.startLineNumber}-${selection.endLineNumber}\n\n${text}`,
                });
              }}
            >
              {t('chatComposer.addContext')}
            </Button>
            <DiffToolbarButton
              label={t('sourceControl.diffToolbar.openFile')}
              onClick={toolbar.onOpenFile}
            >
              <HugeiconsIcon icon={File01Icon} strokeWidth={1.7} />
            </DiffToolbarButton>
            <DiffToolbarButton
              label={layoutLabel}
              disabled={!editorReady}
              onClick={() =>
                applyToolbarState({
                  ...toolbarState,
                  layout: toolbarState.layout === 'side-by-side' ? 'inline' : 'side-by-side',
                })
              }
            >
              <HugeiconsIcon
                icon={
                  toolbarState.layout === 'side-by-side' ? LayoutTwoRowIcon : LayoutTwoColumnIcon
                }
                strokeWidth={1.7}
              />
            </DiffToolbarButton>
            <DiffToolbarButton
              label={t('sourceControl.diffToolbar.previousChange')}
              disabled={!hasChanges}
              onClick={() => editorRef.current?.goToDiff('previous')}
            >
              <HugeiconsIcon icon={ArrowUp01Icon} strokeWidth={1.8} />
            </DiffToolbarButton>
            <DiffToolbarButton
              label={t('sourceControl.diffToolbar.nextChange')}
              disabled={!hasChanges}
              onClick={() => editorRef.current?.goToDiff('next')}
            >
              <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={1.8} />
            </DiffToolbarButton>
            <DiffToolbarButton
              label={wrapLabel}
              disabled={!editorReady}
              aria-pressed={toolbarState.wordWrap}
              className={toolbarState.wordWrap ? 'bg-accent text-accent-foreground' : undefined}
              onClick={() =>
                applyToolbarState({ ...toolbarState, wordWrap: !toolbarState.wordWrap })
              }
            >
              <HugeiconsIcon icon={TextWrapIcon} strokeWidth={1.7} />
            </DiffToolbarButton>
          </div>
        </header>
      ) : null}
      {editorContent}
    </div>
  );
}
