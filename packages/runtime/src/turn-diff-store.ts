import { Worker } from 'node:worker_threads';
import { turnSnapshotWorkerSource } from './turn-snapshot-worker.ts';

export interface StoredTurnDiff {
  path: string;
  state: 'text' | 'patch' | 'missing';
  originalExists?: boolean;
  modifiedExists?: boolean;
  originalMode?: number;
  modifiedMode?: number;
  original?: string;
  modified?: string;
  patch?: string;
  additions?: number;
  deletions?: number;
}

export interface TurnCaptureMetadata {
  phase: 'collecting' | 'finalizing' | 'settled';
  source: 'snapshot';
  reasons: string[];
  overlap: boolean;
  revision: number;
  startedAt: number;
}

// Built-ins only: the worker remains self-contained in both the Electron bundle and SSH relay.
const source = String.raw`
const { parentPort, workerData } = require('node:worker_threads');
const { DatabaseSync } = require('node:sqlite');
const { createHash } = require('node:crypto');
const { gzipSync, gunzipSync } = require('node:zlib');
const db = new DatabaseSync(workerData.path);
const MAX_STORAGE = workerData.maxStorageBytes;
const GC_TARGET = workerData.gcTargetBytes;
db.exec('PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON');
db.exec('CREATE TABLE IF NOT EXISTS blobs (hash TEXT PRIMARY KEY, bytes BLOB NOT NULL, raw_size INTEGER NOT NULL); CREATE TABLE IF NOT EXISTS turns (workspace TEXT NOT NULL, thread TEXT NOT NULL, turn TEXT NOT NULL, time INTEGER NOT NULL, PRIMARY KEY(thread,turn)); CREATE TABLE IF NOT EXISTS files (thread TEXT NOT NULL, turn TEXT NOT NULL, path TEXT NOT NULL, hash TEXT NOT NULL, summary TEXT NOT NULL, PRIMARY KEY(thread,turn,path), FOREIGN KEY(thread,turn) REFERENCES turns(thread,turn) ON DELETE CASCADE);');
function workspaceSize(workspace, thread = '', turn = '') {
  return db
    .prepare(
      'SELECT COALESCE(SUM(raw_size),0) AS size FROM blobs WHERE hash IN (SELECT f.hash FROM files f JOIN turns t ON t.thread=f.thread AND t.turn=f.turn WHERE t.workspace=? AND NOT(f.thread=? AND f.turn=?) UNION SELECT b.hash FROM baselines b JOIN captures c ON c.thread=b.thread AND c.turn=b.turn WHERE c.workspace=? AND NOT(b.thread=? AND b.turn=?))',
    )
    .get(workspace, thread, turn, workspace, thread, turn).size;
}
// Reclaim settled history before dropping live text. Active baselines are never eviction candidates.
function reclaimHistory(
  workspace,
  thread,
  turn,
  required,
  replacing = false,
  now = Date.now(),
) {
  db.prepare(
    "DELETE FROM turns WHERE workspace=? AND time < ? AND NOT(thread=? AND turn=?) AND NOT EXISTS (SELECT 1 FROM captures c WHERE c.thread=turns.thread AND c.turn=turns.turn AND json_extract(c.meta,'$.phase')!='settled')",
  ).run(workspace, now - 100 * 86400000, thread, turn);
  db.prepare(
    "DELETE FROM captures WHERE workspace=? AND json_extract(meta,'$.phase')='settled' AND json_extract(meta,'$.startedAt') < ?",
  ).run(workspace, now - 100 * 86400000);
  const size = () =>
    workspaceSize(workspace, replacing ? thread : '', replacing ? turn : '');
  if (size() + required > MAX_STORAGE) {
    const oldest = db
      .prepare(
        "SELECT t.thread,t.turn FROM turns t WHERE t.workspace=? AND NOT(t.thread=? AND t.turn=?) AND NOT EXISTS (SELECT 1 FROM captures c WHERE c.thread=t.thread AND c.turn=t.turn AND json_extract(c.meta,'$.phase')!='settled') ORDER BY t.time,t.thread,t.turn",
      )
      .all(workspace, thread, turn);
    for (const row of oldest) {
      if (size() + required <= GC_TARGET) break;
      db.prepare('DELETE FROM turns WHERE thread=? AND turn=?').run(
        row.thread,
        row.turn,
      );
      const meta = captureMeta(row.thread, row.turn);
      if (meta)
        putMeta(row.thread, row.turn, {
          ...meta,
          reasons: [...new Set([...meta.reasons, 'retention-limit'])],
          revision: meta.revision + 1,
        });
    }
  }
}
${turnSnapshotWorkerSource}
function read(thread,turn,path) {
 const row=db.prepare('SELECT b.* FROM files f JOIN blobs b ON b.hash=f.hash WHERE f.thread=? AND f.turn=? AND f.path=?').get(thread,turn,path);
 if(!row || row.raw_size>12000000) return null;
 const raw=gunzipSync(row.bytes,{maxOutputLength:12000000});
 if(createHash('sha256').update(raw).digest('hex')!==row.hash) throw Error('Snapshot checksum mismatch');
 return JSON.parse(raw.toString());
}
parentPort.on('message', ({id,op,args})=>{try {
 let value=null;
 if(op.startsWith('capture.')) value=snapshotOperation(op,args);
 if(op==='read') value=read(args.thread,args.turn,args.path);
 if(op==='list') value=db.prepare('SELECT summary FROM files WHERE thread=? AND turn=? ORDER BY path').all(args.thread,args.turn).map(r=>JSON.parse(r.summary));
 if(op==='record') {
  const meta=captureMeta(args.thread,args.turn);
  if(args.fillMissing){
   if(meta?.phase!=='settled'){parentPort.postMessage({id,value:null});return;}
   // Only enrich known unavailable files; never revive reverted paths or replace snapshots.
   args.files=args.files.filter(file=>file.state==='patch' && file.patch?.trim() && read(args.thread,args.turn,file.path)?.state==='missing');
   if(!args.files.length){parentPort.postMessage({id,value:null});return;}
  }else if(meta?.phase==='settled' && !args.meta){parentPort.postMessage({id,value:null});return;}
  db.exec('BEGIN IMMEDIATE');
  try {
   const incoming=args.files||[args.file];
   const required=incoming.reduce((sum,file)=>sum+Buffer.byteLength(JSON.stringify(file)),0);
   reclaimHistory(args.workspace,args.thread,args.turn,required,!!args.meta,args.now);
   let remaining=MAX_STORAGE-(args.meta?workspaceSize(args.workspace,args.thread,args.turn):0);
   const encoded=incoming.map(file=>{
    let raw=Buffer.from(JSON.stringify(file));
    if(args.meta && raw.length>remaining){file={path:file.path,state:'missing'};raw=Buffer.from(JSON.stringify(file));args.meta.reasons=[...new Set([...args.meta.reasons,'storage-limit'])];}
    remaining-=raw.length;
    if(raw.length>12000000) throw Error('Snapshot exceeds size limit');
    return {raw,hash:createHash('sha256').update(raw).digest('hex'),bytes:gzipSync(raw,{level:1}),file};
   });
   db.prepare('INSERT OR IGNORE INTO turns VALUES (?,?,?,?)').run(args.workspace,args.thread,args.turn,args.capturedAt);
   if(args.meta)db.prepare('DELETE FROM files WHERE thread=? AND turn=?').run(args.thread,args.turn);
   for(const {raw,hash,bytes,file} of encoded){
    const summary=JSON.stringify({path:file.path,state:file.state,additions:file.additions,deletions:file.deletions});
    db.prepare('INSERT OR IGNORE INTO blobs VALUES (?,?,?)').run(hash,bytes,raw.length);
    db.prepare('INSERT INTO files VALUES (?,?,?,?,?) ON CONFLICT(thread,turn,path) DO UPDATE SET hash=excluded.hash,summary=excluded.summary').run(args.thread,args.turn,file.path,hash,summary);
   }
   if(args.meta){putMeta(args.thread,args.turn,args.meta);db.prepare('DELETE FROM baselines WHERE thread=? AND turn=?').run(args.thread,args.turn);}
   if(args.fillMissing)putMeta(args.thread,args.turn,{...meta,reasons:[...new Set([...meta.reasons,'provider-fallback'])],revision:meta.revision+1});
   db.exec('DELETE FROM blobs WHERE hash NOT IN (SELECT hash FROM files UNION SELECT hash FROM baselines)');
   db.exec('COMMIT');
  }catch(error){db.exec('ROLLBACK');throw error;}
 }
 if(op==='delete'){db.prepare('DELETE FROM baselines WHERE thread=?').run(args.thread);db.prepare('DELETE FROM captures WHERE thread=?').run(args.thread);db.prepare('DELETE FROM turns WHERE thread=?').run(args.thread);db.exec('DELETE FROM blobs WHERE hash NOT IN (SELECT hash FROM files UNION SELECT hash FROM baselines)');}
 if(op==='close'){db.close();parentPort.postMessage({id,value:null});parentPort.close();return;}
 parentPort.postMessage({id,value});
}catch(error){parentPort.postMessage({id,error:String(error)});}});
`;

/** Owns compressed historical content off the Runtime event loop. No Renderer holds the database. */
export class TurnDiffStore {
  private worker?: Worker;
  private sequence = 0;
  private pending = new Map<
    number,
    { resolve(value: unknown): void; reject(error: Error): void }
  >();
  private readonly workerData: { path: string; maxStorageBytes: number; gcTargetBytes: number };
  constructor(path: string, options: { maxStorageBytes?: number; gcTargetBytes?: number } = {}) {
    const maxStorageBytes = options.maxStorageBytes ?? 1073741824;
    const gcTargetBytes = Math.min(options.gcTargetBytes ?? 943718400, maxStorageBytes);
    if (
      !Number.isSafeInteger(maxStorageBytes) ||
      maxStorageBytes <= 0 ||
      !Number.isSafeInteger(gcTargetBytes) ||
      gcTargetBytes <= 0
    )
      throw new Error('Invalid turn diff storage limits');
    this.workerData = { path, maxStorageBytes, gcTargetBytes };
  }
  private request<T>(op: string, args: unknown): Promise<T> {
    if (!this.worker) {
      this.worker = new Worker(source, { eval: true, workerData: this.workerData });
      this.worker.unref();
      this.worker.on('message', ({ id, value, error }) => {
        const request = this.pending.get(id);
        this.pending.delete(id);
        if (error) request?.reject(new Error(error));
        else request?.resolve(value);
        if (!this.pending.size) this.worker?.unref();
      });
      const worker = this.worker;
      this.worker.on('exit', () => {
        if (this.worker !== worker) return;
        this.worker = undefined;
        for (const request of this.pending.values())
          request.reject(new Error('Turn diff worker exited'));
        this.pending.clear();
      });
      this.worker.on('error', (error) => {
        for (const request of this.pending.values())
          request.reject(error instanceof Error ? error : new Error(String(error)));
        this.pending.clear();
        this.worker = undefined;
      });
    }
    this.worker.ref();
    const id = ++this.sequence;
    return new Promise<T>((resolve, reject) => {
      this.pending.set(id, { resolve: (value) => resolve(value as T), reject });
      this.worker!.postMessage({ id, op, args });
    });
  }
  read(thread: string, turn: string, path: string): Promise<StoredTurnDiff | null> {
    return this.request('read', { thread, turn, path });
  }
  list(thread: string, turn: string): Promise<StoredTurnDiff[]> {
    return this.request('list', { thread, turn });
  }
  record(
    workspace: string,
    thread: string,
    turn: string,
    file: StoredTurnDiff,
    now: number,
  ): Promise<void> {
    return this.recordMany(workspace, thread, turn, [file], now);
  }
  recordMany(
    workspace: string,
    thread: string,
    turn: string,
    files: StoredTurnDiff[],
    capturedAt: number,
  ): Promise<void> {
    return this.request('record', { workspace, thread, turn, files, capturedAt, now: Date.now() });
  }
  /** Supplements unavailable settled files without changing the captured file set. */
  fillMissing(
    workspace: string,
    thread: string,
    turn: string,
    files: StoredTurnDiff[],
  ): Promise<void> {
    return this.request('record', {
      workspace,
      thread,
      turn,
      files,
      fillMissing: true,
      capturedAt: Date.now(),
      now: Date.now(),
    });
  }
  /** Captures the actual workspace before Provider execution, without touching its Git index. */
  begin(workspace: string, thread: string, turn: string, root: string): Promise<void> {
    return this.request('capture.begin', { workspace, thread, turn, root });
  }
  bind(thread: string, from: string, turn: string): Promise<void> {
    return this.request('capture.bind', { thread, from, turn });
  }
  metadata(thread: string, turn: string): Promise<TurnCaptureMetadata | null> {
    return this.request('capture.meta', { thread, turn });
  }
  finish(
    thread: string,
    turn: string,
  ): Promise<{ files: StoredTurnDiff[]; meta: TurnCaptureMetadata } | null> {
    return this.request('capture.end', { thread, turn });
  }
  fail(thread: string, turn: string): Promise<void> {
    return this.request('capture.fail', { thread, turn });
  }
  recover(): Promise<void> {
    return this.request('capture.recover', {});
  }
  replace(
    workspace: string,
    thread: string,
    turn: string,
    files: StoredTurnDiff[],
    meta: TurnCaptureMetadata,
  ): Promise<void> {
    return this.request('record', {
      workspace,
      thread,
      turn,
      files,
      meta,
      capturedAt: meta.startedAt,
      now: Date.now(),
    });
  }
  delete(thread: string): Promise<void> {
    return this.request('delete', { thread });
  }
  async close(): Promise<void> {
    if (this.worker) {
      await this.request('close', {});
      this.worker = undefined;
    }
  }
}
