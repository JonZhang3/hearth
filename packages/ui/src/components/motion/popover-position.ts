'use client';

import { type MutableRefObject, useCallback, useLayoutEffect, useState } from 'react';
import { useHostEnvironment } from '@hearth/ui/lib/host-environment';

export type PortalLayout = {
  trigger: {
    left: number;
    top: number;
    width: number;
    height: number;
  };
  content: {
    width: number;
    height: number;
  };
  boundary: {
    left: number;
    top: number;
    width: number;
    height: number;
  };
};

export type PopoverSide = 'top' | 'bottom';
export type PopoverAlign = 'start' | 'end';

export interface PopoverPositionOptions {
  side: PopoverSide;
  align: PopoverAlign;
  sideOffset: number;
  collisionPadding: number;
  anchorPadding: number;
}

export interface ResolvedPopoverPosition {
  left: number;
  top: number;
  side: PopoverSide;
  align: PopoverAlign;
  anchorX: number;
  availableWidth: number;
  availableHeight: number;
}

function sameLayout(a: PortalLayout | null, b: PortalLayout) {
  return (
    a?.trigger.left === b.trigger.left &&
    a.trigger.top === b.trigger.top &&
    a.trigger.width === b.trigger.width &&
    a.trigger.height === b.trigger.height &&
    a.content.width === b.content.width &&
    a.content.height === b.content.height &&
    a.boundary.left === b.boundary.left &&
    a.boundary.top === b.boundary.top &&
    a.boundary.width === b.boundary.width &&
    a.boundary.height === b.boundary.height
  );
}

function clamp(value: number, minimum: number, maximum: number) {
  return Math.min(Math.max(value, minimum), Math.max(minimum, maximum));
}

/** Resolves size, side, alignment, and minimum shift inside one collision boundary. */
export function resolvePopoverPosition(
  layout: PortalLayout,
  options: PopoverPositionOptions,
): ResolvedPopoverPosition {
  const { trigger, content, boundary } = layout;
  const padding = Math.max(0, options.collisionPadding);
  const boundaryRight = boundary.left + boundary.width;
  const boundaryBottom = boundary.top + boundary.height;
  const minimumLeft = boundary.left + padding;
  const minimumTop = boundary.top + padding;
  const availableWidth = Math.max(0, boundary.width - padding * 2);
  const contentWidth = Math.min(content.width, availableWidth);
  const availableAbove = Math.max(0, trigger.top - options.sideOffset - minimumTop);
  const availableBelow = Math.max(
    0,
    boundaryBottom - padding - (trigger.top + trigger.height + options.sideOffset),
  );
  const preferredSpace = options.side === 'bottom' ? availableBelow : availableAbove;
  const oppositeSpace = options.side === 'bottom' ? availableAbove : availableBelow;
  const contentHeight = Math.min(content.height, Math.max(availableAbove, availableBelow));
  const side =
    contentHeight <= preferredSpace || preferredSpace >= oppositeSpace
      ? options.side
      : options.side === 'bottom'
        ? 'top'
        : 'bottom';
  const availableHeight = side === 'bottom' ? availableBelow : availableAbove;
  const resolvedHeight = Math.min(content.height, availableHeight);
  const bottomTop = trigger.top + trigger.height + options.sideOffset;
  const topTop = trigger.top - resolvedHeight - options.sideOffset;
  const maximumLeft = boundaryRight - padding - contentWidth;
  const maximumTop = boundaryBottom - padding - resolvedHeight;
  const leftFor = (align: PopoverAlign) =>
    align === 'end' ? trigger.left + trigger.width - contentWidth : trigger.left;
  const overflowFor = (left: number) =>
    Math.max(0, minimumLeft - left) + Math.max(0, left + contentWidth - (boundaryRight - padding));
  const oppositeAlign = options.align === 'end' ? 'start' : 'end';
  const preferredLeft = leftFor(options.align);
  const oppositeLeft = leftFor(oppositeAlign);
  const align =
    overflowFor(oppositeLeft) < overflowFor(preferredLeft) ? oppositeAlign : options.align;
  const left = clamp(leftFor(align), minimumLeft, maximumLeft);
  const anchorInset = Math.min(Math.max(0, options.anchorPadding), contentWidth / 2);
  const anchorX = clamp(
    trigger.left + trigger.width / 2 - left,
    anchorInset,
    contentWidth - anchorInset,
  );

  return {
    left,
    top: clamp(side === 'bottom' ? bottomTop : topTop, minimumTop, maximumTop),
    side,
    align,
    anchorX,
    availableWidth,
    availableHeight,
  };
}

/** Measures a trigger and portalled panel in viewport coordinates. */
export function usePopoverPortalPosition<
  TriggerElement extends HTMLElement,
  ContentElement extends HTMLElement,
>(
  triggerRef: MutableRefObject<TriggerElement | null>,
  contentRef: MutableRefObject<ContentElement | null>,
  boundaryRef: MutableRefObject<HTMLElement | null> | undefined,
  active: boolean,
) {
  const [layout, setLayout] = useState<PortalLayout | null>(null);
  const { window: hostWindow } = useHostEnvironment();

  const update = useCallback(() => {
    const trigger = triggerRef.current;
    const content = contentRef.current;
    if (!trigger || !content) return;

    const rect = trigger.getBoundingClientRect();
    const boundaryRect = boundaryRef?.current?.getBoundingClientRect();
    const boundaryLeft = Math.max(0, boundaryRect?.left ?? 0);
    const boundaryTop = Math.max(0, boundaryRect?.top ?? 0);
    const boundaryRight = Math.min(
      hostWindow.innerWidth,
      boundaryRect?.right ?? hostWindow.innerWidth,
    );
    const boundaryBottom = Math.min(
      hostWindow.innerHeight,
      boundaryRect?.bottom ?? hostWindow.innerHeight,
    );
    const next: PortalLayout = {
      trigger: {
        left: rect.left,
        top: rect.top,
        width: rect.width,
        height: rect.height,
      },
      content: {
        width: content.offsetWidth,
        height: content.offsetHeight,
      },
      boundary: {
        left: boundaryLeft,
        top: boundaryTop,
        width: Math.max(0, boundaryRight - boundaryLeft),
        height: Math.max(0, boundaryBottom - boundaryTop),
      },
    };
    setLayout((current) => (sameLayout(current, next) ? current : next));
  }, [boundaryRef, contentRef, triggerRef, hostWindow]);

  useLayoutEffect(() => {
    update();
    if (!active) return;

    const trigger = triggerRef.current;
    const content = contentRef.current;
    const boundary = boundaryRef?.current;
    const observer = new ResizeObserver(update);
    if (trigger) observer.observe(trigger);
    if (content) observer.observe(content);
    if (boundary) observer.observe(boundary);

    hostWindow.addEventListener('scroll', update, true);
    hostWindow.addEventListener('resize', update);
    return () => {
      observer.disconnect();
      hostWindow.removeEventListener('scroll', update, true);
      hostWindow.removeEventListener('resize', update);
    };
  }, [active, boundaryRef, contentRef, triggerRef, update, hostWindow]);

  return layout;
}
