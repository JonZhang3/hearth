import {
  CHAT_DRAFT_MAX_IMAGES,
  type BrowserAnnotation,
  type ChatContext,
  type ChatImage,
  type ThreadId,
} from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';
import { createBrowserAnnotationChatContext } from './browser-annotation-context';

const queues = new Map<string, Promise<void>>();

/** Atomically adds ordered annotations to one draft after image imports succeed. */
export async function appendBrowserAnnotationsToChatDraft(
  annotations: readonly BrowserAnnotation[],
  threadId: ThreadId,
): Promise<void> {
  const previous = queues.get(threadId);
  const operation = (previous?.catch(() => undefined) ?? Promise.resolve()).then(async () => {
    const store = useAppStore.getState();
    await store.loadChatThread(threadId);
    const initial = useAppStore.getState().chatThreads[threadId];
    if (initial?.mutation === 'send' || initial?.mutation === 'move')
      throw new Error('CHAT_DRAFT_BUSY');
    const document = initial?.draftDocument ?? { version: 1 as const, contexts: [], images: [] };
    const imageCount = annotations.filter((annotation) => annotation.screenshot).length;
    if (document.images.length + imageCount > CHAT_DRAFT_MAX_IMAGES)
      throw new Error('CHAT_IMAGE_LIMIT');
    if (document.contexts.length + annotations.length > 100) throw new Error('CHAT_CONTEXT_LIMIT');
    const contexts: ChatContext[] = [];
    const images: ChatImage[] = [];
    for (const annotation of annotations) {
      const context = createBrowserAnnotationChatContext(annotation);
      if (annotation.screenshot) {
        const imported = await window.hearth.chat.action(threadId, {
          action: 'image.import',
          name: 'browser-annotation.png',
          data: annotation.screenshot.dataUrl.split(',')[1] ?? '',
        });
        if (imported.action !== 'image.import') throw new Error('CHAT_IMAGE_IMPORT_FAILED');
        context.browserAnnotation = { ...context.browserAnnotation!, imageId: imported.image.id };
        images.push(imported.image);
      }
      contexts.push(context);
    }
    const current = useAppStore.getState().chatThreads[threadId];
    if (current?.mutation === 'send' || current?.mutation === 'move')
      throw new Error('CHAT_DRAFT_BUSY');
    const latest = current?.draftDocument ?? { version: 1 as const, contexts: [], images: [] };
    if (
      latest.images.length + images.length > CHAT_DRAFT_MAX_IMAGES ||
      latest.contexts.length + contexts.length > 100
    )
      throw new Error('CHAT_DRAFT_LIMIT');
    useAppStore.getState().setChatDraft(threadId, current?.draft ?? '', {
      ...latest,
      contexts: [...latest.contexts, ...contexts],
      images: [...latest.images, ...images],
    });
    await useAppStore.getState().flushChatDraft(threadId);
  });
  queues.set(threadId, operation);
  try {
    await operation;
  } finally {
    if (queues.get(threadId) === operation) queues.delete(threadId);
  }
}

/** Replaces one draft attachment after its refreshed screenshot is imported. */
export async function replaceBrowserAnnotationInChatDraft(
  threadId: ThreadId,
  contextId: string,
  annotation: BrowserAnnotation,
): Promise<void> {
  await useAppStore.getState().loadChatThread(threadId);
  const initial = useAppStore.getState().chatThreads[threadId];
  if (initial?.mutation === 'send' || initial?.mutation === 'move')
    throw new Error('CHAT_DRAFT_BUSY');
  const previous = initial?.draftDocument?.contexts.find(({ id }) => id === contextId);
  if (!previous?.browserAnnotation) throw new Error('CHAT_ANNOTATION_MISSING');
  const replacement = createBrowserAnnotationChatContext(annotation);
  let image: ChatImage | undefined;
  if (annotation.screenshot) {
    const retainedImageCount =
      initial?.draftDocument?.images.filter(({ id }) => id !== previous.browserAnnotation?.imageId)
        .length ?? 0;
    if (retainedImageCount >= CHAT_DRAFT_MAX_IMAGES) throw new Error('CHAT_IMAGE_LIMIT');
    const imported = await window.hearth.chat.action(threadId, {
      action: 'image.import',
      name: 'browser-annotation.png',
      data: annotation.screenshot.dataUrl.split(',')[1] ?? '',
    });
    if (imported.action !== 'image.import') throw new Error('CHAT_IMAGE_IMPORT_FAILED');
    image = imported.image;
  }
  const current = useAppStore.getState().chatThreads[threadId];
  const document = current?.draftDocument;
  if (current?.mutation === 'send' || current?.mutation === 'move')
    throw new Error('CHAT_DRAFT_BUSY');
  const currentContext = document?.contexts.find(({ id }) => id === contextId);
  if (!current || !document || !currentContext?.browserAnnotation)
    throw new Error('CHAT_ANNOTATION_MISSING');
  const oldImageId = currentContext.browserAnnotation.imageId;
  const nextImages = [
    ...document.images.filter(({ id }) => id !== oldImageId),
    ...(image ? [image] : []),
  ];
  if (nextImages.length > CHAT_DRAFT_MAX_IMAGES) throw new Error('CHAT_IMAGE_LIMIT');
  useAppStore.getState().setChatDraft(threadId, current.draft, {
    ...document,
    contexts: document.contexts.map((context) =>
      context.id === contextId
        ? {
            ...replacement,
            id: contextId,
            browserAnnotation: {
              ...replacement.browserAnnotation!,
              ...(image ? { imageId: image.id } : {}),
            },
          }
        : context,
    ),
    images: nextImages,
  });
  await useAppStore.getState().flushChatDraft(threadId);
}
