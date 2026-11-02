import type { GitRemoteNotificationResult, GitRemoteSummary } from '@hearth/contracts';
import type { TFunction } from 'i18next';
import { userErrorMessage } from '../../user-error-message';

/** Formats only observed facts; missing counts must never be interpreted as zero. */
export function remoteNotification(
  action: GitRemoteSummary['action'],
  result: GitRemoteNotificationResult,
  t: TFunction,
  refreshFailed = false,
  language = 'en',
): {
  type: 'success' | 'warning' | 'error' | 'info';
  title: string;
  description: string;
  duration: number;
} {
  const summary = result.ok ? result.result.remoteSummary : result.summary;
  const tr = (key: string, count?: number) =>
    t(
      `sourceControl.notifications.${key}`,
      count === undefined
        ? { defaultValue: key }
        : {
            defaultValue: key,
            count,
            formattedCount: new Intl.NumberFormat(language).format(count),
          },
    );
  const reason = (message: string) => {
    const rules: [RegExp, string][] = [
      [
        /could not resolve|unable to access.*(?:connect|timed out)|connection (?:refused|reset|timed out)|network is unreachable|ETIMEDOUT|ENOTFOUND/i,
        'networkFailure',
      ],
      [
        /authentication failed|permission denied|could not read (?:Username|Password)|access denied|HTTP.*403/i,
        'authFailure',
      ],
      [/protected branch|pre-receive hook declined|repository rule/i, 'policyRejected'],
      [/not possible to fast-forward|cannot fast-forward/i, 'fastForwardFailed'],
      [/non-fast-forward|fetch first/i, 'pushRejected'],
    ];
    const match = rules.find(([pattern]) => pattern.test(message));
    return match ? tr(match[1]) : userErrorMessage(new Error(message), 'userErrors.git', t);
  };
  const parts: string[] = [];
  let title = tr(
    action === 'sync'
      ? 'syncDone'
      : action === 'pull' || action === 'fast-forward'
        ? 'pullDone'
        : 'fetchDone',
  );
  let type: 'success' | 'warning' | 'error' | 'info' = 'success';
  if (!result.ok && !summary?.completed) {
    type = 'error';
    title = tr(
      action === 'sync'
        ? 'syncFailed'
        : action === 'pull' || action === 'fast-forward'
          ? 'pullFailed'
          : 'fetchFailed',
    );
    if (summary?.failedPhase === 'push') {
      title =
        summary.pulled === undefined
          ? tr('pullDonePushFailed')
          : tr('pulledPushFailed', summary.pulled);
    } else if (summary?.failedPhase === 'pull' && (summary.conflicts ?? 0) > 0) {
      title = tr(action === 'sync' ? 'syncConflict' : 'pullConflict');
      parts.push(tr('conflicts', summary!.conflicts));
    }
    if (action === 'sync' && summary?.failedPhase === 'pull') parts.push(tr('notPushed'));
    parts.push(reason(result.message));
  } else if (action === 'fetch' || action === 'fetch-all') {
    const remotes = summary?.remotes ?? (result.ok ? result.result.remoteResults : undefined);
    if (remotes?.length === 0) {
      title = tr('noRemotes');
      type = 'info';
    } else if (remotes) {
      const failures = remotes.filter((remote) => remote.error);
      if (failures.length) {
        type = failures.length === remotes.length ? 'error' : 'warning';
        title = tr(type === 'error' ? 'fetchFailed' : 'fetchPartial');
        parts.push(tr('remotesSucceeded', remotes.length - failures.length));
        parts.push(...failures.map((remote) => `${remote.remote}: ${reason(remote.error!)}`));
      }
    }
    if (summary) {
      const keys = [
        'updatedBranches',
        'addedBranches',
        'removedBranches',
        'forcedBranches',
        'changedTags',
        'newCommits',
      ] as const;
      for (const key of keys) if ((summary[key] ?? 0) > 0) parts.push(tr(key, summary[key]));
      if (
        type === 'success' &&
        ['updatedBranches', 'addedBranches', 'removedBranches', 'changedTags'].every(
          (key) => summary[key as keyof GitRemoteSummary] === 0,
        )
      )
        title = tr('fetchUnchanged');
    }
  } else if (action === 'sync') {
    if (summary?.pulled === 0 && summary.pushed === 0 && summary.changed === false)
      title = tr('syncUnchanged');
    else {
      parts.push(summary?.pulled === undefined ? tr('pullDone') : tr('pulled', summary.pulled));
      parts.push(
        summary?.pushed === undefined
          ? tr('pushDone')
          : summary.pushed === 0
            ? tr('nothingToPush')
            : tr('pushed', summary.pushed),
      );
    }
  } else if (summary?.pulled !== undefined) {
    title =
      summary.pulled === 0 && summary.changed === false
        ? tr('pullUnchanged')
        : summary.pulled > 0
          ? tr('pulled', summary.pulled)
          : title;
  }
  if (refreshFailed || (!result.ok && summary?.completed)) {
    if (type === 'success') type = 'warning';
    parts.push(tr('refreshFailed'));
  }
  return {
    type,
    title,
    description: parts.join(' · '),
    duration: type === 'success' || type === 'info' ? 4000 : 8000,
  };
}
