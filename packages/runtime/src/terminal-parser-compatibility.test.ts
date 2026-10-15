import { expect, test } from 'bun:test';
import { writeHeadlessSynchronously } from './terminal-parser-compatibility';

test('uses the synchronous parser with its receiver intact', () => {
  const core = {
    value: '',
    writeSync(data: string) {
      this.value += data;
    },
  };
  expect(writeHeadlessSynchronously({ _core: core }, 'screen')).toBe(true);
  expect(core.value).toBe('screen');
});
test('falls back only when the synchronous entry is absent', () => {
  expect(writeHeadlessSynchronously({}, 'screen')).toBe(false);
  expect(() =>
    writeHeadlessSynchronously(
      {
        _core: {
          writeSync() {
            throw new Error('partial parse');
          },
        },
      },
      'screen',
    ),
  ).toThrow('partial parse');
});
