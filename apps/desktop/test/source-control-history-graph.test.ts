import { describe, expect, test } from 'bun:test';
import type { GitHistoryItem } from '@hearth/contracts';

import {
  EMPTY_HISTORY_GRAPH_STATE,
  projectHistoryGraphPage,
} from '../src/renderer/features/source-control/source-control-history-graph';

/** Creates compact history records while preserving the production graph contract. */
function commit(id: string, parentIds: string[], isHead = false, refName?: string): GitHistoryItem {
  const branchName = refName ?? 'main';
  return {
    id,
    parentIds,
    subject: id,
    message: id,
    author: 'Author',
    authorEmail: 'author@example.invalid',
    authoredAt: '2026-01-01T00:00:00.000Z',
    committedAt: '2026-01-01T00:00:00.000Z',
    refs:
      isHead || refName
        ? [{ fullName: `refs/heads/${branchName}`, name: branchName, kind: 'local', isHead }]
        : [],
  };
}

/** Creates one remote branch decoration without changing the compact commit fixture. */
function remoteRef(name: string): GitHistoryItem['refs'][number] {
  return { fullName: `refs/remotes/${name}`, name, kind: 'remote', isHead: false };
}

describe('Source Control history graph', () => {
  test('keeps a linear branch in one stable lane', () => {
    const projected = projectHistoryGraphPage([
      commit('c3', ['c2'], true),
      commit('c2', ['c1']),
      commit('c1', []),
    ]);
    expect(projected.rows[0]?.inputLanes).toEqual([]);
    expect(projected.rows.map((row) => row.nodeLane)).toEqual([0, 0, 0]);
    expect(projected.rows.map((row) => row.nodeColor)).toEqual(['lane-1', 'lane-1', 'lane-1']);
  });

  test('only continues above the first node when a leading row seeds HEAD', () => {
    const head = commit('c2', ['c1'], true);
    const projected = projectHistoryGraphPage([head], {
      lanes: [{ id: head.id, color: 'current' }],
    });
    expect(projected.rows[0]?.inputLanes).toEqual([{ id: head.id, color: 'current' }]);
  });

  test('continues merge topology across page boundaries', () => {
    const first = projectHistoryGraphPage([commit('merge', ['main-parent', 'side-parent'], true)]);
    expect(first.state.lanes.map((lane) => lane.id)).toEqual(['main-parent', 'side-parent']);
    const second = projectHistoryGraphPage(
      [commit('main-parent', ['base']), commit('side-parent', ['base']), commit('base', [])],
      first.state,
    );
    expect(second.rows[0]?.nodeLane).toBe(0);
    expect(second.rows[1]?.nodeLane).toBe(1);
    expect(second.rows[2]?.outputLanes).toEqual([]);
  });

  test('marks hidden topology instead of connecting unrelated filtered matches', () => {
    const projected = projectHistoryGraphPage(
      [commit('c5', ['c4']), commit('c2', ['c1'])],
      EMPTY_HISTORY_GRAPH_STATE,
      true,
    );
    expect(projected.rows[0]?.gapBefore).toBeFalse();
    expect(projected.rows[1]?.gapBefore).toBeTrue();
  });

  test('assigns deterministic distinct colors to concurrent lanes', () => {
    const history = [
      commit('merge', ['main', 'side-a', 'side-b', 'side-c'], true),
      commit('main', ['base']),
      commit('side-a', ['base']),
      commit('side-b', ['base']),
      commit('side-c', ['base']),
      commit('base', []),
    ];
    const first = projectHistoryGraphPage(history);
    const second = projectHistoryGraphPage(history);
    const colors = first.rows[0]?.outputLanes.map((lane) => lane.color) ?? [];
    expect(new Set(colors).size).toBe(colors.length);
    expect(second.rows.map((row) => row.nodeColor)).toEqual(first.rows.map((row) => row.nodeColor));
  });

  test('keeps an unselected branch pointer on its existing topology lane', () => {
    const main = commit('main-tip', ['base'], false, 'main');
    const first = projectHistoryGraphPage([main, commit('base', [])], {
      lanes: [{ id: main.id, color: 'lane-3' }],
      previousItem: commit('newer', [main.id]),
    });
    const second = projectHistoryGraphPage([main, commit('base', [])], {
      lanes: [{ id: main.id, color: 'lane-3' }],
      previousItem: commit('newer', [main.id]),
    });
    expect(first.rows[0]?.referenceColors['refs/heads/main']).toBeUndefined();
    expect(first.rows.map((row) => row.nodeColor)).toEqual(['lane-3', 'lane-3']);
    expect(second.rows.map((row) => row.nodeColor)).toEqual(first.rows.map((row) => row.nodeColor));
  });

  test('shows only active refs and keeps one color for one linear topology', () => {
    const current = commit('new-chat', ['main'], true, 'new-chat');
    const main = commit('main', ['remote-main'], false, 'main');
    const remoteMain = { ...commit('remote-main', ['base']), refs: [remoteRef('origin/main')] };
    const anchors = { currentHead: current.id, currentRef: 'refs/heads/new-chat' };
    const first = projectHistoryGraphPage(
      [current, main, remoteMain, commit('base', [])],
      EMPTY_HISTORY_GRAPH_STATE,
      false,
      anchors,
    );
    const second = projectHistoryGraphPage(
      [current, main, remoteMain, commit('base', [])],
      EMPTY_HISTORY_GRAPH_STATE,
      false,
      anchors,
    );
    expect(first.rows[0]?.referenceColors['refs/heads/new-chat']).toBe('current');
    expect(first.rows[1]?.referenceColors['refs/heads/main']).toBeUndefined();
    expect(first.rows[2]?.referenceColors['refs/remotes/origin/main']).toBeUndefined();
    expect(first.rows.slice(0, 3).map((row) => row.nodeColor)).toEqual([
      'current',
      'current',
      'current',
    ]);
    expect(second.rows.map((row) => row.nodeColor)).toEqual(first.rows.map((row) => row.nodeColor));
  });

  test('switches semantic colors at current and comparison refs while preserving both merge-base lanes', () => {
    const current = commit('current', ['base'], true);
    const comparison = { ...commit('target', ['base']), refs: [remoteRef('origin/main')] };
    const projected = projectHistoryGraphPage(
      [current, comparison, commit('base', [])],
      EMPTY_HISTORY_GRAPH_STATE,
      false,
      {
        currentHead: current.id,
        currentRef: 'refs/heads/main',
        comparisonHead: comparison.id,
        comparisonRef: 'refs/remotes/origin/main',
      },
    );

    expect(projected.rows.map((row) => row.nodeColor)).toEqual([
      'current',
      'comparison',
      'current',
    ]);
    expect(projected.rows[0]?.referenceColors['refs/heads/main']).toBe('current');
    expect(projected.rows[1]?.referenceColors['refs/remotes/origin/main']).toBe('comparison');
    expect(projected.rows[1]?.outputLanes).toEqual([
      { id: 'base', color: 'current' },
      { id: 'base', color: 'comparison' },
    ]);
    expect(projected.rows[2]?.inputLanes).toEqual(projected.rows[1]?.outputLanes);
    expect(projected.rows[2]?.outputLanes).toEqual([]);
  });

  test('preserves deterministic colors across page boundaries', () => {
    const firstPage = projectHistoryGraphPage([commit('merge', ['main', 'side'], true)]);
    const secondPage = projectHistoryGraphPage(
      [commit('main', ['base']), commit('side', ['base']), commit('base', [])],
      firstPage.state,
    );
    const complete = projectHistoryGraphPage([
      commit('merge', ['main', 'side'], true),
      commit('main', ['base']),
      commit('side', ['base']),
      commit('base', []),
    ]);
    expect(secondPage.rows.map((row) => row.nodeColor)).toEqual(
      complete.rows.slice(1).map((row) => row.nodeColor),
    );
  });
});
