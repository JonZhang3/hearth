import type { PowerPreferencesPatch, PowerStatus } from '@hearth/contracts';
import { Switch } from '@hearth/ui/components/switch';
import { Button } from '@hearth/ui/components/button';
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { SettingsRow } from './settings-section';

/** Device-owned power preferences remain effective when this view is unmounted. */
export function PowerSettings() {
  const { t } = useTranslation();
  const [status, setStatus] = useState<PowerStatus>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<'load' | 'save'>();
  const mounted = useRef(false);
  const accept = (next: PowerStatus) => {
    if (mounted.current)
      setStatus((current) => (!current || next.revision >= current.revision ? next : current));
  };
  const load = async () => {
    setBusy(true);
    try {
      accept(await window.hearth.power.get());
      if (mounted.current) setError(undefined);
    } catch {
      if (mounted.current) setError('load');
    } finally {
      if (mounted.current) setBusy(false);
    }
  };
  useEffect(() => {
    mounted.current = true;
    const unsubscribe = window.hearth.power.onChanged(accept);
    void load();
    return () => {
      mounted.current = false;
      unsubscribe();
    };
  }, []);
  const update = async (patch: PowerPreferencesPatch) => {
    if (busy) return;
    setBusy(true);
    try {
      accept(await window.hearth.power.update(patch));
      if (mounted.current) setError(undefined);
    } catch {
      if (mounted.current) setError('save');
    } finally {
      if (mounted.current) setBusy(false);
    }
  };
  return (
    <>
      <SettingsRow
        id="general-prevent-sleep"
        label={t('settings.power.title')}
        description={
          <>
            {t('settings.power.description')}
            {status?.sleep.error && (
              <span className="block text-destructive" role="alert">
                {t(`settings.power.errors.${status.sleep.error}`)}
              </span>
            )}
          </>
        }
      >
        <Switch
          aria-label={t('settings.power.title')}
          checked={status?.preferences.preventSleep ?? false}
          disabled={busy || !status}
          onCheckedChange={(preventSleep) => void update({ preventSleep })}
        />
      </SettingsRow>
      {status?.platform === 'linux' && (
        <SettingsRow
          id="general-lid-awake"
          label={t('settings.power.lidTitle')}
          description={
            <>
              {t('settings.power.platform.linux')}
              {status.lid.error && (
                <span className="block text-destructive" role="alert">
                  {t(`settings.power.errors.${status.lid.error}`)}
                </span>
              )}
            </>
          }
        >
          <Switch
            aria-label={t('settings.power.lidTitle')}
            checked={status.preferences.keepAwakeOnLidClose}
            disabled={busy || !status.preferences.preventSleep}
            onCheckedChange={(keepAwakeOnLidClose) => void update({ keepAwakeOnLidClose })}
          />
        </SettingsRow>
      )}
      {error && (
        <div role="alert" className="flex items-center justify-between gap-3 text-destructive">
          <span>{t(`settings.power.errors.${error}`)}</span>
          {error === 'load' && (
            <Button variant="outline" disabled={busy} onClick={() => void load()}>
              {t('settings.power.retry')}
            </Button>
          )}
        </div>
      )}
    </>
  );
}
