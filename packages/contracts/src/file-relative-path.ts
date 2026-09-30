import { z } from 'zod';

export const FileRelativePathSchema = z
  .string()
  .max(4096)
  .refine(
    (value) =>
      value === '' ||
      (!value.startsWith('/') &&
        !value.startsWith('\\') &&
        !/^[A-Za-z]:/.test(value) &&
        !value.split(/[\\/]/).includes('..') &&
        !value.includes('\0')),
    { message: 'File path must stay relative to its Workspace.' },
  );
export type FileRelativePath = z.infer<typeof FileRelativePathSchema>;
