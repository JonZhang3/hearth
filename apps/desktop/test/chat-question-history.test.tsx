import { expect, test } from 'bun:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { createInstance } from 'i18next';
import { I18nextProvider } from 'react-i18next';
import { ChatActivitySchema } from '@hearth/contracts';

import { TRANSLATION_CATALOGS } from '../src/i18n/resources';
import { ChatQuestionHistory } from '../src/renderer/features/chat/chat-question-history';

import { useAppStore } from '../src/renderer/store/app-store';

const questions = [
  {
    id: 'scope',
    title: 'Choose scope',
    options: [
      { value: 'all', label: 'All providers', description: 'Apply everywhere.' },
      { value: 'current', label: 'Current provider', description: 'Apply once.' },
    ],
  },
  { id: 'notes', title: 'Notes', allowCustom: true },
  { id: 'optional', title: 'Optional', required: false },
];

function activity(status: 'pending' | 'done') {
  return ChatActivitySchema.parse({
    id: 'question',
    threadId: 'thread',
    ordinal: 0,
    kind: 'user-input',
    eventType: status === 'done' ? 'userInput.resolved' : 'userInput.requested',
    status,
    title: 'Question',
    payload:
      status === 'done'
        ? { answers: { scope: ['all'], notes: ['Custom note'], optional: [] } }
        : {},
    interaction: { questions },
    answerDetails:
      status === 'done'
        ? {
            scope: { selected: ['all'] },
            notes: { selected: [], custom: 'Custom note' },
            optional: { selected: [], custom: '' },
          }
        : undefined,
    createdAt: '2026-09-28T00:00:00.000Z',
    updatedAt: '2026-09-28T00:00:00.000Z',
  });
}

async function renderHistory(
  status: 'pending' | 'done',
  expanded = false,
  value = activity(status),
) {
  const i18n = createInstance();
  await i18n.init({
    lng: 'en',
    resources: { en: { translation: TRANSLATION_CATALOGS.en } },
    interpolation: { escapeValue: false },
  });
  const getInitialState = useAppStore.getInitialState;
  const initial = getInitialState();
  const previousThreads = initial.chatThreads;
  initial.chatThreads = {
    thread: {
      draft: '',
      draftDirty: false,
      draftSaving: false,
      loading: false,
      observedSequence: 0,
      expandedItems: expanded ? ['questions:question'] : [],
    },
  };
  try {
    return renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <ChatQuestionHistory activity={value} />
      </I18nextProvider>,
    );
  } finally {
    initial.chatThreads = previousThreads;
  }
}

test('pending question history shows only a compact waiting summary', async () => {
  const markup = await renderHistory('pending');
  expect(markup).toContain('Asking 3 questions');
  expect(markup).toContain('Waiting for your answer');
  expect(markup).not.toContain('Choose scope');
  expect(markup).not.toContain('All providers');
});

test('answered question history renders selected and custom answers without other options', async () => {
  const markup = await renderHistory('done', true);
  expect(markup).toContain('aria-expanded="true"');
  expect(markup).toContain('Choose scope');
  expect(markup).toContain('All providers');
  expect(markup).toContain('Apply everywhere.');
  expect(markup).toContain('Custom note');
  expect(markup).toContain('No answer provided');
  expect(markup).not.toContain('Current provider');
  expect(markup).not.toContain('Apply once.');
});

test('answered question history defaults to a collapsed count summary', async () => {
  const markup = await renderHistory('done');
  expect(markup).toContain('Asked 3 questions');
  expect(markup).toContain('aria-expanded="false"');
  expect(markup).not.toContain('Choose scope');
  expect(markup).not.toContain('Custom note');
});

test('a single question uses a singular summary', async () => {
  const value = activity('done');
  value.interaction!.questions = questions.slice(0, 1);
  expect(await renderHistory('done', false, value)).toContain('Asked 1 question</span>');
});

test('legacy answered history without questions retains its fallback detail', async () => {
  const value = activity('done');
  value.interaction = undefined;
  value.detail = 'Legacy answer';
  expect(await renderHistory('done', true, value)).toContain('Legacy answer');
});

test('interrupted questions keep the compact status without answer disclosure', async () => {
  const value = activity('pending');
  value.status = 'resolved';
  const markup = await renderHistory('pending', false, value);
  expect(markup).toContain('Interrupted');
  expect(markup).not.toContain('aria-expanded');
  expect(markup).not.toContain('Choose scope');
});
