interface ScrollPosition {
  left: number;
  top: number;
}

export interface ImageViewerSessionState {
  scroll: ScrollPosition;
  zoom: number;
}

export interface PdfViewerSessionState {
  page: number;
  query: string;
  scale: number;
  top: number;
}

export interface NotebookViewerSessionState {
  activeCell?: string;
  scrollTop: number;
  trusted: boolean;
}

const imageStates = new Map<string, ImageViewerSessionState>();
const pdfStates = new Map<string, PdfViewerSessionState>();
const notebookStates = new Map<string, NotebookViewerSessionState>();
const scrollStates = new Map<string, ScrollPosition>();

function writeBounded<T>(states: Map<string, T>, key: string, value: T, limit = 30): void {
  states.delete(key);
  states.set(key, value);
  while (states.size > limit) states.delete(states.keys().next().value!);
}

export const readImageViewerSessionState = (key: string) => imageStates.get(key);
export const writeImageViewerSessionState = (key: string, value: ImageViewerSessionState) =>
  writeBounded(imageStates, key, value);
export const readPdfViewerSessionState = (key: string) => pdfStates.get(key);
export const writePdfViewerSessionState = (key: string, value: PdfViewerSessionState) =>
  writeBounded(pdfStates, key, value);
export const readNotebookViewerSessionState = (key: string) => notebookStates.get(key);
export const writeNotebookViewerSessionState = (key: string, value: NotebookViewerSessionState) =>
  writeBounded(notebookStates, key, value);
export const readFileScrollSessionState = (key: string) => scrollStates.get(key);
export const writeFileScrollSessionState = (key: string, value: ScrollPosition) =>
  writeBounded(scrollStates, key, value);

export function clearFileViewerSessionState(keyPrefix: string): void {
  for (const states of [imageStates, pdfStates, notebookStates, scrollStates]) {
    for (const key of states.keys()) if (key.startsWith(keyPrefix)) states.delete(key);
  }
}
