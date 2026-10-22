/** Desktop-only native chrome; never part of Runtime transport contracts. */
export const WINDOWS_HEADER_HEIGHT = 40;
export const WINDOWS_MENU_IDS = ['file', 'edit', 'view', 'window'] as const;
export type WindowsMenuId = (typeof WINDOWS_MENU_IDS)[number];
export type WindowsMenuRequestId = WindowsMenuId | 'application';
export interface WindowsHeaderAppearance {
  color: string;
  symbolColor: string;
}

export function isWindowsHeaderAppearance(value: unknown): value is WindowsHeaderAppearance {
  if (!value || typeof value !== 'object') return false;
  const input = value as WindowsHeaderAppearance;
  return /^#[\da-f]{6}$/i.test(input.color) && /^#[\da-f]{6}$/i.test(input.symbolColor);
}

export function isWindowsMenuRequest(
  value: unknown,
): value is { menu: WindowsMenuRequestId; x: number; y: number } {
  if (!value || typeof value !== 'object') return false;
  const input = value as { menu: WindowsMenuRequestId; x: number; y: number };
  return (
    (input.menu === 'application' || WINDOWS_MENU_IDS.includes(input.menu)) &&
    Number.isFinite(input.x) &&
    Number.isFinite(input.y) &&
    input.x >= 0 &&
    input.y >= 0
  );
}
