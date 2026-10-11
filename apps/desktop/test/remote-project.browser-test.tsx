import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import '@hearth/ui/globals.css';
import { Toaster, toast } from '@hearth/ui/components/sonner';
import { AddProjectPalette } from '../src/renderer/features/projects/add-project-palette';
import { initializeI18n } from '../src/renderer/i18n';
import { useSshWorkspaceState } from '../src/renderer/store/ssh-workspace-state';
import { ProjectWithWorkspacesSchema, type RemoteProjectAddInput } from '@hearth/contracts';

const requests: RemoteProjectAddInput[] = [];
let directoryRequests = 0;
let failClone = true;
const now = new Date().toISOString();
Object.assign(window, {
  hearth: {
    getPlatform: () => 'darwin',
    sshTargets: {
      list: async () => [
        {
          id: 'host',
          label: 'Test host',
          host: 'localhost',
          username: 'test',
          port: 22,
          source: 'manual',
          createdAt: now,
          updatedAt: now,
        },
      ],
    },
    onProjectCloneProgress: () => () => {},
    browseRemoteProjectDirectory: async () => {
      directoryRequests++;
      return {
        path: '/remote',
        parentPath: '/',
        pathFlavor: 'posix',
        entries: [{ name: 'repo', path: '/remote/repo' }],
      };
    },
  },
});
const result = ProjectWithWorkspacesSchema.parse({
  project: {
    id: 'new-remote',
    name: 'Remote',
    rootPath: '/remote/repo',
    vcs: 'git',
    createdAt: now,
    updatedAt: now,
  },
  workspaces: [],
});
function Fixture() {
  const [open, setOpen] = useState(true);
  return (
    <>
      <button onClick={() => setOpen(true)}>Reopen</button>
      <AddProjectPalette
        open={open}
        onOpenChange={setOpen}
        platform="darwin"
        pickDirectory={async () => {
          throw new Error('Remote flows must not open native pickers');
        }}
        getDefaultParentDirectory={async () => '/local'}
        addLocalProject={async () => {
          throw new Error('Unexpected local add');
        }}
        cloneProject={async () => {
          throw new Error('Unexpected local clone');
        }}
        createProject={async () => {
          throw new Error('Unexpected local create');
        }}
        onCloneProgress={() => () => {}}
        addRemoteProject={async (input) => {
          requests.push(input);
          if (input.source.kind === 'clone' && failClone) {
            failClone = false;
            throw new Error('REMOTE_OUTCOME_UNKNOWN: retry');
          }
          if (input.source.kind === 'existing' && input.source.input.mode === 'detect')
            return { status: 'confirmation-required', path: '/remote/repo' };
          return { status: 'added', project: result };
        }}
      />
      <Toaster />
    </>
  );
}
const wait = () => new Promise((resolve) => setTimeout(resolve, 250));
function check(value: unknown, message: string) {
  if (!value) throw new Error(message);
}
function click(text: string, selector = 'button') {
  const element = [...document.querySelectorAll<HTMLElement>(selector)].find(
    (item) => item.textContent?.trim() === text,
  );
  check(element, `Missing ${text}`);
  element!.click();
}
function input(id: string, value: string) {
  const element = document.getElementById(id) as HTMLInputElement;
  check(element, `Missing input ${id}`);
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(element, value);
  element.dispatchEvent(new Event('input', { bubbles: true }));
}
async function selectHost() {
  document.querySelector<HTMLElement>('[aria-haspopup="listbox"]')!.click();
  await wait();
  const option = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find((item) =>
    item.textContent?.includes('Test host'),
  )!;
  check(option, 'Host selector missing');
  option.click();
  await wait();
}
async function run() {
  await initializeI18n(['zh-CN']);
  createRoot(document.getElementById('root')!).render(<Fixture />);
  await wait();
  await selectHost();
  check(directoryRequests === 0 && requests.length === 0, 'Selecting a host must not connect');
  check(
    document.querySelector('[aria-haspopup="listbox"]')?.textContent?.includes('Test host'),
    'Selected host label missing',
  );
  console.log('REMOTE_PROJECT_UI: PREVIEW');
  await new Promise<void>((resolve) => {
    Object.assign(window, { resumeRemoteProjectVerification: resolve });
  });
  click('打开主机上的项目打开已有 Git 仓库或普通文件夹', '[cmdk-item]');
  await wait();
  click('浏览');
  await wait();
  check(directoryRequests === 1, 'Remote browser was not used');
  click('选择此目录');
  await wait();
  check(
    requests.length === 1 &&
      requests[0].source.kind === 'existing' &&
      requests[0].source.input.path === '/remote',
    'Selecting an existing directory must open the selected path immediately',
  );
  check(document.body.textContent?.includes('此目录不是 Git 仓库'), 'Folder confirmation missing');
  click('作为文件夹打开');
  await wait();
  check(
    requests.at(-1)?.source.kind === 'existing' &&
      (requests.at(-1)!.source as any).input.mode === 'folder',
    'Folder mode missing',
  );
  check(!document.querySelector('[role="dialog"]'), 'Success did not close palette');
  click('Reopen');
  await wait();
  await selectHost();
  click('Git URL在所选 SSH 主机上克隆仓库', '[cmdk-item]');
  await wait();
  const requestsBeforeBrowse = requests.length;
  click('浏览');
  await wait();
  click('选择此目录');
  await wait();
  check(requests.length === requestsBeforeBrowse, 'Selecting a clone parent must not submit');
  check(
    (document.getElementById('remote-project-path') as HTMLInputElement).value === '/remote',
    'Selected clone parent missing',
  );
  input('remote-project-value', 'https://example.test/repo.git');
  await wait();
  click('克隆');
  await wait();
  check(
    document.querySelector('[data-sonner-toast][data-type="error"]'),
    'Clone failure toast missing',
  );
  check(document.querySelector('[role="dialog"]'), 'Failure discarded form');
  click('克隆');
  await wait();
  check(
    requests.at(-1)!.operationId === requests.at(-2)!.operationId,
    'Unknown outcome retry changed operation ID',
  );
  check(
    Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
    'Authentication scope leaked',
  );
  toast.dismiss();
  click('Reopen');
  await wait();
  await selectHost();
  click('创建新项目在主机上创建新的 Git 仓库', '[cmdk-item]');
  await wait();
  input('remote-project-value', 'new-project');
  await wait();
  click('创建项目');
  await wait();
  check(requests.at(-1)?.source.kind === 'create', 'Remote create not routed');
  check(!document.querySelector('[role="dialog"]'), 'Create did not close palette');
  console.log('REMOTE_PROJECT_UI: PASS');
}
void run().catch((error) => console.error(`REMOTE_PROJECT_UI: FAIL ${error.stack}`));
