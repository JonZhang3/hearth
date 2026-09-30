export interface ImageSize {
  width: number;
  height: number;
}

export interface ImageTransform {
  zoom: number;
  x: number;
  y: number;
}

export const MIN_IMAGE_ZOOM = 0.25;
export const MAX_IMAGE_ZOOM = 8;
export const INITIAL_IMAGE_TRANSFORM: ImageTransform = { zoom: 1, x: 0, y: 0 };

/** Fits the original image inside the stage without enlarging small images. */
export function fitImage(image: ImageSize, stage: ImageSize): ImageSize {
  if (!image.width || !image.height) return { width: 0, height: 0 };
  const factor = Math.min(1, stage.width / image.width, stage.height / image.height);
  return { width: image.width * factor, height: image.height * factor };
}

/** Keeps enlarged image edges inside the stage and centers axes that still fit. */
export function clampImageTransform(
  transform: ImageTransform,
  image: ImageSize,
  stage: ImageSize,
): ImageTransform {
  const zoom = Math.max(MIN_IMAGE_ZOOM, Math.min(MAX_IMAGE_ZOOM, transform.zoom));
  const maxX = Math.max(0, (image.width * zoom - stage.width) / 2);
  const maxY = Math.max(0, (image.height * zoom - stage.height) / 2);
  return {
    zoom,
    x: Math.max(-maxX, Math.min(maxX, transform.x)),
    y: Math.max(-maxY, Math.min(maxY, transform.y)),
  };
}

/** Preserves the image point under a gesture anchor, measured from the stage center. */
export function zoomImage(
  transform: ImageTransform,
  factor: number,
  anchor: { x: number; y: number },
  image: ImageSize,
  stage: ImageSize,
): ImageTransform {
  const zoom = Math.max(MIN_IMAGE_ZOOM, Math.min(MAX_IMAGE_ZOOM, transform.zoom * factor));
  const ratio = zoom / transform.zoom;
  return clampImageTransform(
    {
      zoom,
      x: anchor.x - (anchor.x - transform.x) * ratio,
      y: anchor.y - (anchor.y - transform.y) * ratio,
    },
    image,
    stage,
  );
}

/** Distinguishes a drag from click jitter before backdrop dismissal is allowed. */
export function isImageDrag(
  start: { x: number; y: number },
  end: { x: number; y: number },
): boolean {
  return Math.hypot(end.x - start.x, end.y - start.y) > 4;
}
