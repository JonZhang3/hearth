import { whitespaceDiffOptions } from './diff-parse-options';
import { parseDiffFromFile, parsePatchFiles } from '@pierre/diffs';

self.onmessage = ({
  data,
}: MessageEvent<{
  ignoreWhitespace?: boolean;
  id: number;
  path: string;
  original?: string;
  modified?: string;
  patch?: string;
}>) => {
  try {
    const files =
      data.patch !== undefined
        ? parsePatchFiles(
            /^@@/.test(data.patch)
              ? `--- a/${data.path.replace(/[\r\n]/g, '')}\n+++ b/${data.path.replace(/[\r\n]/g, '')}\n${data.patch}`
              : data.patch,
            `patch-${data.id}`,
            true,
          ).flatMap((patch) => patch.files)
        : [
            parseDiffFromFile(
              { name: data.path, contents: data.original ?? '' },
              { name: data.path, contents: data.modified ?? '' },
              data.ignoreWhitespace ? whitespaceDiffOptions : undefined,
              true,
            ),
          ];
    self.postMessage({ id: data.id, files });
  } catch {
    self.postMessage({ id: data.id, error: true });
  }
};
