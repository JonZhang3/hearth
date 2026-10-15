import { Worker } from 'node:worker_threads';

export interface StoredTurnDiff {
  path: string;
  state: 'text' | 'patch' | 'missing';
  original?: string;
  modified?: string;
  patch?: string;
  additions?: number;
  deletions?: number;
}

// Built-ins only: the worker remains self-contained in both the Electron bundle and SSH relay.
const source = String.raw`
const { parentPort, workerData } = require('node:worker_threads');
const { DatabaseSync } = require('node:sqlite');
const { createHash } = require('node:crypto');
const { gzipSync, gunzipSync } = require('node:zlib');
const db = new DatabaseSync(workerData);
db.exec('PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON');
db.exec('CREATE TABLE IF NOT EXISTS blobs (hash TEXT PRIMARY KEY, bytes BLOB NOT NULL, raw_size INTEGER NOT NULL); CREATE TABLE IF NOT EXISTS turns (workspace TEXT NOT NULL, thread TEXT NOT NULL, turn TEXT NOT NULL, time INTEGER NOT NULL, PRIMARY KEY(thread,turn)); CREATE TABLE IF NOT EXISTS files (thread TEXT NOT NULL, turn TEXT NOT NULL, path TEXT NOT NULL, hash TEXT NOT NULL, summary TEXT NOT NULL, PRIMARY KEY(thread,turn,path), FOREIGN KEY(thread,turn) REFERENCES turns(thread,turn) ON DELETE CASCADE);');
function read(thread,turn,path) {
 const row=db.prepare('SELECT b.* FROM files f JOIN blobs b ON b.hash=f.hash WHERE f.thread=? AND f.turn=? AND f.path=?').get(thread,turn,path);
 if(!row || row.raw_size>12000000) return null;
 const raw=gunzipSync(row.bytes,{maxOutputLength:12000000});
 if(createHash('sha256').update(raw).digest('hex')!==row.hash) throw Error('Snapshot checksum mismatch');
 return JSON.parse(raw.toString());
}
parentPort.on('message', ({id,op,args})=>{try {
 let value=null;
 if(op==='read') value=read(args.thread,args.turn,args.path);
 if(op==='list') value=db.prepare('SELECT summary FROM files WHERE thread=? AND turn=? ORDER BY path').all(args.thread,args.turn).map(r=>JSON.parse(r.summary));
 if(op==='record') {
  const encoded=(args.files||[args.file]).map(file=>{
   const raw=Buffer.from(JSON.stringify(file));
   if(raw.length>12000000) throw Error('Snapshot exceeds size limit');
   return {raw,hash:createHash('sha256').update(raw).digest('hex'),bytes:gzipSync(raw,{level:1}),file};
  });
  db.exec('BEGIN IMMEDIATE');
  try {
   db.prepare('INSERT OR IGNORE INTO turns VALUES (?,?,?,?)').run(args.workspace,args.thread,args.turn,args.capturedAt);
   for(const {raw,hash,bytes,file} of encoded){
    const summary=JSON.stringify({path:file.path,state:file.state,additions:file.additions,deletions:file.deletions});
    db.prepare('INSERT OR IGNORE INTO blobs VALUES (?,?,?)').run(hash,bytes,raw.length);
    db.prepare('INSERT INTO files VALUES (?,?,?,?,?) ON CONFLICT(thread,turn,path) DO UPDATE SET hash=excluded.hash,summary=excluded.summary').run(args.thread,args.turn,file.path,hash,summary);
   }
   db.prepare('DELETE FROM turns WHERE time < ?').run(args.now-100*86400000);
   const size=()=>db.prepare('SELECT COALESCE(SUM(b.raw_size),0) AS size FROM files f JOIN turns t ON t.thread=f.thread AND t.turn=f.turn JOIN blobs b ON b.hash=f.hash WHERE t.workspace=?').get(args.workspace).size;
   if(size()>1073741824) {
    const oldest=db.prepare('SELECT thread,turn FROM turns WHERE workspace=? AND NOT(thread=? AND turn=?) ORDER BY time').all(args.workspace,args.thread,args.turn);
    for(const row of oldest){ if(size()<=943718400)break; db.prepare('DELETE FROM turns WHERE thread=? AND turn=?').run(row.thread,row.turn); }
   }
   db.exec('DELETE FROM blobs WHERE hash NOT IN (SELECT hash FROM files)');
   db.exec('COMMIT');
  }catch(error){db.exec('ROLLBACK');throw error;}
 }
 if(op==='delete'){db.prepare('DELETE FROM turns WHERE thread=?').run(args.thread);db.exec('DELETE FROM blobs WHERE hash NOT IN (SELECT hash FROM files)');}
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
  private readonly path: string;
  constructor(path: string) {
    this.path = path;
  }
  private request<T>(op: string, args: unknown): Promise<T> {
    if (!this.worker) {
      this.worker = new Worker(source, { eval: true, workerData: this.path });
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
