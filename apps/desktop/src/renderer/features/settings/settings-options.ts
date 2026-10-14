import { type LanguagePreference } from '../../store/app-store';
import type { Theme } from '../../theme/theme-state';
import type { DiffLayoutPreference } from '../files/git-diff-preferences';

export const LANGUAGES: ReadonlyArray<{ value: LanguagePreference; label: string }> = [
  { value: 'system', label: 'System' },
  { value: 'en', label: 'English' },
  { value: 'ja', label: '日本語' },
  { value: 'zh-CN', label: '简体中文' },
  { value: 'zh-TW', label: '繁體中文（台灣）' },
  { value: 'zh-HK', label: '繁體中文（香港）' },
];

export const THEMES: readonly Theme[] = ['system', 'light', 'dark'];

export const DIFF_LAYOUTS: readonly DiffLayoutPreference[] = ['side-by-side', 'inline'];
