type ParserState = 'ground' | 'escape' | 'csi' | 'osc' | 'osc-escape';

/** Mirrors application keyboard negotiation without interpreting escape-like text inside OSC. */
export class TerminalKeyboardMode {
  private state: ParserState = 'ground';
  private parameters = '';
  private mainFlags = 0;
  private alternateFlags = 0;
  private alternate = false;
  private readonly mainStack: number[] = [];
  private readonly alternateStack: number[] = [];

  get active(): boolean {
    return this.currentFlags > 0;
  }

  get currentFlags(): number {
    return this.alternate ? this.alternateFlags : this.mainFlags;
  }

  restore(flags: number, screen: 'normal' | 'alternate' = 'normal'): void {
    this.state = 'ground';
    this.parameters = '';
    this.mainStack.length = 0;
    this.alternateStack.length = 0;
    const value = Number.isSafeInteger(flags) && flags >= 0 ? flags : 0;
    this.mainFlags = screen === 'normal' ? value : 0;
    this.alternateFlags = screen === 'alternate' ? value : 0;
    this.alternate = screen === 'alternate';
  }

  scan(chunk: string): void {
    for (const character of chunk) {
      if (this.state === 'osc') {
        if (character === '\x07') this.state = 'ground';
        else if (character === '\x1b') this.state = 'osc-escape';
        continue;
      }
      if (this.state === 'osc-escape') {
        this.state = character === '\\' ? 'ground' : 'osc';
        continue;
      }
      if (this.state === 'ground') {
        if (character === '\x1b') this.state = 'escape';
        continue;
      }
      if (this.state === 'escape') {
        this.state = character === '[' ? 'csi' : character === ']' ? 'osc' : 'ground';
        this.parameters = '';
        if (character === 'c') this.restore(0);
        continue;
      }
      if (character >= '@' && character <= '~') {
        this.applyCsi(character);
        this.state = 'ground';
        this.parameters = '';
      } else if (this.parameters.length < 64) {
        this.parameters += character;
      } else {
        this.state = 'ground';
        this.parameters = '';
      }
    }
  }

  private applyCsi(final: string): void {
    const operation = this.parameters[0];
    if (final === 'u' && (operation === '>' || operation === '=' || operation === '<')) {
      const parameters = this.parameters.slice(1);
      if (!/^\d*(;\d*)?$/.test(parameters)) return;
      const [rawValue = '', rawMode] = parameters.split(';');
      const value = Number(rawValue || 0);
      if (!Number.isSafeInteger(value)) return;
      const stack = this.alternate ? this.alternateStack : this.mainStack;
      if (operation === '>') {
        if (rawMode !== undefined) return;
        if (stack.length >= 16) stack.shift();
        stack.push(this.currentFlags);
        this.setFlags(value);
      } else if (operation === '=') {
        const mode = Number(rawMode || 1) || 1;
        if (mode === 1) this.setFlags(value);
        else if (mode === 2) this.setFlags(this.currentFlags | value);
        else if (mode === 3) this.setFlags(this.currentFlags & ~value);
      } else {
        if (rawMode !== undefined) return;
        const count = Math.max(1, value);
        for (let index = 0; index < count && stack.length > 0; index++) {
          this.setFlags(stack.pop()!);
        }
        if (stack.length === 0) this.setFlags(0);
      }
    } else if ((final === 'h' || final === 'l') && /^\?(47|1047|1049)$/.test(this.parameters)) {
      this.alternate = final === 'h';
    }
  }

  private setFlags(value: number): void {
    if (this.alternate) this.alternateFlags = value;
    else this.mainFlags = value;
  }
}
