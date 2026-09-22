import { describe, expect, test } from 'bun:test';

import {
  resizePreviousSourceControlSectionFromKey,
  resizePreviousSourceControlSectionFromPointer,
  resizeSourceControlSectionPair,
  resizeSourceControlSectionPairFromKey,
  resizeSourceControlSectionPairFromPointer,
} from '../src/renderer/features/source-control/source-control-section-layout';

describe('Source Control section resizing', () => {
  test('moves only the selected boundary while preserving the pair height', () => {
    const result = resizeSourceControlSectionPairFromPointer(
      { previousHeight: 300, currentHeight: 220 },
      'commits',
      'changes',
      400,
      360,
    );
    expect(result).toEqual({ previousHeight: 260, currentHeight: 260 });
  });

  test('clamps both directions to the adjacent section minimums', () => {
    expect(
      resizeSourceControlSectionPair({
        previousHeight: 300,
        currentHeight: 220,
        currentId: 'commits',
        previousId: 'changes',
        desiredCurrentHeight: 500,
      }),
    ).toEqual({ previousHeight: 224, currentHeight: 296 });
    expect(
      resizeSourceControlSectionPair({
        previousHeight: 220,
        currentHeight: 260,
        currentId: 'remotes',
        previousId: 'branches',
        desiredCurrentHeight: 80,
      }),
    ).toEqual({ previousHeight: 336, currentHeight: 144 });
  });

  test('supports arrow and boundary keyboard commands', () => {
    const pair = { previousHeight: 300, currentHeight: 220 };
    expect(
      resizeSourceControlSectionPairFromKey(pair, 'commits', 'changes', 'ArrowUp').currentHeight,
    ).toBe(228);
    expect(
      resizeSourceControlSectionPairFromKey(pair, 'commits', 'changes', 'ArrowDown').currentHeight,
    ).toBe(212);
    expect(
      resizeSourceControlSectionPairFromKey(pair, 'commits', 'changes', 'Home').currentHeight,
    ).toBe(160);
    expect(resizeSourceControlSectionPairFromKey(pair, 'commits', 'changes', 'End')).toEqual({
      previousHeight: 224,
      currentHeight: 296,
    });
    expect(resizeSourceControlSectionPairFromKey(pair, 'commits', 'changes', 'Enter')).toBe(pair);
  });

  test('preserves an impossible clipped pair until the container recovers', () => {
    expect(
      resizeSourceControlSectionPair({
        previousHeight: 120,
        currentHeight: 100,
        currentId: 'branches',
        previousId: 'commits',
        desiredCurrentHeight: 180,
      }),
    ).toEqual({ previousHeight: 120, currentHeight: 100 });
  });

  test('resizes the expanded upper section while the lower section remains collapsed', () => {
    const pair = { previousHeight: 300, currentHeight: 33 };
    expect(resizePreviousSourceControlSectionFromPointer(pair, 'commits', 240, 400, 460)).toEqual({
      previousHeight: 360,
      currentHeight: 33,
    });
    expect(resizePreviousSourceControlSectionFromPointer(pair, 'commits', 240, 400, 100)).toEqual({
      previousHeight: 160,
      currentHeight: 33,
    });
  });

  test('uses the free space below collapsed sections as the keyboard maximum', () => {
    const pair = { previousHeight: 300, currentHeight: 33 };
    expect(
      resizePreviousSourceControlSectionFromKey(pair, 'commits', 240, 'ArrowUp').previousHeight,
    ).toBe(292);
    expect(
      resizePreviousSourceControlSectionFromKey(pair, 'commits', 240, 'ArrowDown').previousHeight,
    ).toBe(308);
    expect(
      resizePreviousSourceControlSectionFromKey(pair, 'commits', 240, 'Home').previousHeight,
    ).toBe(160);
    expect(
      resizePreviousSourceControlSectionFromKey(pair, 'commits', 240, 'End').previousHeight,
    ).toBe(540);
  });
});
