import { describe, expect, test } from 'bun:test';
import {
  resolvePopoverPosition,
  type PopoverPositionOptions,
  type PortalLayout,
} from '@hearth/ui/components/motion/popover-position';

const options: PopoverPositionOptions = {
  side: 'bottom',
  align: 'end',
  sideOffset: 8,
  collisionPadding: 8,
  anchorPadding: 16,
};

const layout: PortalLayout = {
  trigger: { left: 900, top: 700, width: 120, height: 32 },
  content: { width: 580, height: 440 },
  boundary: { left: 0, top: 0, width: 1024, height: 768 },
};

describe('popover portal positioning', () => {
  test('preserves start alignment when the panel fits inside the boundary', () => {
    expect(
      resolvePopoverPosition(
        {
          ...layout,
          trigger: { left: 200, top: 100, width: 120, height: 32 },
          content: { width: 300, height: 200 },
        },
        { ...options, align: 'start' },
      ),
    ).toMatchObject({
      left: 200,
      align: 'start',
    });
  });

  test('flips above while preserving end alignment and a trigger-relative anchor', () => {
    expect(resolvePopoverPosition(layout, options)).toEqual({
      left: 436,
      top: 252,
      side: 'top',
      align: 'end',
      anchorX: 524,
      availableWidth: 1008,
      availableHeight: 684,
    });
  });

  test('switches alignment before shifting the panel', () => {
    expect(
      resolvePopoverPosition(
        {
          ...layout,
          trigger: { left: 20, top: 100, width: 80, height: 32 },
          content: { width: 300, height: 200 },
          boundary: { left: 0, top: 0, width: 800, height: 600 },
        },
        options,
      ),
    ).toEqual({
      left: 20,
      top: 140,
      side: 'bottom',
      align: 'start',
      anchorX: 40,
      availableWidth: 784,
      availableHeight: 452,
    });
  });

  test('uses the minimum shift when neither alignment fits', () => {
    expect(
      resolvePopoverPosition(
        {
          ...layout,
          trigger: { left: 380, top: 100, width: 40, height: 32 },
          content: { width: 780, height: 200 },
          boundary: { left: 0, top: 0, width: 800, height: 600 },
        },
        options,
      ),
    ).toEqual({
      left: 8,
      top: 140,
      side: 'bottom',
      align: 'end',
      anchorX: 392,
      availableWidth: 784,
      availableHeight: 452,
    });
  });

  test('sizes and positions the panel inside a nested collision boundary', () => {
    expect(
      resolvePopoverPosition(
        {
          ...layout,
          boundary: { left: 560, top: 0, width: 464, height: 768 },
        },
        { ...options, collisionPadding: 12 },
      ),
    ).toEqual({
      left: 572,
      top: 252,
      side: 'top',
      align: 'end',
      anchorX: 388,
      availableWidth: 440,
      availableHeight: 680,
    });
  });

  test('chooses the roomier side and limits height when neither side fits', () => {
    expect(
      resolvePopoverPosition(
        {
          ...layout,
          trigger: { left: 300, top: 300, width: 80, height: 32 },
          content: { width: 320, height: 760 },
        },
        options,
      ),
    ).toEqual({
      left: 60,
      top: 340,
      side: 'bottom',
      align: 'end',
      anchorX: 280,
      availableWidth: 1008,
      availableHeight: 420,
    });
  });
});
