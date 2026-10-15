let listCalls = 0;
import '../src/renderer/index.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { I18nextProvider } from 'react-i18next';
import { McpSettings } from '../src/renderer/features/settings/mcp-settings';
import { initializeI18n, desktopI18n } from '../src/renderer/i18n';
import {
  ProviderSettingsEntrySchema,
  type McpAddInput,
  type McpInventory,
  type McpEditSnapshot,
  type McpEditResult,
  type McpServerConfig,
} from '@hearth/contracts';
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectGroup,
  SelectItem,
} from '@hearth/ui/components/motion/select';
import { TooltipProvider } from '@hearth/ui/components/tooltip';

function assert(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}
async function until(condition: () => boolean) {
  const limit = Date.now() + 8000;
  while (!condition()) {
    if (Date.now() > limit) throw new Error('MCP UI timeout: ' + document.body.textContent);
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
}
function button(label: string): HTMLButtonElement {
  const item = [...document.querySelectorAll('button')].find(
    (item) => item.textContent?.trim() === label,
  );
  assert(item, `Missing button: ${label}`);
  return item;
}
function input(id: string, value: string) {
  const element = document.getElementById(id) as HTMLInputElement;
  Object.getOwnPropertyDescriptor(
    element instanceof HTMLTextAreaElement
      ? HTMLTextAreaElement.prototype
      : HTMLInputElement.prototype,
    'value',
  )!.set!.call(element, value);
  element.dispatchEvent(new Event('input', { bubbles: true }));
}
async function run() {
  await initializeI18n(['en']);
  await desktopI18n.changeLanguage('en');
  Object.assign(window, {
    mcpTestLanguage: (language: string) => desktopI18n.changeLanguage(language),
  });
  const entries = ['codex', 'claude', 'opencode', 'pi'].map((kind) =>
    ProviderSettingsEntrySchema.parse({
      config: {
        instanceId: kind,
        kind,
        displayName: kind,
        enabled: true,
        binaryPath: kind,
        environmentBindings: [],
      },
      snapshot: null,
      terminalLaunchable: true,
      isDefault: kind === 'codex',
      maintenance: { methods: [], latestVersion: null, updateAvailable: false, checking: false },
    }),
  );
  entries.push(
    ProviderSettingsEntrySchema.parse({
      ...entries[0],
      config: { ...entries[0]!.config, instanceId: 'unavailable', displayName: 'unavailable' },
      terminalLaunchable: false,
    }),
    ProviderSettingsEntrySchema.parse({
      ...entries[0],
      config: {
        ...entries[0]!.config,
        instanceId: 'disabled',
        displayName: 'disabled',
        enabled: false,
      },
      terminalLaunchable: true,
    }),
  );
  const listed: string[] = [];
  let releaseInitialLoad!: () => void;
  const initialLoad = new Promise<void>((resolve) => {
    releaseInitialLoad = resolve;
  });
  let releaseSlowProvider!: () => void;
  const slowProviderLoad = new Promise<void>((resolve) => {
    releaseSlowProvider = resolve;
  });
  const saved = new Map<string, McpInventory>();
  let added: McpAddInput | undefined;
  let failNext = false;
  let failToggle = false;
  let failAdd: string | undefined;
  const additions: McpAddInput[] = [];
  const configurations = new Map<string, McpServerConfig>();
  const editSnapshots = new Map<string, McpEditSnapshot>();
  let editReadDelay = 0;
  const editOperations = new Map<
    string,
    { snapshot: McpEditSnapshot; config: McpServerConfig; result: McpEditResult }
  >();
  const edits: string[] = [];
  let failEdit: string | undefined;
  async function saveEdit(
    operationId: string,
    snapshot: McpEditSnapshot,
    config: McpServerConfig,
    previous?: McpEditResult,
  ): Promise<McpEditResult> {
    const members = [];
    const inventories: McpInventory[] = [];
    for (const member of snapshot.members) {
      if (
        previous?.members.find((m) => m.providerInstanceId === member.providerInstanceId)
          ?.status === 'saved'
      ) {
        members.push({ ...member, status: 'saved' as const });
        continue;
      }
      edits.push(member.providerInstanceId);
      if (failEdit === member.providerInstanceId) {
        failEdit = undefined;
        members.push({ ...member, status: 'failed' as const, error: 'MCP_OPERATION_FAILED' });
        continue;
      }
      configurations.set(member.providerInstanceId, config);
      const current = saved.get(member.providerInstanceId)!;
      const inventory: McpInventory = {
        ...current,
        servers: current.servers.map((server) =>
          server.name === snapshot.name
            ? { ...server, endpoint: config.type === 'http' ? config.url : config.command }
            : server,
        ),
      };
      saved.set(member.providerInstanceId, inventory);
      inventories.push(inventory);
      members.push({ ...member, status: 'saved' as const });
    }
    const result: McpEditResult = {
      operationId,
      members,
      complete: members.every((member) => member.status === 'saved'),
      inventories,
    };
    if (!result.complete) editOperations.set(operationId, { snapshot, config, result });
    else editOperations.delete(operationId);
    return result;
  }

  const oauthClients = new Map<string, McpAddInput['oauthClient']>();
  const authListeners = new Set<(value: { managedId: string; state: string }) => void>();
  Object.defineProperty(window, 'hearth', {
    configurable: true,
    value: {
      providers: {
        onMcpChanged: (listener: (value: { managedId: string; state: string }) => void) => {
          authListeners.add(listener);
          return () => authListeners.delete(listener);
        },
        authorizeMcp: async ({ managedId, action }: { managedId: string; action: string }) => {
          const state = action === 'start' ? 'authorizing' : 'unauthorized';
          for (const listener of authListeners) listener({ managedId, state });
          if (action === 'start')
            setTimeout(() => {
              for (const [id, inventory] of saved)
                saved.set(id, {
                  ...inventory,
                  servers: inventory.servers.map((server) =>
                    server.managedId === managedId
                      ? { ...server, authState: 'authorized' }
                      : server,
                  ),
                });
              for (const listener of authListeners) listener({ managedId, state: 'authorized' });
            }, 80);
          return { managedId, state };
        },
        listMcp: async (id: McpInventory['providerInstanceId']) => {
          listCalls++;
          listed.push(id);
          await initialLoad;
          if (id === 'pi') await slowProviderLoad;
          await new Promise((resolve) => setTimeout(resolve, 50));
          if (failNext) {
            failNext = false;
            throw new Error('MCP_OPERATION_FAILED');
          }
          return (
            saved.get(id) ?? {
              providerInstanceId: id,
              target: `/config/${id}`,
              canToggle: id !== 'claude',
              servers: [
                {
                  name: `${id}-existing`,
                  transport: 'http',
                  endpoint: 'https://example.com/mcp',
                  enabled: true,
                },
              ],
            }
          );
        },
        setMcpEnabled: async (value: {
          providerInstanceId: McpInventory['providerInstanceId'];
          name: string;
          enabled: boolean;
        }) => {
          await new Promise((resolve) => setTimeout(resolve, 120));
          if (failToggle) {
            failToggle = false;
            throw new Error('MCP_OPERATION_FAILED');
          }
          const result = saved.get(value.providerInstanceId)!;
          const updated = {
            ...result,
            servers: result.servers.map((server) =>
              server.name === value.name ? { ...server, enabled: value.enabled } : server,
            ),
          };
          saved.set(value.providerInstanceId, updated);
          return updated;
        },
        readMcpEdit: async (target: { providerInstanceId: string; name: string }) => {
          const inventory = saved.get(target.providerInstanceId)!;
          const server = inventory.servers.find((server) => server.name === target.name)!;
          const members = [...saved.values()]
            .filter((item) =>
              server.groupId
                ? item.servers.some((s) => s.groupId === server.groupId)
                : item.providerInstanceId === target.providerInstanceId,
            )
            .map((item) => ({
              providerInstanceId: item.providerInstanceId,
              name: target.name,
              kind: entries.find((e) => e.config.instanceId === item.providerInstanceId)!.config
                .kind,
              displayName: item.providerInstanceId,
              target: item.target,
              revision: 'revision',
              status: 'pending' as const,
            }));
          const pending = [...editOperations.values()].find(
            (operation) => operation.snapshot.name === target.name,
          );
          const snapshot: McpEditSnapshot = {
            editId: crypto.randomUUID(),
            name: target.name,
            groupId: server.groupId,
            managedId: server.managedId,
            authState: server.authState,
            oauthClient: oauthClients.get(target.providerInstanceId),
            members,
            config: pending?.config ?? configurations.get(target.providerInstanceId)!,
            ...(pending ? { operationId: pending.result.operationId } : {}),
          };
          editSnapshots.set(snapshot.editId, snapshot);
          if (editReadDelay) await new Promise((resolve) => setTimeout(resolve, editReadDelay));
          return snapshot;
        },
        releaseMcpEdit: async (editId: string) => {
          editSnapshots.delete(editId);
          return { released: true as const };
        },
        removeMcp: async (editId: string) => {
          const snapshot = editSnapshots.get(editId)!;
          const inventories = snapshot.members.map((member) => {
            const current = saved.get(member.providerInstanceId)!;
            const next = {
              ...current,
              servers: current.servers.filter((server) => server.name !== member.name),
            };
            saved.set(member.providerInstanceId, next);
            return next;
          });
          return {
            operationId: editId,
            complete: true,
            members: snapshot.members.map((member) => ({ ...member, status: 'saved' as const })),
            inventories,
          };
        },
        updateMcp: async (input: { editId: string; config: McpServerConfig }) =>
          saveEdit(crypto.randomUUID(), editSnapshots.get(input.editId)!, input.config),
        retryMcpEdit: async (operationId: string) => {
          const operation = editOperations.get(operationId)!;
          return saveEdit(operationId, operation.snapshot, operation.config, operation.result);
        },
        addMcp: async (value: McpAddInput) => {
          added = value;
          oauthClients.set(value.providerInstanceId, value.oauthClient);
          additions.push(value);
          if (value.providerInstanceId === failAdd) {
            failAdd = undefined;
            throw new Error('MCP_OPERATION_FAILED');
          }
          await new Promise((resolve) => setTimeout(resolve, 120));
          const result: McpInventory = {
            providerInstanceId: value.providerInstanceId,
            target: `/config/${value.providerInstanceId}`,
            canToggle: value.providerInstanceId !== 'claude',
            servers: [
              {
                name: value.name,
                groupId: value.groupId,
                transport: value.config.type,
                endpoint: value.config.type === 'http' ? value.config.url : value.config.command,
                enabled: true,
                ...(value.name === 'managed-oauth'
                  ? { managedId: value.groupId, authState: 'unauthorized' as const }
                  : {}),
              },
            ],
          };
          if (value.name === 'managed-oauth')
            result.servers.unshift(...(saved.get(value.providerInstanceId)?.servers ?? []));
          saved.set(value.providerInstanceId, result);
          configurations.set(value.providerInstanceId, value.config);
          return result;
        },
      },
    },
  });
  const root = createRoot(document.getElementById('root')!);
  const renderEntries = (nextEntries = entries) =>
    root.render(
      <StrictMode>
        <I18nextProvider i18n={desktopI18n}>
          <TooltipProvider>
            <main className="mx-auto max-w-3xl p-6">
              <McpSettings entries={nextEntries} />
            </main>
          </TooltipProvider>
        </I18nextProvider>
      </StrictMode>,
    );
  renderEntries();
  await until(() => !!document.querySelector('[data-slot="skeleton"]'));
  assert(!document.querySelector('[data-slot="mcp-row"]'), 'Initial loading showed MCP rows');
  releaseInitialLoad();
  await until(() => document.querySelectorAll('[data-slot="mcp-row"]').length === 3);
  assert(
    (document.querySelector('[aria-label="Refresh MCP"]') as HTMLButtonElement).disabled,
    'Refresh must remain busy while a Provider is loading',
  );
  assert(
    !document.querySelector('[data-slot="skeleton"]'),
    'Partial MCP inventory showed trailing loading skeletons',
  );
  releaseSlowProvider();
  await until(() => document.body.textContent?.includes('codex-existing') === true);
  await until(() => document.querySelectorAll('[data-slot="mcp-row"]').length === 4);
  assert(
    (document.querySelector('[aria-label="Enable claude-existing · claude"]') as HTMLButtonElement)
      .disabled,
    'Claude user switch must be disabled',
  );
  assert(
    !listed.includes('unavailable') && !listed.includes('disabled'),
    'Unavailable Providers were queried',
  );
  (document.querySelector('[aria-label="Agent provider"]') as HTMLButtonElement).click();
  await until(() => document.querySelectorAll('[role="option"]').length > 0);
  assert(
    ![...document.querySelectorAll('[role="option"]')].some((option) =>
      ['unavailable', 'disabled'].includes(option.textContent ?? ''),
    ),
    'Unavailable Providers remain in filter',
  );
  button('All Agents').click();
  const search = document.querySelector('input[placeholder="Filter"]') as HTMLInputElement;
  search.id = 'mcp-test-filter';
  input('mcp-test-filter', 'claude-existing');
  await until(() => document.querySelectorAll('[data-slot="mcp-row"]').length === 1);
  input('mcp-test-filter', 'no-such-server');
  await until(
    () => document.body.textContent?.includes('No MCP servers match this filter.') === true,
  );
  input('mcp-test-filter', '');
  await until(() => document.querySelectorAll('[data-slot="mcp-row"]').length === 4);
  button('Add MCP').click();
  await until(() => !!document.getElementById('mcp-name'));
  assert(
    (document.getElementById('mcp-cwd') as HTMLInputElement).value === '~/hearth/mcp',
    'Missing default MCP working directory',
  );
  (document.querySelector('form [aria-label="Agent provider"]') as HTMLButtonElement).click();
  await until(() => !!document.querySelector('form [role="listbox"][aria-hidden="false"]'));
  assert(
    !document
      .querySelector('form [role="listbox"][aria-hidden="false"]')!
      .textContent?.includes('unavailable'),
    'Unavailable Provider in Add',
  );
  const defaultAll = document.querySelector('form [role="option"]') as HTMLButtonElement;
  assert(
    defaultAll.getAttribute('aria-selected') === 'true',
    'All Agents did not default to all available providers',
  );
  defaultAll.click();
  await until(() => defaultAll.getAttribute('aria-selected') === 'false');
  (
    [...document.querySelectorAll('form [role="option"]')].find(
      (option) => option.textContent === 'codex',
    ) as HTMLButtonElement
  ).click();
  await until(() => defaultAll.getAttribute('data-selection-state') === 'indeterminate');
  const partialAll = document.querySelector('form [role="option"]')!;
  assert(
    partialAll.getAttribute('data-selection-state') === 'indeterminate' &&
      partialAll.getAttribute('aria-selected') === 'false',
    'Partial selection appears fully selected',
  );
  document
    .querySelector('form [role="listbox"]')!
    .dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }),
    );
  await until(() => !document.querySelector('form [role="listbox"][aria-hidden="false"]'));
  assert(!!document.querySelector('[role="dialog"]'), 'Escape closed the Add dialog');
  input('mcp-name', 'docs');
  button('HTTP').click();
  await until(() => !!document.getElementById('mcp-url'));
  input('mcp-url', 'https://example.com/new');
  input('mcp-bearer-env', 'MCP_TOKEN');
  const envHeaderField = [...document.querySelectorAll('[data-slot="field"]')].find(
    (field) =>
      field.querySelector('[data-slot="field-label"]')?.textContent ===
      'Headers from environment variables',
  )!;
  (envHeaderField.querySelector('button') as HTMLButtonElement).click();
  await until(
    () => !!document.querySelector('[aria-label="Headers from environment variables Key 1"]'),
  );
  for (const [label, value] of [
    ['Key', 'X-API-Key'],
    ['Value', 'MCP_API_KEY'],
  ]) {
    const control = document.querySelector(
      `[aria-label="Headers from environment variables ${label} 1"]`,
    ) as HTMLInputElement;
    control.id = `mcp-test-header-${label}`;
    input(control.id, value);
  }
  // An unrelated probe completion must preserve the current form and selection.
  renderEntries(entries.filter((entry) => entry.config.instanceId !== 'pi'));
  await new Promise((resolve) => setTimeout(resolve, 100));
  assert(
    (document.getElementById('mcp-name') as HTMLInputElement)?.value === 'docs',
    'Provider change discarded draft',
  );
  assert(
    (document.getElementById('mcp-url') as HTMLInputElement)?.value === 'https://example.com/new',
    'Provider change discarded URL',
  );
  renderEntries([]);
  await until(
    () =>
      document
        .querySelector('form')
        ?.textContent?.includes('This agent provider is no longer available.') === true,
  );
  const beforeUnavailableSubmit = additions.length;
  document
    .querySelector('form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await until(() => document.body.textContent?.includes('Retry failed items') === true);
  assert(additions.length === beforeUnavailableSubmit, 'Submitted to unavailable Provider');
  assert(!!document.getElementById('mcp-name'), 'Empty provider list closed dialog');
  renderEntries();
  await until(
    () =>
      !document.querySelector('form [data-slot="field-error"]') &&
      !(document.querySelector('form button[type="submit"]') as HTMLButtonElement).disabled,
  );
  document
    .querySelector('form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await until(() => !!document.querySelector('[data-slot="spinner"]'));
  assert(
    [...document.querySelectorAll('form button')].every(
      (item) => (item as HTMLButtonElement).disabled || !!item.closest('fieldset[disabled]'),
    ),
    'Pending form remains interactive',
  );
  await until(() => !document.querySelector('[role="dialog"]'));
  assert(
    added?.providerInstanceId === 'codex' && added.name === 'docs' && added.config.type === 'http',
    'Wrong form target',
  );
  assert(
    added.config.type === 'http' &&
      added.config.bearerTokenEnvVar === 'MCP_TOKEN' &&
      added.config.envHeaders?.['X-API-Key'] === 'MCP_API_KEY',
    'HTTP environment references were lost',
  );
  await until(
    () => document.querySelector('[data-slot="mcp-row"]')?.textContent?.includes('docs') === true,
  );
  const listsBeforeEdit = listCalls;
  const gear = document.querySelector('[aria-label="Edit docs"]') as HTMLButtonElement;
  gear.click();
  await until(() => !!document.getElementById('mcp-url'));
  assert(!document.getElementById('mcp-name'), 'Edit includes a name input');
  assert(!!document.querySelector('[data-slot="mcp-edit-transport"]'), 'Edit type is not static');
  assert(!document.querySelector('[aria-label="Transport"]'), 'Edit type remains switchable');
  assert(
    (document.getElementById('mcp-url') as HTMLInputElement).value === 'https://example.com/new',
    'Edit does not show configuration',
  );
  button('Cancel').click();
  await until(() => !document.querySelector('[role="dialog"]'));
  assert(listCalls === listsBeforeEdit, 'Cancel refreshed MCP list');
  await until(() => editSnapshots.size === 0);
  editReadDelay = 250;
  gear.click();
  await until(() => editSnapshots.size > 0 && !!document.querySelector('[role="dialog"]'));
  button('Cancel').click();
  await until(() => !document.querySelector('[role="dialog"]'));
  await until(() => editSnapshots.size === 0);
  editReadDelay = 0;
  await until(
    () =>
      !!document.querySelector('[data-slot="mcp-member"] [role="switch"]') &&
      !(document.querySelector('[aria-label="Refresh MCP"]') as HTMLButtonElement).disabled,
  );
  const toggle = document.querySelector(
    '[data-slot="mcp-member"] [role="switch"]',
  ) as HTMLButtonElement;
  toggle.click();
  await until(() => !!document.querySelector('[data-slot="spinner"]'));
  await until(() => toggle.getAttribute('aria-checked') === 'false');
  failToggle = true;
  toggle.click();
  await until(() => !!document.querySelector('[data-slot="spinner"]'));
  await until(() => !document.querySelector('[data-slot="spinner"]'));
  assert(toggle.getAttribute('aria-checked') === 'false', 'Failed toggle changed persisted state');
  button('Add MCP').click();
  await until(() => !!document.getElementById('mcp-name'));
  button('Import JSON').click();
  await until(() => !!document.getElementById('mcp-json'));
  input('mcp-json', '{"mcpServers":{"one":{},"two":{}}}');
  document
    .querySelector('form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await until(() => document.body.textContent?.includes('Import one server at a time.') === true);
  assert(
    (document.getElementById('mcp-json') as HTMLTextAreaElement).value.includes('two'),
    'Failed import lost draft',
  );
  button('Cancel').click();
  await until(() => !document.querySelector('[role="dialog"]'));
  failNext = true;
  (document.querySelector('[aria-label="Refresh MCP"]') as HTMLButtonElement).click();
  await until(() => !!document.querySelector('[role="alert"]'));
  button('Retry').click();
  await until(
    () =>
      !document.querySelector('[role="alert"]') &&
      !!document.querySelector('[data-slot="mcp-row"]'),
  );
  for (const id of ['claude', 'opencode', 'pi']) {
    const select = document.querySelector('[aria-label="Agent provider"]') as HTMLButtonElement;
    select.click();
    await until(() =>
      [...document.querySelectorAll('[role="option"]')].some((item) => item.textContent === id),
    );
    const option = [...document.querySelectorAll('[role="option"]')].find(
      (item) => item.textContent === id,
    )!;
    (option as HTMLButtonElement).click();
    await until(
      () =>
        document.querySelector('[data-slot="mcp-row"]')?.textContent?.includes(`${id}-existing`) ===
        true,
    );
  }
  button('Add MCP').click();
  await until(() => !!document.getElementById('mcp-name'));
  button('Import JSON').click();
  await until(() => !!document.getElementById('mcp-json'));
  input('mcp-json', '{"mcpServers":{"pi-docs":{"url":"https://example.com/pi"}}}');
  document
    .querySelector('form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await until(() => !document.querySelector('[role="dialog"]'));
  assert(
    added?.providerInstanceId === 'pi' && added.name === 'pi-docs',
    'JSON import targeted another Provider',
  );
  const filterSelect = document.querySelector('[aria-label="Agent provider"]') as HTMLButtonElement;
  filterSelect.click();
  await until(() => !!document.querySelector('[role="option"]'));
  (
    [...document.querySelectorAll('[role="option"]')].find(
      (option) => option.textContent === 'All Agents',
    ) as HTMLButtonElement
  ).click();
  button('Add MCP').click();
  await until(() => !!document.getElementById('mcp-name'));
  (document.querySelector('form [aria-label="Agent provider"]') as HTMLButtonElement).click();
  await until(() => !!document.querySelector('form [role="listbox"][aria-hidden="false"]'));
  const allCheckbox = document.querySelector(
    'form [role="listbox"][aria-hidden="false"] [role="option"]',
  ) as HTMLButtonElement;
  assert(
    allCheckbox.getAttribute('aria-selected') === 'true',
    'Shared Add should preselect all providers',
  );
  assert(
    document.querySelector('form [role="listbox"]')?.getAttribute('aria-multiselectable') ===
      'true',
    'Missing multi-select semantics',
  );
  assert(
    !!document.querySelector('form [role="listbox"][aria-hidden="false"]'),
    'Multi selection closed menu',
  );
  (document.querySelector('form [aria-label="Agent provider"]') as HTMLButtonElement).click();
  await until(() => !document.querySelector('form [role="listbox"][aria-hidden="false"]'));
  input('mcp-name', 'shared-docs');
  button('HTTP').click();
  await until(() => !!document.getElementById('mcp-url'));
  input('mcp-url', 'https://example.com/shared');
  input('mcp-bearer-env', 'MCP_SHARED_TOKEN');
  failAdd = 'claude';
  document
    .querySelector('form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await until(() => !!document.querySelector('form [data-slot="spinner"]'));
  renderEntries([]);
  await until(
    () =>
      document
        .querySelector('form')
        ?.textContent?.includes('This agent provider is no longer available.') === true,
  );
  await until(() => document.body.textContent?.includes('Retry failed items') === true);
  assert(
    !!document.querySelector('[role="dialog"]'),
    'Provider change discarded pending batch results',
  );
  renderEntries();
  await until(() => document.querySelectorAll('[data-slot="mcp-row"]').length > 0);
  const sharedRows = [...document.querySelectorAll('[data-slot="mcp-row"]')].filter((row) =>
    row.textContent?.includes('shared-docs'),
  );
  assert(
    sharedRows.length === 1 &&
      sharedRows[0]!.textContent?.includes('codex') &&
      sharedRows[0]!.textContent?.includes('pi'),
    'Successful batch members did not merge',
  );
  assert(
    (document.querySelector('form fieldset') as HTMLFieldSetElement).disabled,
    'Partial success draft is editable',
  );
  button('Retry failed items').click();
  await until(() => !document.querySelector('[role="dialog"]'));
  assert(
    additions.filter(
      (input) => input.name === 'shared-docs' && input.providerInstanceId === 'codex',
    ).length === 1,
    'Retry repeated successful Codex write',
  );
  assert(
    additions.filter(
      (input) => input.name === 'shared-docs' && input.providerInstanceId === 'claude',
    ).length === 2,
    'Retry did not target failed member',
  );
  assert(
    additions
      .filter((input) => input.name === 'shared-docs')
      .every(
        (input) =>
          input.config.type === 'http' && input.config.bearerTokenEnvVar === 'MCP_SHARED_TOKEN',
      ),
    'Common credentials were not delivered to every provider',
  );
  assert(
    new Set(additions.filter((input) => input.name === 'shared-docs').map((input) => input.groupId))
      .size === 1,
    'Batch group changed across retry',
  );
  await until(() => document.querySelectorAll('[data-slot="mcp-row"]').length === 1);
  (document.querySelector('[aria-label="Agent provider"]') as HTMLButtonElement).click();
  await until(() => !!document.querySelector('[role="option"]'));
  (
    [...document.querySelectorAll('[role="option"]')].find(
      (option) => option.textContent === 'codex',
    ) as HTMLButtonElement
  ).click();
  await until(() => document.querySelectorAll('[data-slot="mcp-row"]').length === 1);
  (document.querySelector('[aria-label="Edit shared-docs"]') as HTMLButtonElement).click();
  await until(() => !!document.getElementById('mcp-url'));
  assert(
    document.querySelector('form')?.textContent?.includes('/config/claude'),
    'Filtered group editor omitted Claude',
  );
  input('mcp-url', 'https://example.com/edited');
  failEdit = 'claude';
  document
    .querySelector('form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await until(
    () => document.querySelector('form')?.textContent?.includes('Retry failed items') === true,
  );
  button('Cancel').click();
  await until(() => !document.querySelector('[role="dialog"]'));
  await until(
    () =>
      !!document.querySelector('[aria-label="Edit shared-docs"]') &&
      !(document.querySelector('[aria-label="Edit shared-docs"]') as HTMLButtonElement).disabled,
  );
  (document.querySelector('[aria-label="Edit shared-docs"]') as HTMLButtonElement).click();
  await until(() => !!document.getElementById('mcp-url'));
  assert(
    (document.getElementById('mcp-url') as HTMLInputElement).value === 'https://example.com/edited',
    'Retry draft was lost',
  );
  button('Retry failed items').click();
  await until(() => !document.querySelector('[role="dialog"]'));
  assert(
    edits.filter((id) => id === 'codex').length === 1 &&
      edits.filter((id) => id === 'claude').length === 2,
    'Edit retry repeated successful writes',
  );
  (document.querySelector('[aria-label="Agent provider"]') as HTMLButtonElement).click();
  await until(() => !!document.querySelector('[role="option"]'));
  (
    [...document.querySelectorAll('[role="option"]')].find(
      (option) => option.textContent === 'All Agents',
    ) as HTMLButtonElement
  ).click();
  await until(
    () => !(document.querySelector('[aria-label="Refresh MCP"]') as HTMLButtonElement).disabled,
  );
  button('Add MCP').click();
  await until(() => !!document.getElementById('mcp-name'));
  input('mcp-name', 'advanced-local');
  input('mcp-command', 'node');
  input('mcp-cwd', '~/code');
  button('Add variable').click();
  await until(() => !!document.querySelector('[aria-label="Environment variable passthrough 1"]'));
  (
    document.querySelector('[aria-label="Environment variable passthrough 1"]') as HTMLInputElement
  ).id = 'mcp-test-env-var';
  input('mcp-test-env-var', 'MCP_API_KEY');
  (document.querySelector('form [aria-label="Agent provider"]') as HTMLButtonElement).click();
  await until(() => !!document.querySelector('form [role="listbox"][aria-hidden="false"]'));
  assert(
    document.querySelector('form [role="option"]')?.getAttribute('aria-selected') === 'true',
    'All Agents lost default selection',
  );
  (document.querySelector('form [aria-label="Agent provider"]') as HTMLButtonElement).click();
  const beforeUnsupported = additions.length;
  document
    .querySelector('form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await until(
    () =>
      document.querySelector('form [role="alert"]')?.textContent?.includes('do not all support') ===
      true,
  );
  assert(additions.length === beforeUnsupported, 'Unsupported multi-add performed partial writes');
  (document.querySelector('form [aria-label="Agent provider"]') as HTMLButtonElement).click();
  await until(() => !!document.querySelector('form [role="listbox"][aria-hidden="false"]'));
  (document.querySelector('form [role="option"]') as HTMLButtonElement).click();
  await until(
    () => document.querySelector('form [role="option"]')?.getAttribute('aria-selected') === 'false',
  );
  (
    [...document.querySelectorAll('form [role="option"]')].find(
      (option) => option.textContent === 'codex',
    ) as HTMLButtonElement
  ).click();
  await until(
    () =>
      [...document.querySelectorAll('form [role="option"]')]
        .find((option) => option.textContent === 'codex')
        ?.getAttribute('aria-selected') === 'true',
  );
  (document.querySelector('form [aria-label="Agent provider"]') as HTMLButtonElement).click();
  document
    .querySelector('form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await until(() => !document.querySelector('[role="dialog"]'));
  assert(
    added?.config.type === 'stdio' &&
      added.config.cwd === '~/code' &&
      added.config.envVars?.[0] === 'MCP_API_KEY',
    'STDIO advanced fields were lost',
  );
  await until(() => !!document.querySelector('[aria-label="Edit advanced-local"]'));
  (document.querySelector('[aria-label="Edit advanced-local"]') as HTMLButtonElement).click();
  await until(() => !!document.getElementById('mcp-command'));
  button('Uninstall').click();
  assert(
    saved.get('codex')!.servers.some((server) => server.name === 'advanced-local'),
    'Uninstall skipped confirmation',
  );
  await until(() =>
    [...document.querySelectorAll('button')].some(
      (button) => button.textContent === 'Confirm uninstall',
    ),
  );
  button('Confirm uninstall').click();
  await until(() => !document.querySelector('[role="dialog"]'));
  await until(() => !document.querySelector('[aria-label="Edit advanced-local"]'));
  await until(() => !button('Add MCP').disabled);
  button('Add MCP').click();
  await until(() => !!document.getElementById('mcp-name'));
  input('mcp-name', 'managed-oauth');
  button('HTTP').click();
  await until(() => !!document.getElementById('mcp-url'));
  input('mcp-url', 'https://example.com/oauth');
  assert(
    document.querySelector('[data-state="on"]')?.textContent ||
      document.body.textContent?.includes('Hearth shared authorization'),
    'Missing managed mode',
  );
  assert(!document.getElementById('mcp-client-id'), 'New MCP exposes manual OAuth setup');
  document
    .querySelector('form')!
    .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await until(() => !document.querySelector('[role="dialog"]'));
  assert(
    added?.management === 'hearth' && !added.oauthClient,
    'Automatic OAuth should not require a registered client',
  );
  await until(() =>
    [...document.querySelectorAll('[data-slot="mcp-row"]')].some((row) =>
      row.textContent?.includes('managed-oauth'),
    ),
  );
  const beforeAuth = listCalls;
  button('Authorize').click();
  await until(() => document.body.textContent?.includes('Waiting for authorization') === true);
  await until(() => document.body.textContent?.includes('Authorized') === true);
  assert(listCalls === beforeAuth, 'Authorization state triggered native config scans');
  (document.querySelector('[aria-label="Edit managed-oauth"]') as HTMLButtonElement).click();
  await until(() => !!document.getElementById('mcp-url'));
  const authActions = document.querySelector('[aria-label="Management actions"]');
  assert(authActions, 'Managed edit lacks authorization menu');
  authActions.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'ContextMenu', bubbles: true, cancelable: true }),
  );
  await until(() => !!document.querySelector('[role="menu"]'));
  const authMenu = document.querySelector('[role="menu"]')!;
  assert(
    authMenu.textContent?.includes('Disconnect authorization') &&
      authMenu.textContent?.includes('Authorize again') &&
      authMenu.textContent?.includes('Copy to native configuration'),
    'Managed edit lacks authorization actions',
  );
  authMenu.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }),
  );
  await until(() => !document.querySelector('[role="menu"]'));
  assert(!document.getElementById('mcp-client-id'), 'Authorized MCP exposes manual OAuth setup');
  const managedId = saved
    .get('codex')!
    .servers.find((server) => server.name === 'managed-oauth')!.managedId!;
  for (const listener of authListeners) listener({ managedId, state: 'failed' });
  await new Promise((resolve) => setTimeout(resolve, 50));
  assert(!document.getElementById('mcp-client-id'), 'Generic failure exposes manual OAuth setup');
  for (const listener of authListeners) listener({ managedId, state: 'client_required' });
  await until(() => !!document.getElementById('mcp-client-id'));
  assert(
    document.querySelector('form details')?.hasAttribute('open'),
    'Required client setup stays collapsed',
  );
  input('mcp-client-id', 'registered-client');
  input('mcp-client-secret', 'client-secret');
  input('mcp-oauth-scope', 'read');
  button('Cancel').click();
  await until(() => !document.querySelector('[role="dialog"]'));
  assert(listCalls === beforeAuth, 'Canceling managed dialog refreshed native config');
  (document.querySelector('[aria-label="Edit managed-oauth"]') as HTMLButtonElement).click();
  await until(() => !!document.getElementById('mcp-url'));
  button('Uninstall').click();
  await until(() =>
    [...document.querySelectorAll('button')].some(
      (item) => item.textContent === 'Confirm uninstall',
    ),
  );
  button('Confirm uninstall').click();
  await until(() => !document.querySelector('[role="dialog"]'));
  const fixture = document.createElement('div');
  fixture.id = 'select-fixtures';
  fixture.style.cssText = 'position:fixed;right:20px;bottom:20px';
  document.body.append(fixture);
  let fixtureValues: string[] = ['a'];
  Object.assign(window, { selectFixtureValues: () => fixtureValues });
  createRoot(fixture).render(
    <div id="multiple-fixture">
      <Select
        multiple
        defaultValue={['a']}
        onValueChange={(values) => {
          fixtureValues = values;
        }}
      >
        <SelectTrigger aria-label="Multiple fixture">
          <SelectValue placeholder="Choose values" />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value="a">Alpha</SelectItem>
            <SelectItem value="b" disabled>
              Beta
            </SelectItem>
            <SelectItem value="c">Charlie</SelectItem>
          </SelectGroup>
        </SelectContent>
      </Select>
      <button id="after-multiple">After</button>
    </div>,
  );
  await until(() => !!document.querySelector('[aria-label="Multiple fixture"]'));
  console.log('MCP_SETTINGS_UI: READY');
}
run().catch((error) => console.error('MCP_SETTINGS_UI: FAIL ' + error.stack));
