/** Embedded in the storage worker so packaged and remote runtimes use identical capture rules. */
export const turnSnapshotWorkerSource = String.raw`
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const excluded = new Set([
  '.git',
  '.cache',
  '__pycache__',
  'node_modules',
  'dist',
  'build',
  '.next',
  'target',
  '.venv',
  '.wrangler',
]);
db.exec(
  'CREATE TABLE IF NOT EXISTS captures (thread TEXT NOT NULL, turn TEXT NOT NULL, workspace TEXT NOT NULL, root TEXT NOT NULL, meta TEXT NOT NULL, PRIMARY KEY(thread,turn)); CREATE TABLE IF NOT EXISTS baselines (thread TEXT NOT NULL, turn TEXT NOT NULL, path TEXT NOT NULL, hash TEXT NOT NULL, PRIMARY KEY(thread,turn,path));',
);
// Coverage is local capture state, never part of the public summary.
if (
  !db
    .prepare('PRAGMA table_info(captures)')
    .all()
    .some((column) => column.name === 'coverage')
)
  db.exec('ALTER TABLE captures ADD COLUMN coverage TEXT');
function captureMeta(thread, turn) {
  const row = db
    .prepare('SELECT meta FROM captures WHERE thread=? AND turn=?')
    .get(thread, turn);
  return row ? JSON.parse(row.meta) : null;
}
function putMeta(thread, turn, meta) {
  db.prepare('UPDATE captures SET meta=? WHERE thread=? AND turn=?').run(
    JSON.stringify(meta),
    thread,
    turn,
  );
}
function blob(value) {
  const raw = Buffer.from(JSON.stringify(value));
  const hash = createHash('sha256').update(raw).digest('hex');
  db.prepare('INSERT OR IGNORE INTO blobs VALUES (?,?,?)').run(
    hash,
    gzipSync(raw, { level: 1 }),
    raw.length,
  );
  return hash;
}
function readBlob(hash) {
  const row = db.prepare('SELECT * FROM blobs WHERE hash=?').get(hash);
  if (!row || row.raw_size > 12000000) throw Error('Missing snapshot content');
  const raw = gunzipSync(row.bytes, { maxOutputLength: 12000000 });
  if (createHash('sha256').update(raw).digest('hex') !== hash)
    throw Error('Snapshot checksum mismatch');
  return JSON.parse(raw.toString());
}
function scan(root, baselinePaths = [], captureExcluded = false) {
  const files = new Map(),
    reasons = new Set(),
    unknown = new Set();
  let truncatedAfter;
  let names = [],
    total = 0,
    hashedBytes = 0;
  const MAX_FILES = 100000,
    MAX_TEXT = 256 * 1024 * 1024;
  let git = false;
  try {
    const inside = execFileSync(
      'git',
      ['-C', root, 'rev-parse', '--is-inside-work-tree'],
      {
        stdio: ['ignore', 'pipe', 'ignore'],
        timeout: 10000,
      },
    );
    git = inside.toString().trim() === 'true';
  } catch {}
  const safePath = (relative) => {
    if (
      path.isAbsolute(relative) ||
      relative.length > 4096 ||
      relative.startsWith('\\\\') ||
      /^[A-Za-z]:/.test(relative) ||
      relative.split(/[\\/]/).some((part) => part === '..' || part === '.git')
    )
      return false;
    let parent = root;
    for (const part of relative.split('/').filter(Boolean)) {
      parent = path.join(parent, part);
      try {
        if (fs.lstatSync(parent).isSymbolicLink()) return false;
      } catch {
        break;
      }
    }
    return true;
  };
  const visit = (dir, prefix = '') => {
    let entries;
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true });
    } catch {
      reasons.add('unreadable');
      unknown.add(prefix);
      return;
    }
    for (const entry of entries) {
      const relative = prefix + entry.name;
      if (
        excluded.has(entry.name) ||
        ['.DS_Store', 'Thumbs.db', 'desktop.ini'].includes(entry.name) ||
        entry.name.startsWith('._') ||
        entry.name.startsWith('.hearth-write-')
      ) {
        if (captureExcluded)
          files.set(relative + (entry.isDirectory() ? '/' : ''), {
            kind: 'excluded',
          });
        continue;
      }
      if (names.length >= MAX_FILES) {
        reasons.add('file-limit');
        unknown.add(relative + (entry.isDirectory() ? '/' : ''));
        continue;
      }
      if (entry.isDirectory())
        visit(path.join(dir, entry.name), relative + '/');
      else names.push(relative);
    }
  };
  const listGit = (dir, prefix = '') => {
    try {
      const listed = execFileSync(
        'git',
        [
          '-C',
          dir,
          'ls-files',
          '--cached',
          '--others',
          '--exclude-standard',
          '-z',
        ],
        { encoding: 'utf8', maxBuffer: 32 * 1024 * 1024, timeout: 30000 },
      )
        .split('\0')
        .filter(Boolean);
      if (captureExcluded) {
        const ignored = execFileSync(
          'git',
          [
            '-C',
            dir,
            'ls-files',
            '--others',
            '--ignored',
            '--exclude-standard',
            '--directory',
            '--no-empty-directory',
            '-z',
          ],
          { encoding: 'utf8', maxBuffer: 32 * 1024 * 1024, timeout: 30000 },
        )
          .split('\0')
          .filter(Boolean);
        for (const name of ignored.slice(0, MAX_FILES))
          files.set(prefix + name, { kind: 'excluded' });
        if (ignored.length > MAX_FILES) {
          reasons.add('file-limit');
          for (const name of ignored.slice(MAX_FILES))
            unknown.add(prefix + name);
        }
      }
      for (const name of listed) {
        const relative = prefix + name.replace(/\/$/, '');
        if (names.length >= MAX_FILES) {
          reasons.add('file-limit');
          unknown.add(relative);
          unknown.add(relative + '/');
          continue;
        }
        // Gitlinks and embedded repositories need their own listing and ignore scope.
        if (safePath(relative)) {
          try {
            if (fs.lstatSync(path.join(root, relative)).isDirectory()) {
              const directory = path.join(root, relative);
              let nested = false;
              try {
                nested =
                  execFileSync(
                    'git',
                    ['-C', directory, 'rev-parse', '--show-prefix'],
                    {
                      encoding: 'utf8',
                      timeout: 10000,
                      stdio: ['ignore', 'pipe', 'ignore'],
                    },
                  ).trim() === '';
              } catch {}
              if (nested) listGit(directory, relative + '/');
              else visit(directory, relative + '/');
              continue;
            }
          } catch {}
        }
        names.push(relative);
      }
    } catch {
      reasons.add('scan-failed');
      unknown.add(prefix);
    }
  };
  if (git) listGit(root);
  else visit(root);
  // A changed ignore rule must not turn an existing baseline file into a deletion.
  names = [...new Set([...baselinePaths, ...names])].sort();
  if (names.length > MAX_FILES) {
    truncatedAfter = names[MAX_FILES - 1];
    names = names.slice(0, MAX_FILES);
    reasons.add('file-limit');
  }
  for (const relative of names) {
    if (
      relative.length > 4096 ||
      relative.startsWith('\\') ||
      /^[A-Za-z]:/.test(relative) ||
      relative.split(/[\\/]/).includes('..')
    ) {
      reasons.add('unsupported-path');
      unknown.add(relative);
      continue;
    }
    if (
      path.isAbsolute(relative) ||
      relative.split('/').some((p) => p === '..' || p === '.git')
    )
      continue;
    const absolute = path.join(root, relative);
    try {
      // Never traverse a symlink parent, including one replaced during the scan.
      let parent = root,
        safe = true;
      for (const part of relative.split('/').slice(0, -1)) {
        parent = path.join(parent, part);
        if (fs.lstatSync(parent).isSymbolicLink()) {
          safe = false;
          break;
        }
      }
      if (!safe) {
        reasons.add('unreadable');
        unknown.add(relative);
        continue;
      }
      const stat = fs.lstatSync(absolute);
      if (stat.isDirectory()) continue;
      let entry = {
        mode: stat.mode & 4095,
        kind: stat.isSymbolicLink() ? 'symlink' : 'file',
      };
      if (stat.isSymbolicLink()) {
        entry.hash = createHash('sha256')
          .update(fs.readlinkSync(absolute))
          .digest('hex');
      } else if (stat.isFile()) {
        const fd = fs.openSync(
          absolute,
          fs.constants.O_RDONLY | (fs.constants.O_NOFOLLOW || 0),
        );
        try {
          const before = fs.fstatSync(fd),
            hash = createHash('sha256'),
            chunks = [];
          if (
            before.size > 64 * 1024 * 1024 ||
            hashedBytes + before.size > 512 * 1024 * 1024
          ) {
            files.set(relative, {
              ...entry,
              hash:
                'opaque:' +
                before.size +
                ':' +
                before.mtimeMs +
                ':' +
                before.ctimeMs,
              reason: 'hash-limit',
            });
            reasons.add('hash-limit');
            continue;
          }
          const keep =
            before.size <= 1000000 && total + before.size <= MAX_TEXT;
          const buffer = Buffer.alloc(65536);
          let count,
            readBytes = 0;
          while (
            (count = fs.readSync(fd, buffer, 0, buffer.length, null)) > 0
          ) {
            readBytes += count;
            if (readBytes > 64 * 1024 * 1024)
              throw Error('File changed during capture');
            hash.update(buffer.subarray(0, count));
            if (keep) chunks.push(Buffer.from(buffer.subarray(0, count)));
          }
          hashedBytes += readBytes;
          entry.hash = hash.digest('hex');
          const after = fs.lstatSync(absolute);
          if (
            before.mtimeMs !== after.mtimeMs ||
            before.ctimeMs !== after.ctimeMs ||
            before.size !== after.size ||
            before.ino !== after.ino ||
            before.dev !== after.dev
          ) {
            entry.hash = undefined;
            reasons.add('unstable');
          }
          if (keep && entry.hash) {
            const bytes = Buffer.concat(chunks);
            try {
              if (bytes.includes(0)) throw Error();
              entry.text = new TextDecoder('utf-8', {
                fatal: true,
                ignoreBOM: true,
              }).decode(bytes);
              total += bytes.length;
            } catch {
              entry.reason = 'binary';
            }
          } else
            entry.reason =
              before.size > 1000000 ? 'file-too-large' : 'text-limit';
        } finally {
          fs.closeSync(fd);
        }
      } else {
        entry.reason = 'unsupported';
      }
      files.set(relative, entry);
    } catch (error) {
      // A replaced parent directory makes its former children absent as well.
      if (error.code !== 'ENOENT' && error.code !== 'ENOTDIR') {
        files.set(relative, { kind: 'unknown', reason: 'unreadable' });
        reasons.add('unreadable');
        unknown.add(relative);
      }
    }
  }
  return {
    files,
    reasons: [...reasons],
    coverage: { unknown: [...unknown], truncatedAfter, git },
  };
}
function absenceKnown(coverage, name) {
  return (
    coverage &&
    !(
      coverage.truncatedAfter !== undefined && name > coverage.truncatedAfter
    ) &&
    !coverage.unknown.some(
      (scope) =>
        scope === '' ||
        scope === name ||
        (scope.endsWith('/') && name.startsWith(scope)),
    )
  );
}
function snapshotOperation(op, args) {
  if (op === 'capture.meta') return captureMeta(args.thread, args.turn);
  if (op === 'capture.recover') {
    for (const row of db.prepare('SELECT * FROM captures').all()) {
      const meta = JSON.parse(row.meta);
      if (meta.phase !== 'settled') {
        putMeta(row.thread, row.turn, {
          ...meta,
          phase: 'settled',
          reasons: [...new Set([...meta.reasons, 'interrupted-capture'])],
          revision: meta.revision + 1,
        });
      }
    }
    db.exec('DELETE FROM baselines');
    return null;
  }
  if (op === 'capture.begin') {
    if (captureMeta(args.thread, args.turn)) return null;
    const snapshot = scan(args.root, [], true);
    const overlapping = db
      .prepare('SELECT * FROM captures WHERE workspace=?')
      .all(args.workspace)
      .filter((row) => JSON.parse(row.meta).phase !== 'settled');
    const meta = {
      phase: 'collecting',
      source: 'snapshot',
      reasons: snapshot.reasons,
      overlap: overlapping.length > 0,
      revision: 1,
      startedAt: Date.now(),
    };
    db.exec('BEGIN IMMEDIATE');
    try {
      for (const row of overlapping)
        putMeta(row.thread, row.turn, {
          ...JSON.parse(row.meta),
          overlap: true,
        });
      db.prepare(
        'INSERT INTO captures (thread,turn,workspace,root,meta,coverage) VALUES (?,?,?,?,?,?)',
      ).run(
        args.thread,
        args.turn,
        args.workspace,
        args.root,
        JSON.stringify(meta),
        JSON.stringify(snapshot.coverage),
      );
      const insert = db.prepare('INSERT INTO baselines VALUES (?,?,?,?)');
      const required = [...snapshot.files.values()].reduce(
        (sum, entry) => sum + Buffer.byteLength(JSON.stringify(entry)),
        0,
      );
      reclaimHistory(args.workspace, args.thread, args.turn, required);
      let retained = workspaceSize(args.workspace);
      for (const [name, entry] of snapshot.files) {
        const size = Buffer.byteLength(JSON.stringify(entry));
        if (retained + size > MAX_STORAGE) {
          delete entry.text;
          entry.reason = 'storage-limit';
          if (!meta.reasons.includes('storage-limit'))
            meta.reasons.push('storage-limit');
        }
        retained += Buffer.byteLength(JSON.stringify(entry));
        insert.run(args.thread, args.turn, name, blob(entry));
      }
      putMeta(args.thread, args.turn, meta);
      db.exec(
        'DELETE FROM blobs WHERE hash NOT IN (SELECT hash FROM files UNION SELECT hash FROM baselines)',
      );
      db.exec('COMMIT');
    } catch (error) {
      db.exec('ROLLBACK');
      throw error;
    }
    return null;
  }
  if (op === 'capture.bind') {
    if (args.from === args.turn) return null;
    db.exec('BEGIN IMMEDIATE');
    try {
      db.prepare('UPDATE captures SET turn=? WHERE thread=? AND turn=?').run(
        args.turn,
        args.thread,
        args.from,
      );
      db.prepare('UPDATE baselines SET turn=? WHERE thread=? AND turn=?').run(
        args.turn,
        args.thread,
        args.from,
      );
      db.exec('COMMIT');
    } catch (error) {
      db.exec('ROLLBACK');
      throw error;
    }
    return null;
  }
  if (op === 'capture.end') {
    const row = db
      .prepare('SELECT * FROM captures WHERE thread=? AND turn=?')
      .get(args.thread, args.turn);
    if (!row) return null;
    const meta = JSON.parse(row.meta);
    if (meta.phase === 'settled') return null;
    putMeta(args.thread, args.turn, { ...meta, phase: 'finalizing' });
    const before = new Map(
        db
          .prepare('SELECT path,hash FROM baselines WHERE thread=? AND turn=?')
          .all(args.thread, args.turn)
          .map((row) => [row.path, readBlob(row.hash)]),
      ),
      after = scan(
        row.root,
        [...before.keys()].filter(
          (name) => before.get(name).kind !== 'excluded',
        ),
      );
    const coverage = row.coverage ? JSON.parse(row.coverage) : null;
    // Normalize both boundaries together if either belongs to Git, including init/removal mid-turn.
    // Raw snapshot modes preserve full permissions when neither boundary belongs to Git.
    const mode = (entry) => {
      if (!entry) return undefined;
      if ((coverage?.git || after.coverage.git) && entry.kind === 'file')
        return entry.mode & 0o100 ? 0o755 : 0o644;
      return entry.mode;
    };
    const reasons = [...new Set([...meta.reasons, ...after.reasons])],
      files = [];
    const observed = new Set([...before.keys(), ...after.files.keys()]);
    const excludedBefore = (name) => {
      const parts = name.split('/');
      return (
        before.get(name)?.kind === 'excluded' ||
        parts
          .slice(0, -1)
          .some(
            (_, index) =>
              before.get(parts.slice(0, index + 1).join('/') + '/')?.kind ===
              'excluded',
          )
      );
    };
    for (const name of observed) {
      const old = before.get(name),
        next = after.files.get(name);
      if (old?.kind === 'excluded' && !next) continue;
      const wasExcluded = excludedBefore(name);
      if (wasExcluded) {
        // A newly visible path has no captured pre-image, even if enumeration succeeded.
        if (!reasons.includes('scope-changed')) reasons.push('scope-changed');
        files.push({
          path: name,
          state: 'missing',
          modifiedExists: true,
          modifiedMode: mode(next),
        });
        continue;
      }
      if (
        old &&
        next &&
        old.hash &&
        old.hash === next.hash &&
        mode(old) === mode(next) &&
        old.kind === next.kind
      )
        continue;
      const file = {
        path: name,
        state: 'missing',
        originalExists: old
          ? true
          : absenceKnown(coverage, name)
            ? false
            : undefined,
        modifiedExists: next
          ? true
          : absenceKnown(after.coverage, name)
            ? false
            : undefined,
        originalMode: mode(old),
        modifiedMode: mode(next),
      };
      // Absence is trustworthy only when enumeration completed on that side.
      const oldKnown = old
        ? typeof old.text === 'string'
        : absenceKnown(coverage, name);
      const nextKnown = next
        ? typeof next.text === 'string'
        : absenceKnown(after.coverage, name);
      if (oldKnown && nextKnown) {
        file.state = 'text';
        file.original = old?.text ?? '';
        file.modified = next?.text ?? '';
      } else if (old?.hash && old.hash === next?.hash) {
        file.state = 'patch';
        file.patch = '';
        file.additions = 0;
        file.deletions = 0;
      }
      if (file.state !== 'text') {
        const evidence = read(args.thread, args.turn, name);
        const matches = (entry, text, absenceKnown) =>
          typeof text === 'string' &&
          (entry
            ? entry.kind === 'file' &&
              entry.hash === createHash('sha256').update(text).digest('hex')
            : absenceKnown && text === '');
        // Retain tool contents only when both ends agree with the actual workspace boundary.
        if (
          evidence?.state === 'text' &&
          matches(old, evidence.original, absenceKnown(coverage, name)) &&
          matches(next, evidence.modified, absenceKnown(after.coverage, name))
        ) {
          file.state = 'text';
          file.original = evidence.original;
          file.modified = evidence.modified;
        }
      }
      files.push(file);
    }
    // Supplement only paths whose own boundary coverage is unknown. Unrelated scan failures
    // cannot turn a confirmed absence into a change or revive a temporary file.
    for (const { path: name } of db
      .prepare('SELECT path FROM files WHERE thread=? AND turn=?')
      .all(args.thread, args.turn)) {
      if (
        observed.has(name) ||
        (absenceKnown(coverage, name) && absenceKnown(after.coverage, name))
      )
        continue;
      if (excludedBefore(name)) continue;
      const evidence = read(args.thread, args.turn, name);
      if (evidence) files.push(evidence);
    }
    return {
      files,
      meta: { ...meta, phase: 'settled', reasons, revision: meta.revision + 1 },
    };
  }
  if (op === 'capture.fail') {
    const meta = captureMeta(args.thread, args.turn);
    if (meta)
      putMeta(args.thread, args.turn, {
        ...meta,
        phase: 'settled',
        reasons: [...new Set([...meta.reasons, 'capture-failed'])],
        revision: meta.revision + 1,
      });
    db.prepare('DELETE FROM baselines WHERE thread=? AND turn=?').run(
      args.thread,
      args.turn,
    );
    return null;
  }
}
`;
