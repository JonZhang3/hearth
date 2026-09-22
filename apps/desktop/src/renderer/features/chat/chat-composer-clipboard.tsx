import { useEffect } from 'react';
import { useLexicalComposerContext } from '@lexical/react/LexicalComposerContext';
import {
  $createTextNode,
  $createLineBreakNode,
  $getRoot,
  $getSelection,
  $isRangeSelection,
  COPY_COMMAND,
  CUT_COMMAND,
  PASTE_COMMAND,
  COMMAND_PRIORITY_HIGH,
  type LexicalNode,
} from 'lexical';
import { ChatDraftDocumentSchema } from '@hearth/contracts';
import {
  ChatMentionNode,
  composerPointOffset,
  readComposerReferences,
} from './chat-composer-nodes';
import { resolveInlineRanges } from './chat-composer-document';

const REFERENCE_CLIPBOARD_TYPE = 'application/x-hearth-chat-references';

/** Preserves reference metadata between editors while external plain text remains plain text. */
export function ComposerClipboardPlugin() {
  const [editor] = useLexicalComposerContext();
  useEffect(() => {
    const copy = (event: ClipboardEvent | KeyboardEvent | null, cut: boolean) => {
      if (!(event instanceof ClipboardEvent) || !event.clipboardData) return false;
      const selection = $getSelection();
      if (!$isRangeSelection(selection) || selection.isCollapsed()) return false;
      const anchor = composerPointOffset(selection.anchor),
        focus = composerPointOffset(selection.focus);
      const start = Math.min(anchor, focus),
        end = Math.max(anchor, focus);
      const text = $getRoot().getTextContent().slice(start, end);
      const references = readComposerReferences();
      const ranges = references.ranges
        .filter((range) => range.start >= start && range.end <= end)
        .map((range) => ({ ...range, start: range.start - start, end: range.end - start }));
      event.clipboardData.setData('text/plain', text);
      event.clipboardData.setData(
        REFERENCE_CLIPBOARD_TYPE,
        JSON.stringify({
          text,
          document: {
            version: 1,
            images: [],
            contexts: references.contexts.filter(({ id }) =>
              ranges.some(({ contextId }) => contextId === id),
            ),
            inlineReferences: { version: 1, ranges },
          },
        }),
      );
      event.preventDefault();
      if (cut) selection.removeText();
      return true;
    };
    const unregister = [
      editor.registerCommand(COPY_COMMAND, (event) => copy(event, false), COMMAND_PRIORITY_HIGH),
      editor.registerCommand(CUT_COMMAND, (event) => copy(event, true), COMMAND_PRIORITY_HIGH),
      editor.registerCommand(
        PASTE_COMMAND,
        (event) => {
          if (
            !(event instanceof ClipboardEvent) ||
            !event.clipboardData ||
            event.clipboardData.files.length
          )
            return false;
          const selection = $getSelection();
          if (!$isRangeSelection(selection)) return false;
          const text = event.clipboardData.getData('text/plain');
          if (!text) return false;
          let document;
          try {
            const payload = JSON.parse(event.clipboardData.getData(REFERENCE_CLIPBOARD_TYPE));
            if (payload.text === text) document = ChatDraftDocumentSchema.parse(payload.document);
          } catch {
            /* Missing or invalid metadata falls back to the clipboard's plain text. */
          }
          const ranges = resolveInlineRanges(text, document);
          const nodes: LexicalNode[] = [];
          const append = (value: string) =>
            value.split('\n').forEach((line, index) => {
              if (index) nodes.push($createLineBreakNode());
              if (line) nodes.push($createTextNode(line));
            });
          let cursor = 0;
          for (const range of ranges) {
            append(text.slice(cursor, range.start));
            const context = document!.contexts.find(({ id }) => id === range.contextId)!;
            nodes.push(new ChatMentionNode({ ...context, id: crypto.randomUUID() }));
            cursor = range.end;
          }
          append(text.slice(cursor));
          selection.insertNodes(nodes);
          event.preventDefault();
          return true;
        },
        COMMAND_PRIORITY_HIGH,
      ),
    ];
    return () => {
      for (const dispose of unregister) dispose();
    };
  }, [editor]);
  return null;
}
