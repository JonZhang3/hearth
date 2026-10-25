import { AppUpdateSettings } from '../app-updates/app-update-settings';
import { PowerSettings } from './power-settings';
import { type ExternalApplicationId } from '@hearth/contracts';
import { Input } from '@hearth/ui/components/input';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { useEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { SettingsRow, SettingsSectionPanel } from './settings-section';

import { useAppStore, type LanguagePreference } from '../../store/app-store';
import { ExternalApplicationIcon } from '../external-applications/external-application-icon';
import { resolveDefaultExternalApplication } from '../external-applications/external-application-preference';
import {
  MAX_AUTO_SAVE_DELAY_MS,
  MIN_AUTO_SAVE_DELAY_MS,
  type AutoSaveMode,
} from '../files/auto-save-preferences';
import { LANGUAGES } from './settings-options';

/** Configures general application preferences. */
export function GeneralSettings() {
  const { t } = useTranslation();
  const {
    languagePreference,
    availableExternalApplications,
    externalApplicationsLoading,
    externalApplicationsError,
    defaultExternalApplicationId,
    autoSaveMode,
    autoSaveDelayMs,
    setLanguagePreference,
    loadExternalApplications,
    setDefaultExternalApplication,
    setAutoSaveMode,
    setAutoSaveDelayMs,
  } = useAppStore(
    useShallow((state) => ({
      languagePreference: state.languagePreference,
      availableExternalApplications: state.availableExternalApplications,
      externalApplicationsLoading: state.externalApplicationsLoading,
      externalApplicationsError: state.externalApplicationsError,
      defaultExternalApplicationId: state.defaultExternalApplicationId,
      autoSaveMode: state.autoSaveMode,
      autoSaveDelayMs: state.autoSaveDelayMs,
      setLanguagePreference: state.setLanguagePreference,
      loadExternalApplications: state.loadExternalApplications,
      setDefaultExternalApplication: state.setDefaultExternalApplication,
      setAutoSaveMode: state.setAutoSaveMode,
      setAutoSaveDelayMs: state.setAutoSaveDelayMs,
    })),
  );
  const effectiveExternalApplicationId = resolveDefaultExternalApplication(
    defaultExternalApplicationId,
    availableExternalApplications,
  );

  useEffect(() => {
    void loadExternalApplications();
  }, [loadExternalApplications]);

  return (
    <>
      <SettingsSectionPanel>
        <SettingsRow
          id="general-language"
          label={t('settings.language.title')}
          description={t('settings.language.description')}
        >
          <Select
            className="w-full sm:w-48"
            value={languagePreference}
            onValueChange={(value) => void setLanguagePreference(value as LanguagePreference)}
          >
            <SelectTrigger className="w-full" aria-label={t('settings.language.label')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent className="w-full settings-ui-font-size">
              <SelectGroup>
                {LANGUAGES.map((language) => (
                  <SelectItem key={language.value} value={language.value}>
                    {language.value === 'system' ? t('settings.theme.system') : language.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </SettingsRow>
        <SettingsRow
          id="general-auto-save"
          label={t('settings.autoSave.title')}
          description={t('settings.autoSave.description')}
        >
          <Select
            className="w-full sm:w-52"
            value={autoSaveMode}
            onValueChange={(value) => setAutoSaveMode(value as AutoSaveMode)}
          >
            <SelectTrigger className="w-full" aria-label={t('settings.autoSave.title')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent className="w-full settings-ui-font-size">
              <SelectGroup>
                {(['off', 'after-delay', 'on-focus-change', 'on-window-change'] as const).map(
                  (mode) => (
                    <SelectItem key={mode} value={mode}>
                      {t(`settings.autoSave.${mode}`)}
                    </SelectItem>
                  ),
                )}
              </SelectGroup>
            </SelectContent>
          </Select>
        </SettingsRow>
        {autoSaveMode === 'after-delay' ? (
          <SettingsRow
            id="general-auto-save-delay"
            label={t('settings.autoSave.delayTitle')}
            description={t('settings.autoSave.delayDescription')}
          >
            <Input
              className="w-full sm:w-32"
              type="number"
              min={MIN_AUTO_SAVE_DELAY_MS}
              max={MAX_AUTO_SAVE_DELAY_MS}
              step={100}
              value={autoSaveDelayMs}
              onChange={(event) => setAutoSaveDelayMs(Number(event.target.value))}
              aria-label={t('settings.autoSave.delayTitle')}
            />
          </SettingsRow>
        ) : null}
        <SettingsRow
          id="general-default-open-application"
          label={t('settings.defaultOpenApplication.title')}
          description={
            externalApplicationsError ? (
              <span className="text-destructive">{t('settings.defaultOpenApplication.error')}</span>
            ) : (
              t('settings.defaultOpenApplication.description')
            )
          }
        >
          <Select
            className="w-full sm:w-56"
            value={effectiveExternalApplicationId ?? undefined}
            disabled={externalApplicationsLoading || availableExternalApplications.length === 0}
            onValueChange={(value) => setDefaultExternalApplication(value as ExternalApplicationId)}
          >
            <SelectTrigger
              className="w-full"
              aria-label={t('settings.defaultOpenApplication.label')}
            >
              <SelectValue
                placeholder={t(
                  externalApplicationsLoading
                    ? 'settings.defaultOpenApplication.loading'
                    : 'settings.defaultOpenApplication.empty',
                )}
              />
            </SelectTrigger>
            <SelectContent className="w-full settings-ui-font-size">
              <SelectGroup>
                {availableExternalApplications.map((application) => (
                  <SelectItem
                    key={application.id}
                    value={application.id}
                    textValue={application.label}
                    label={
                      <>
                        <ExternalApplicationIcon application={application} />
                        <span>{application.label}</span>
                      </>
                    }
                  >
                    <ExternalApplicationIcon application={application} />
                    <span>{application.label}</span>
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </SettingsRow>
        <PowerSettings />
        <AppUpdateSettings />
      </SettingsSectionPanel>
    </>
  );
}
