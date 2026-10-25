import { expect, test } from 'bun:test';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

for (const scenario of [
  'abort',
  'success',
  'failure',
  'elevation',
  'shell-success',
  'shell-failure',
  'shell-rejection',
  'native-listeners',
]) {
  test(`updater adapter: ${scenario}`, () => {
    const output = execFileSync(
      process.execPath,
      [fileURLToPath(new URL('./app-update-client.fixture.ts', import.meta.url)), scenario],
      { encoding: 'utf8', timeout: 10_000, stdio: ['ignore', 'pipe', 'pipe'] },
    );
    expect(output).toContain(`PASS ${scenario}`);
  });
}
