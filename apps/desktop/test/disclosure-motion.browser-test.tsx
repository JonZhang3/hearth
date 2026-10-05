import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { ChatActivitySchema } from '@hearth/contracts';
import { AgentDisclosure } from '@hearth/ui/components/agents/agent-disclosure';
import { TodoList } from '@hearth/ui/components/agents/todo-list';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ChatDisclosureMotion } from '../src/renderer/features/chat/chat-disclosure-motion';
import { ChatTaskPlan } from '../src/renderer/features/chat/chat-task-plan';
import sidebarSource from '../src/renderer/features/shell/workspace-sidebar.tsx?raw';
import { useAppStore } from '../src/renderer/store/app-store';
import {
  disposeResponseFixture,
  mountResponseFixture,
  setResponseFixtureScenario,
} from './chat-response.browser-test';

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const frame = () => new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
const checks: string[] = [];
function check(name: string, value: unknown): asserts value {
  if (!value) throw new Error(name);
  checks.push(name);
}
function progress(element: HTMLElement, height: number) {
  return {
    height: element.getBoundingClientRect().height / height,
    opacity: Number(getComputedStyle(element).opacity),
  };
}
function synchronized(name: string, element: HTMLElement, height: number) {
  const value = progress(element, height);
  check(`${name}: intermediate height`, value.height > 0 && value.height < 1);
  check(`${name}: height and opacity progress`, Math.abs(value.height - value.opacity) < 0.06);
}

/** Exercises real components and intermediate frames, including the virtualized Chat View. */
async function runDisclosureMotionRegression() {
  checks.length = 0;
  const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
  const host = document.createElement('div');
  host.style.cssText = 'width:760px;min-height:680px';
  document.body.append(host);
  const root = createRoot(host);
  try {
    const render = (open: boolean) =>
      flushSync(() =>
        root.render(
          <AgentDisclosure open={open} data-agent-motion>
            <div style={{ height: 128 }}>Retained disclosure content</div>
          </AgentDisclosure>,
        ),
      );
    render(false);
    await frame();
    render(true);
    const agent = host.querySelector<HTMLElement>('[data-agent-motion]')!;
    await wait(reduced ? 40 : 60);
    if (!reduced) synchronized('Agent enter', agent, 128);
    await wait(250);
    render(false);
    await wait(reduced ? 40 : 35);
    if (!reduced) synchronized('Agent exit', agent, 128);
    check('Agent exit is inert', agent.inert);
    const interrupted = progress(agent, 128);
    render(true);
    if (!reduced) {
      const resumed = progress(agent, 128);
      check('Agent reversal retains height', Math.abs(resumed.height - interrupted.height) < 0.06);
      check(
        'Agent reversal retains opacity',
        Math.abs(resumed.opacity - interrupted.opacity) < 0.06,
      );
    }
    await wait(250);
    check('Agent reversal settles expanded', Math.abs(agent.offsetHeight - 128) < 1);

    const details = (open: boolean) =>
      flushSync(() =>
        root.render(
          <ChatDisclosureMotion open={open}>
            <div style={{ height: 128 }}>Tool details</div>
          </ChatDisclosureMotion>,
        ),
      );
    details(false);
    await frame();
    details(true);
    await wait(reduced ? 40 : 60);
    if (!reduced) synchronized('Chat details enter', host.firstElementChild as HTMLElement, 128);
    await wait(250);
    details(false);
    await wait(reduced ? 40 : 35);
    if (!reduced) synchronized('Chat details exit', host.firstElementChild as HTMLElement, 128);
    details(true);
    await wait(250);
    check('Chat details reversal restores content', host.textContent?.includes('Tool details'));

    flushSync(() =>
      root.render(
        <TodoList
          defaultOpen
          items={[
            { id: 'a', title: 'First task' },
            { id: 'b', title: 'Second task' },
          ]}
        />,
      ),
    );
    await wait(100);
    const todoButton = host.querySelector<HTMLButtonElement>('button[aria-controls]')!;
    const todo = document.getElementById(todoButton.getAttribute('aria-controls')!)!;
    const todoHeight = todo.offsetHeight;
    flushSync(() => todoButton.click());
    await wait(reduced ? 40 : 35);
    if (!reduced) synchronized('Todo exit', todo, todoHeight);
    await wait(200);
    check('Todo exit settles at zero height', todo.offsetHeight === 0);

    const activity = ChatActivitySchema.parse({
      id: 'task-plan',
      threadId: 'fixture-chat',
      turnId: 'turn',
      ordinal: 1,
      kind: 'plan',
      eventType: 'plan.updated',
      title: 'Tasks',
      status: 'running',
      payload: {},
      steps: [
        { id: 'a', title: 'First task', status: 'in-progress' },
        { id: 'b', title: 'Second task', status: 'pending' },
      ],
      createdAt: '2026-10-05T00:00:00Z',
      updatedAt: '2026-10-05T00:00:00Z',
    });
    flushSync(() => root.render(<ChatTaskPlan activity={activity} />));
    await frame();
    const taskButton = host.querySelector<HTMLButtonElement>('button[aria-expanded]')!;
    const task = taskButton.nextElementSibling as HTMLElement;
    check('Composer task drawer initially collapsed', task.offsetHeight === 0);
    flushSync(() => taskButton.click());
    await wait(220);
    const taskHeight = task.offsetHeight;
    flushSync(() => taskButton.click());
    await wait(reduced ? 40 : 25);
    if (!reduced) synchronized('Composer task drawer exit', task, taskHeight);
    flushSync(() => taskButton.click());
    await wait(220);
    check('Composer task drawer reversal restores height', task.offsetHeight === taskHeight);

    const actionsClass = sidebarSource.match(
      /'([^'\n]*pointer-events-none flex w-16[^'\n]*)'/,
    )?.[1];
    check('Project actions source class exists', actionsClass);
    flushSync(() =>
      root.render(
        <div className="group/project flex">
          <button>Focus project actions</button>
          <span className={actionsClass}>Project actions</span>
        </div>,
      ),
    );
    await frame();
    const actions = host.querySelector('span')!;
    check(
      'Project actions transition includes translate',
      getComputedStyle(actions).transitionProperty.includes('translate') || reduced,
    );
    if (reduced) {
      check(
        'Reduced motion disables project translation',
        getComputedStyle(actions).translate === 'none',
      );
    } else {
      host.querySelector('button')!.focus();
      await wait(60);
      const style = getComputedStyle(actions);
      const x = parseFloat(style.translate);
      check(
        'Project action opacity and movement progress',
        Math.abs(1 - x / 4 - Number(style.opacity)) < 0.02,
      );
    }
  } finally {
    root.unmount();
    host.remove();
  }

  await mountResponseFixture();
  try {
    setResponseFixtureScenario('tools');
    await wait(350);
    const fold = document.querySelector<HTMLButtonElement>(
      '[data-chat-row^="turn-fold:"] button[aria-expanded]',
    );
    check('Real Chat Turn fold exists', fold);
    flushSync(() => fold.click());
    await wait(350);
    const content = document.querySelector<HTMLElement>('.chat-turn-disclosure-content');
    check('Real Chat Turn unfolds content', content);
    const followingRow = document.querySelector<HTMLElement>('[data-chat-row="message:answer"]');
    check('Real Chat following row exists', followingRow);
    const expandedTop = parseFloat(getComputedStyle(followingRow).top);
    flushSync(() => fold.click());
    await wait(reduced ? 20 : 35);
    if (!reduced) {
      check('Turn exit retains content', content.isConnected);
      check('Turn exit is inert', content.inert);
      const opacity = Number(getComputedStyle(content).opacity);
      const targetTop = parseFloat(followingRow.style.top);
      const liveTop = parseFloat(getComputedStyle(followingRow).top);
      check(
        'Turn exit moves following rows concurrently',
        targetTop < expandedTop && liveTop < expandedTop,
      );
      check(
        'Turn exit synchronizes opacity and following rows',
        Math.abs((expandedTop - liveTop) / (expandedTop - targetTop) - (1 - opacity)) < 0.04,
      );
      flushSync(() => fold.click());
      check(
        'Turn reversal continues visible opacity',
        Math.abs(Number(getComputedStyle(content).opacity) - opacity) < 0.06,
      );
      await wait(350);
      check('Turn reversal settles visible', Number(getComputedStyle(content).opacity) === 1);
      check(
        'Turn reversal persists expanded state',
        useAppStore.getState().chatThreads['fixture-chat']?.expandedItems?.includes('turn'),
      );
    } else {
      check('Reduced motion removes Turn exit rows immediately', !content.isConnected);
    }
  } finally {
    disposeResponseFixture();
  }
  return { reduced, checks: [...checks] };
}

Object.assign(window, { runDisclosureMotionRegression });
