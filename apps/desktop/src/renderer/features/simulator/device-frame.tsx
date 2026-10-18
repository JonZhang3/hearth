import { useEffect, useRef, useState, type ReactNode, type CSSProperties } from 'react';
import { useTranslation } from 'react-i18next';
import type { SimulatorAction, SimulatorDevice } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import {
  deviceFrameLayout,
  supportsHardwareButton,
  type HardwareButton,
  type FrameButton,
} from './device-frame-layout';
import { HardwareButtonGesture } from './hardware-button-gesture';

function PhysicalButton({
  button,
  device,
  enabled,
  style,
  side,
  input,
}: {
  button: HardwareButton;
  device: SimulatorDevice;
  enabled: boolean;
  style: CSSProperties;
  side: FrameButton['edge'];
  input(action: SimulatorAction): unknown;
}) {
  const { t } = useTranslation();
  const [pressed, setPressed] = useState(false);
  const emit = useRef(input);
  emit.current = input;
  const gesture = useRef<HardwareButtonGesture | null>(null);
  if (!gesture.current)
    gesture.current = new HardwareButtonGesture((press) =>
      emit.current({ kind: 'button', button, press }),
    );
  const long = device.longPressButtons?.includes(button) ?? false;
  const disabled = !enabled || !supportsHardwareButton(device, button);
  useEffect(() => {
    const cancel = () => {
      gesture.current?.cancel();
      setPressed(false);
    };
    if (disabled) cancel();
    window.addEventListener('blur', cancel);
    return () => {
      gesture.current?.cancel();
      window.removeEventListener('blur', cancel);
    };
  }, [disabled]);
  const cancel = () => {
    gesture.current?.cancel();
    setPressed(false);
  };
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="ghost"
          size="icon-sm"
          className="simulator-hardware-key"
          style={style}
          data-button={button}
          data-pressed={pressed}
          disabled={disabled}
          aria-label={t(`simulator.${button}`)}
          onPointerDown={(event) => {
            if (event.button !== 0) return;
            event.preventDefault();
            event.stopPropagation();
            event.currentTarget.focus();
            event.currentTarget.setPointerCapture(event.pointerId);
            setPressed(true);
            gesture.current?.start(long);
          }}
          onPointerUp={(event) => {
            event.stopPropagation();
            gesture.current?.end();
            setPressed(false);
          }}
          onPointerCancel={cancel}
          onLostPointerCapture={cancel}
          onBlur={cancel}
          onKeyDown={(event) => {
            if (event.key !== ' ' && event.key !== 'Enter') return;
            event.preventDefault();
            event.stopPropagation();
            if (!event.repeat) {
              setPressed(true);
              gesture.current?.start(long);
            }
          }}
          onKeyUp={(event) => {
            if (event.key === ' ' || event.key === 'Enter') {
              event.preventDefault();
              event.stopPropagation();
              gesture.current?.end();
              setPressed(false);
            }
          }}
          onClick={(event) => {
            event.stopPropagation();
            if (event.detail === 0 && !pressed) emit.current({ kind: 'button', button });
          }}
        />
      </TooltipTrigger>
      <TooltipContent side={side}>{t(`simulator.${button}`)}</TooltipContent>
    </Tooltip>
  );
}

export function DeviceFrame({
  layout,
  screenScale,
  pixels,
  device,
  enabled,
  visible,
  input,
  children,
}: {
  layout: ReturnType<typeof deviceFrameLayout>;
  screenScale: number;
  pixels: { width: number; height: number };
  device: SimulatorDevice;
  enabled: boolean;
  visible: boolean;
  input(action: SimulatorAction): unknown;
  children: ReactNode;
}) {
  const { width, height, screen, landscape, extent } = layout;
  const scale = (Math.min(pixels.width, pixels.height) * screenScale) / screen.width;
  const outerWidth = (landscape ? height : width) + extent * 2;
  const outerHeight = (landscape ? width : height) + extent * 2;
  return (
    <div
      className="simulator-device"
      style={{
        width: outerWidth * scale,
        height: outerHeight * scale,
        display: visible ? undefined : 'none',
      }}
    >
      <div
        className="simulator-frame-coordinate-space"
        style={{ width: outerWidth, height: outerHeight, transform: `scale(${scale})` }}
      >
        <div
          className="simulator-frame-body"
          data-framed={layout.enabled}
          style={{
            left: extent,
            top: extent,
            width: landscape ? height : width,
            height: landscape ? width : height,
            borderRadius: layout.radius,
          }}
        />
        <div
          className="simulator-frame-screen"
          style={{
            left: extent + (landscape ? height - screen.y - screen.height : screen.x),
            top: extent + (landscape ? screen.x : screen.y),
            width: landscape ? screen.height : screen.width,
            height: landscape ? screen.width : screen.height,
            borderRadius: layout.screenRadius,
          }}
        >
          {children}
        </div>
        {layout.buttons.map((key, index) => {
          const horizontal = key.edge === 'top' || key.edge === 'bottom';
          const home = key.button === 'home';
          const w = home ? 44 : horizontal ? key.length : 7;
          const h = home ? 44 : horizontal ? 7 : key.length;
          const x = key.edge === 'left' ? -6 : key.edge === 'right' ? width - 1 : key.offset;
          const y = key.edge === 'top' ? -6 : key.edge === 'bottom' ? height - 57 : key.offset;
          const style: CSSProperties = {
            left: extent + (landscape ? height - y - h : x),
            top: extent + (landscape ? x : y),
            width: landscape ? h : w,
            height: landscape ? w : h,
          };
          return key.button ? (
            <PhysicalButton
              key={`${device.id}:${key.button}`}
              button={key.button}
              device={device}
              enabled={enabled}
              input={input}
              style={style}
              side={
                landscape
                  ? ({ left: 'top', right: 'bottom', top: 'right', bottom: 'left' } as const)[
                      key.edge
                    ]
                  : key.edge
              }
            />
          ) : (
            <span
              key={index}
              className="simulator-hardware-decoration"
              style={style}
              aria-hidden="true"
            />
          );
        })}
      </div>
    </div>
  );
}
