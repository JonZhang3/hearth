import { expect, test } from 'bun:test';
import { parseTerminalArguments } from '../src/renderer/features/settings/terminal-arguments';

test('parses spaced flags and quoted values without shell expansion', () => {
  expect(parseTerminalArguments('  --model "name with spaces" --flag=value  ')).toEqual([
    '--model',
    'name with spaces',
    '--flag=value',
  ]);
  expect(parseTerminalArguments("--path 'folder with spaces' $HOME ; *.ts")).toEqual([
    '--path',
    'folder with spaces',
    '$HOME',
    ';',
    '*.ts',
  ]);
  expect(parseTerminalArguments(String.raw`--path C:\tools\agent`)).toEqual([
    '--path',
    String.raw`C:\tools\agent`,
  ]);
  expect(parseTerminalArguments('   ')).toEqual([]);
  expect(parseTerminalArguments('--model "unfinished')).toBeNull();
  expect(parseTerminalArguments("--model 'unfinished")).toBeNull();
  expect(parseTerminalArguments('""')).toBeNull();
});
