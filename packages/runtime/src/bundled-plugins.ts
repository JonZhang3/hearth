import { bundledPluginFiles as codeSimplifierFiles } from '@hearth/plugin-code-simplifier';

// Explicitly select the independently versioned plugins shipped by Hearth.
export const bundledPluginFiles: Readonly<Record<string, string>> = {
  ...codeSimplifierFiles,
};
