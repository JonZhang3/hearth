import { MAX_COMMIT_MESSAGE_PROMPT_LENGTH } from '@hearth/contracts';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { LayoutTwoColumnIcon, LayoutTwoRowIcon, Settings02Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { SettingsRow, SettingsSectionPanel } from './settings-section';

import { useAppStore } from '../../store/app-store';
import type { DiffLayoutPreference } from '../files/git-diff-preferences';
import { ProviderModelEffortPicker } from '../providers/provider-model-effort-picker';
import { AutoSaveTextareaRow } from './settings-auto-save-row';
import { DIFF_LAYOUTS } from './settings-options';

type SettingsIcon = typeof Settings02Icon;

/** Maps each diff layout to the same visual language used by the diff editor. */
const DIFF_LAYOUT_ICONS = {
  'side-by-side': LayoutTwoColumnIcon,
  inline: LayoutTwoRowIcon,
} satisfies Record<DiffLayoutPreference, SettingsIcon>;

/** Configures Git diff defaults and application-wide commit-message generation. */
export function GitSourceControlSettings() {
  const { t } = useTranslation();
  const {
    defaultDiffLayout,
    entries,
    applicationSettings,
    setDefaultDiffLayout,
    updateApplicationSettings,
  } = useAppStore(
    useShallow((state) => ({
      defaultDiffLayout: state.defaultDiffLayout,
      entries: state.providerEntries,
      applicationSettings: state.providerApplicationSettings,
      setDefaultDiffLayout: state.setDefaultDiffLayout,
      updateApplicationSettings: state.updateProviderApplicationSettings,
    })),
  );
  const selectableModelCount = entries.reduce(
    (count, entry) =>
      count +
      (entry.config.enabled
        ? (entry.snapshot?.models.filter(({ availability }) => availability !== 'unavailable')
            .length ?? 0)
        : 0),
    0,
  );

  return (
    <SettingsSectionPanel>
      <SettingsRow
        id="git-source-control-default-layout"
        label={t('settings.gitSourceControl.defaultDiffLayoutTitle')}
        description={t('settings.gitSourceControl.defaultDiffLayoutDescription')}
      >
        <Select
          className="w-full sm:w-44"
          value={defaultDiffLayout}
          onValueChange={(value) => setDefaultDiffLayout(value as DiffLayoutPreference)}
        >
          <SelectTrigger
            className="w-full"
            aria-label={t('settings.gitSourceControl.defaultDiffLayoutTitle')}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="w-full settings-ui-font-size">
            <SelectGroup>
              {DIFF_LAYOUTS.map((layout) => (
                <SelectItem
                  key={layout}
                  value={layout}
                  textValue={t(`settings.gitSourceControl.${layout}`)}
                  label={
                    <>
                      <HugeiconsIcon
                        icon={DIFF_LAYOUT_ICONS[layout]}
                        className="size-4 shrink-0"
                        strokeWidth={1.7}
                        aria-hidden="true"
                      />
                      {t(`settings.gitSourceControl.${layout}`)}
                    </>
                  }
                >
                  <HugeiconsIcon
                    icon={DIFF_LAYOUT_ICONS[layout]}
                    className="size-4 shrink-0"
                    strokeWidth={1.7}
                    aria-hidden="true"
                  />
                  {t(`settings.gitSourceControl.${layout}`)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </SettingsRow>
      <SettingsRow
        id="git-source-control-commit-message-model"
        label={t('settings.gitSourceControl.commitMessageModel')}
        description={t('settings.gitSourceControl.commitMessageModelDescription')}
      >
        <ProviderModelEffortPicker
          entries={entries}
          value={applicationSettings?.commitMessageModel ?? null}
          ariaLabel={t('settings.gitSourceControl.commitMessageModel')}
          disabled={!applicationSettings || selectableModelCount === 0}
          presentation="settings"
          onSelectModel={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
          onSelectEffort={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
          onSelectFastMode={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
          onSelectAuto={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
          onSelectVariant={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
        />
      </SettingsRow>
      {applicationSettings ? (
        <AutoSaveTextareaRow
          id="git-source-control-commit-message-prompt"
          label={t('settings.gitSourceControl.commitMessagePrompt')}
          description={t('settings.gitSourceControl.commitMessagePromptDescription')}
          value={applicationSettings.commitMessagePrompt}
          maxLength={MAX_COMMIT_MESSAGE_PROMPT_LENGTH}
          rows={4}
          stacked
          className="h-[calc(4lh+1rem+2px)] min-h-[calc(4lh+1rem+2px)] max-h-[calc(6lh+1rem+2px)] w-full resize-y overflow-y-auto sm:w-full"
          onCommit={async (commitMessagePrompt) => {
            await updateApplicationSettings({ commitMessagePrompt });
          }}
        />
      ) : null}
    </SettingsSectionPanel>
  );
}
