import type { ChatMessage } from '@hearth/contracts';
import { $getRoot, $getSelection, $isRangeSelection } from 'lexical';
import { restoreComposerDocument, selectComposerRange } from './chat-composer-nodes';

/** Recalls only the latest user text into an empty editor inside a Lexical command update. */
export function recallComposerMessage(
  event: KeyboardEvent,
  messages: readonly ChatMessage[],
): boolean {
  if (
    event.key !== 'ArrowUp' ||
    event.isComposing ||
    event.shiftKey ||
    event.metaKey ||
    event.ctrlKey ||
    event.altKey ||
    $getRoot().getTextContent() !== ''
  )
    return false;
  const selection = $getSelection();
  if (!$isRangeSelection(selection) || !selection.isCollapsed()) return false;
  const message = messages.findLast(
    (message) => message.role === 'user' && message.source === 'user',
  );
  // Do not leave an empty final line when history text includes trailing line endings.
  const text = message?.content.replace(/[\r\n]+$/, '');
  if (!text?.trim()) return false;

  // Historical attachments, references, and native commands must not be restored with the text.
  restoreComposerDocument(text);
  selectComposerRange(text.length);
  event.preventDefault();
  return true;
}
