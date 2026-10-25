import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import type { IconSvgElement } from '@hugeicons/react';
import { FileTypeIcon } from '../../components/file-type-icon';
import {
  Command,
  CommandList,
  CommandGroup,
  CommandItem,
  CommandEmpty,
} from '@hearth/ui/components/command';
import { Badge } from '@hearth/ui/components/badge';
import { Button } from '@hearth/ui/components/button';
import { composerMenuScrollTop } from './chat-composer-menu-scroll';

export type ComposerMenuGroup = 'primary' | 'commands' | 'plugins' | 'skills';

export interface ComposerMenuItem {
  /** Stable dispatch or catalog identity when the visible label is not unique enough. */
  id?: string;
  label: string;
  description: string;
  argumentHint?: string;
  kind: 'file' | 'skill' | 'command' | 'action';
  pathKind?: 'file' | 'directory';
  icon?: IconSvgElement;
  /** Plugin artwork supplied as a bundled image data URL by Runtime. */
  iconUrl?: string;
  group?: ComposerMenuGroup;
  badge?: string;
  searchTerms?: string[];
  /** Skill execution metadata remains attached to the visible catalog entry. */
  skillExecution?: {
    kind: 'file' | 'native';
    invocation: string;
    aliases?: string[];
  };
  /** For 'command' items: dispatch this Provider-discovered command name instead of inserting
   * `label` as literal text — set when a builtin (e.g. `/init`) has a discovered native equivalent. */
  nativeCommand?: string;
}

/** Fixed render order for grouped items; anything without a recognized group renders last, unheaded. */
const GROUP_ORDER: ComposerMenuGroup[] = ['primary', 'plugins', 'commands', 'skills'];

/** Uses resource identity rather than result position for keyboard and pointer selection. */
export function composerMenuItemId(item: ComposerMenuItem): string {
  return `${item.kind}:${item.id ?? item.label}`;
}

/** Fades overflowing edges while keeping content clear of the Composer overlap. */
function updateScrollFade(viewport: HTMLElement, overlap: number): void {
  viewport.style.setProperty('--composer-fade-top', viewport.scrollTop > 1 ? '1.5rem' : '0px');
  viewport.style.setProperty(
    '--composer-fade-bottom',
    viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop > 1 ? '1.5rem' : '0px',
  );
  viewport.style.setProperty('--composer-overlap', `${overlap}px`);
}

/** Positions an attached drawer without changing Composer height or the conversation viewport. */
export function ComposerMenu({
  anchor,
  menuRef,
  items,
  activeId,
  status,
  searching = true,
  errorMessage,
  onRetry,
  onDismiss,
  onActive,
  onSelect,
}: {
  anchor: RefObject<HTMLDivElement | null>;
  menuRef: RefObject<HTMLDivElement | null>;
  items: ComposerMenuItem[];
  activeId: string;
  status: 'loading' | 'ready' | 'error';
  searching?: boolean;
  errorMessage?: string;
  onRetry(): void;
  onDismiss(): void;
  onActive(id: string): void;
  onSelect(item: ComposerMenuItem): void;
}) {
  const { t } = useTranslation();
  const [showLoading, setShowLoading] = useState(false);
  useEffect(() => {
    setShowLoading(false);
    if (!searching || status !== 'loading') return;
    const timer = setTimeout(() => setShowLoading(true), 300);
    return () => clearTimeout(timer);
  }, [searching, status]);
  const [geometry, setGeometry] = useState<{
    left: number;
    bottom: number;
    width: number;
    maxHeight: number;
    overlap: number;
  }>();
  const list = useRef<HTMLDivElement>(null);
  const scrolledActiveId = useRef<string | undefined>(undefined);
  const pointerActiveId = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    const element = anchor.current;
    const shell = element?.closest<HTMLElement>('[data-slot="chat-composer-shell"]');
    if (!element || !shell) return;
    const measure = () => {
      const rect = element.getBoundingClientRect();
      const shellRect = shell.getBoundingClientRect();
      const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
      const overlap = rem + 1;
      const next = {
        // Retained workspace surfaces are transformed, so viewport coordinates cannot
        // position a fixed descendant. Keep the drawer in its portal shell's coordinates.
        left: rect.left - shellRect.left + rem * 1.375,
        bottom: shellRect.bottom - rect.top - overlap,
        width: Math.max(0, rect.width - rem * 2.75),
        maxHeight: Math.max(0, Math.min(rem * 18, rect.top - 8 + overlap)),
        overlap,
      };
      setGeometry((current) => (JSON.stringify(current) === JSON.stringify(next) ? current : next));
    };
    measure();
    const observer = new ResizeObserver(measure);
    for (let node: HTMLElement | null = element; node; node = node.parentElement)
      observer.observe(node);
    window.addEventListener('resize', measure);
    window.addEventListener('scroll', measure, true);
    return () => {
      observer.disconnect();
      window.removeEventListener('resize', measure);
      window.removeEventListener('scroll', measure, true);
    };
  }, [anchor]);
  useLayoutEffect(() => {
    const viewport = list.current;
    const input = anchor.current?.querySelector<HTMLElement>('[contenteditable]');
    if (!viewport) return;
    const markKeyboardSelection = () => {
      pointerActiveId.current = undefined;
    };
    input?.addEventListener('keydown', markKeyboardSelection, true);
    const sync = () => {
      const selected = Array.from(viewport.querySelectorAll<HTMLElement>('[cmdk-item]')).find(
        (item) => item.dataset.value === activeId,
      );
      if (input) {
        input.setAttribute('aria-controls', viewport.id);
        if (selected) input.setAttribute('aria-activedescendant', selected.id);
        else input.removeAttribute('aria-activedescendant');
      }
      // Pointer hover should highlight in place; only keyboard/programmatic selection follows the safe viewport.
      if (
        selected &&
        pointerActiveId.current !== activeId &&
        scrolledActiveId.current !== activeId
      ) {
        const row = selected.getBoundingClientRect();
        const bounds = viewport.getBoundingClientRect();
        viewport.scrollTop = composerMenuScrollTop({
          scrollTop: viewport.scrollTop,
          viewportHeight: viewport.clientHeight,
          scrollHeight: viewport.scrollHeight,
          itemTop: row.top - bounds.top - viewport.clientTop + viewport.scrollTop,
          itemHeight: row.height,
          fade: parseFloat(getComputedStyle(document.documentElement).fontSize) * 1.5,
          bottomOcclusion: geometry?.overlap ?? 0,
        });
      }
      scrolledActiveId.current = activeId;
      updateScrollFade(viewport, geometry?.overlap ?? 0);
    };
    sync();
    // Command registers generated option IDs during commit; synchronize again after registration.
    const frame = requestAnimationFrame(sync);
    const observer = new ResizeObserver(sync);
    observer.observe(viewport);
    if (viewport.firstElementChild) observer.observe(viewport.firstElementChild);
    return () => {
      cancelAnimationFrame(frame);
      observer.disconnect();
      input?.removeEventListener('keydown', markKeyboardSelection, true);
      input?.removeAttribute('aria-controls');
      input?.removeAttribute('aria-activedescendant');
    };
  }, [activeId, items, geometry, anchor]);
  const portalRoot = anchor.current?.closest<HTMLElement>('[data-slot="chat-composer-shell"]');
  if (!geometry || !portalRoot) return null;
  // Product actions stay unheaded; catalog resources have explicit section headings.
  const groupLabels: Partial<Record<ComposerMenuGroup, string>> = {
    plugins: t('chatComposer.groupPlugins'),
    commands: t('chatComposer.groupCommands'),
    skills: t('chatComposer.groupSkills'),
  };
  // File mentions and other ungrouped resources render last, unheaded.
  const buckets = [
    ...GROUP_ORDER.map((group) => ({
      key: group,
      heading: groupLabels[group],
      entries: items.filter((item) => item.group === group),
    })),
    {
      key: 'ungrouped',
      heading: undefined,
      entries: items.filter((item) => !item.group || !GROUP_ORDER.includes(item.group)),
    },
  ].filter((bucket) => bucket.entries.length > 0);
  return createPortal(
    <div
      ref={menuRef}
      data-chat-composer-menu
      className="pointer-events-none absolute z-0"
      style={{ left: geometry.left, bottom: geometry.bottom, width: geometry.width }}
    >
      <Command
        label={t('chatComposer.suggestions')}
        shouldFilter={false}
        value={activeId}
        onValueChange={onActive}
        className="pointer-events-auto h-auto rounded-t-2xl rounded-b-none border border-b-0 border-edge bg-[color-mix(in_oklab,var(--popover)_66%,transparent)] shadow-overlay backdrop-blur-xl [--composer-menu-selection:color-mix(in_oklab,var(--foreground)_6%,var(--popover))]"
        onMouseDown={(event) => event.preventDefault()}
        onPointerMoveCapture={(event) => {
          const item =
            event.target instanceof Element
              ? event.target.closest<HTMLElement>('[cmdk-item]')
              : null;
          pointerActiveId.current = item?.dataset.value;
        }}
      >
        <CommandList
          ref={list}
          label={t('chatComposer.suggestions')}
          aria-busy={status === 'loading'}
          className="app-scrollbar overscroll-contain"
          onScroll={(event) => updateScrollFade(event.currentTarget, geometry.overlap)}
          style={{
            maxHeight: Math.max(0, geometry.maxHeight - 10),
            paddingBottom: geometry.overlap,
            scrollPaddingBlockStart: '1.5rem',
            scrollPaddingBlockEnd: `calc(1.5rem + ${geometry.overlap}px)`,
            maskImage:
              'linear-gradient(to bottom,transparent,black var(--composer-fade-top,0px),black calc(100% - var(--composer-overlap,0px) - var(--composer-fade-bottom,0px)),transparent calc(100% - var(--composer-overlap,0px)),transparent)',
          }}
        >
          {buckets.map((bucket) => (
            <CommandGroup key={bucket.key} heading={bucket.heading}>
              {bucket.entries.map((item) => (
                <CommandItem
                  key={composerMenuItemId(item)}
                  value={composerMenuItemId(item)}
                  onSelect={() => onSelect(item)}
                  className="gap-2 px-2.5 py-1.5"
                  style={
                    activeId === composerMenuItemId(item)
                      ? { backgroundColor: 'var(--composer-menu-selection)' }
                      : undefined
                  }
                >
                  {item.iconUrl ? (
                    <img
                      src={item.iconUrl}
                      alt=""
                      className="size-4 shrink-0 rounded-sm object-cover"
                      draggable={false}
                    />
                  ) : item.icon ? (
                    <HugeiconsIcon
                      icon={item.icon}
                      className="size-4 shrink-0 text-muted-foreground"
                      aria-hidden="true"
                    />
                  ) : item.kind === 'file' ? (
                    <FileTypeIcon path={item.label} directory={item.pathKind === 'directory'} />
                  ) : null}
                  <span className="max-w-[45%] shrink-0 truncate">
                    {item.kind === 'file' ? item.label.split('/').at(-1) : item.label}
                  </span>
                  {item.argumentHint ? (
                    <span
                      className="max-w-[30%] truncate text-muted-foreground"
                      title={item.argumentHint}
                    >
                      {item.argumentHint}
                    </span>
                  ) : null}
                  <span className="min-w-0 flex-1 truncate text-muted-foreground">
                    {item.description}
                  </span>
                  {item.badge ? (
                    <Badge
                      variant="outline"
                      className="h-5 border-edge bg-background/30 px-2 py-0 text-[0.78em] font-normal text-muted-foreground"
                    >
                      {item.badge}
                    </Badge>
                  ) : null}
                </CommandItem>
              ))}
            </CommandGroup>
          ))}
          {status === 'ready' ? (
            <CommandEmpty>{t('chatComposer.noResults')}</CommandEmpty>
          ) : status === 'error' || (searching && showLoading) ? (
            <div
              role="status"
              className="flex items-center gap-2 px-2.5 py-2 text-muted-foreground"
            >
              <span className="min-w-0 flex-1">
                {status === 'loading'
                  ? t('chatComposer.searching')
                  : (errorMessage ?? t('chatComposer.searchFailed'))}
              </span>
              {status === 'error' ? (
                <Button
                  data-composer-retry
                  type="button"
                  variant="ghost"
                  size="sm"
                  onMouseDown={(event) => event.preventDefault()}
                  // Keep Enter on this button from selecting the active command row.
                  onKeyDown={(event) => {
                    event.stopPropagation();
                    if (event.key === 'Escape') {
                      event.preventDefault();
                      onDismiss();
                    }
                  }}
                  onClick={onRetry}
                >
                  {t('chatComposer.retrySearch')}
                </Button>
              ) : null}
            </div>
          ) : null}
        </CommandList>
      </Command>
    </div>,
    portalRoot,
  );
}
