import '../src/renderer/index.css';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import {
  ProviderSettingsEntrySchema,
  ProviderAccountStateSchema,
  ProviderAccountUsageSnapshotSchema,
} from '@hearth/contracts';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ProviderAccountUsageStatus } from '../src/renderer/features/shell/provider-account-usage-status';
import { CommitHistoryRow } from '../src/renderer/features/source-control/source-control-history-row';
import { HISTORY_GRAPH_COLORS } from '../src/renderer/features/source-control/source-control-history-graph';
import { Input } from '@hearth/ui/components/input';
import { Textarea } from '@hearth/ui/components/textarea';
import { Button } from '@hearth/ui/components/button';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from '@hearth/ui/components/motion/select';
import { COLOR_THEMES, type ColorMode } from '@hearth/ui/lib/color-themes';
import { applyAppearance } from '../src/renderer/theme/color-theme-state';
import { ColorThemeSettings } from '../src/renderer/features/settings/color-theme-settings';
import { SettingsSectionPanel } from '../src/renderer/features/settings/settings-section';
import { ChatUsageDetails } from '../src/renderer/features/chat/chat-context-meter';
import { ChatSkillChip } from '../src/renderer/features/chat/chat-skill-chip';
import { useAppStore } from '../src/renderer/store/app-store';
import { initializeI18n } from '../src/renderer/i18n';

const root = createRoot(document.getElementById('root')!);
const pause = () => new Promise((resolve) => setTimeout(resolve, 220));
const context = document.createElement('canvas').getContext('2d', { willReadFrequently: true })!;
function rgba(color: string) {
  context.clearRect(0, 0, 1, 1);
  context.fillStyle = color;
  context.fillRect(0, 0, 1, 1);
  return [...context.getImageData(0, 0, 1, 1).data];
}
function background(element: Element | null): number[] {
  if (!element) return [255, 255, 255];
  const color = rgba(getComputedStyle(element).backgroundColor);
  const under = background(element.parentElement);
  return color
    .slice(0, 3)
    .map((channel, i) => (channel * color[3]!) / 255 + under[i]! * (1 - color[3]! / 255));
}
function ratio(a: number[], b: number[]) {
  const lum = (rgb: number[]) =>
    rgb.slice(0, 3).reduce((sum, c, i) => {
      const v = c / 255;
      return (
        sum +
        (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4) * [0.2126, 0.7152, 0.0722][i]!
      );
    }, 0);
  return (Math.max(lum(a), lum(b)) + 0.05) / (Math.min(lum(a), lum(b)) + 0.05);
}
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
function checkText(element: Element, pseudo?: string) {
  const contrast = ratio(rgba(getComputedStyle(element, pseudo).color), background(element));
  assert(
    contrast >= 4.5,
    `${element.tagName} ${element.textContent?.slice(0, 40)} ${pseudo ?? ''}: ${contrast.toFixed(2)}`,
  );
}

async function renderTheme(series: string, mode: ColorMode) {
  const appearance = { series, overrides: {} };
  document.documentElement.classList.toggle('dark', mode === 'dark');
  document.documentElement.style.colorScheme = mode;
  applyAppearance(appearance, mode);
  useAppStore.setState({ appearance, resolvedTheme: mode });
  flushSync(() =>
    root.render(
      <TooltipProvider>
        <main className="min-h-screen space-y-5 bg-panel p-8 text-foreground">
          <h1>
            {series} · {mode}
          </h1>
          <SettingsSectionPanel title="主题">
            <ColorThemeSettings />
          </SettingsSectionPanel>
          <section className="grid grid-cols-3 gap-4" aria-label="Control states">
            <Input aria-label="Value" defaultValue="Readable input" />
            <Input aria-label="Placeholder" placeholder="Placeholder" />
            <Input aria-label="Disabled" disabled defaultValue="Disabled input" />
            <Input aria-label="Invalid" aria-invalid defaultValue="Invalid input" />
            <InputGroup>
              <InputGroupAddon>HEX</InputGroupAddon>
              <InputGroupInput aria-label="Grouped" defaultValue="#f2ecbc" />
            </InputGroup>
            <Select defaultValue="one">
              <SelectTrigger aria-label="Fixture select">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="one">Selected item</SelectItem>
                <SelectItem value="two">Available item</SelectItem>
              </SelectContent>
            </Select>
            <Textarea aria-label="Multiline" defaultValue="Multiline input" />
            <Button variant="secondary">Secondary action</Button>
            <div>
              <ChatSkillChip invocation="review" />
            </div>
          </section>
          <ChatUsageDetails
            usage={
              { usedTokens: 35000, maxTokens: 100000 } as Parameters<
                typeof ChatUsageDetails
              >[0]['usage']
            }
          />
          <div aria-label="Git reference colors">
            {HISTORY_GRAPH_COLORS.map((color, index) => (
              <div key={color} className="h-8">
                <CommitHistoryRow
                  row={{
                    kind: 'commit',
                    key: color,
                    graph: {
                      item: {
                        id: color,
                        parentIds: [],
                        subject: `Reference ${color}`,
                        message: '',
                        author: 'Fixture',
                        authorEmail: '',
                        authoredAt: '2026-01-01T00:00:00Z',
                        committedAt: '2026-01-01T00:00:00Z',
                        refs: [
                          {
                            fullName: `refs/heads/${color}`,
                            name: color,
                            kind: index % 2 ? 'tag' : 'local',
                            isHead: index === 0,
                          },
                        ],
                      },
                      inputLanes: [],
                      outputLanes: [],
                      nodeLane: 0,
                      nodeColor: color,
                      referenceColors: { [`refs/heads/${color}`]: color },
                      gapBefore: false,
                    },
                  }}
                  expanded={false}
                  metrics={{ laneLimit: 8, laneWidth: 12 }}
                  locale="en"
                  remoteNames={[]}
                  onToggle={() => {}}
                  onOpenFile={() => {}}
                  onCopyCommitHash={() => {}}
                  onCopyCommitMessage={() => {}}
                  onCreateTag={() => {}}
                  onOpenGitHubCommit={() => {}}
                />
              </div>
            ))}
          </div>
          <ProviderAccountUsageStatus />
        </main>
      </TooltipProvider>,
    ),
  );
  await pause();
  if (mode === 'light') {
    document
      .querySelectorAll(
        'input:not(:disabled):not([type=color]), textarea, .settings-setting-description, [data-chat-skill]',
      )
      .forEach((element) => checkText(element));
    checkText(document.querySelector('[aria-label=Placeholder]')!, '::placeholder');
    const bar = document.querySelector('[role=progressbar]')!;
    assert(
      ratio(background(bar.firstElementChild!), background(bar)) >= 3,
      'Context fill contrast',
    );
  }
  const refs = document.querySelectorAll('.history-row-ref');
  assert(refs.length === HISTORY_GRAPH_COLORS.length, 'Missing Git reference colors');
  refs.forEach((element) => checkText(element));
  const input = document.querySelector<HTMLInputElement>('[aria-label=Value]')!;
  input.focus();
  assert(document.activeElement === input, 'Input cannot receive focus');
  const trigger = document.querySelector<HTMLButtonElement>('[aria-label="Fixture select"]')!;
  trigger.click();
  await pause();
  assert(trigger.getAttribute('aria-expanded') === 'true', 'Select failed to open');
  if (mode === 'light') {
    for (const element of document.querySelectorAll<HTMLElement>('[role=option]')) {
      checkText(element);
      element.focus();
      await pause();
      checkText(element);
    }
  }
  const available = [...document.querySelectorAll<HTMLElement>('[role=option]')].find((element) =>
    element.textContent?.includes('Available item'),
  );
  assert(available, 'Available option missing');
  available.click();
  await pause();
  assert(trigger.textContent?.includes('Available item'), 'Select did not commit choice');
  trigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await pause();
  input.blur();
  return `${series}/${mode}`;
}

async function run() {
  Object.assign(window, { hearth: { plugins: { list: async () => [] } } });
  await initializeI18n(['zh-CN']);
  useAppStore.setState({
    providerEntries: [
      ProviderSettingsEntrySchema.parse({
        config: {
          instanceId: 'codex',
          kind: 'codex',
          displayName: 'Codex',
          enabled: true,
          binaryPath: 'codex',
          environmentBindings: [],
        },
        snapshot: {
          instanceId: 'codex',
          kind: 'codex',
          displayName: 'Codex',
          status: 'ready',
          installed: true,
          auth: { status: 'authenticated' },
          version: '1',
          models: [],
          capabilities: { provider: 'codex', resume: true, features: [] },
          checkedAt: new Date(0).toISOString(),
        },
        terminalLaunchable: true,
        isDefault: true,
        maintenance: { methods: [], latestVersion: null, updateAvailable: false, checking: false },
      }),
    ],
    providerAccountStates: [
      ProviderAccountStateSchema.parse({
        providerInstanceId: 'codex',
        provider: 'codex',
        accounts: [],
        activeAccountId: null,
        systemDefault: { authStatus: 'authenticated' },
      }),
    ],
    providerAccountUsage: [
      ProviderAccountUsageSnapshotSchema.parse({
        providerInstanceId: 'codex',
        provider: 'codex',
        accountId: null,
        status: 'ok',
        session: { usedPercent: 17, windowMinutes: 300, resetsAt: null },
        weekly: null,
        updatedAt: new Date(0).toISOString(),
        error: null,
      }),
    ],
  });
  Object.assign(window, { renderTheme, checkText });
  if (new URLSearchParams(location.search).has('manual')) return;
  for (const theme of COLOR_THEMES)
    for (const mode of ['light', 'dark'] as const) await renderTheme(theme.id, mode);
  await renderTheme('kanagawa', 'light');
  console.log(
    'LIGHT_THEME:PASS 24 palette/mode cases, rendered text and progress contrast, input focus and select opening',
  );
}
void run().catch((error) => console.error('LIGHT_THEME:FAIL ' + String(error)));
