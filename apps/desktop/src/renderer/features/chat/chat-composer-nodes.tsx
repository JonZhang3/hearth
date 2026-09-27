import {
  $createParagraphNode,
  $createLineBreakNode,
  $createTextNode,
  $getRoot,
  $isElementNode,
  $isTextNode,
  $createRangeSelection,
  $setSelection,
  DecoratorNode,
  type LexicalNode,
  type NodeKey,
  type SerializedLexicalNode,
  type RangeSelection,
} from 'lexical';
import type { ReactElement } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { BookOpen02Icon } from '@hugeicons/core-free-icons';
import { ChatContextSchema, type ChatContext, type ChatDraftDocument } from '@hearth/contracts';
import { FileTypeIcon } from '../../components/file-type-icon';
import { referenceText, resolveInlineRanges, type InlineRange } from './chat-composer-document';

/** An immutable inline reference whose display label never changes its serialized path. */
export class ChatMentionNode extends DecoratorNode<ReactElement> {
  __context: ChatContext;
  static getType(): string {
    return 'chat-mention';
  }
  static clone(node: ChatMentionNode): ChatMentionNode {
    return new ChatMentionNode(node.__context, node.__key);
  }
  static importJSON(value: SerializedLexicalNode & { context: ChatContext }): ChatMentionNode {
    return new ChatMentionNode(ChatContextSchema.parse(value.context));
  }
  constructor(context: ChatContext, key?: NodeKey) {
    super(key);
    this.__context = context;
  }
  createDOM(): HTMLElement {
    const element = document.createElement('span');
    element.className = 'inline-block align-baseline rounded-sm [&[data-selected]]:bg-accent';
    element.dataset.chatReference = this.__context.id;
    return element;
  }
  updateDOM(): false {
    return false;
  }
  exportJSON(): SerializedLexicalNode & { context: ChatContext } {
    return { ...super.exportJSON(), type: 'chat-mention', version: 1, context: this.__context };
  }
  getTextContent(): string {
    return referenceText(this.__context);
  }
  isInline(): true {
    return true;
  }
  isKeyboardSelectable(): false {
    return false;
  }
  decorate(): ReactElement {
    const context = this.__context;
    return (
      <span
        title={context.label}
        contentEditable={false}
        spellCheck={false}
        className="inline-flex max-w-full select-none items-center gap-1 align-[-0.125em] font-mono text-[length:var(--ui-font-size)] leading-none text-primary"
      >
        {context.kind === 'file' ? (
          <FileTypeIcon
            path={context.label}
            directory={context.pathKind === 'directory'}
            className="size-[1em]"
          />
        ) : null}
        <span className="max-w-[30ch] truncate">
          {context.kind === 'file' ? context.label.split('/').at(-1) : context.label}
        </span>
      </span>
    );
  }
}

/** An atomic Skill invocation that remains plain slash text in the submitted prompt. */
export class ChatSkillNode extends DecoratorNode<ReactElement> {
  __invocation: string;
  static getType(): string {
    return 'chat-skill';
  }
  static clone(node: ChatSkillNode): ChatSkillNode {
    return new ChatSkillNode(node.__invocation, node.__key);
  }
  static importJSON(value: SerializedLexicalNode & { invocation: string }): ChatSkillNode {
    return new ChatSkillNode(value.invocation);
  }
  constructor(invocation: string, key?: NodeKey) {
    super(key);
    this.__invocation = invocation.replace(/^\/+/, '');
  }
  createDOM(): HTMLElement {
    const element = document.createElement('span');
    element.className = 'inline-block align-baseline rounded-md';
    return element;
  }
  updateDOM(): false {
    return false;
  }
  exportJSON(): SerializedLexicalNode & { invocation: string } {
    return { ...super.exportJSON(), type: 'chat-skill', version: 1, invocation: this.__invocation };
  }
  getTextContent(): string {
    return `/${this.__invocation}`;
  }
  isInline(): true {
    return true;
  }
  isKeyboardSelectable(): false {
    return false;
  }
  decorate(): ReactElement {
    return (
      <span
        title={`/${this.__invocation}`}
        contentEditable={false}
        spellCheck={false}
        className="inline-flex max-w-full select-none items-center gap-1 rounded-md bg-primary px-1.5 py-0.5 align-[-0.125em] text-[length:var(--ui-font-size)] leading-none text-primary-foreground"
      >
        <HugeiconsIcon icon={BookOpen02Icon} className="size-[1em] shrink-0" strokeWidth={2} />
        <span className="max-w-[30ch] truncate">{this.__invocation}</span>
      </span>
    );
  }
}

/** Enumerates leaf offsets using Lexical's paragraph separator semantics. */
export function composerLeaves(): Array<{ node: LexicalNode; start: number; end: number }> {
  const leaves: Array<{ node: LexicalNode; start: number; end: number }> = [];
  let offset = 0;
  const visit = (node: LexicalNode) => {
    if ($isElementNode(node) && node.getChildrenSize()) {
      for (const child of node.getChildren()) visit(child);
      return;
    }
    const size = node.getTextContentSize();
    leaves.push({ node, start: offset, end: offset + size });
    offset += size;
  };
  $getRoot()
    .getChildren()
    .forEach((node, index) => {
      if (index) offset += 2;
      visit(node);
    });
  return leaves;
}

/** Converts a Lexical selection point to the persisted text coordinate system. */
export function composerPointOffset(point: RangeSelection['anchor']): number {
  const leaves = composerLeaves();
  const node = point.getNode();
  if ($isTextNode(node))
    return (leaves.find((leaf) => leaf.node.getKey() === node.getKey())?.start ?? 0) + point.offset;
  if ($isElementNode(node)) {
    const children = node.getChildren();
    const child = children[point.offset];
    if (child)
      return leaves.find((leaf) => leaf.node.is(child) || child.isParentOf(leaf.node))?.start ?? 0;
    const last = children.at(-1);
    if (last)
      return (
        leaves.filter((leaf) => leaf.node.is(last) || last.isParentOf(leaf.node)).at(-1)?.end ?? 0
      );
  }
  return leaves.find((leaf) => leaf.node.is(node))?.start ?? 0;
}

/** Selects a text range, placing token-boundary cursors in their parent instead of inside a chip. */
export function selectComposerRange(start: number, end = start): RangeSelection {
  const selection = $createRangeSelection();
  const leaves = composerLeaves();
  const set = (point: RangeSelection['anchor'], offset: number) => {
    const leaf = leaves.find((item) => offset >= item.start && offset <= item.end) ?? leaves.at(-1);
    if (!leaf) {
      point.set($getRoot().getKey(), 0, 'element');
      return;
    }
    if ($isTextNode(leaf.node))
      point.set(
        leaf.node.getKey(),
        Math.max(0, Math.min(offset - leaf.start, leaf.end - leaf.start)),
        'text',
      );
    else if ($isElementNode(leaf.node)) point.set(leaf.node.getKey(), 0, 'element');
    else
      point.set(
        leaf.node.getParentOrThrow().getKey(),
        leaf.node.getIndexWithinParent() + (offset >= leaf.end ? 1 : 0),
        'element',
      );
  };
  set(selection.anchor, start);
  set(selection.focus, end);
  $setSelection(selection);
  return selection;
}

/** Collects current node identities and positions after edits, including undo and paste. */
export function readComposerReferences(): { contexts: ChatContext[]; ranges: InlineRange[] } {
  const contexts: ChatContext[] = [];
  const ranges: InlineRange[] = [];
  for (const { node, start, end } of composerLeaves())
    if (node instanceof ChatMentionNode) {
      contexts.push(node.__context);
      ranges.push({ contextId: node.__context.id, start, end });
    }
  return { contexts, ranges };
}

/** Restores an external document only; normal edits never rebuild the editor tree. */
export function restoreComposerDocument(text: string, document?: ChatDraftDocument): void {
  const root = $getRoot();
  root.clear();
  const ranges = resolveInlineRanges(text, document);
  const paragraph = $createParagraphNode();
  root.append(paragraph);
  const append = (value: string) => {
    value.split('\n').forEach((line, index) => {
      if (index) paragraph.append($createLineBreakNode());
      if (line) paragraph.append($createTextNode(line));
    });
  };
  let cursor = 0;
  for (const range of ranges) {
    append(text.slice(cursor, range.start));
    paragraph.append(
      new ChatMentionNode(document!.contexts.find(({ id }) => id === range.contextId)!),
    );
    cursor = range.end;
  }
  append(text.slice(cursor));
}
