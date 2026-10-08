import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { WorkspaceIdSchema, type ChatDraftDocument } from '@hearth/contracts';
import { ChatMarkdown } from '../src/renderer/features/chat/chat-markdown';
import '../src/renderer/index.css';

const root = createRoot(document.getElementById('root')!);
const workspaceId = WorkspaceIdSchema.parse('directory-fixture');
const calls: string[][] = [];
let reject = false;
const opened: string[] = [];
Object.assign(window, {
  hearth: {
    files: {
      resolveReferences: async (_workspaceId: string, paths: string[]) => {
        calls.push(paths);
        if (reject) throw new Error('Workspace unavailable');
        return paths.map((requestedPath) => ({
          requestedPath,
          resolvedPath: ['apps', 'apps/desktop', 'assets.json', 'LICENSE'].includes(requestedPath)
            ? requestedPath
            : null,
          pathKind: requestedPath === 'LICENSE' ? 'file' : 'directory',
        }));
      },
    },
  },
});
const userDocument: ChatDraftDocument = {
  version: 1,
  images: [],
  contexts: [
    {
      id: 'd19ec312-72ee-45a9-a652-4ddad12c7995',
      kind: 'file',
      label: 'apps',
      text: 'Directory: apps',
      pathKind: 'directory',
    },
  ],
};
function render(content: string, document?: ChatDraftDocument, streaming = false) {
  flushSync(() =>
    root.render(
      <TooltipProvider>
        <ChatMarkdown
          content={content}
          document={document}
          streaming={streaming}
          workspaceId={workspaceId}
          workspacePath="/workspace"
          onOpenFile={(path) => opened.push(path)}
        />
      </TooltipProvider>,
    ),
  );
}
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
const tags = () => [...document.querySelectorAll<HTMLButtonElement>('button.markdown-inline-link')];
const folders = () => tags().filter((tag) => tag.querySelector('svg') && !tag.querySelector('use'));
async function settle() {
  await new Promise((resolve) => setTimeout(resolve, 80));
}
async function run() {
  render('@apps', userDocument);
  assert(folders().length === 1, 'Persisted user directory lost its icon before resolution');
  await settle();
  assert(folders().length === 1, 'User directory lost its icon after resolution');

  reject = true;
  render('See @apps', userDocument);
  await settle();
  assert(folders().length === 1, 'Failed resolution erased persisted directory metadata');
  reject = false;

  const content =
    '[Apps](apps) `apps/desktop` `./assets.json` [File](./LICENSE) `LICENSE` `missing` `/api/v1`';
  render(content);
  await settle();
  assert(folders().length === 3, 'Agent directory links did not render folder icons');
  assert(
    tags().filter((tag) => tag.querySelector('use')).length === 1,
    'Extensionless file icon changed',
  );
  assert(
    document.querySelectorAll('code.markdown-inline-code').length === 3,
    'Ordinary inline code became file tags',
  );
  assert(
    folders().every((tag) => tag.disabled),
    'Directory was opened as an editor file',
  );
  tags()
    .find((tag) => !tag.disabled)!
    .click();
  assert(opened.join() === 'LICENSE', 'File navigation changed');

  render(content, { version: 1, contexts: [], images: [] });
  await settle();
  assert(folders().length === 3, 'User Markdown directories did not render folder icons');

  const probes = Array.from({ length: 100 }, (_, index) => `\`symbol${index}\``).join(' ');
  render(`${probes} [File](./LICENSE) @apps`, userDocument);
  await settle();
  assert(calls.at(-1)?.length === 100, 'Directory probe batch exceeded the RPC limit');
  assert(
    calls.at(-1)?.slice(0, 2).join() === 'apps,LICENSE',
    'Code probes displaced Composer or explicit references',
  );
  assert(
    tags().some((tag) => !tag.disabled),
    'Explicit file became non-openable after 100 code probes',
  );

  flushSync(() => root.render(null));
  const before = calls.length;
  for (let index = 0; index < 10; index++) render('`apps` streaming ' + index, undefined, true);
  await settle();
  assert(calls.length === before, 'Mutable streaming content repeatedly resolved paths');
  render('`apps` complete');
  await settle();
  assert(folders().length === 1, 'Streaming completion did not resolve directory');
  console.log(
    'CHAT_DIRECTORY:PASS user metadata, failed lookup, Agent/user Markdown, dotted directory, file navigation, plain code, streaming',
  );
}
void run().catch((error) => console.log(`CHAT_DIRECTORY:FAIL ${error.stack ?? error}`));
