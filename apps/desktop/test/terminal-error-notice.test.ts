import { expect, test } from 'bun:test';
import { TerminalErrorNotice } from '../src/renderer/features/terminal/terminal-error-notice';

function harness() {
  let message: string | undefined;
  const notices = new TerminalErrorNotice((value) => {
    message = value;
  });
  return { notices, message: () => message };
}

test('a newer resize clears an older failure even when both requests started before the failure', () => {
  const h = harness();
  const first = h.notices.begin('resize');
  const second = h.notices.begin('resize');
  first.fail('resize failed');
  second.succeed();
  expect(h.message()).toBeUndefined();
});

test('a late old failure cannot restore a notice after a newer success', () => {
  const h = harness();
  const first = h.notices.begin('resize');
  h.notices.begin('resize').succeed();
  first.fail('obsolete failure');
  expect(h.message()).toBeUndefined();
});

test('older successes and unrelated operations cannot dismiss a newer failure', () => {
  const h = harness();
  const first = h.notices.begin('resize');
  h.notices.begin('resize').fail('new failure');
  first.succeed();
  h.notices.begin('display').succeed();
  expect(h.message()).toBe('new failure');
});

test('session replacement clears old errors and rejects old callbacks without clearing new errors', () => {
  const h = harness();
  h.notices.setSession('old');
  const pending = h.notices.begin('resize');
  h.notices.begin('input').fail('old input failure');
  h.notices.setSession('new');
  expect(h.message()).toBeUndefined();
  h.notices.begin('resize').fail('new resize failure');
  pending.succeed();
  pending.fail('late old failure');
  expect(h.message()).toBe('new resize failure');
});

test('reattaching the same session preserves unrelated errors', () => {
  const h = harness();
  h.notices.setSession('same');
  h.notices.begin('copy').fail('copy failed');
  h.notices.setSession('same');
  h.notices.begin('connect').succeed();
  expect(h.message()).toBe('copy failed');
});

test('dismissal invalidates callbacks that were already in flight', () => {
  const h = harness();
  const pending = h.notices.begin('paste');
  h.notices.dismiss();
  pending.fail('late failure');
  expect(h.message()).toBeUndefined();
  h.notices.begin('paste').fail('new attempt failed');
  expect(h.message()).toBe('new attempt failed');
});
