import '../src/renderer/index.css';
import { ChatActivitySchema, ThreadIdSchema } from '@hearth/contracts';
import { mountResponseFixture } from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';

const wait = () => new Promise((resolve) => setTimeout(resolve, 350));
const threadId = ThreadIdSchema.parse('fixture-chat');
const checks: string[] = [];
function check(name: string, condition: boolean) {
  if (!condition) throw new Error(name);
  checks.push(name);
}
async function run() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.cssText = 'height:0;flex:1';
  const current = useAppStore.getState().chatThreads[threadId]!;
  const at = new Date().toISOString();
  const activity = ChatActivitySchema.parse({
    id: 'compound',
    threadId,
    turnId: 'layout-turn',
    ordinal: 1,
    kind: 'tool',
    eventType: 'item.completed',
    status: 'done',
    title: 'Read files',
    detail: 'line one\nline two',
    createdAt: at,
    updatedAt: at,
    payload: {
      toolName: 'commandExecution',
      itemType: 'command',
      action: 'run',
      status: 'completed',
      target: 'read files',
      data: {
        item: {
          commandActions: Array.from({ length: 5 }, (_, index) => ({
            type: 'read',
            command: 'cat file',
            path:
              index === 0
                ? `node_modules/${'long-package-name/'.repeat(15)}index.ts`
                : `src/file-${index}.tsx`,
          })),
        },
      },
    },
  });
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...current,
        status: 'idle',
        snapshot: { ...current.snapshot!, messages: [], activities: [activity] },
      },
    },
  });
  await wait();
  const header = document.querySelector<HTMLButtonElement>('.chat-tool-tree-header button')!;
  if (header.getAttribute('aria-expanded') !== 'true') header.click();
  await wait();
  for (const width of [760, 420]) {
    host.style.width = `${width}px`;
    await wait();
    const rows = [...host.querySelectorAll<HTMLElement>('.chat-tool-tree-step')];
    check(`${width}: five visible branches`, rows.length === 5);
    check(
      `${width}: only final branch ends rail`,
      rows.filter((row) => row.hasAttribute('data-last')).length === 1 &&
        rows.at(-1)!.hasAttribute('data-last'),
    );
    for (const row of rows) {
      const button = row.querySelector<HTMLElement>('[role="button"]')!;
      const label = button.firstElementChild as HTMLElement;
      const chip = button.querySelector<HTMLElement>('.group\\/path')!;
      check(
        `${width}: label does not overlap path`,
        label.getBoundingClientRect().right <= chip.getBoundingClientRect().left,
      );
      check(`${width}: row fits available width`, button.scrollWidth <= button.clientWidth + 1);
      check(`${width}: branch exists`, getComputedStyle(row, '::after').content === '""');
    }
  }
  const buttons = host.querySelectorAll<HTMLElement>('.chat-tool-tree-step > [role="button"]');
  buttons[0]!.click();
  await wait();
  check(
    'all action rows share disclosure state',
    [...buttons].every((button) => button.getAttribute('aria-expanded') === 'true'),
  );
}
run()
  .then(() => console.log(`TOOL_LAYOUT:PASS ${checks.length} checks`))
  .catch((error) => console.error(`TOOL_LAYOUT:FAIL ${error.stack}`));
