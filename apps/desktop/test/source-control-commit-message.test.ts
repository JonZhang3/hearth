import { describe, expect, test } from 'bun:test';

import { preserveEditedCommitMessage } from '../src/renderer/features/source-control/source-control-panel';

describe('Source Control commit-message generation', () => {
  test('applies a generated message when the draft is unchanged', () => {
    expect(
      preserveEditedCommitMessage('Existing draft', 'Existing draft', 'Generated message'),
    ).toBe('Generated message');
  });

  test('preserves user edits made while generation is running', () => {
    expect(preserveEditedCommitMessage('User edit', 'Existing draft', 'Generated message')).toBe(
      'User edit',
    );
  });
});
