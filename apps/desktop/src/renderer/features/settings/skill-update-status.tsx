import type { DiscoveredProviderSkill } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Spinner } from '@hearth/ui/components/spinner';
import { Badge } from '@hearth/ui/components/badge';
import { useTranslation } from 'react-i18next';

/** Shared inventory/detail status; unsupported and failed checks never imply up-to-date. */
export function SkillUpdateStatus({
  skill,
  showReason = false,
  presentation = 'badge',
  onUpdate,
  updating = false,
}: {
  skill: DiscoveredProviderSkill;
  showReason?: boolean;
  presentation?: 'badge' | 'text';
  onUpdate?(): void;
  updating?: boolean;
}) {
  const { t } = useTranslation();
  if (skill.scope === 'builtin' || !skill.update) return null;
  const { reason } = skill.update;
  const status = updating ? 'updating' : skill.update.status;
  const busy = status === 'checking' || status === 'updating';
  const label = t(`settings.skills.updates.status.${status}`);
  const content = (
    <>
      {busy ? <Spinner data-icon="inline-start" aria-label={label} /> : null}
      {label}
    </>
  );
  return (
    <div className="flex flex-wrap items-center gap-2" aria-live="polite">
      {onUpdate && (status === 'available' || status === 'updating') ? (
        <Button variant="outline" size="sm" disabled={busy} onClick={onUpdate} aria-busy={busy}>
          {content}
        </Button>
      ) : presentation === 'text' ? (
        <span className="inline-flex items-center gap-2" aria-busy={busy}>
          {content}
        </span>
      ) : (
        <Badge variant={status === 'available' ? 'secondary' : 'outline'}>{content}</Badge>
      )}
      {showReason && reason ? (
        <span className="text-muted-foreground">
          {t(`settings.skills.updates.reasons.${reason}`, {
            defaultValue: t('settings.skills.updates.reasons.network'),
          })}
        </span>
      ) : null}
      {showReason && skill.update.detail ? (
        <details className="w-full text-muted-foreground">
          <summary>{t('settings.skills.updates.diagnostics')}</summary>
          <pre className="mt-2 max-h-40 overflow-auto whitespace-pre-wrap break-words text-[length:var(--code-font-size)]">
            {skill.update.detail}
          </pre>
        </details>
      ) : null}
    </div>
  );
}
