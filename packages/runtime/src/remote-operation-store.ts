import { createHash } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';
import type { RuntimeRequest, RuntimeResponse, RuntimeEventEnvelope } from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import { serializeRemoteValue } from './remote-frame.ts';

type Receipt = { request_hash: string; response_json: string | null };

/** Crash-surviving receipts prevent reconnects from repeating operations with an unknown outcome. */
export class RemoteOperationStore {
  private readonly database: DatabaseSync;
  private journalBytes = 0;
  private journalCount = 0;
  constructor(path: string) {
    this.database = new DatabaseSync(path);
    this.database.exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
      CREATE TABLE IF NOT EXISTS operation_receipts(id TEXT PRIMARY KEY, request_hash TEXT NOT NULL,
        response_json TEXT, created_at INTEGER NOT NULL);
      CREATE TABLE IF NOT EXISTS relay_events(sequence INTEGER PRIMARY KEY, envelope_json TEXT NOT NULL, bytes INTEGER NOT NULL);
      CREATE INDEX IF NOT EXISTS relay_event_cursor ON relay_events(json_extract(envelope_json, '$.runtimeInstanceId'), CAST(json_extract(envelope_json, '$.sequence') AS INTEGER));`);
    const journal = this.database
      .prepare('SELECT COALESCE(SUM(bytes), 0) AS bytes, COUNT(*) AS count FROM relay_events')
      .get() as { bytes: number; count: number };
    this.journalBytes = journal.bytes;
    this.journalCount = journal.count;
  }
  begin(request: RuntimeRequest): RuntimeResponse | undefined {
    if (request.id.length > 128)
      throw new HearthRuntimeError(
        'REMOTE_REQUEST_INVALID',
        'Remote operation IDs cannot exceed 128 characters.',
      );
    const hash = createHash('sha256')
      .update(JSON.stringify({ method: request.method, params: request.params }))
      .digest('hex');
    const existing = this.database
      .prepare('SELECT request_hash, response_json FROM operation_receipts WHERE id = ?')
      .get(request.id) as Receipt | undefined;
    if (existing) {
      if (existing.request_hash !== hash)
        throw new HearthRuntimeError(
          'REMOTE_OPERATION_CONFLICT',
          'This operation ID belongs to a different request.',
        );
      if (existing.response_json) return JSON.parse(existing.response_json) as RuntimeResponse;
      throw new HearthRuntimeError(
        'REMOTE_OUTCOME_UNKNOWN',
        'This operation is pending or its outcome was not recorded. Reconcile host state before retrying.',
        false,
        undefined,
        { operationId: request.id },
      );
    }
    this.database
      .prepare('DELETE FROM operation_receipts WHERE created_at < ? AND response_json IS NOT NULL')
      .run(Date.now() - 30 * 86400_000);
    const { count } = this.database
      .prepare('SELECT COUNT(*) AS count FROM operation_receipts')
      .get() as { count: number };
    if (count >= 100_000)
      throw new HearthRuntimeError(
        'REMOTE_RECEIPT_LIMIT',
        'The host operation receipt limit has been reached.',
      );
    this.database
      .prepare('INSERT INTO operation_receipts(id, request_hash, created_at) VALUES (?, ?, ?)')
      .run(request.id, hash, Date.now());
    return undefined;
  }
  complete(response: RuntimeResponse): void {
    const json = serializeRemoteValue(response);
    if (Buffer.byteLength(json) > 8 * 1024 * 1024)
      throw new HearthRuntimeError(
        'REMOTE_RESULT_TOO_LARGE',
        'Remote operation result exceeds its size limit.',
      );
    const result = this.database
      .prepare(
        'UPDATE operation_receipts SET response_json = ? WHERE id = ? AND response_json IS NULL',
      )
      .run(json, response.id);
    if (result.changes !== 1) throw new Error('Remote operation receipt was not pending.');
  }
  appendEvent(envelope: RuntimeEventEnvelope): void {
    const json = serializeRemoteValue(envelope);
    const bytes = Buffer.byteLength(json);
    if (bytes > 8 * 1024 * 1024) return;
    this.database
      .prepare('INSERT INTO relay_events(envelope_json, bytes) VALUES (?, ?)')
      .run(json, bytes);
    this.journalBytes += bytes;
    this.journalCount++;
    // Prune in bounded batches instead of scanning the whole journal for every streamed delta.
    while (this.journalBytes > 64 * 1024 * 1024 || this.journalCount > 100_000) {
      const rows = this.database
        .prepare('SELECT sequence, bytes FROM relay_events ORDER BY sequence LIMIT 256')
        .all() as { sequence: number; bytes: number }[];
      if (!rows.length) break;
      this.database
        .prepare('DELETE FROM relay_events WHERE sequence <= ?')
        .run(rows.at(-1)!.sequence);
      this.journalBytes -= rows.reduce((sum, row) => sum + row.bytes, 0);
      this.journalCount -= rows.length;
    }
  }
  readEvents(incarnation: string, after: number): RuntimeEventEnvelope[] {
    const rows = this.database
      .prepare(
        "SELECT envelope_json FROM relay_events WHERE json_extract(envelope_json, '$.runtimeInstanceId') = ? AND CAST(json_extract(envelope_json, '$.sequence') AS INTEGER) > ? ORDER BY CAST(json_extract(envelope_json, '$.sequence') AS INTEGER) LIMIT 32",
      )
      .all(incarnation, after) as { envelope_json: string }[];
    return rows.map((row) => JSON.parse(row.envelope_json) as RuntimeEventEnvelope);
  }
  close(): void {
    this.database.close();
  }
}
