/** Reads NAL units from a complete Annex B access unit in either host or browser code. */
export function annexBUnits(data: Uint8Array): Uint8Array[] {
  const starts: Array<{ prefix: number; payload: number }> = [];
  for (let i = 0; i + 2 < data.length; i++) {
    if (data[i] !== 0 || data[i + 1] !== 0) continue;
    if (data[i + 2] === 1) {
      starts.push({ prefix: i, payload: i + 3 });
      i += 2;
    } else if (data[i + 2] === 0 && data[i + 3] === 1) {
      starts.push({ prefix: i, payload: i + 4 });
      i += 3;
    }
  }
  return starts
    .map((start, index) => data.subarray(start.payload, starts[index + 1]?.prefix ?? data.length))
    .filter((unit) => unit.length > 0);
}
