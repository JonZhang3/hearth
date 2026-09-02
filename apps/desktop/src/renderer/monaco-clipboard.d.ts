declare module 'monaco-editor/editor/browser/controller/editContext/clipboardUtils.js' {
  export const InMemoryClipboardMetadataManager: {
    readonly INSTANCE: {
      get(text: string): unknown;
    };
  };
}
