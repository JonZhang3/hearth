import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { useState } from 'react';
import type { GitBranch } from '@hearth/contracts';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { initializeI18n } from '../src/renderer/i18n';
import { SourceControlComparisonRefs } from '../src/renderer/features/source-control/source-control-comparison-refs';

const denseMetrics = new URLSearchParams(window.location.search).has('dense');
const longNames = new URLSearchParams(window.location.search).has('long');
const branchLabel = longNames ? 'feature/' + 'long-branch-name-'.repeat(8) : 'master';
const initialTarget = longNames ? 'origin/' + branchLabel : 'origin/master';
const branches: GitBranch[] = ['master', 'origin/master', 'origin/release'].map((name) => ({
  name,
  fullName: name.startsWith('origin/') ? `refs/remotes/${name}` : `refs/heads/${name}`,
  kind: name.startsWith('origin/') ? 'remote' : 'local',
  current: name === 'master',
  target: 'abc',
  upstream: null,
  ahead: 0,
  behind: 0,
  subject: '',
  checkedOutWorkspaceId: null,
}));
function Fixture() {
  const [target, setTarget] = useState(initialTarget);
  return (
    <TooltipProvider>
      <SourceControlComparisonRefs
        metrics={
          <div className="source-control-summary-metrics flex min-h-5 items-center justify-end whitespace-nowrap text-xs tabular-nums">
            <div
              tabIndex={0}
              title="1,234 ahead; 5,678 behind; +123,456 -987,654"
              className="min-w-0 max-w-full truncate"
            >
              {denseMetrics ? (
                <span className="mr-3 inline-flex items-center gap-1.5 align-middle">
                  <span className="inline-flex items-center gap-0.5">
                    <svg className="size-3 shrink-0" />
                    1,234
                  </span>
                  <span className="inline-flex items-center gap-0.5">
                    <svg className="size-3 shrink-0" />
                    5,678
                  </span>
                </span>
              ) : null}
              <span className="inline-flex items-center gap-1.5 align-middle">
                <span className="text-git-added">+{denseMetrics ? '123,456' : '306'}</span>
                <span className="text-git-deleted">-{denseMetrics ? '987,654' : '46'}</span>
              </span>
            </div>
          </div>
        }
        branchLabel={branchLabel}
        branches={branches}
        currentBranch="master"
        value={target}
        onValueChange={(value) => {
          setTarget(value);
          document.body.dataset.selected = value;
        }}
      />
    </TooltipProvider>
  );
}
await initializeI18n(['zh-CN']);
const root = createRoot(document.querySelector('#fixture')!);
root.render(<Fixture />);
import.meta.hot?.dispose(() => root.unmount());

/** Exercises portal events without relying on pointer position or a running Provider. */
async function checkDisclosure() {
  const checks: string[] = [];
  const check = (name: string, condition: unknown) => {
    if (!condition) throw new Error(name);
    checks.push(name);
  };
  const wait = () => new Promise((resolve) => setTimeout(resolve, 300));
  await wait();
  const region = document.querySelector<HTMLElement>('.source-control-comparison-refs')!;
  const reveal = region.querySelector<HTMLElement>('.source-control-comparison-reveal')!;
  const outside = document.querySelector<HTMLButtonElement>('#outside')!;
  const metrics = region.querySelector<HTMLElement>('.source-control-comparison-metrics')!;
  const currentBranch = region.querySelector<HTMLElement>('.source-control-current-branch')!;
  const centerY = (element: HTMLElement) => {
    const bounds = element.getBoundingClientRect();
    return (bounds.top + bounds.bottom) / 2;
  };
  check(
    'branch and metrics share one row',
    Math.abs(centerY(currentBranch) - centerY(metrics)) < 1,
  );
  check(
    'metrics align to the right edge',
    Math.abs(metrics.getBoundingClientRect().right - region.getBoundingClientRect().right) < 1,
  );
  metrics.querySelector<HTMLElement>('[tabindex]')!.focus();
  await wait();
  check('reading metrics does not reveal comparison controls', reveal.inert);
  outside.focus();
  check(
    'collapsed controls are inert and take no width',
    reveal.inert && reveal.getBoundingClientRect().width === 0,
  );
  region
    .querySelector('.source-control-current-branch')!
    .dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  await wait();
  check('hover reveals controls', !reveal.inert && reveal.getBoundingClientRect().width > 0);
  region.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  await wait();
  check('blank space retains hover while the label changes width', !reveal.inert);

  reveal.querySelector<HTMLButtonElement>('button')!.click();
  await wait();
  region.dispatchEvent(new PointerEvent('pointerout', { bubbles: true, relatedTarget: outside }));
  await wait();
  check('open menu keeps controls visible', region.dataset.revealed === 'true');
  const option = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find((el) =>
    el.textContent?.includes('origin/release'),
  )!;
  option.dispatchEvent(new MouseEvent('mouseover', { bubbles: true, relatedTarget: outside }));
  option.dispatchEvent(new PointerEvent('pointerover', { bubbles: true, relatedTarget: outside }));
  option.click();
  await wait();
  check(
    'selection returns focus to the trigger',
    document.activeElement === reveal.querySelector('button'),
  );
  outside.focus();
  await wait();
  check(
    'selection closes menu and portal events do not retain hover',
    document.body.dataset.selected === 'origin/release' &&
      !document.querySelector('[role="dialog"]') &&
      reveal.inert &&
      reveal.getBoundingClientRect().width === 0,
  );
  region.querySelector<HTMLElement>('.source-control-current-branch')!.focus();
  await wait();
  check('keyboard focus reveals controls', !reveal.inert);
  reveal.querySelector<HTMLButtonElement>('button')!.click();
  await wait();
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await wait();
  check('Escape closes the menu', !document.querySelector('[role="dialog"]'));
  outside.focus();
  await wait();
  const host = document.querySelector<HTMLElement>('#fixture')!;
  host.style.width = '220px';
  const rowHeight = region.getBoundingClientRect().height;
  check('narrow panels retain a visible branch', currentBranch.getBoundingClientRect().width >= 40);
  check(
    'metrics remain inside the row',
    metrics.getBoundingClientRect().right <= region.getBoundingClientRect().right + 1 &&
      region.scrollWidth <= region.clientWidth,
  );

  currentBranch.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  await wait();
  const targetBounds = reveal.getBoundingClientRect();
  const metricBounds = metrics.getBoundingClientRect();
  const overlapLeft = Math.max(targetBounds.left, metricBounds.left);
  const overlapRight = Math.min(targetBounds.right, metricBounds.right);
  check(
    'comparison overlays metrics in a narrow panel',
    overlapRight > overlapLeft &&
      document
        .elementFromPoint((overlapLeft + overlapRight) / 2, centerY(metrics))
        ?.closest('.source-control-comparison-content'),
  );
  check(
    'reveal keeps the same row height',
    region.getBoundingClientRect().height === rowHeight &&
      Math.abs(centerY(currentBranch) - centerY(metrics)) < 1,
  );
  currentBranch.dispatchEvent(
    new PointerEvent('pointerout', { bubbles: true, relatedTarget: outside }),
  );
  host.style.width = '480px';
  await wait();
  document.querySelector('#report')!.textContent = `COMPARISON_REVEAL:PASS\n${checks.join('\n')}`;
}
if (new URLSearchParams(window.location.search).has('check'))
  void checkDisclosure().catch((error) => {
    document.querySelector('#report')!.textContent = `COMPARISON_REVEAL:FAIL\n${String(error)}`;
    console.error(error);
  });
