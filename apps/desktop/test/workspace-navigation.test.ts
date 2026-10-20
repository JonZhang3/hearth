import { afterEach, expect, test } from 'bun:test';
import { createWorkspaceSession } from '@hearth/core';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { useAppStore } from '../src/renderer/store/app-store';
import { navigateWorkspace } from '../src/renderer/features/detached-tabs/workspace-navigation';

const original = useAppStore.getState();
const originalWindow = globalThis.window;
const source = createWorkspaceSession(WorkspaceIdSchema.parse('navigation-source'));
const other = createWorkspaceSession(WorkspaceIdSchema.parse('navigation-other'));
const projects = [
  {
    project: { id: 'navigation-project' },
    workspaces: [{ id: source.workspaceId }, { id: other.workspaceId }],
  },
] as unknown as typeof original.projects;

function setup(focusMain: () => Promise<void> = async () => undefined) {
  useAppStore.setState({ projects, workspaceSession: source, selectingWorkspaceId: undefined });
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: { hearth: { detachedTabs: { focusMain } } },
  });
}
afterEach(() => {
  useAppStore.setState(original, true);
  if (originalWindow)
    Object.defineProperty(globalThis, 'window', { configurable: true, value: originalWindow });
  else delete (globalThis as { window?: Window }).window;
});

test('navigation retains normal actions in the selected Workspace', async () => {
  setup();
  let called = false;
  await navigateWorkspace(source.workspaceId, () => {
    called = true;
  });
  expect(called).toBe(true);
});

test('native focus cannot redirect an action into a newer Main selection', async () => {
  setup(async () => {
    useAppStore.setState({ workspaceSession: other });
  });
  let called = false;
  await navigateWorkspace(source.workspaceId, () => {
    called = true;
  });
  expect(called).toBe(false);
  expect(useAppStore.getState().workspaceSession).toBe(other);
});

test('an unsuccessful Workspace selection cannot run the requested action', async () => {
  setup();
  useAppStore.setState({ workspaceSession: other, selectWorkspace: async () => undefined });
  let called = false;
  await navigateWorkspace(source.workspaceId, () => {
    called = true;
  });
  expect(called).toBe(false);
});

test('successful navigation runs only after the owning Workspace is selected', async () => {
  setup();
  useAppStore.setState({
    workspaceSession: other,
    selectWorkspace: async () => {
      useAppStore.setState({ workspaceSession: source });
    },
  });
  let selected;
  await navigateWorkspace(source.workspaceId, () => {
    selected = useAppStore.getState().workspaceSession?.workspaceId;
  });
  expect(selected).toBe(source.workspaceId);
});

test('a later navigation supersedes an earlier pending native focus', async () => {
  const releases: Array<() => void> = [];
  setup(() => new Promise<void>((resolve) => releases.push(resolve)));
  const called: string[] = [];
  const first = navigateWorkspace(source.workspaceId, () => {
    called.push('first');
  });
  const second = navigateWorkspace(source.workspaceId, () => {
    called.push('second');
  });
  releases[1]!();
  await second;
  releases[0]!();
  await first;
  expect(called).toEqual(['second']);
});

test('a selection superseded while loading cannot run a stale action', async () => {
  setup();
  let release!: () => void;
  useAppStore.setState({
    workspaceSession: other,
    selectWorkspace: () =>
      new Promise<void>((resolve) => {
        release = resolve;
      }),
  });
  let called = false;
  const navigation = navigateWorkspace(source.workspaceId, () => {
    called = true;
  });
  await new Promise((resolve) => setTimeout(resolve, 0));
  useAppStore.setState({ workspaceSession: other });
  release();
  await navigation;
  expect(called).toBe(false);
});
