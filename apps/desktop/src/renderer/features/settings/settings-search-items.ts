import {
  type AvailableExternalApplication,
  type DiscoveredProviderSkill,
  type ProviderKind,
  type ProviderSettingsEntry,
} from '@hearth/contracts';
import { COLOR_THEMES } from '@hearth/ui/lib/color-themes';
import type { TFunction } from 'i18next';

import { type SettingsSection } from '../../store/app-store';
import { NOTIFICATION_SOUND_OPTIONS } from '../notification-sound';
import { getProviderStatusPresentation } from './provider-presentation';
import { DIFF_LAYOUTS, LANGUAGES, THEMES } from './settings-options';
import { type SettingsSearchItem } from './settings-search';

/** Builds the localized, cross-section index used by Settings search. */
export function buildSettingsSearchItems(
  t: TFunction,
  entries: readonly ProviderSettingsEntry[],
  externalApplications: readonly AvailableExternalApplication[],
  skills: readonly DiscoveredProviderSkill[],
  platform?: string,
): SettingsSearchItem[] {
  const sectionLabel = (section: SettingsSection) => t(`settings.sections.${section}`);
  const items: SettingsSearchItem[] = [
    {
      id: 'plugins-github',
      section: 'plugins',
      sectionLabel: sectionLabel('plugins'),
      label: 'GitHub',
      description: t('github.description'),
      keywords: ['github', 'issue', 'pr', 'fork', '任务', '授权'],
    },
    {
      id: 'general-app-updates',
      section: 'general',
      sectionLabel: sectionLabel('general'),
      label: t('appUpdates.title'),
      keywords: ['update', 'version', 'download', '更新', '版本', '下载'],
    },
    ...(platform === 'linux' ? ['prevent-sleep', 'lid-awake'] : ['prevent-sleep']).map((kind) => ({
      id: `general-${kind}`,
      section: 'general' as const,
      sectionLabel: sectionLabel('general'),
      label: t(kind === 'prevent-sleep' ? 'settings.power.title' : 'settings.power.lidTitle'),
      description: t('settings.power.description'),
      keywords: ['sleep', 'awake', 'power', 'lid', '休眠', '唤醒', '合盖', '熄屏'],
    })),
    {
      id: 'plugins-overview',
      section: 'plugins',
      sectionLabel: sectionLabel('plugins'),
      label: t('settings.sections.plugins'),
      description: t('settings.plugins.description'),
      keywords: ['plugin', 'simplify', 'code-simplifier'],
    },
    {
      id: 'mcp-overview',
      section: 'mcp',
      sectionLabel: sectionLabel('mcp'),
      label: 'MCP',
      description: t('settings.mcp.description'),
      keywords: [
        'mcp',
        'model context protocol',
        'stdio',
        'http',
        'Codex',
        'Claude',
        'OpenCode',
        'Pi',
      ],
    },
    {
      id: 'archived-chats',
      section: 'archived-chats',
      sectionLabel: sectionLabel('archived-chats'),
      label: t('settings.archive.title'),
      keywords: ['archive', t('settings.archive.restore')],
    },
    {
      id: 'skills-overview',
      section: 'skills',
      sectionLabel: sectionLabel('skills'),
      label: t('settings.skills.title'),
      description: t('settings.skills.description'),
      keywords: ['skills', 'agent skills'],
    },
    {
      id: 'general-language',
      section: 'general',
      sectionLabel: sectionLabel('general'),
      label: t('settings.language.title'),
      description: t('settings.language.description'),
      keywords: LANGUAGES.map((language) => language.label),
    },
    {
      id: 'general-auto-save',
      section: 'general',
      sectionLabel: sectionLabel('general'),
      label: t('settings.autoSave.title'),
      description: t('settings.autoSave.description'),
      keywords: [
        'auto save',
        'autosave',
        'editor',
        'diff',
        t('settings.autoSave.after-delay'),
        t('settings.autoSave.on-focus-change'),
        t('settings.autoSave.on-window-change'),
      ],
    },
    {
      id: 'general-auto-save-delay',
      section: 'general',
      sectionLabel: sectionLabel('general'),
      label: t('settings.autoSave.delayTitle'),
      description: t('settings.autoSave.delayDescription'),
      keywords: ['delay', 'milliseconds', 'ms'],
    },
    {
      id: 'notifications-system-permission',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('notifications.systemPermission'),
      description: t('notifications.systemPermissionDescription'),
      keywords: ['notification', 'system', 'permission'],
    },
    {
      id: 'notifications-timing',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('settings.notifications.timing'),
      description: t('settings.notifications.timingDescription'),
      keywords: ['notification', 'focus', t('settings.notifications.when-unfocused')],
    },
    {
      id: 'notifications-sound',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('settings.notifications.sound'),
      description: t('settings.notifications.soundDescription'),
      keywords: [
        'notification',
        'sound',
        'audio',
        'volume',
        t('settings.notifications.soundVolume'),
        ...NOTIFICATION_SOUND_OPTIONS.map(({ title }) => title),
      ],
    },
    {
      id: 'notifications-permission',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('settings.notifications.permission'),
      description: t('settings.notifications.permissionDescription'),
      keywords: ['agent', 'permission'],
    },
    {
      id: 'notifications-question',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('settings.notifications.question'),
      description: t('settings.notifications.questionDescription'),
      keywords: ['agent', 'question', 'input'],
    },
    {
      id: 'general-default-open-application',
      section: 'general',
      sectionLabel: sectionLabel('general'),
      label: t('settings.defaultOpenApplication.title'),
      description: t('settings.defaultOpenApplication.description'),
      keywords: externalApplications.map(({ label }) => label),
    },
    {
      id: 'appearance-theme',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.theme.title'),
      description: t('settings.theme.description'),
      keywords: THEMES.map((theme) => t(`settings.theme.${theme}`)),
    },
    ...(['theme', 'accent', 'background', 'foreground'] as const).map((field) => ({
      id: field === 'theme' ? 'appearance-color-theme' : `appearance-color-${field}`,
      section: 'appearance' as const,
      sectionLabel: sectionLabel('appearance'),
      label: t(`settings.colors.${field}`),
      description:
        field === 'accent'
          ? t('settings.colors.editing', { mode: t('settings.theme.light') })
          : t(`settings.colors.${field}Description`),
      keywords: field === 'theme' ? COLOR_THEMES.map((theme) => theme.name) : ['HEX'],
    })),
    {
      id: 'appearance-ui-font',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.uiFont.title'),
      description: t('settings.uiFont.description'),
      keywords: ['font', 'family', 'ui', 'system'],
    },
    {
      id: 'appearance-ui-font-size',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.uiFontSize.title'),
      description: t('settings.uiFontSize.description'),
      keywords: ['font', 'size', 'px'],
    },
    {
      id: 'appearance-pointer-cursor',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.pointerCursor.title'),
      description: t('settings.pointerCursor.description'),
      keywords: ['pointer', 'cursor'],
    },
    {
      id: 'appearance-code-font',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.codeFont.title'),
      description: t('settings.codeFont.description'),
      keywords: ['font', 'family', 'code', 'editor', 'terminal', 'system'],
    },
    {
      id: 'appearance-code-font-size',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.codeFontSize.title'),
      description: t('settings.codeFontSize.description'),
      keywords: ['font', 'size', 'code', 'editor', 'terminal', 'px'],
    },
    {
      id: 'ssh-targets',
      section: 'ssh',
      sectionLabel: sectionLabel('ssh'),
      label: t('ssh.targets'),
      description: t('ssh.description'),
      keywords: ['ssh', 'remote', 'host', 'worktree', '远程', '主机'],
    },
    {
      id: 'git-source-control-default-layout',
      section: 'git-source-control',
      sectionLabel: sectionLabel('git-source-control'),
      label: t('settings.gitSourceControl.defaultDiffLayoutTitle'),
      description: t('settings.gitSourceControl.defaultDiffLayoutDescription'),
      keywords: [
        'git',
        'source control',
        'diff',
        t('settings.groups.workflow'),
        ...DIFF_LAYOUTS.map((layout) => t(`settings.gitSourceControl.${layout}`)),
      ],
    },
    {
      id: 'git-source-control-commit-message-model',
      section: 'git-source-control',
      sectionLabel: sectionLabel('git-source-control'),
      label: t('settings.gitSourceControl.commitMessageModel'),
      description: t('settings.gitSourceControl.commitMessageModelDescription'),
      keywords: ['agent', 'provider', 'model', 'commit', 'generation'],
    },
    {
      id: 'git-source-control-commit-message-prompt',
      section: 'git-source-control',
      sectionLabel: sectionLabel('git-source-control'),
      label: t('settings.gitSourceControl.commitMessagePrompt'),
      description: t('settings.gitSourceControl.commitMessagePromptDescription'),
      keywords: ['prompt', 'instructions', 'commit', 'generation'],
    },
    {
      id: 'provider-default-chat-model',
      section: 'providers',
      sectionLabel: sectionLabel('providers'),
      label: t('settings.providers.defaultChatModel'),
      description: t('settings.providers.defaultChatModelDescription'),
      keywords: ['agent', 'provider', 'model', 'effort', 'chat'],
    },
    {
      id: 'provider-chat-title-model',
      section: 'providers',
      sectionLabel: sectionLabel('providers'),
      label: t('settings.providers.chatTitleModel'),
      description: t('settings.providers.chatTitleModelDescription'),
      keywords: ['agent', 'provider', 'model', 'chat', 'title', 'automatic'],
    },
    {
      id: 'provider-agent-status-hooks',
      section: 'providers',
      sectionLabel: sectionLabel('providers'),
      label: t('settings.agentStatusHooks.title'),
      description: t('settings.agentStatusHooks.description'),
      keywords: [
        'agent',
        'hooks',
        'status',
        'working',
        'waiting',
        'done',
        'remove',
        'restore',
        'config',
      ],
    },
    {
      id: 'provider-accounts',
      section: 'providers',
      sectionLabel: sectionLabel('providers'),
      label: t('settings.providerAccounts.title'),
      description: t('settings.providerAccounts.description'),
      keywords: ['agent', 'provider', 'account', 'login', 'switch', 'codex', 'claude'],
    },
    {
      id: 'provider-update-checks',
      section: 'providers',
      sectionLabel: sectionLabel('providers'),
      label: t('settings.providers.updateChecks'),
      description: t('settings.providers.updateChecksDescription'),
      keywords: ['update', 'version', 'provider'],
    },
  ];
  for (const skill of skills) {
    items.push({
      id: `skill-${skill.id}`,
      section: 'skills',
      sectionLabel: sectionLabel('skills'),
      label: skill.name,
      description: skill.description,
      keywords: [
        skill.scope,
        skill.sourceName ?? '',
        ...skill.providers.map(({ displayName }) => displayName),
      ],
    });
  }

  for (const entry of entries) {
    const idPrefix = `provider-${entry.config.instanceId}`;
    const shared = {
      section: 'providers' as const,
      sectionLabel: `${sectionLabel('providers')} · ${entry.config.displayName}`,
      keywords: [entry.config.displayName, entry.config.kind],
    };
    items.push(
      {
        ...shared,
        id: `${idPrefix}-status`,
        label: t('settings.providers.availability'),
        description: t(getProviderStatusPresentation(entry).labelKey),
      },
      {
        ...shared,
        id: `${idPrefix}-binary`,
        label: t('settings.providers.binaryPath'),
        description: t('settings.providers.binaryPathDescription'),
      },
      {
        ...shared,
        id: `${idPrefix}-models`,
        label: t('settings.providers.models'),
        keywords: ['model'],
      },
    );

    for (const optionalField of providerSearchFields(entry.config.kind)) {
      items.push({
        ...shared,
        id: `${idPrefix}-${optionalField}`,
        label: t(`settings.providers.${optionalField}`),
        description:
          optionalField === 'serverUrl' ? t('settings.providers.serverUrlDescription') : undefined,
      });
    }
  }

  return items;
}

type ProviderSearchField =
  | 'terminalLaunchArgs'
  | 'homePath'
  | 'shadowHomePath'
  | 'launchArgs'
  | 'serverUrl'
  | 'agentDir'
  | 'environment';

function providerSearchFields(kind: ProviderKind): ProviderSearchField[] {
  if (kind === 'codex') return ['terminalLaunchArgs', 'homePath', 'shadowHomePath', 'environment'];
  if (kind === 'claude') return ['terminalLaunchArgs', 'homePath', 'launchArgs', 'environment'];
  if (kind === 'opencode') return ['terminalLaunchArgs', 'serverUrl', 'environment'];
  return ['terminalLaunchArgs', 'agentDir', 'environment'];
}
