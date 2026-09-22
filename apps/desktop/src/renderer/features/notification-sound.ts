import type { NotificationDispatchResult, SystemNotificationRequest } from '@hearth/contracts';

import type {
  NotificationPreferences,
  NotificationSoundId,
} from './settings/notification-preferences';
import { normalizeNotificationSoundVolume } from './settings/notification-preferences';

export interface NotificationSoundOption {
  id: Exclude<NotificationSoundId, 'system'>;
  title: string;
  url: string;
}

/** Stable built-in sound catalog displayed by Settings and used for playback. */
export const NOTIFICATION_SOUND_OPTIONS: readonly NotificationSoundOption[] = [
  {
    id: 'correct-answer',
    title: 'Correct answer tone',
    url: new URL('../assets/notification-sounds/correct-answer.wav', import.meta.url).href,
  },
  {
    id: 'long-pop',
    title: 'Long pop',
    url: new URL('../assets/notification-sounds/long-pop.wav', import.meta.url).href,
  },
  {
    id: 'bell',
    title: 'Bell notification',
    url: new URL('../assets/notification-sounds/bell.wav', import.meta.url).href,
  },
  {
    id: 'message-pop',
    title: 'Message pop alert',
    url: new URL('../assets/notification-sounds/message-pop.mp3', import.meta.url).href,
  },
  {
    id: 'happy-bells',
    title: 'Happy bells notification',
    url: new URL('../assets/notification-sounds/happy-bells.wav', import.meta.url).href,
  },
  {
    id: 'sci-fi-confirmation',
    title: 'Sci Fi confirmation',
    url: new URL('../assets/notification-sounds/sci-fi-confirmation.wav', import.meta.url).href,
  },
  {
    id: 'positive',
    title: 'Positive notification',
    url: new URL('../assets/notification-sounds/positive.wav', import.meta.url).href,
  },
  {
    id: 'confirmation',
    title: 'Confirmation tone',
    url: new URL('../assets/notification-sounds/confirmation.wav', import.meta.url).href,
  },
  {
    id: 'magic-ring',
    title: 'Magic notification ring',
    url: new URL('../assets/notification-sounds/magic-ring.wav', import.meta.url).href,
  },
  {
    id: 'clear-announce',
    title: 'Clear announce tones',
    url: new URL('../assets/notification-sounds/clear-announce.wav', import.meta.url).href,
  },
  {
    id: 'interface-hint',
    title: 'Interface hint notification',
    url: new URL('../assets/notification-sounds/interface-hint.wav', import.meta.url).href,
  },
  {
    id: 'digital-quick',
    title: 'Digital quick tone',
    url: new URL('../assets/notification-sounds/digital-quick.wav', import.meta.url).href,
  },
] as const;

/** Resolves persisted IDs without duplicating catalog branching in playback callers. */
const SOUND_OPTION_BY_ID = new Map(NOTIFICATION_SOUND_OPTIONS.map((option) => [option.id, option]));
let activeAudio: HTMLAudioElement | undefined;

/** Plays one bundled notification sound without allowing overlapping alerts. */
export async function playNotificationSound(
  sound: NotificationSoundId,
  volume: number,
): Promise<boolean> {
  if (sound === 'system') return false;
  const option = SOUND_OPTION_BY_ID.get(sound);
  if (!option || typeof Audio === 'undefined') return false;

  activeAudio?.pause();
  const audio = new Audio(option.url);
  activeAudio = audio;
  audio.preload = 'auto';
  audio.volume = normalizeNotificationSoundVolume(volume) / 100;
  try {
    await audio.play();
    return true;
  } catch (error) {
    if (activeAudio === audio) activeAudio = undefined;
    console.warn('[notifications] sound playback failed', error);
    return false;
  }
}

/** Applies the shared sound preference to any native notification request. */
export async function dispatchConfiguredSystemNotification(
  request: Omit<SystemNotificationRequest, 'soundMode'>,
  preferences: Pick<NotificationPreferences, 'sound' | 'soundVolume'>,
): Promise<NotificationDispatchResult> {
  const result = await window.hearth.notifications.dispatch({
    ...request,
    soundMode: preferences.sound === 'system' ? 'system' : 'application',
  });
  if (result.state === 'shown' && preferences.sound !== 'system') {
    await playNotificationSound(preferences.sound, preferences.soundVolume);
  }
  return result;
}
