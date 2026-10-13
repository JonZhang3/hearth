import { pathToFileURL } from 'node:url';

// CLI process.exit and stdout interception stay isolated from the application Runtime.
const startupTimeout = setTimeout(() => process.exit(1), 30_000);
process.parentPort?.once('message', (event) => {
  clearTimeout(startupTimeout);
  const { entry, args } = event.data as { entry: string; args: string[] };
  process.argv = [process.execPath, entry, ...args];
  void import(/* @vite-ignore */ pathToFileURL(entry).href).catch((error: unknown) => {
    console.error(error);
    process.exit(1);
  });
});
process.parentPort?.postMessage({ type: 'skills.cli.ready' });
