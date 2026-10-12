import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { ChatActivitySchema } from '@hearth/contracts';
import { initializeI18n } from '../src/renderer/i18n';
import { useAppStore } from '../src/renderer/store/app-store';
import { ChatQuestionHistory } from '../src/renderer/features/chat/chat-question-history';

const checks: string[] = [];
function check(name: string, condition: unknown) {
  if (!condition) throw new Error(name);
  checks.push(name);
}
const waitForMotion = () => new Promise((resolve) => setTimeout(resolve, 300));
async function run() {
  await initializeI18n(['zh-CN']);
  const at = '2026-10-12T00:00:00.000Z';
  const activity = ChatActivitySchema.parse({
    id: 'questions',
    threadId: 'question-fixture',
    ordinal: 0,
    kind: 'user-input',
    eventType: 'userInput.resolved',
    status: 'done',
    title: 'Questions',
    payload: { answers: { scope: ['all'], notes: ['Custom note'], secret: ['hidden'] } },
    answerDetails: { notes: { selected: [], custom: 'Custom note' } },
    interaction: {
      questions: [
        {
          id: 'scope',
          title: 'turn 结束后，创建时的子 agent 信息与末尾列表应如何保留？',
          options: [
            {
              value: 'all',
              label: '保留创建记录和末尾列表',
              description: '创建位置保留简短可点击记录，末尾集中显示最终状态。',
            },
            { value: 'none', label: 'Discard' },
          ],
        },
        { id: 'notes', title: '这是一个需要自然换行的较长问题。'.repeat(6), allowCustom: true },
        { id: 'secret', title: 'Private answer', secret: true },
      ],
    },
    createdAt: at,
    updatedAt: at,
  });
  useAppStore.setState({
    chatThreads: {
      'question-fixture': {
        draft: '',
        draftDirty: false,
        draftSaving: false,
        loading: false,
        observedSequence: 0,
      },
    },
  });
  const host = document.querySelector<HTMLElement>('#fixture')!;
  let root = createRoot(host);
  const mount = () => flushSync(() => root.render(<ChatQuestionHistory activity={activity} />));
  mount();
  const trigger = () => host.querySelector<HTMLButtonElement>('button')!;
  check(
    'default collapsed count',
    trigger().textContent?.includes('询问了 3 个问题') &&
      trigger().getAttribute('aria-expanded') === 'false',
  );
  check('answers hidden by default', !host.textContent?.includes('Custom note'));
  trigger().click();
  await waitForMotion();
  check(
    'expanded answers retained',
    host.textContent?.includes('Custom note') &&
      host.textContent?.includes('保留创建记录和末尾列表'),
  );
  check(
    'unselected and secret answers hidden',
    !host.textContent?.includes('Discard') && !host.textContent?.includes('hidden'),
  );
  check('each question has an icon', host.querySelectorAll('p.font-medium > svg').length === 3);
  check('long questions fit container', host.scrollWidth <= host.clientWidth);
  check(
    'accessible content target',
    document.getElementById(trigger().getAttribute('aria-controls')!) !== null,
  );
  root.unmount();
  root = createRoot(host);
  mount();
  check('expanded state survives remount', trigger().getAttribute('aria-expanded') === 'true');
  trigger().click();
  await waitForMotion();
  check('collapse hides answers', !host.textContent?.includes('Custom note'));
  root.unmount();
  root = createRoot(host);
  mount();
  check('collapsed state survives remount', trigger().getAttribute('aria-expanded') === 'false');
  document.querySelector('#report')!.textContent = `QUESTION_HISTORY:PASS\n${checks.join('\n')}`;
}
run().catch((error) => {
  document.querySelector('#report')!.textContent = `QUESTION_HISTORY:FAIL\n${String(error)}`;
  console.error(error);
});
