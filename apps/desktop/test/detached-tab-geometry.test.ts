import { describe, expect, test } from 'bun:test';
import { detachedTabGeometry } from '../src/main/detached-tab-geometry';
const area = { x: 0, y: 25, width: 1440, height: 875 };
const fallback = { x: 100, y: 100 };
describe('independent Tab window bounds', () => {
  test('enforces different Chat and Terminal content minimums', () => {
    expect(detachedTabGeometry('chat', { width: 1, height: 1 }, area, fallback)).toMatchObject({
      width: 440,
      height: 480,
    });
    expect(detachedTabGeometry('terminal', { width: 1, height: 1 }, area, fallback)).toMatchObject({
      width: 640,
      height: 400,
    });
  });
  test('recovers an unreachable saved position after a monitor is removed', () => {
    const result = detachedTabGeometry(
      'terminal',
      { x: -2400, y: -900, width: 5000, height: 3000 },
      area,
      fallback,
    );
    expect(result).toEqual(area);
  });
  test('preserves zero coordinates and negative coordinates on a connected monitor', () => {
    expect(detachedTabGeometry('chat', { x: 0, y: 0 }, { ...area, y: 0 }, fallback).x).toBe(0);
    expect(detachedTabGeometry('chat', { x: -900, y: 50 }, { ...area, x: -1440 }, fallback).x).toBe(
      -900,
    );
  });
  test('fits small work areas and rejects nonfinite persisted values', () => {
    expect(
      detachedTabGeometry(
        'chat',
        { x: NaN, height: Infinity },
        { x: 0, y: 0, width: 500, height: 400 },
        fallback,
      ),
    ).toEqual({ x: 0, y: 0, width: 500, height: 400 });
  });
});
