import { DETACHED_TAB_SIZES } from '@hearth/contracts';

type Rectangle = { x: number; y: number; width: number; height: number };
/** Saved dimensions are content sizes; position is clamped again after native window chrome is known. */
export function detachedTabGeometry(
  kind: keyof typeof DETACHED_TAB_SIZES,
  saved: Partial<Rectangle>,
  workArea: Rectangle,
  fallback: { x: number; y: number },
): Rectangle {
  const preset = DETACHED_TAB_SIZES[kind];
  const finite = (value: number | undefined, otherwise: number) =>
    Number.isFinite(value) ? value! : otherwise;
  const width = Math.min(
    workArea.width,
    Math.max(preset.minimum.width, finite(saved.width, preset.initial.width)),
  );
  const height = Math.min(
    workArea.height,
    Math.max(preset.minimum.height, finite(saved.height, preset.initial.height)),
  );
  return {
    width,
    height,
    x: Math.max(
      workArea.x,
      Math.min(finite(saved.x, fallback.x), workArea.x + workArea.width - width),
    ),
    y: Math.max(
      workArea.y,
      Math.min(finite(saved.y, fallback.y), workArea.y + workArea.height - height),
    ),
  };
}
