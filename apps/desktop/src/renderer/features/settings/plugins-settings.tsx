import { GitHubConnection } from '../github/github-connection';
import { useGitHubState } from '../github/github-state';
import { pluginInvocation } from '@hearth/core';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { PluginCategorySchema, type PluginDetail, type PluginSummary } from '@hearth/contracts';
import { PuzzleIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { Switch } from '@hearth/ui/components/switch';
import { Skeleton } from '@hearth/ui/components/skeleton';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@hearth/ui/components/dialog';
import { toast } from '@hearth/ui/components/toast';
import { userErrorMessage } from '../../user-error-message';
import { ChatMarkdown } from '../chat/chat-markdown';
import { SettingsPageHeader, SettingsSearchInput } from './settings-section';

function PluginIcon({ plugin }: { plugin: PluginSummary }) {
  if (plugin.icon)
    return (
      <img
        src={plugin.icon}
        alt=""
        className="size-12 shrink-0 rounded-xl object-cover"
        draggable={false}
      />
    );
  return (
    <span className="flex size-12 shrink-0 items-center justify-center overflow-hidden rounded-xl bg-muted ring-1 ring-edge">
      <HugeiconsIcon
        icon={PuzzleIcon}
        className="size-6 text-muted-foreground"
        aria-hidden="true"
      />
    </span>
  );
}

/** Bundled plugins update with Hearth; their component state follows the plugin switch. */
export function PluginsSettings() {
  const { t } = useTranslation();
  const githubEnabled = useGitHubState((state) => state.connection?.enabled);
  const [plugins, setPlugins] = useState<PluginSummary[]>();
  const [githubDetail, setGithubDetail] = useState(false);
  const [detail, setDetail] = useState<PluginDetail>();
  const [pending, setPending] = useState<string>();
  const [error, setError] = useState<string>();
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<'all' | 'enabled'>('all');
  useEffect(() => {
    let active = true;
    const refresh = () =>
      void window.hearth.plugins
        .list()
        .then((value) => {
          if (active) {
            setPlugins(value);
            setError(undefined);
          }
        })
        .catch((cause) => {
          if (active) setError(userErrorMessage(cause, 'userErrors.settings'));
        });
    refresh();
    const off = window.hearth.plugins.onChanged(refresh);
    return () => {
      active = false;
      off();
    };
  }, []);
  const toggle = async (plugin: PluginSummary, enabled: boolean) => {
    setPending(plugin.id);
    try {
      setPlugins(await window.hearth.plugins.setEnabled(plugin.id, enabled));
    } catch (cause) {
      toast.error(userErrorMessage(cause, 'userErrors.settings'));
    } finally {
      setPending(undefined);
    }
  };
  const description = (plugin: PluginSummary) =>
    plugin.components.some((component) => component.quickAction === 'simplify')
      ? t('chatComposer.simplifyDescription')
      : plugin.description;
  const search = query.trim().toLocaleLowerCase();
  const showGitHub =
    (filter === 'all' || githubEnabled) &&
    (!search ||
      [
        'github',
        t('github.description'),
        t('github.pluginSummary'),
        t('settings.plugins.categories.development'),
      ]
        .join(' ')
        .toLocaleLowerCase()
        .includes(search));
  const groups = PluginCategorySchema.options
    .map((category) => ({
      category,
      github: category === 'development' && (showGitHub || githubDetail),
      plugins: (plugins ?? []).filter(
        (plugin) =>
          (plugin.category ?? 'other') === category &&
          (filter === 'all' || plugin.enabled) &&
          (!search ||
            [
              plugin.displayName,
              plugin.name,
              description(plugin),
              t(`settings.plugins.categories.${category}`),
            ]
              .filter(Boolean)
              .join(' ')
              .toLocaleLowerCase()
              .includes(search)),
      ),
    }))
    .filter((group) => group.plugins.length > 0 || group.github);
  return (
    <div className="@container flex flex-col gap-8">
      {!githubDetail ? (
        <SettingsPageHeader
          title={t('settings.sections.plugins')}
          description={t('settings.plugins.description')}
          actions={
            <div className="w-64 max-w-full">
              <SettingsSearchInput
                aria-label={t('settings.plugins.search')}
                placeholder={t('settings.plugins.search')}
                value={query}
                onChange={(event) => setQuery(event.target.value)}
              />
            </div>
          }
        />
      ) : null}
      <div id="plugins-overview" tabIndex={-1} className="scroll-mt-24 outline-none">
        <div
          role="group"
          aria-label={t('settings.plugins.filter')}
          className={githubDetail ? 'hidden' : 'mb-8 flex gap-2'}
        >
          {(['all', 'enabled'] as const).map((value) => (
            <Button
              key={value}
              variant={filter === value ? 'secondary' : 'ghost'}
              className="rounded-full px-4"
              aria-pressed={filter === value}
              onClick={() => setFilter(value)}
            >
              {t(`settings.plugins.${value}`)}
            </Button>
          ))}
        </div>
        {error ? (
          <p role="alert" className="py-6 text-destructive">
            {error}
          </p>
        ) : !plugins ? (
          <div className="grid grid-cols-1 gap-x-10 gap-y-6 @2xl:grid-cols-2" aria-busy="true">
            {[0, 1].map((key) => (
              <div key={key} className="flex items-center gap-3.5 py-3">
                <Skeleton className="size-12 shrink-0 rounded-xl" />
                <div className="flex-1 space-y-2">
                  <Skeleton className="h-4 w-32" />
                  <Skeleton className="h-4 w-3/4" />
                </div>
              </div>
            ))}
          </div>
        ) : groups.length === 0 ? (
          <p role="status" className="py-12 text-center text-muted-foreground">
            {t('settings.plugins.noResults')}
          </p>
        ) : (
          <div className={githubDetail ? '' : 'space-y-10'}>
            {groups.map((group) => (
              <section
                hidden={githubDetail && !group.github}
                key={group.category}
                aria-labelledby={`plugins-${group.category}-title`}
              >
                <h2
                  id={`plugins-${group.category}-title`}
                  className={githubDetail ? 'hidden' : 'mb-4 flex items-center gap-2 font-medium'}
                >
                  {t(`settings.plugins.categories.${group.category}`)}
                  <span className="font-normal text-muted-foreground tabular-nums">
                    {group.plugins.length + (group.github ? 1 : 0)}
                  </span>
                </h2>
                <ul
                  className={
                    githubDetail
                      ? 'grid grid-cols-1'
                      : 'grid grid-cols-1 gap-x-10 gap-y-2 @2xl:grid-cols-2'
                  }
                >
                  {group.github ? (
                    <li key="native-github" className="min-w-0">
                      <GitHubConnection details={githubDetail} onDetailsChange={setGithubDetail} />
                    </li>
                  ) : null}
                  {group.plugins.map((plugin) => (
                    <li
                      key={plugin.id}
                      id={`plugin-${plugin.id}`}
                      tabIndex={-1}
                      className={
                        githubDetail
                          ? 'hidden'
                          : '-mx-3 flex min-w-0 scroll-mt-24 items-center gap-3 rounded-lg px-3 py-3 outline-none hover:bg-state-hover focus-visible:bg-state-hover'
                      }
                    >
                      <button
                        type="button"
                        className="flex min-w-0 flex-1 items-center gap-3.5 rounded-lg text-left outline-none focus-visible:bg-state-hover"
                        aria-label={t('settings.plugins.detailsFor', {
                          name: plugin.displayName ?? plugin.name,
                        })}
                        onClick={() =>
                          void window.hearth.plugins
                            .read(plugin.id)
                            .then(setDetail)
                            .catch((cause) =>
                              toast.error(userErrorMessage(cause, 'userErrors.settings')),
                            )
                        }
                      >
                        <PluginIcon plugin={plugin} />
                        <span className="min-w-0 flex-1">
                          <span
                            id={`plugin-${plugin.id}-label`}
                            className="block truncate font-medium text-foreground"
                          >
                            {plugin.displayName ?? plugin.name}
                          </span>
                          <span className="mt-1 block text-muted-foreground">
                            {description(plugin)}
                          </span>
                        </span>
                      </button>
                      <Switch
                        aria-labelledby={`plugin-${plugin.id}-label`}
                        checked={plugin.enabled}
                        disabled={pending === plugin.id}
                        onCheckedChange={(enabled) => void toggle(plugin, enabled)}
                      />
                    </li>
                  ))}
                </ul>
              </section>
            ))}
          </div>
        )}
      </div>
      <Dialog
        open={Boolean(detail)}
        onOpenChange={(open) => {
          if (!open) setDetail(undefined);
        }}
      >
        <DialogContent
          className="settings-ui-font-size flex max-h-[85svh] flex-col sm:max-w-3xl"
          closeLabel={t('common.close')}
        >
          <DialogHeader>
            {detail ? <PluginIcon plugin={detail} /> : null}
            <DialogTitle>{detail?.displayName ?? detail?.name}</DialogTitle>
            <DialogDescription>
              {detail
                ? [detail.version, detail.license, t('settings.plugins.bundled')]
                    .filter(Boolean)
                    .join(' · ')
                : ''}
            </DialogDescription>
          </DialogHeader>
          {detail ? (
            <div className="app-scrollbar flex min-h-0 flex-col gap-6 overflow-y-auto">
              <p>
                {detail.components
                  .map(
                    (component) => `Skill /${pluginInvocation(detail.name, component.invocation)}`,
                  )
                  .join(', ')}
              </p>
              <ChatMarkdown
                streaming={false}
                onOpenFile={() => undefined}
                content={detail.markdown
                  .replace(/^---\s*\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/, '')
                  .trim()}
              />
              {detail.upstream ? (
                <ChatMarkdown
                  streaming={false}
                  onOpenFile={() => undefined}
                  content={detail.upstream}
                />
              ) : null}
              {detail.licenseText ? (
                <details>
                  <summary className="cursor-pointer">{detail.license ?? 'LICENSE'}</summary>
                  <pre className="mt-3 whitespace-pre-wrap font-sans text-[length:var(--ui-font-size)]">
                    {detail.licenseText}
                  </pre>
                </details>
              ) : null}
            </div>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}
