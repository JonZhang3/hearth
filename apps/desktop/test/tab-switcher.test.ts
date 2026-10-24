import { afterEach, expect, test } from 'bun:test';
import { createTerminalTab, createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import { WorkspaceIdSchema } from '@hearth/contracts';
import {
  cycleSwitcherIndex,
  orderSwitcherTabs,
  pruneSwitcherTabs,
  switcherTabKey,
} from '../src/renderer/features/shortcuts/tab-switcher-model';
import { useAppStore } from '../src/renderer/store/app-store';
import { useDetachedTabs } from '../src/renderer/features/detached-tabs/detached-tab-state';
import {
  beginTabSwitch,
  cancelTabSwitch,
  commitTabSwitch,
  moveTabSwitch,
  recordSwitcherVisit,
  refreshSwitcherMetadata,
  switcherCandidates,
  useTabSwitcher,
} from '../src/renderer/features/shortcuts/tab-switcher-state';
import { ShortcutMatcher } from '../src/renderer/features/shortcuts/shortcut-dispatch';

const original = useAppStore.getState();
const originalWindow = globalThis.window;
const a = WorkspaceIdSchema.parse('switcher-a');
const b = WorkspaceIdSchema.parse('switcher-b');
const first = insertWorkspaceTab(
  createWorkspaceSession(a),
  createTerminalTab({ id: 'first', paneId: 'first-pane' }),
);
const second = insertWorkspaceTab(
  createWorkspaceSession(b),
  createTerminalTab({ id: 'second', paneId: 'second-pane' }),
);
const event = { key: 'Tab', ctrlKey: true, altKey: false, metaKey: false, shiftKey: false };
let activated: string[] = [];
let focused: string[] = [];
let restored = 0;
function setup() {
  activated = [];
  focused = [];
  restored = 0;
  useAppStore.setState({
    activeView: 'workbench',
    projects: [
      {
        project: { id: 'p', name: 'Project' },
        workspaces: [a, b].map((id) => ({ id, availability: 'available', path: `/test/${id}` })),
      },
    ] as typeof original.projects,
    workspaceSessions: { [a]: first, [b]: second },
    workspaceSession: first,
    pendingTabClosures: {},
    selectingWorkspaceId: undefined,
    activateTab: async (id) => {
      activated.push(id);
    },
    selectWorkspace: async (workspace) => {
      useAppStore.setState({ workspaceSession: workspace.id === a ? first : second });
    },
  });
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      document: {
        activeElement: {
          isConnected: true,
          focus: () => {
            restored++;
          },
        },
      },
      hearth: {
        detachedTabs: {
          focusMain: async () => undefined,
          focus: async (target: { tabId: string }) => {
            focused.push(target.tabId);
          },
        },
      },
    },
  });
  recordSwitcherVisit(b, second.activeTabId!);
  recordSwitcherVisit(a, first.activeTabId!);
}
afterEach(() => {
  cancelTabSwitch(false);
  useDetachedTabs.setState({ states: [] });
  useAppStore.setState(original, true);
  if (originalWindow)
    Object.defineProperty(globalThis, 'window', { configurable: true, value: originalWindow });
  else delete (globalThis as { window?: Window }).window;
});

test('MRU ordering deduplicates identities across workspaces and cycles both ways', () => {
  setup();
  const entries = switcherCandidates();
  const recent = [switcherTabKey(entries[1]!), switcherTabKey(entries[0]!)];
  expect(orderSwitcherTabs([...entries, entries[0]!], recent).map(switcherTabKey)).toEqual(recent);
  expect(cycleSwitcherIndex(0, -1, 2)).toBe(1);
  expect(cycleSwitcherIndex(1, 1, 2)).toBe(0);
});

test('preview remains frozen and cancellation restores focus without activating anything', () => {
  setup();
  beginTabSwitch(window, 1, event);
  expect(useTabSwitcher.getState().session?.entries[1]?.workspaceId).toBe(b);
  moveTabSwitch(1);
  expect(useTabSwitcher.getState().session?.selected).toBe(0);
  cancelTabSwitch();
  expect(activated).toEqual([]);
  expect(restored).toBe(1);
});

test('selecting a detached tab focuses its existing window exactly once', async () => {
  setup();
  useDetachedTabs.setState({
    states: [
      {
        workspaceId: b,
        tabId: second.activeTabId!,
        kind: 'terminal',
        generation: 1,
        phase: 'detached',
      },
    ],
  });
  beginTabSwitch(window, 1, event);
  await Promise.all([commitTabSwitch(), commitTabSwitch()]);
  expect(focused).toEqual([second.activeTabId!]);
  expect(activated).toEqual([]);
  expect(useAppStore.getState().workspaceSession?.workspaceId).toBe(a);
});

test.each([0, 1])(
  'detached confirmation restores source input before focusing target %s',
  async (index) => {
    setup();
    useDetachedTabs.setState({
      states: [first, second].map((session) => ({
        workspaceId: session.workspaceId,
        tabId: session.activeTabId!,
        kind: 'terminal',
        generation: 1,
        phase: 'detached',
      })),
    });
    window.hearth.detachedTabs.focus = async () => {
      expect(restored).toBe(1);
      return null;
    };
    beginTabSwitch(window, 1, event, undefined, {
      workspaceId: a,
      tabId: first.activeTabId!,
    });
    await commitTabSwitch(index);
    expect(restored).toBe(1);
    expect(activated).toEqual([]);
  },
);

test('confirmation does not refocus an input removed while previewing', async () => {
  setup();
  beginTabSwitch(window, 1, event);
  Object.defineProperty(window.document.activeElement, 'isConnected', { value: false });
  useAppStore.setState({ pendingTabClosures: { [second.activeTabId!]: true } });
  await commitTabSwitch();
  expect(restored).toBe(0);
});

test('a closed target cannot be committed and pruning preserves surviving selection', async () => {
  setup();
  const entries = switcherCandidates();
  expect(pruneSwitcherTabs(entries, 1, [entries[1]!])).toEqual({
    entries: [entries[1]!],
    selected: 0,
  });
  beginTabSwitch(window, 1, event);
  useAppStore.setState({ pendingTabClosures: { [second.activeTabId!]: true } });
  await commitTabSwitch();
  expect(activated).toEqual([]);
  expect(focused).toEqual([]);
});

test('cancellation during native focus prevents stale cross-workspace navigation', async () => {
  setup();
  let release!: () => void;
  window.hearth.detachedTabs.focusMain = () =>
    new Promise<null>((resolve) => {
      release = () => resolve(null);
    });
  beginTabSwitch(window, 1, event);
  const pending = commitTabSwitch();
  cancelTabSwitch(false);
  release();
  await pending;
  expect(useAppStore.getState().workspaceSession?.workspaceId).toBe(a);
  expect(activated).toEqual([]);
});

test.each(['darwin', 'win32', 'linux'])(
  'switcher keys work and repeat across all content scopes on %s',
  (platform) => {
    const matcher = new ShortcutMatcher();
    for (const scope of ['chat', 'editor', 'terminal', 'browser'] as const) {
      const context = { scope, editable: true, target: null };
      expect(matcher.match(event, context, platform).id).toBe('tab.recentNext');
      expect(matcher.match({ ...event, repeat: true, shiftKey: true }, context, platform).id).toBe(
        'tab.recentPrevious',
      );
      expect(matcher.match({ ...event, isComposing: true }, context, platform).id).toBeUndefined();
    }
  },
);

test('background session loading does not activate workspaces or reorder an open switcher', async () => {
  setup();
  // Let an earlier empty refresh finish before replacing the metadata source.
  await new Promise((resolve) => setTimeout(resolve, 0));
  useAppStore.setState({ workspaceSessions: { [a]: first } });
  let release!: (value: typeof second) => void;
  let reads = 0;
  window.hearth.getWorkspaceSession = () => {
    reads++;
    return new Promise((resolve) => {
      release = resolve;
    });
  };
  refreshSwitcherMetadata();
  expect(reads).toBe(1);
  expect(useAppStore.getState().workspaceSession?.workspaceId).toBe(a);
  release(second);
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(switcherCandidates().some((entry) => entry.workspaceId === b)).toBe(true);
  beginTabSwitch(window, 1, event);
  const frozen = useTabSwitcher.getState().session!.entries.map(switcherTabKey);
  release({
    ...second,
    tabs: [...second.tabs, createTerminalTab({ id: 'late-tab', paneId: 'late-pane' })],
  });
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(useTabSwitcher.getState().session!.entries.map(switcherTabKey)).toEqual(frozen);
  expect(activated).toEqual([]);
});

test('cross-workspace confirmation activates only after selecting the target workspace', async () => {
  setup();
  const originalFrame = globalThis.requestAnimationFrame;
  globalThis.requestAnimationFrame = () => 0;
  try {
    useAppStore.setState({
      activateTab: async (id) => {
        expect(useAppStore.getState().workspaceSession?.workspaceId).toBe(b);
        activated.push(id);
      },
    });
    beginTabSwitch(window, 1, event);
    await commitTabSwitch();
    expect(activated).toEqual([second.activeTabId!]);
  } finally {
    globalThis.requestAnimationFrame = originalFrame;
  }
});
