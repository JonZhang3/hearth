/** Uses the pinned parser's synchronous entry without replaying partially parsed failures. */
export function writeHeadlessSynchronously(terminal: unknown, data: string): boolean {
  const core = (terminal as { _core?: { writeSync?: (value: string) => void } })._core;
  if (typeof core?.writeSync !== 'function') return false;
  core.writeSync(data);
  return true;
}
