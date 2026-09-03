export interface ChatComposerLayout {
  compactControls: boolean;
  compactModelPicker: boolean;
}

/** Resolves Composer controls from its own width instead of the application viewport. */
export function chatComposerLayout(width: number | null): ChatComposerLayout {
  return {
    compactControls: width !== null && width < 620,
    compactModelPicker: width !== null && width < 420,
  };
}
