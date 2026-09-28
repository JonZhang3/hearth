import { describe, expect, test } from 'bun:test';
import {
  buildScriptCommandSubmission,
  observeMarkerlessScriptForeground,
} from './terminal-script-command.ts';

describe('Terminal script command submission', () => {
  test('preserves multiline POSIX syntax as one bracketed paste', () => {
    const command = `cat <<'EOF'
hello
EOF`;
    expect(buildScriptCommandSubmission(command, 'zsh')).toBe(`\x1b[200~${command}\x1b[201~\r`);
  });

  test('preserves Windows command text without POSIX separators', () => {
    expect(buildScriptCommandSubmission('echo one\r\necho two', 'cmd.exe')).toBe(
      'echo one\r\necho two\r',
    );
  });

  test('does not treat an initial Shell observation as completion', () => {
    const initialShell = observeMarkerlessScriptForeground(false, 'shell');
    expect(initialShell).toEqual({
      foregroundObserved: false,
      finished: false,
    });
    expect(observeMarkerlessScriptForeground(initialShell.foregroundObserved, 'shell')).toEqual({
      foregroundObserved: false,
      finished: false,
    });
    expect(observeMarkerlessScriptForeground(false, 'other')).toEqual({
      foregroundObserved: true,
      finished: false,
    });
    expect(observeMarkerlessScriptForeground(true, 'shell')).toEqual({
      foregroundObserved: true,
      finished: true,
    });
  });
});
