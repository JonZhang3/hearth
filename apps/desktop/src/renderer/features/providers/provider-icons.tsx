import { memo, type ReactNode, type SVGProps } from 'react';
import type { ProviderKind } from '@hearth/contracts';
import { cn } from '@hearth/ui/lib/utils';

type ProviderSvgProps = SVGProps<SVGSVGElement>;

/** Renders the Codex provider mark. */
function CodexIcon({ className, ...props }: ProviderSvgProps) {
  return (
    <svg {...props} viewBox="0 0 256 260" className={cn('fill-foreground', className)}>
      <path d="M239.184 106.203a64.716 64.716 0 0 0-5.576-53.103C219.452 28.459 191 15.784 163.213 21.74A65.586 65.586 0 0 0 52.096 45.22a64.716 64.716 0 0 0-43.23 31.36c-14.31 24.602-11.061 55.634 8.033 76.74a64.665 64.665 0 0 0 5.525 53.102c14.174 24.65 42.644 37.324 70.446 31.36a64.72 64.72 0 0 0 48.754 21.744c28.481.025 53.714-18.361 62.414-45.481a64.767 64.767 0 0 0 43.229-31.36c14.137-24.558 10.875-55.423-8.083-76.483Zm-97.56 136.338a48.397 48.397 0 0 1-31.105-11.255l53.205-30.695a8.595 8.595 0 0 0 4.247-7.367v-72.85l21.845 12.636c.218.111.37.32.409.563v60.367c-.056 26.818-21.783 48.545-48.601 48.601Zm-104.466-44.61a48.345 48.345 0 0 1-5.781-32.589l53.256 30.747a8.339 8.339 0 0 0 8.441 0l63.181-36.425v25.221a.87.87 0 0 1-.358.665l-52.335 30.184c-23.257 13.398-52.97 5.431-66.404-17.803ZM23.549 85.38a48.499 48.499 0 0 1 25.58-21.333v61.39a8.288 8.288 0 0 0 4.195 7.316l62.874 36.272-21.845 12.636a.819.819 0 0 1-.767 0L41.353 151.53c-23.211-13.454-31.171-43.144-17.804-66.405v.256Zm179.466 41.695-63.08-36.63L161.73 77.86a.819.819 0 0 1 .768 0l52.233 30.184a48.6 48.6 0 0 1-7.316 87.635v-61.391a8.544 8.544 0 0 0-4.4-7.213Zm21.742-32.69-53.154-31.003a8.39 8.39 0 0 0-8.492 0L99.98 99.808V74.587a.716.716 0 0 1 .307-.665l52.233-30.133a48.652 48.652 0 0 1 72.236 50.391v.205ZM88.061 139.097l-21.845-12.585a.87.87 0 0 1-.41-.614V65.685a48.652 48.652 0 0 1 79.757-37.346l-53.205 30.695a8.595 8.595 0 0 0-4.246 7.367l-.051 72.697Zm11.868-25.58 28.138-16.217 28.188 16.218v32.434l-28.086 16.218-28.188-16.218-.052-32.434Z" />
    </svg>
  );
}

/** Renders the Claude provider mark in its brand color. */
function ClaudeIcon({ className, ...props }: ProviderSvgProps) {
  return (
    <svg {...props} viewBox="0 0 256 257" className={cn('fill-[#d97757]', className)}>
      <path d="m50.228 170.321 50.357-28.257.843-2.463-.843-1.361h-2.462l-92.42-4.926L0 125.796l.583-3.759 5.12-3.434 91.577 7.193h4.148l.583-1.685-80.753-56.685-1.685-10.758 7-7.713 11.795 1.297L98.706 95.14l1.555-1.102-40.117-74.012 6.87-18.6L71.42 0 82.05 1.426l46.793 96.308h1.685l5.184-79.003 4.018-9.722 7.971-5.25 6.222 2.981 5.12 7.324-11.666 76.117h2.268l40.83-51.489 5.833-4.601h11.018l8.1 12.055-49.845 85.858.778 1.166 55.559-12.833 8.88 4.148.971 4.213-3.5 8.62-57.68 13.869-.454.324.519.648 49.514 4.342 8.426 5.574 5.055 6.805-.843 5.184-12.962 6.611-56.774-13.221h-1.944v1.167l60.487 55.607 1.36 6.157-3.434 4.86-3.63-.518-53.144-42.969h-1.36v1.814l29.747 44.525 1.296 11.536-1.814 3.76-6.481 2.268-7.13-1.297-41.932-64.431-1.49.843-7.194 77.448-3.37 3.953-7.778 2.981-6.48-4.925-3.436-7.972 12.014-62.911-1.49.194-56.968 72.134-4.407 1.75-7.648-3.954.713-7.064 4.277-6.286 50.743-64.097-.065-1.686h-.583L44.07 198.125l-12.055 1.555-5.185-4.86.648-7.972 22.813-16.592-.064.065Z" />
    </svg>
  );
}

/** Renders the OpenCode provider mark for the active color scheme. */
function OpenCodeIcon(props: ProviderSvgProps) {
  return (
    <svg {...props} viewBox="0 0 32 40" fill="none">
      <path className="dark:hidden" d="M24 32H8V16H24V32Z" fill="#CFCECD" />
      <path className="dark:hidden" d="M24 8H8V32H24V8ZM32 40H0V0H32V40Z" fill="#211E1E" />
      <path className="hidden dark:block" d="M24 32H8V16H24V32Z" fill="#4B4646" />
      <path className="hidden dark:block" d="M24 8H8V32H24V8ZM32 40H0V0H32V40Z" fill="#F1ECEC" />
    </svg>
  );
}

/** Renders the Pi provider mark. */
function PiIcon({ className, ...props }: ProviderSvgProps) {
  return (
    <svg {...props} viewBox="0 0 800 800" className={className}>
      <rect width="800" height="800" rx="160" fill="#000" />
      <path
        fill="#fff"
        fillRule="evenodd"
        d="M165.29 165.29H517.36V400H400V517.36H282.65V634.72H165.29ZM282.65 282.65V400H400V282.65Z"
      />
      <path fill="#fff" d="M517.36 400H634.72V634.72H517.36Z" />
    </svg>
  );
}

const PROVIDER_ICONS: Record<ProviderKind, (props: ProviderSvgProps) => ReactNode> = {
  codex: CodexIcon,
  claude: ClaudeIcon,
  opencode: OpenCodeIcon,
  pi: PiIcon,
};

/** Renders the shared stable brand glyph for one Provider kind. */
export const ProviderIcon = memo(function ProviderIcon({
  kind,
  displayName,
  showTitle = true,
  className,
}: {
  kind: ProviderKind;
  displayName: string;
  showTitle?: boolean;
  className?: string;
}) {
  const Icon = PROVIDER_ICONS[kind];
  return (
    <span
      className={cn('inline-flex shrink-0 items-center justify-center', className)}
      {...(showTitle ? { title: displayName } : {})}
    >
      <Icon className="size-full" aria-hidden="true" />
    </span>
  );
});
