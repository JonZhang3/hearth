import { describe, expect, test } from 'bun:test';
import {
  clampImageTransform,
  fitImage,
  INITIAL_IMAGE_TRANSFORM,
  isImageDrag,
  zoomImage,
} from '../src/renderer/features/chat/chat-image-transform';

const image = { width: 1000, height: 600 };
const stage = { width: 1000, height: 600 };

describe('Chat image transforms', () => {
  test('fits both axes and preserves small image dimensions', () => {
    expect(fitImage({ width: 2000, height: 1200 }, stage)).toEqual(image);
    expect(fitImage({ width: 300, height: 900 }, stage)).toEqual({ width: 200, height: 600 });
    expect(fitImage({ width: 80, height: 40 }, stage)).toEqual({ width: 80, height: 40 });
  });

  test('clamps zoom and centers images smaller than the stage', () => {
    expect(zoomImage(INITIAL_IMAGE_TRANSFORM, 100, { x: 0, y: 0 }, image, stage).zoom).toBe(8);
    expect(zoomImage({ zoom: 8, x: 50, y: 30 }, 0.001, { x: 0, y: 0 }, image, stage)).toEqual({
      zoom: 0.25,
      x: 0,
      y: 0,
    });
  });

  test('keeps the gesture anchor at the same image coordinate', () => {
    const start = { zoom: 2, x: -50, y: 20 };
    const anchor = { x: 100, y: -80 };
    const result = zoomImage(start, 1.25, anchor, image, stage);
    expect((anchor.x - result.x) / result.zoom).toBe((anchor.x - start.x) / start.zoom);
    expect((anchor.y - result.y) / result.zoom).toBe((anchor.y - start.y) / start.zoom);
  });

  test('limits panning on each axis and restores the initial center', () => {
    expect(clampImageTransform({ zoom: 2, x: 10000, y: -10000 }, image, stage)).toEqual({
      zoom: 2,
      x: 500,
      y: -300,
    });
    expect(clampImageTransform(INITIAL_IMAGE_TRANSFORM, image, stage)).toEqual({
      zoom: 1,
      x: 0,
      y: 0,
    });
    expect(
      clampImageTransform({ zoom: 2, x: 20, y: 10000 }, { width: 100, height: 600 }, stage),
    ).toEqual({ zoom: 2, x: 0, y: 300 });
  });

  test('does not classify click jitter as a drag', () => {
    expect(isImageDrag({ x: 20, y: 20 }, { x: 22, y: 22 })).toBe(false);
    expect(isImageDrag({ x: 20, y: 20 }, { x: 25, y: 20 })).toBe(true);
  });
});
