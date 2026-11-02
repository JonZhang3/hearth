import './source-control-actions.browser-test';
import { toastStore } from '@hearth/ui/lib/toast-store';
import { desktopI18n } from '../src/renderer/i18n';
import type { GitRemoteNotificationResult } from '@hearth/contracts';

const wait = () => new Promise((resolve) => setTimeout(resolve, 25));
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
async function until(check: () => unknown) {
  const end = Date.now() + 10000;
  while (!check()) {
    if (Date.now() > end) throw new Error('Timed out');
    await wait();
  }
}
async function run() {
  let release!: (result: GitRemoteNotificationResult) => void;
  let calls = 0;
  window.hearth.git.remoteWithSummary = async () => {
    calls++;
    return new Promise((resolve) => {
      release = resolve;
    });
  };
  const label = desktopI18n.t('sourceControl.fetchAll');
  const button = () => document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`);
  await until(() => button() && !button()!.disabled);
  toastStore.toast.dismiss();
  button()!.click();
  await until(() => calls === 1);
  button()!.click();
  await wait();
  assert(calls === 1, 'Duplicate action was dispatched');
  assert(toastStore.getSnapshot().length === 0, 'Progress toast should not appear');
  release({
    ok: true,
    result: {
      status: {} as never,
      remoteSummary: {
        action: 'fetch-all',
        remotes: [{ remote: 'origin' }],
      },
    },
  });
  await until(() => toastStore.getSnapshot().length === 1);
  const notice = toastStore.getSnapshot()[0]!;
  assert(notice.type === 'success', 'Successful fetch was not reported as success');
  await wait();
  assert(toastStore.getSnapshot().length === 1, 'Duplicate final notification');
  toastStore.toast.dismiss();
  await until(() => !button()!.disabled);
  button()!.click();
  await until(() => calls === 2);
  release({ ok: false, message: 'Network unavailable' });
  await until(() => toastStore.getSnapshot().length === 1);
  assert(toastStore.getSnapshot()[0]!.type === 'error', 'Failed fetch needs an error notification');
  console.log('SC_NOTIFICATIONS:PASS final-only notifications, deduplication and failure');
}
void run().catch((error) => console.log(`SC_NOTIFICATIONS:FAIL ${error.stack ?? error}`));
