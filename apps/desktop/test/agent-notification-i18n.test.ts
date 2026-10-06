import { expect, test } from 'bun:test';
import { createInstance } from 'i18next';

import { I18NEXT_RESOURCES, SUPPORTED_LOCALES, TRANSLATION_CATALOGS } from '../src/i18n/resources';
import {
  buildAgentNotification,
  buildChatAgentNotification,
  chatNotificationInteractionMessage,
  createAgentNotificationLabels,
} from '../src/renderer/features/agent-notification';

test('Chat and Terminal notifications follow the selected locale for every status', async () => {
  const i18n = createInstance();
  await i18n.init({
    resources: I18NEXT_RESOURCES,
    lng: 'en',
    interpolation: { escapeValue: false },
  });
  const activities = ['done', 'waiting-input', 'waiting-permission'] as const;
  const actionKeys = ['done', 'question', 'permission'] as const;
  for (const locale of SUPPORTED_LOCALES) {
    // The selected application locale must win even if the instance still uses another language.
    const labels = createAgentNotificationLabels(i18n.getFixedT(locale));
    const catalog = TRANSLATION_CATALOGS[locale];
    for (const [index, activity] of activities.entries()) {
      const expected = {
        title: `Hearth / master - Codex ${catalog.agentNotification.actions[actionKeys[index]!]}`,
        body: catalog.notifications.agent[actionKeys[index]!],
      };
      expect(
        buildChatAgentNotification({
          activity,
          providerKind: 'codex',
          chatTitle: activity === 'done' ? '' : 'Current work',
          projectName: 'Hearth',
          workspaceName: 'master',
          labels,
        }),
      ).toEqual(expected);
      expect(
        buildAgentNotification({
          agent: {
            kind: 'codex',
            activity,
            generation: 1,
            statusSequence: 1,
            updatedAt: '2026-10-06T00:00:00.000Z',
            chatTitle: activity === 'done' ? '' : 'Current work',
          },
          projectName: 'Hearth',
          workspaceName: 'master',
          labels,
        }),
      ).toEqual(expected);
    }
    expect(
      buildChatAgentNotification({ activity: 'done', providerKind: null, chatTitle: '', labels })
        .title,
    ).toBe(
      `${catalog.notifications.agent.workspace} - ${catalog.notifications.agent.assistant} ${catalog.agentNotification.actions.done}`,
    );
  }
});

test('new notifications use the locale after a language switch', async () => {
  const i18n = createInstance();
  await i18n.init({ resources: I18NEXT_RESOURCES, lng: 'en' });
  for (const locale of ['zh-CN', 'ja', 'en'] as const) {
    await i18n.changeLanguage(locale);
    const content = buildChatAgentNotification({
      activity: 'waiting-input',
      providerKind: 'codex',
      chatTitle: 'Current work',
      labels: createAgentNotificationLabels(i18n.getFixedT(locale)),
    });
    expect(content.body).toBe(TRANSLATION_CATALOGS[locale].notifications.agent.question);
  }
});

test('interaction previews preserve actual questions and approval details', () => {
  expect(chatNotificationInteractionMessage(undefined)).toBeUndefined();
  expect(chatNotificationInteractionMessage({})).toBeUndefined();
  expect(chatNotificationInteractionMessage({ description: '  Run bun test?  ' })).toBe(
    'Run bun test?',
  );
  expect(
    chatNotificationInteractionMessage({
      questions: [
        { id: 'one', title: 'Which environment?' },
        { id: 'two', title: 'Choose a region' },
      ],
    }),
  ).toBe('Which environment?\nChoose a region');
  expect(
    chatNotificationInteractionMessage({ questions: [{ id: 'one', title: 'Response' }] }),
  ).toBeUndefined();
});
