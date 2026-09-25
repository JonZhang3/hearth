import { expect, test } from 'bun:test';

import { commitComposerSelection } from '../src/renderer/features/chat/chat-composer-selection';

test('defers slash action effects until a queued editor update commits', () => {
  let queuedUpdate: (() => void) | undefined;
  let queuedCommit: (() => void) | undefined;
  let opened = false;

  commitComposerSelection(
    {
      update(update, options) {
        queuedUpdate = update;
        queuedCommit = options.onUpdate;
      },
    },
    () => true,
    () => {
      opened = true;
    },
  );

  expect(opened).toBe(false);
  queuedUpdate!();
  expect(opened).toBe(false);
  queuedCommit!();
  expect(opened).toBe(true);
});

test('does not run an action when the slash trigger is no longer valid', () => {
  let opened = false;

  commitComposerSelection(
    {
      update(update, options) {
        update();
        options.onUpdate();
      },
    },
    () => false,
    () => {
      opened = true;
    },
  );

  expect(opened).toBe(false);
});
