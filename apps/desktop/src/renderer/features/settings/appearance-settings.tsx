import { Input } from '@hearth/ui/components/input';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { Switch } from '@hearth/ui/components/switch';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { DEFAULT_CODE_FONT_FAMILY, DEFAULT_UI_FONT_FAMILY } from '../../theme/typography-state';
import { ColorThemeSettings } from './color-theme-settings';
import { FontFamilyInput } from './font-family-input';
import { SettingsRow, SettingsSectionPanel } from './settings-section';

import { useAppStore } from '../../store/app-store';
import type { Theme } from '../../theme/theme-state';
import {
  MAX_CODE_FONT_SIZE,
  MAX_UI_FONT_SIZE,
  MIN_CODE_FONT_SIZE,
  MIN_UI_FONT_SIZE,
  clampFontSize,
} from '../../theme/typography-state';
import { THEMES } from './settings-options';

/** Applies the selected appearance immediately through the shared preference store. */
export function AppearanceSettings() {
  const { t } = useTranslation();
  const {
    theme,
    pointerCursorEnabled,
    uiFontFamilies,
    codeFontFamilies,
    setUiFontFamilies,
    setCodeFontFamilies,
    uiFontSize,
    codeFontSize,
    setTheme,
    setPointerCursorEnabled,
    setUiFontSize,
    setCodeFontSize,
  } = useAppStore(
    useShallow((state) => ({
      theme: state.theme,
      pointerCursorEnabled: state.pointerCursorEnabled,
      uiFontFamilies: state.uiFontFamilies,
      codeFontFamilies: state.codeFontFamilies,
      setUiFontFamilies: state.setUiFontFamilies,
      setCodeFontFamilies: state.setCodeFontFamilies,
      uiFontSize: state.uiFontSize,
      codeFontSize: state.codeFontSize,
      setTheme: state.setTheme,
      setPointerCursorEnabled: state.setPointerCursorEnabled,
      setUiFontSize: state.setUiFontSize,
      setCodeFontSize: state.setCodeFontSize,
    })),
  );

  return (
    <>
      <SettingsSectionPanel title={t('settings.appearanceGroups.theme')}>
        <SettingsRow
          id="appearance-theme"
          label={t('settings.theme.title')}
          description={t('settings.theme.description')}
        >
          <Select
            className="w-full sm:w-40"
            value={theme}
            onValueChange={(value) => setTheme(value as Theme)}
          >
            <SelectTrigger className="w-full" aria-label={t('settings.theme.title')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent className="w-full settings-ui-font-size">
              <SelectGroup>
                {THEMES.map((value) => (
                  <SelectItem key={value} value={value}>
                    {t(`settings.theme.${value}`)}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </SettingsRow>
        <ColorThemeSettings />
      </SettingsSectionPanel>
      <SettingsSectionPanel title={t('settings.appearanceGroups.fonts')}>
        <SettingsRow
          id="appearance-ui-font"
          label={t('settings.uiFont.title')}
          description={t('settings.uiFont.description')}
        >
          <FontFamilyInput
            families={uiFontFamilies}
            defaultFontFamily={DEFAULT_UI_FONT_FAMILY}
            label={t('settings.uiFont.title')}
            onChange={setUiFontFamilies}
          />
        </SettingsRow>
        <SettingsRow
          id="appearance-ui-font-size"
          label={t('settings.uiFontSize.title')}
          description={t('settings.uiFontSize.description')}
        >
          <FontSizeInput
            value={uiFontSize}
            minimum={MIN_UI_FONT_SIZE}
            maximum={MAX_UI_FONT_SIZE}
            label={t('settings.uiFontSize.title')}
            onChange={setUiFontSize}
          />
        </SettingsRow>
        <SettingsRow
          id="appearance-code-font"
          label={t('settings.codeFont.title')}
          description={t('settings.codeFont.description')}
        >
          <FontFamilyInput
            families={codeFontFamilies}
            defaultFontFamily={DEFAULT_CODE_FONT_FAMILY}
            label={t('settings.codeFont.title')}
            onChange={setCodeFontFamilies}
          />
        </SettingsRow>
        <SettingsRow
          id="appearance-code-font-size"
          label={t('settings.codeFontSize.title')}
          description={t('settings.codeFontSize.description')}
        >
          <FontSizeInput
            value={codeFontSize}
            minimum={MIN_CODE_FONT_SIZE}
            maximum={MAX_CODE_FONT_SIZE}
            label={t('settings.codeFontSize.title')}
            onChange={setCodeFontSize}
          />
        </SettingsRow>
      </SettingsSectionPanel>
      <SettingsSectionPanel title={t('settings.appearanceGroups.other')}>
        <SettingsRow
          id="appearance-pointer-cursor"
          label={t('settings.pointerCursor.title')}
          description={t('settings.pointerCursor.description')}
        >
          <Switch
            checked={pointerCursorEnabled}
            onCheckedChange={setPointerCursorEnabled}
            aria-label={t('settings.pointerCursor.title')}
          />
        </SettingsRow>
      </SettingsSectionPanel>
    </>
  );
}

interface FontSizeInputProps {
  value: number;
  minimum: number;
  maximum: number;
  label: string;
  onChange(value: number): void;
}

/** Edits one live integer preference while allowing a temporary empty draft. */
function FontSizeInput({ value, minimum, maximum, label, onChange }: FontSizeInputProps) {
  const [draft, setDraft] = useState(String(value));

  useEffect(() => setDraft(String(value)), [value]);

  /** Commits the draft or restores the active preference when it is not numeric. */
  const commit = () => {
    if (draft.trim() === '') {
      setDraft(String(value));
      return;
    }
    const parsed = Number(draft);
    if (!Number.isFinite(parsed)) {
      setDraft(String(value));
      return;
    }
    const next = clampFontSize(parsed, minimum, maximum);
    setDraft(String(next));
    onChange(next);
  };

  return (
    <div className="flex items-center gap-3">
      <Input
        className="w-24 text-left tabular-nums"
        type="number"
        min={minimum}
        max={maximum}
        step={1}
        inputMode="numeric"
        aria-label={label}
        value={draft}
        onBlur={commit}
        onChange={(event) => {
          const nextDraft = event.target.value;
          setDraft(nextDraft);
          const parsed = Number(nextDraft);
          if (
            nextDraft !== '' &&
            Number.isInteger(parsed) &&
            parsed >= minimum &&
            parsed <= maximum
          )
            onChange(parsed);
        }}
        onKeyDown={(event) => {
          if (event.key === 'Enter') {
            event.preventDefault();
            commit();
            event.currentTarget.blur();
          } else if (event.key === 'Escape') {
            event.preventDefault();
            setDraft(String(value));
          }
        }}
      />
      <span className="w-5 text-muted-foreground">px</span>
    </div>
  );
}
