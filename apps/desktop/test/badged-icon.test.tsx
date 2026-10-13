import { describe, expect, test } from 'bun:test';
import { renderToStaticMarkup } from 'react-dom/server';

import { BadgedIcon, sshBadgeTone } from '../src/renderer/components/badged-icon';

describe('Badged icon', () => {
  test('renders the bare icon without a cutout when no badge applies', () => {
    const html = renderToStaticMarkup(
      <BadgedIcon>
        <svg data-base />
      </BadgedIcon>,
    );
    expect(html).toContain('data-base');
    expect(html).not.toContain('data-icon-badge');
    expect(html).not.toContain('mask-image');
  });

  test('cuts out the base icon and paints the badge with its tone', () => {
    const html = renderToStaticMarkup(
      <BadgedIcon badge="remote" tone="error">
        <svg data-base />
      </BadgedIcon>,
    );
    expect(html).toContain('data-icon-badge="remote"');
    expect(html).toContain('data-icon-badge-tone="error"');
    expect(html).toContain('mask-image');
    expect(html).toContain('text-destructive');
  });

  test('maps SSH connection states to remote badge tones', () => {
    expect(sshBadgeTone('connected')).toBe('connected');
    expect(sshBadgeTone('connecting')).toBe('connecting');
    expect(sshBadgeTone('error')).toBe('error');
    expect(sshBadgeTone('disconnected')).toBe('disconnected');
    expect(sshBadgeTone(undefined)).toBe('disconnected');
  });
});
