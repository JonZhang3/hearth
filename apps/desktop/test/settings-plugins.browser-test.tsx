import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { PluginDetailSchema, type PluginSummary } from '@hearth/contracts';
import { bundledPluginFiles } from '../../../packages/plugins/code-simplifier/bundled-plugins.generated';
import { initializeI18n, desktopI18n } from '../src/renderer/i18n';
import { PluginsSettings } from '../src/renderer/features/settings/plugins-settings';

const manifest = JSON.parse(bundledPluginFiles['code-simplifier/plugin.json']!);
const original = PluginDetailSchema.parse({
  id: manifest.hearth.id,
  name: manifest.name,
  displayName: manifest.displayName,
  category: manifest.category,
  icon: `data:image/png;base64,${bundledPluginFiles['code-simplifier/icon.png']}`,
  description: manifest.description,
  version: manifest.version,
  origin: 'bundled',
  enabled: true,
  components: [
    {
      id: 'simplifier-skill',
      kind: 'skill',
      invocation: 'code-simplifier',
      quickAction: 'simplify',
    },
  ],
  markdown: bundledPluginFiles['code-simplifier/skills/code-simplifier/SKILL.md'],
});
const grouped = [
  original,
  {
    ...original,
    id: 'review',
    name: 'code-review',
    displayName: 'Code Review',
    icon: undefined,
    components: [],
    description: 'Review a set of code changes.',
  },
  {
    ...original,
    id: 'notes',
    name: 'design-notes',
    displayName: 'Design Notes',
    category: 'design',
    icon: undefined,
    components: [],
    description: 'Capture design decisions.',
    enabled: false,
  },
  {
    ...original,
    id: 'helper',
    name: 'workspace-helper',
    displayName: undefined,
    category: undefined,
    icon: undefined,
    components: [],
    description: 'Organize workspace notes.',
  },
] as (typeof original)[];
let catalog = structuredClone(grouped);
let failure = false;
const listeners = new Set<() => void>();
const summary = () => catalog.map(({ markdown, licenseText, upstream, ...entry }) => entry);
Object.defineProperty(window, 'hearth', {
  configurable: true,
  value: {
    plugins: {
      list: async () => {
        if (failure) throw new Error('Catalog unavailable');
        return summary();
      },
      read: async (id: string) => catalog.find((plugin) => plugin.id === id),
      setEnabled: async (id: string, enabled: boolean): Promise<PluginSummary[]> => {
        catalog = catalog.map((plugin) => (plugin.id === id ? { ...plugin, enabled } : plugin));
        return summary();
      },
      onChanged: (listener: () => void) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      },
    },
  },
});
Object.assign(window, {
  pluginFixture: {
    reset(mode: 'original' | 'grouped' | 'empty' | 'error' = 'grouped') {
      failure = mode === 'error';
      catalog = structuredClone(mode === 'original' ? [original] : mode === 'empty' ? [] : grouped);
      for (const listener of listeners) listener();
    },
    enabled: (id: string) => catalog.find((plugin) => plugin.id === id)?.enabled,
  },
});
await initializeI18n(['zh-CN']);
await desktopI18n.changeLanguage('zh-CN');
createRoot(document.getElementById('root')!).render(
  <main className="settings-ui-font-size min-h-screen bg-background p-8 text-foreground">
    <div className="mx-auto max-w-5xl">
      <PluginsSettings />
    </div>
  </main>,
);
