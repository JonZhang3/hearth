import { resolveAppearance } from '../../theme/color-theme-state';
import { ensureMonacoColorTheme } from './monaco-setup';
import { fontFamilyStack } from '../../theme/typography-state';
import { registerMonacoDisposer } from './monaco-lazy';
import Editor, { type OnMount } from '@monaco-editor/react';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import { toast } from '@hearth/ui/components/sonner';
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { editor, IPosition } from 'monaco-editor';
import { InMemoryClipboardMetadataManager } from 'monaco-editor/editor/browser/controller/editContext/clipboardUtils.js';

import { classifyClipboardText } from '../../../clipboard-text';
import { useAppStore } from '../../store/app-store';
import { requestChatContext } from '../chat/chat-context-target';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { SCROLLBAR_THUMB_SIZE, SCROLLBAR_TRACK_SIZE } from '../../theme/scrollbar-state';
import { useTheme } from '../../theme/theme-provider';
import { ShortcutKbd } from '../shortcuts/shortcut-kbd';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Attachment01Icon,
  ClipboardPasteIcon,
  Copy01Icon,
  ScissorIcon,
} from '@hugeicons/core-free-icons';
import { MonacoFindWidget } from './monaco-find-widget';
import { exceedsSelectionDragThreshold, hasSelectedText } from './monaco-interactions';
import { pasteMonacoText, type MonacoClipboardMetadata } from './monaco-paste';
import { installMonacoScrollbarActivity } from './monaco-scrollbar-activity';
import {
  ensureMonacoLanguage,
  MONACO_DARK_THEME,
  MONACO_LIGHT_THEME,
  monaco,
} from './monaco-setup';
import type { SyntaxLanguageId } from './language';

export { ensureMonacoLanguage } from './monaco-setup';

const MAX_VIEW_STATES = 20;
const viewStates = new Map<string, editor.ICodeEditorViewState>();
const CLIPBOARD_ACTIONS = {
  copy: 'editor.action.clipboardCopyAction',
  cut: 'editor.action.clipboardCutAction',
} as const;

function rememberViewState(key: string, state: editor.ICodeEditorViewState | null): void {
  if (!state) return;
  viewStates.delete(key);
  viewStates.set(key, state);
  while (viewStates.size > MAX_VIEW_STATES) viewStates.delete(viewStates.keys().next().value!);
}

export function disposeFileModels(modelPathPrefix: string): void {
  for (const model of monaco.editor.getModels()) {
    if (model.uri.toString().startsWith(modelPathPrefix)) model.dispose();
  }
  for (const key of [...viewStates.keys()]) {
    if (key.startsWith(modelPathPrefix)) viewStates.delete(key);
  }
}

interface SelectionClickCandidate {
  model: editor.ITextModel;
  moved: boolean;
  origin: { clientX: number; clientY: number };
  pointerId: number;
  position: IPosition;
}

/** Preserves Monaco text dragging while collapsing a selected range after a stationary click. */
function installSelectionClickCollapse(instance: editor.IStandaloneCodeEditor): () => void {
  const container = instance.getContainerDomNode();
  let candidate: SelectionClickCandidate | null = null;
  let collapseFrame: number | undefined;

  const onPointerDown = (event: PointerEvent): void => {
    candidate = null;
    if (
      event.button !== 0 ||
      event.detail !== 1 ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    )
      return;

    const target = instance.getTargetAtClientPoint(event.clientX, event.clientY);
    const model = instance.getModel();
    if (!model || target?.type !== monaco.editor.MouseTargetType.CONTENT_TEXT || !target.position)
      return;
    const startsInsideSelection =
      instance
        .getSelections()
        ?.some(
          (selection) => !selection.isEmpty() && selection.containsPosition(target.position!),
        ) ?? false;
    if (!startsInsideSelection) return;

    candidate = {
      model,
      moved: false,
      origin: { clientX: event.clientX, clientY: event.clientY },
      pointerId: event.pointerId,
      position: target.position,
    };
  };

  const onPointerMove = (event: PointerEvent): void => {
    if (!candidate || candidate.pointerId !== event.pointerId || candidate.moved) return;
    candidate.moved = exceedsSelectionDragThreshold(candidate.origin, event);
  };

  const onPointerUp = (event: PointerEvent): void => {
    const completed = candidate;
    candidate = null;
    if (
      !completed ||
      completed.pointerId !== event.pointerId ||
      completed.moved ||
      exceedsSelectionDragThreshold(completed.origin, event)
    )
      return;

    // Monaco completes its drag-and-drop branch during pointerup; collapse on the next frame afterward.
    collapseFrame = window.requestAnimationFrame(() => {
      collapseFrame = undefined;
      if (instance.getModel() !== completed.model) return;
      instance.setPosition(completed.position);
      instance.focus();
    });
  };

  const cancelCandidate = (): void => {
    candidate = null;
  };

  container.addEventListener('pointerdown', onPointerDown);
  window.addEventListener('pointermove', onPointerMove, true);
  window.addEventListener('pointerup', onPointerUp, true);
  window.addEventListener('pointercancel', cancelCandidate, true);

  return () => {
    container.removeEventListener('pointerdown', onPointerDown);
    window.removeEventListener('pointermove', onPointerMove, true);
    window.removeEventListener('pointerup', onPointerUp, true);
    window.removeEventListener('pointercancel', cancelCandidate, true);
    if (collapseFrame !== undefined) window.cancelAnimationFrame(collapseFrame);
  };
}

/** Runs Monaco's native clipboard semantics for either selected text or the current line. */
function triggerClipboardAction(
  instance: editor.IStandaloneCodeEditor | null,
  action: keyof typeof CLIPBOARD_ACTIONS,
): void {
  if (!instance) return;
  instance.focus();
  const source = hasSelectedText(instance.getSelections())
    ? 'context-menu-selection'
    : 'context-menu-line';
  instance.trigger(source, CLIPBOARD_ACTIONS[action], null);
}

/** Renders a local-worker Monaco model while retaining undo and view state across tab switches. */
export function FileMonacoEditor({
  modelPath,
  language,
  content,
  readOnly = false,
  workspaceFileContext = true,
  navigationTarget,
  onChange,
  onBlur,
}: {
  modelPath: string;
  language: SyntaxLanguageId;
  content: string;
  readOnly?: boolean;
  workspaceFileContext?: boolean;
  navigationTarget?: { line: number; column?: number; nonce: number };
  onChange: (content: string) => void;
  onBlur?: () => void;
}) {
  const appearance = useAppStore((state) => state.appearance);
  const series = appearance.series;
  const [paletteTheme, setPaletteTheme] = useState<string>();
  const codeFontSize = useAppStore((state) => state.codeFontSize);
  const codeFontFamilies = useAppStore((state) => state.codeFontFamilies);
  const codeFontFamily = fontFamilyStack(
    codeFontFamilies,
    monaco.editor.EditorOptions.fontFamily.defaultValue,
  );
  const { t } = useTranslation();
  const { resolvedTheme } = useTheme();
  useEffect(() => {
    let active = true;
    void ensureMonacoColorTheme(
      series,
      resolvedTheme,
      resolveAppearance(appearance, resolvedTheme).colors,
    )
      .then((name) => {
        if (active) {
          monaco.editor.setTheme(name);
          setPaletteTheme(name);
        }
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [series, resolvedTheme, appearance]);
  const [syntaxReady, setSyntaxReady] = useState(false);
  const [editorGeneration, setEditorGeneration] = useState(0);
  const editorRef = useRef<editor.IStandaloneCodeEditor | null>(null);
  const contentRef = useRef(content);
  const onBlurRef = useRef(onBlur);
  const suppressChangeRef = useRef(false);
  const mountCleanupRef = useRef<(() => void) | undefined>(undefined);
  contentRef.current = content;
  onBlurRef.current = onBlur;

  /** Reads and inserts Clipboard text through the same bounded policy as native paste events. */
  const pasteFromContextMenu = useCallback(async (): Promise<void> => {
    const instance = editorRef.current;
    if (!instance || readOnly) return;
    instance.focus();
    const model = instance.getModel();
    if (!model) return;

    let clipboardResult;
    try {
      clipboardResult = await window.hearth.clipboard.readText();
    } catch {
      toast.error(t('editor.pasteReadFailed'));
      return;
    }
    if (!clipboardResult.ok) {
      toast.error(t('editor.pasteTooLarge'));
      return;
    }
    if (!clipboardResult.text || editorRef.current !== instance || instance.getModel() !== model)
      return;

    const metadata = InMemoryClipboardMetadataManager.INSTANCE.get(
      clipboardResult.text,
    ) as MonacoClipboardMetadata | null;
    suppressChangeRef.current = true;
    try {
      const result = await pasteMonacoText(instance, clipboardResult.text, {
        emptySelectionClipboard: Boolean(
          instance.getOption(monaco.editor.EditorOption.emptySelectionClipboard),
        ),
        isCurrent: () => editorRef.current === instance && instance.getModel() === model,
        metadata,
      });
      if (result.status === 'pasted' || result.chunksWritten > 0) onChange(model.getValue());
      if (result.status === 'rejected' && result.reason === 'too-large') {
        toast.error(t('editor.pasteTooLarge'));
      }
    } finally {
      suppressChangeRef.current = false;
    }
  }, [onChange, readOnly, t]);

  useEffect(() => {
    let active = true;
    setSyntaxReady(false);
    void ensureMonacoLanguage(language)
      .then(() => {
        if (active) setSyntaxReady(true);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [language]);

  const handleMount = useCallback<OnMount>(
    (instance, monaco) => {
      // Application routing owns these commands, including explicitly unassigned defaults.
      for (const key of [
        monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyF,
        monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyH,
        monaco.KeyMod.CtrlCmd | monaco.KeyMod.Alt | monaco.KeyCode.KeyF,
        monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS,
      ]) {
        instance.addCommand(key, () => undefined);
      }
      editorRef.current = instance;
      // React state tracks only a primitive generation; the imperative Monaco instance remains Ref-owned.
      setEditorGeneration((generation) => generation + 1);
      const model = instance.getModel();
      if (model && model.getValue() !== contentRef.current) {
        suppressChangeRef.current = true;
        model.pushEditOperations(
          [],
          [{ range: model.getFullModelRange(), text: contentRef.current }],
          () => null,
        );
        suppressChangeRef.current = false;
      }
      const saved = viewStates.get(modelPath);
      if (saved && !navigationTarget) requestAnimationFrame(() => instance.restoreViewState(saved));
      const container = instance.getContainerDomNode();
      const host = container.closest<HTMLElement>('.file-monaco-editor-host');
      const onPasteEvent = (event: ClipboardEvent): void => {
        const text = event.clipboardData?.getData('text/plain') ?? '';
        const size = classifyClipboardText(text);
        if (size === 'direct') return;
        event.preventDefault();
        if (size === 'too-large') {
          toast.error(t('editor.pasteTooLarge'));
          return;
        }
        suppressChangeRef.current = true;
        void pasteMonacoText(instance, text, {
          emptySelectionClipboard: false,
          isCurrent: () => editorRef.current === instance,
          metadata: null,
        })
          .then((result) => {
            if (result.status === 'pasted' || result.chunksWritten > 0)
              onChange(model?.getValue() ?? instance.getValue());
          })
          .finally(() => {
            suppressChangeRef.current = false;
          });
      };
      container.addEventListener('paste', onPasteEvent, { capture: true });
      const disposeSelectionClickCollapse = installSelectionClickCollapse(instance);
      const disposeScrollbarActivity = host
        ? installMonacoScrollbarActivity([instance], host)
        : () => undefined;
      const disposeContextMenuCursor = instance.onContextMenu((event) => {
        const position = event.target.position;
        if (!position) return;
        instance.focus();
        const keepsSelection =
          instance.getSelections()?.some((selection) => selection.containsPosition(position)) ??
          false;
        if (!keepsSelection) instance.setPosition(position);
      });
      const disposeBlur = instance.onDidBlurEditorWidget(() => onBlurRef.current?.());
      mountCleanupRef.current = () => {
        container.removeEventListener('paste', onPasteEvent, { capture: true });
        disposeSelectionClickCollapse();
        disposeScrollbarActivity();
        disposeContextMenuCursor.dispose();
        disposeBlur.dispose();
      };
    },
    [modelPath, navigationTarget, onChange, t],
  );

  /** Returns the current imperative editor without exposing it through React State or Props. */
  const getEditor = useCallback(() => editorRef.current, []);

  useEffect(() => {
    const instance = editorRef.current;
    const model = instance?.getModel();
    if (!model || model.getValue() === content) return;
    suppressChangeRef.current = true;
    instance?.pushUndoStop();
    model.pushEditOperations([], [{ range: model.getFullModelRange(), text: content }], () => null);
    instance?.pushUndoStop();
    suppressChangeRef.current = false;
  }, [content]);

  /** Moves an existing Monaco model to a Chat-provided source location without recreating it. */
  useEffect(() => {
    const instance = editorRef.current;
    const model = instance?.getModel();
    if (!instance || !model || !navigationTarget) return;
    const lineNumber = Math.min(navigationTarget.line, model.getLineCount());
    const column = Math.min(navigationTarget.column ?? 1, model.getLineMaxColumn(lineNumber));
    instance.setPosition({ lineNumber, column });
    instance.revealPositionInCenter({ lineNumber, column });
    instance.focus();
  }, [editorGeneration, navigationTarget]);

  useLayoutEffect(
    () => () => {
      rememberViewState(modelPath, editorRef.current?.saveViewState() ?? null);
      mountCleanupRef.current?.();
      mountCleanupRef.current = undefined;
      editorRef.current = null;
    },
    [modelPath],
  );

  // Syntax highlighting enhances an already usable editor and must never block its first paint.
  const editorLanguage = syntaxReady && language !== 'text' ? language : 'plaintext';
  const editorTheme =
    paletteTheme ??
    (syntaxReady
      ? resolvedTheme === 'dark'
        ? MONACO_DARK_THEME
        : MONACO_LIGHT_THEME
      : resolvedTheme === 'dark'
        ? 'vs-dark'
        : 'vs');

  return (
    <ContextMenu>
      <ContextMenuTrigger asChild className="h-full min-h-0 min-w-0 select-text">
        <div
          className="file-monaco-editor-host @container/find-editor relative h-full min-h-0 min-w-0"
          onContextMenuCapture={(event) => {
            const target = event.target;
            if (
              target instanceof Element &&
              target.closest('input, textarea, [contenteditable="true"]')
            ) {
              event.stopPropagation();
            }
          }}
        >
          <Editor
            path={modelPath}
            language={editorLanguage}
            theme={editorTheme}
            defaultValue={content}
            onMount={handleMount}
            onChange={(value) => {
              if (!suppressChangeRef.current) onChange(value ?? '');
            }}
            keepCurrentModel
            saveViewState={false}
            options={{
              automaticLayout: true,
              readOnly,
              contextmenu: false,
              emptySelectionClipboard: true,
              find: { addExtraSpaceOnTop: false },
              minimap: { enabled: false },
              scrollBeyondLastLine: false,
              fontSize: codeFontSize,
              fontFamily: codeFontFamily,
              largeFileOptimizations: true,
              quickSuggestions: false,
              parameterHints: { enabled: false },
              suggestOnTriggerCharacters: false,
              wordBasedSuggestions: 'off',
              hover: { enabled: 'off' },
              folding: false,
              codeLens: false,
              links: false,
              occurrencesHighlight: 'off',
              selectionHighlight: false,
              cursorSmoothCaretAnimation: 'off',
              wordWrap: 'off',
              scrollbar: {
                // Monaco owns overflow geometry; the host owns hover and idle visibility.
                horizontal: 'visible',
                verticalScrollbarSize: SCROLLBAR_TRACK_SIZE,
                verticalSliderSize: SCROLLBAR_THUMB_SIZE,
                vertical: 'visible',
                horizontalScrollbarSize: SCROLLBAR_TRACK_SIZE,
                horizontalSliderSize: SCROLLBAR_THUMB_SIZE,
              },
            }}
          />
          {editorGeneration > 0 ? (
            <MonacoFindWidget
              editorGeneration={editorGeneration}
              getEditor={getEditor}
              readOnly={readOnly}
            />
          ) : null}
        </div>
      </ContextMenuTrigger>
      <ContextMenuContent>
        <ContextMenuGroup>
          <ContextMenuItem
            disabled={readOnly}
            onSelect={() => triggerClipboardAction(editorRef.current, 'cut')}
          >
            <HugeiconsIcon icon={ScissorIcon} />
            {t('editor.cut')}
            <ShortcutKbd className="ml-auto" commandId="editor.cut" />
          </ContextMenuItem>
          <ContextMenuItem onSelect={() => triggerClipboardAction(editorRef.current, 'copy')}>
            <HugeiconsIcon icon={Copy01Icon} />
            {t('editor.copy')}
            <ShortcutKbd className="ml-auto" commandId="editor.copy" />
          </ContextMenuItem>
          <ContextMenuItem
            disabled={!workspaceFileContext}
            onSelect={() => {
              const editor = editorRef.current;
              const selection = editor?.getSelection();
              const parts = new URL(modelPath).pathname
                .split('/')
                .filter(Boolean)
                .map(decodeURIComponent);
              if (!editor || !selection || parts[0] !== 'hearth' || !parts[1]) return;
              const path = parts.slice(2).join('/');
              const text = editor.getModel()?.getValueInRange(selection) ?? '';
              requestChatContext(WorkspaceIdSchema.parse(parts[1]), {
                kind: 'file',
                label: `${path}:${selection.startLineNumber}`,
                text: `File: ${path}:${selection.startLineNumber}-${selection.endLineNumber}\n\n${text}`,
              });
            }}
          >
            <HugeiconsIcon icon={Attachment01Icon} />
            {t('chatComposer.addContext')}
          </ContextMenuItem>
          <ContextMenuItem
            disabled={readOnly}
            onSelect={() => {
              void pasteFromContextMenu();
            }}
          >
            <HugeiconsIcon icon={ClipboardPasteIcon} />
            {t('editor.paste')}
            <ShortcutKbd className="ml-auto" commandId="editor.paste" />
          </ContextMenuItem>
        </ContextMenuGroup>
      </ContextMenuContent>
    </ContextMenu>
  );
}

registerMonacoDisposer(disposeFileModels);
