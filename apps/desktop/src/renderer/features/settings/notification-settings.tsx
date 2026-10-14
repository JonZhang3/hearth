import { type NotificationPermissionStatus, type NotificationTiming } from '@hearth/contracts';
import { Alert, AlertAction, AlertDescription, AlertTitle } from '@hearth/ui/components/alert';
import { Button } from '@hearth/ui/components/button';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { Slider } from '@hearth/ui/components/slider';
import { toast } from '@hearth/ui/components/sonner';
import { Switch } from '@hearth/ui/components/switch';
import { AlertCircleIcon, InformationCircleIcon, Settings02Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { SettingsRow, SettingsSectionPanel } from './settings-section';

import { useAppStore } from '../../store/app-store';
import { NOTIFICATION_SOUND_OPTIONS, playNotificationSound } from '../notification-sound';
import {
  resolveNotificationPermissionPresentation,
  type NotificationPermissionPresentation,
} from './notification-permission-presentation';
import type { NotificationSoundId } from './notification-preferences';

/** Configures generic native notification delivery and Agent interaction categories. */
export function NotificationSettings() {
  const { t } = useTranslation();
  const { preferences, setPreference } = useAppStore(
    useShallow((state) => ({
      preferences: state.notificationPreferences,
      setPreference: state.setNotificationPreference,
    })),
  );
  const disabled = preferences.timing === 'never';
  const [soundVolumeDraft, setSoundVolumeDraft] = useState(preferences.soundVolume);
  const [systemStatus, setSystemStatus] = useState<NotificationPermissionStatus>();
  const [checking, setChecking] = useState(false);
  const refreshStatus = useCallback(async () => {
    setChecking(true);
    try {
      setSystemStatus(await window.hearth.notifications.getPermissionStatus());
    } finally {
      setChecking(false);
    }
  }, []);

  useEffect(() => {
    void refreshStatus();
    window.addEventListener('focus', refreshStatus);
    return () => window.removeEventListener('focus', refreshStatus);
  }, [refreshStatus]);

  useEffect(() => setSoundVolumeDraft(preferences.soundVolume), [preferences.soundVolume]);

  /** Requests native permission and refreshes the authoritative system state. */
  const requestNotificationPermission = async () => {
    setChecking(true);
    try {
      setSystemStatus(await window.hearth.notifications.requestPermission());
      setSystemStatus(await window.hearth.notifications.getPermissionStatus());
    } finally {
      setChecking(false);
    }
  };
  const permissionPresentation = resolveNotificationPermissionPresentation(
    systemStatus,
    preferences.timing,
  );

  /** Opens the operating-system notification pane. */
  const openNotificationSettings = () => {
    void window.hearth.notifications.openSystemSettings();
  };

  /** Persists a sound choice and previews bundled sounds from the start. */
  const selectNotificationSound = async (sound: NotificationSoundId) => {
    setPreference('sound', sound);
    if (sound !== 'system' && !(await playNotificationSound(sound, soundVolumeDraft))) {
      toast.error(t('settings.notifications.soundPlaybackFailed'));
    }
  };

  return (
    <SettingsSectionPanel
      id="notifications-system-permission"
      notice={
        <NotificationPermissionNotice
          presentation={permissionPresentation}
          checking={checking}
          onRequest={() => void requestNotificationPermission()}
          onOpenSettings={openNotificationSettings}
          onRefresh={() => void refreshStatus()}
        />
      }
    >
      <SettingsRow
        id="notifications-timing"
        label={t('settings.notifications.timing')}
        description={t('settings.notifications.timingDescription')}
      >
        <Select
          className="w-full sm:w-48"
          value={preferences.timing}
          onValueChange={(value) => setPreference('timing', value as NotificationTiming)}
        >
          <SelectTrigger className="w-full" aria-label={t('settings.notifications.timing')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="w-full settings-ui-font-size">
            <SelectGroup>
              {(['never', 'when-unfocused', 'always'] as const).map((timing) => (
                <SelectItem key={timing} value={timing}>
                  {t(`settings.notifications.${timing}`)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </SettingsRow>
      <SettingsRow
        id="notifications-sound"
        label={t('settings.notifications.sound')}
        description={t('settings.notifications.soundDescription')}
      >
        <Select
          className="w-full sm:w-72"
          value={preferences.sound}
          disabled={disabled}
          onValueChange={(value) => void selectNotificationSound(value as NotificationSoundId)}
        >
          <SelectTrigger className="w-full" aria-label={t('settings.notifications.sound')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="w-full settings-ui-font-size">
            <SelectGroup>
              <SelectItem value="system">{t('settings.notifications.systemSound')}</SelectItem>
              {NOTIFICATION_SOUND_OPTIONS.map((sound) => (
                <SelectItem key={sound.id} value={sound.id}>
                  {sound.title}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </SettingsRow>
      {preferences.sound !== 'system' ? (
        <SettingsRow
          id="notifications-sound-volume"
          label={t('settings.notifications.soundVolume')}
          description={t('settings.notifications.soundVolumeDescription')}
        >
          <div className="flex w-full items-center gap-3 sm:w-96">
            <Slider
              value={[soundVolumeDraft]}
              min={0}
              max={100}
              step={1}
              disabled={disabled}
              onValueChange={([value]) => setSoundVolumeDraft(value)}
              onValueCommit={([value]) => setPreference('soundVolume', value)}
              aria-label={t('settings.notifications.soundVolume')}
            />
            <span className="w-10 shrink-0 text-right font-mono text-muted-foreground tabular-nums">
              {soundVolumeDraft}%
            </span>
          </div>
        </SettingsRow>
      ) : null}
      <SettingsRow
        id="notifications-permission"
        label={t('settings.notifications.permission')}
        description={t('settings.notifications.permissionDescription')}
      >
        <Switch
          checked={preferences.permissionEnabled}
          disabled={disabled}
          onCheckedChange={(value) => setPreference('permissionEnabled', value)}
          aria-label={t('settings.notifications.permission')}
        />
      </SettingsRow>
      <SettingsRow
        id="notifications-question"
        label={t('settings.notifications.question')}
        description={t('settings.notifications.questionDescription')}
      >
        <Switch
          checked={preferences.questionEnabled}
          disabled={disabled}
          onCheckedChange={(value) => setPreference('questionEnabled', value)}
          aria-label={t('settings.notifications.question')}
        />
      </SettingsRow>
    </SettingsSectionPanel>
  );
}

/** Renders the actionable permission state without showing a redundant authorized row. */
function NotificationPermissionNotice({
  presentation,
  checking,
  onRequest,
  onOpenSettings,
  onRefresh,
}: {
  presentation: NotificationPermissionPresentation;
  checking: boolean;
  onRequest: () => void;
  onOpenSettings: () => void;
  onRefresh: () => void;
}) {
  const { t } = useTranslation();
  if (!['request', 'blocked', 'unknown'].includes(presentation)) return null;
  const blocked = presentation === 'blocked';
  const request = presentation === 'request';
  const titleKey = request ? 'requestTitle' : blocked ? 'blockedTitle' : 'unknownTitle';
  const descriptionKey = request
    ? 'requestDescription'
    : blocked
      ? 'blockedDescription'
      : 'unknownDescription';
  const action = request ? onRequest : blocked ? onOpenSettings : onRefresh;
  return (
    <Alert
      variant={blocked ? 'warning' : 'default'}
      className="rounded-2xl px-4 py-3.5 sm:min-h-20 sm:pr-52"
    >
      <HugeiconsIcon icon={blocked ? AlertCircleIcon : InformationCircleIcon} />
      <AlertTitle>{t(`notifications.permissionAlert.${titleKey}`)}</AlertTitle>
      <AlertDescription>{t(`notifications.permissionAlert.${descriptionKey}`)}</AlertDescription>
      <AlertAction className="static col-span-full mt-2 justify-self-start sm:absolute sm:top-1/2 sm:right-4 sm:col-span-1 sm:mt-0 sm:-translate-y-1/2 sm:justify-self-auto">
        <Button
          type="button"
          size="sm"
          variant={blocked ? 'default' : 'outline'}
          disabled={checking}
          onClick={action}
        >
          {blocked ? <HugeiconsIcon icon={Settings02Icon} data-icon="inline-start" /> : null}
          {t(
            request
              ? 'notifications.requestPermission'
              : blocked
                ? 'notifications.openSystemSettings'
                : 'notifications.checkAgain',
          )}
        </Button>
      </AlertAction>
    </Alert>
  );
}
