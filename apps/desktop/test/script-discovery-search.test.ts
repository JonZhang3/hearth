import { expect, test } from 'bun:test';
import type { ScriptDiscoveryCandidate } from '@hearth/contracts';
import { createDiscoverySearch } from '../src/renderer/features/scripts/script-discovery-search';

const candidate: ScriptDiscoveryCandidate = {
  id: 'ios',
  name: 'Tourvia: build',
  command: 'xcodebuild -scheme Tourvia build',
  ecosystem: 'iOS',
  workingDirectory: 'apps/ios',
  sources: ['apps/ios/project.yml'],
  kind: 'suggested',
  needsInput: false,
  notes: [],
};

test('matches full and abbreviated paths, sources, case and Windows separators', () => {
  for (const query of [
    '',
    '  ',
    'apps/ios',
    'a/ios',
    'aps/is',
    'A\\IOS',
    './apps/ios/',
    'a/ios/p.yml',
    'a/ios build',
    'Tourvia',
    'xcodebuild',
  ])
    expect(createDiscoverySearch(query)(candidate)).toBe(true);
  expect(
    createDiscoverySearch('a/ios')({ ...candidate, workingDirectory: 'apps\\ios', sources: [] }),
  ).toBe(true);
});

test('keeps path segment order and matches each term without joining unrelated fields', () => {
  for (const query of ['ios/apps', 'apps/android', 'a/ios missing', 'Tourvia/iOS'])
    expect(createDiscoverySearch(query)(candidate)).toBe(false);
  expect(
    createDiscoverySearch('a/ios')({
      ...candidate,
      workingDirectory: 'apps/mobile/ios',
      sources: [],
    }),
  ).toBe(false);
});
