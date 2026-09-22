import type { DesktopLocale } from '@hearth/contracts';

interface TerminalLinkMessages {
  readonly allowTitle: string;
  readonly allowMessage: string;
  readonly accessDuration: string;
  readonly allowAndOpen: string;
  readonly applicationRisk: string;
  readonly applicationLabel: string;
  readonly executableTitle: string;
  readonly executableRisk: string;
  readonly targetLabel: string;
  readonly directoryGrant: (path: string) => string;
  readonly openApplicationTitle: (name: string) => string;
  readonly openOnce: string;
  readonly allowAndOpenOnce: string;
  readonly cancel: string;
}

const TERMINAL_LINK_MESSAGES: Record<DesktopLocale, TerminalLinkMessages> = {
  en: {
    allowTitle: 'Allow Terminal file access?',
    allowMessage: 'Allow this Terminal to open files in this folder?',
    accessDuration: 'Access lasts until this Terminal closes.',
    allowAndOpen: 'Allow and Open',
    applicationRisk: 'This application may run code.',
    applicationLabel: 'Application',
    executableTitle: 'Open executable target?',
    executableRisk: 'This target may run code.',
    targetLabel: 'Target',
    directoryGrant: (path) =>
      `This Terminal will be allowed to open files under ${path} until it closes.`,
    openApplicationTitle: (name) => `Open “${name}”?`,
    openOnce: 'Open Once',
    allowAndOpenOnce: 'Allow and Open Once',
    cancel: 'Cancel',
  },
  'zh-CN': {
    allowTitle: '允许终端访问文件？',
    allowMessage: '允许此终端打开该文件夹中的文件吗？',
    accessDuration: '访问权限将在此终端关闭时失效。',
    allowAndOpen: '允许并打开',
    applicationRisk: '此应用可能会运行代码。',
    applicationLabel: '应用',
    executableTitle: '打开可执行目标？',
    executableRisk: '此目标可能会运行代码。',
    targetLabel: '目标',
    directoryGrant: (path) => `此终端在关闭前可打开 ${path} 目录下的文件。`,
    openApplicationTitle: (name) => `打开“${name}”？`,
    openOnce: '仅打开一次',
    allowAndOpenOnce: '允许并仅打开一次',
    cancel: '取消',
  },
  'zh-TW': {
    allowTitle: '允許終端存取檔案？',
    allowMessage: '允許此終端開啟該資料夾中的檔案嗎？',
    accessDuration: '存取權限將在此終端關閉時失效。',
    allowAndOpen: '允許並開啟',
    applicationRisk: '此應用程式可能會執行程式碼。',
    applicationLabel: '應用程式',
    executableTitle: '開啟可執行目標？',
    executableRisk: '此目標可能會執行程式碼。',
    targetLabel: '目標',
    directoryGrant: (path) => `此終端在關閉前可開啟 ${path} 資料夾下的檔案。`,
    openApplicationTitle: (name) => `開啟「${name}」？`,
    openOnce: '僅開啟一次',
    allowAndOpenOnce: '允許並僅開啟一次',
    cancel: '取消',
  },
  'zh-HK': {
    allowTitle: '允許終端存取檔案？',
    allowMessage: '允許此終端開啟該資料夾中的檔案嗎？',
    accessDuration: '存取權限會在此終端關閉時失效。',
    allowAndOpen: '允許並開啟',
    applicationRisk: '此應用程式可能會執行程式碼。',
    applicationLabel: '應用程式',
    executableTitle: '開啟可執行目標？',
    executableRisk: '此目標可能會執行程式碼。',
    targetLabel: '目標',
    directoryGrant: (path) => `此終端在關閉前可開啟 ${path} 資料夾內的檔案。`,
    openApplicationTitle: (name) => `開啟「${name}」？`,
    openOnce: '只開啟一次',
    allowAndOpenOnce: '允許並只開啟一次',
    cancel: '取消',
  },
  ja: {
    allowTitle: 'ターミナルにファイルアクセスを許可しますか？',
    allowMessage: 'このターミナルがこのフォルダ内のファイルを開くことを許可しますか？',
    accessDuration: 'アクセス権は、このターミナルを閉じるまで有効です。',
    allowAndOpen: '許可して開く',
    applicationRisk: 'このアプリケーションはコードを実行する可能性があります。',
    applicationLabel: 'アプリケーション',
    executableTitle: '実行可能な項目を開きますか？',
    executableRisk: 'この項目はコードを実行する可能性があります。',
    targetLabel: '対象',
    directoryGrant: (path) =>
      `このターミナルを閉じるまで、${path} 内のファイルを開くことが許可されます。`,
    openApplicationTitle: (name) => `「${name}」を開きますか？`,
    openOnce: '今回のみ開く',
    allowAndOpenOnce: '許可して今回のみ開く',
    cancel: 'キャンセル',
  },
};

/** Returns the complete native Terminal authorization catalog for one supported locale. */
export function terminalLinkMessages(locale: DesktopLocale): TerminalLinkMessages {
  return TERMINAL_LINK_MESSAGES[locale];
}

/** Selects the first supported native locale and falls back to English. */
export function resolveTerminalLinkLocale(languages: readonly string[]): DesktopLocale {
  for (const language of languages) {
    let locale: Intl.Locale;
    try {
      locale = new Intl.Locale(language.trim().replaceAll('_', '-'));
    } catch {
      continue;
    }
    if (locale.language === 'en') return 'en';
    if (locale.language === 'ja') return 'ja';
    if (locale.language !== 'zh') continue;
    const region = locale.region?.toUpperCase();
    if (region === 'HK' || region === 'MO') return 'zh-HK';
    if (region === 'TW' || locale.script === 'Hant') return 'zh-TW';
    return 'zh-CN';
  }
  return 'en';
}
