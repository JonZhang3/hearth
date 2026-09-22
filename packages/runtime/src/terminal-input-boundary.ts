const PASTE_START = '\x1b[200~';
const PASTE_END = '\x1b[201~';

/** Finds submitted input outside bracketed paste so markerless shells can request foreground inspection. */
export class TerminalInputBoundaryScanner {
  private carry = '';
  private bracketedPaste = false;

  scan(data: string): boolean {
    let value = this.carry + data;
    this.carry = '';
    let boundary = false;
    for (let index = 0; index < value.length;) {
      if (value.startsWith(PASTE_START, index)) {
        this.bracketedPaste = true;
        index += PASTE_START.length;
        continue;
      }
      if (value.startsWith(PASTE_END, index)) {
        this.bracketedPaste = false;
        index += PASTE_END.length;
        continue;
      }
      const incomplete = [PASTE_START, PASTE_END].find((sequence) =>
        sequence.startsWith(value.slice(index)),
      );
      if (incomplete) {
        this.carry = value.slice(index);
        break;
      }
      const character = value[index] ?? '';
      if (!this.bracketedPaste && ['\r', '\n', '\x03', '\x04'].includes(character)) boundary = true;
      index += 1;
    }
    return boundary;
  }
}
