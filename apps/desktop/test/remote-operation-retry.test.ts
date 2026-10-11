import { expect, test } from 'bun:test';
import { isRemoteOperationOutcomeUnknown } from '../src/renderer/store/remote-operation-retry';

test('a known host rejection starts a new attempt after the user fixes host state', () => {
  expect(
    isRemoteOperationOutcomeUnknown(
      new Error(
        'Error invoking remote method: RuntimeRequestError: BRANCH_ALREADY_EXISTS: Branch exists.',
      ),
    ),
  ).toBe(false);
  expect(isRemoteOperationOutcomeUnknown({ runtimeError: { code: 'GIT_CLONE_FAILED' } })).toBe(
    false,
  );
  expect(isRemoteOperationOutcomeUnknown({ code: 'REMOTE_RELAY_UPGRADE_REQUIRED' })).toBe(false);
});

test('timeout, disconnect, and cancellation retain the receipt instead of duplicating side effects', () => {
  for (const code of ['REMOTE_OUTCOME_UNKNOWN', 'SSH_CONNECTION_LOST', 'REMOTE_REQUEST_CANCELED'])
    expect(isRemoteOperationOutcomeUnknown(new Error(`${code}: Verify the host outcome.`))).toBe(
      true,
    );
  expect(
    isRemoteOperationOutcomeUnknown(new Error('Runtime request workspace.create timed out.')),
  ).toBe(true);
});
