import '../src/renderer/index.css';
import { Profiler } from 'react';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { CodeBlock } from '@hearth/ui/components/agents/code-block';
import { AgentCodeActivityContext } from '@hearth/ui/components/agents/agent-code';
import { TooltipProvider } from '@hearth/ui/components/tooltip';

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const root = createRoot(document.getElementById('root')!);
const tasks: number[] = [];
let maxCommit = 0;
const observer = new PerformanceObserver((entries) =>
  tasks.push(...entries.getEntries().map((entry) => entry.duration)),
);

function HighlightFixture({ code, active }: { code: string; active: boolean }) {
  return (
    <AgentCodeActivityContext.Provider value={active}>
      <CodeBlock code={code} language="typescript" />
    </AgentCodeActivityContext.Provider>
  );
}

async function run() {
  const results = [];
  for (const count of [1000, 5000, 1]) {
    const code =
      Array.from(
        { length: count === 1 ? 2000 : count },
        (_, index) => `const value${index} = { index: ${index}, message: "hello" };`,
      ).join(count === 1 ? ' ' : '\n') + (count === 1 ? '//END_CODE' : '');
    maxCommit = 0;
    tasks.length = 0;
    const fixture = (active: boolean) => (
      <TooltipProvider>
        <Profiler
          id="code"
          onRender={(_id, _phase, duration) => {
            maxCommit = Math.max(maxCommit, duration);
          }}
        >
          <HighlightFixture key={count} code={code} active={active} />
        </Profiler>
      </TooltipProvider>
    );
    flushSync(() => root.render(fixture(true)));
    if (!document.querySelector('code')?.textContent?.includes(`value${count - 1}`))
      throw new Error('Full source is not immediately readable');
    await new Promise(requestAnimationFrame);
    observer.observe({ type: 'longtask', buffered: false });
    const initialCommitMs = maxCommit;
    maxCommit = 0;
    const complete = () =>
      count === 1
        ? [...document.querySelectorAll('[style*="--agent-code-light"]')]
            .at(-1)
            ?.textContent?.endsWith('END_CODE')
        : Boolean(
            document
              .querySelector('code')
              ?.lastElementChild?.querySelector('[style*="--agent-code-light"]'),
          );
    const start = performance.now();
    while (!complete()) {
      if (performance.now() - start > 35_000) throw new Error('Highlighting timed out');
      await wait(50);
    }
    const highlightedBeforePause = document.querySelectorAll(
      '[style*="--agent-code-light"]',
    ).length;
    flushSync(() => root.render(fixture(false)));
    flushSync(() => root.render(fixture(true)));
    await new Promise(requestAnimationFrame);
    if (
      document.querySelectorAll('[style*="--agent-code-light"]').length !== highlightedBeforePause
    )
      throw new Error('Completed highlighting regressed after foreground restoration');
    await wait(100);
    observer.disconnect();
    results.push({
      lines: count,
      elapsedMs: performance.now() - start,
      initialCommitMs,
      maxHighlightCommitMs: maxCommit,
      longTasks: [...tasks],
    });
    root.render(null);
    await wait(100);
  }
  console.log(`PERFORMANCE_FIXTURE:PASS ${JSON.stringify(results)}`);
}
void run().catch((error) => console.error(`PERFORMANCE_FIXTURE:FAIL ${String(error)}`));
