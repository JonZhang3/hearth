import { z } from 'zod';

import { FileRelativePathSchema } from './files.ts';
import { WorkspaceIdSchema } from './workspace.ts';

export const ExternalApplicationIdSchema = z.enum([
  'cursor',
  'trae',
  'kiro',
  'vscode',
  'vscode-insiders',
  'vscodium',
  'zed',
  'android-studio',
  'xcode',
  'warp',
  'terminal',
  'antigravity',
  'idea',
  'aqua',
  'clion',
  'datagrip',
  'dataspell',
  'goland',
  'phpstorm',
  'pycharm',
  'rider',
  'rubymine',
  'rustrover',
  'webstorm',
  'file-manager',
]);
export type ExternalApplicationId = z.infer<typeof ExternalApplicationIdSchema>;

export const ExternalApplicationCategorySchema = z.enum([
  'editor',
  'ide',
  'terminal',
  'file-manager',
]);
export type ExternalApplicationCategory = z.infer<typeof ExternalApplicationCategorySchema>;

/** Describes one installed application without exposing privileged launch details. */
export const AvailableExternalApplicationSchema = z
  .object({
    id: ExternalApplicationIdSchema,
    label: z.string().trim().min(1).max(128),
    category: ExternalApplicationCategorySchema,
    iconDataUrl: z.string().startsWith('data:image/').max(131_072).nullable(),
  })
  .strict();
export type AvailableExternalApplication = z.infer<typeof AvailableExternalApplicationSchema>;

/** Identifies a Workspace target and one allowlisted application. */
export const OpenWithApplicationInputSchema = z
  .object({
    workspaceId: WorkspaceIdSchema,
    relativePath: FileRelativePathSchema,
    applicationId: ExternalApplicationIdSchema,
  })
  .strict();
export type OpenWithApplicationInput = z.infer<typeof OpenWithApplicationInputSchema>;
