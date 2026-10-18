/** A gesture emits one action; cancellation never turns a pending hold into a tap. */
export class HardwareButtonGesture {
  private timer?: ReturnType<typeof setTimeout>;
  private pending = false;
  private fired = false;
  constructor(private readonly emit: (press: 'short' | 'long') => void) {}
  start(longPress: boolean) {
    this.cancel();
    this.pending = true;
    if (longPress)
      this.timer = setTimeout(() => {
        this.fired = true;
        this.timer = undefined;
        this.emit('long');
      }, 500);
  }
  end() {
    const short = this.pending && !this.fired;
    this.cancel();
    if (short) this.emit('short');
  }
  cancel() {
    clearTimeout(this.timer);
    this.timer = undefined;
    this.pending = false;
    this.fired = false;
  }
}
