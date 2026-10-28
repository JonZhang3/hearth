import { expect, test } from 'bun:test';
import {
  formatTerminalArguments,
  parseTerminalArguments,
} from '../src/renderer/features/settings/terminal-arguments';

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

test('editing preserves stored spaces, quotes and backslashes', () => {
  const args = [
    '--flag=value',
    'name with spaces',
    String.raw`C:\Program Files\agent` + String.fromCharCode(92),
    'say "hello"',
    "it's literal",
    '$(echo untouched)',
  ];
  expect(parseTerminalArguments(formatTerminalArguments(args))).toEqual(args);
});
