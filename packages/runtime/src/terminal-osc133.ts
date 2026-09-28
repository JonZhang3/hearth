const PREFIX = '\x1b]133;';
const MAX_CARRY = 4_096;

/** Scans OSC 133 command boundaries across arbitrary PTY chunks. */
export class TerminalOsc133Scanner {
  private carry = '';

  constructor(
    private readonly onStarted: () => void,
    private readonly onFinished: () => void,
    private readonly onPrompt: () => void = () => undefined,
  ) {}

  scan(data: string): void {
    let value = this.carry + data;
    this.carry = '';
    for (;;) {
      const start = value.indexOf(PREFIX);
      if (start < 0) {
        this.carry = suffixPrefix(value);
        return;
      }
      const payloadStart = start + PREFIX.length;
      const bel = value.indexOf('\x07', payloadStart);
      const st = value.indexOf('\x1b\\', payloadStart);
      const end = bel < 0 ? st : st < 0 ? bel : Math.min(bel, st);
      if (end < 0) {
        this.carry = value.slice(start).slice(-MAX_CARRY);
        return;
      }
      const sequence = value.slice(payloadStart, end).split(';', 1)[0];
      if (sequence === 'A') this.onPrompt();
      if (sequence === 'C') this.onStarted();
      if (sequence === 'D') this.onFinished();
      value = value.slice(end + (end === st ? 2 : 1));
    }
  }
}

function suffixPrefix(value: string): string {
  for (let length = Math.min(value.length, PREFIX.length - 1); length > 0; length -= 1) {
    const suffix = value.slice(-length);
    if (PREFIX.startsWith(suffix)) return suffix;
  }
  return '';
}
