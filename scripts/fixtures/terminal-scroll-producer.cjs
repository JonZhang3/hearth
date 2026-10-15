process.stdin.setRawMode(true);
let row = 0;
process.stdout.write('\x1b[?1049h\x1b[?1000h\x1b[?1006h');
let pending = '';
process.stdin.on('data', (data) => {
  pending += data.toString();
  const matches = [...pending.matchAll(/\x1b\[<(64|65);\d+;\d+M/g)];
  if (!matches.length) return;
  for (const match of matches) row += match[1] === '65' ? 1 : -1;
  const last = matches.at(-1);
  pending = pending.slice(last.index + last[0].length);
  process.stdout.write(
    '\x1b[?2026h\x1b[H' +
      Array.from(
        { length: 28 },
        (_, i) => `Row ${row + i} ` + 'abcdef '.repeat(10) + '\x1b[K',
      ).join('\r\n') +
      '\x1b[?2026l',
  );
});
