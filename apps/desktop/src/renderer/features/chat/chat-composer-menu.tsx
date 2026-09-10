import { useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { FileTypeIcon } from '../../components/file-type-icon';
import { Command, CommandList, CommandGroup, CommandItem, CommandEmpty } from '@hearth/ui/components/command';
import { composerMenuScrollTop } from './chat-composer-menu-scroll';

export interface ComposerMenuItem { label: string; description: string; kind: 'file' | 'skill' | 'command' | 'mode'; pathKind?: 'file' | 'directory' }

/** Uses resource identity rather than result position for keyboard and pointer selection. */
export function composerMenuItemId(item: ComposerMenuItem): string { return `${item.kind}:${item.label}`; }

/** Fades only overflowing edges; the same inset is used by keyboard scrolling. */
function updateScrollFade(viewport: HTMLElement): void {
  viewport.style.setProperty('--composer-fade-top', viewport.scrollTop > 1 ? '1.5rem' : '0px');
  viewport.style.setProperty('--composer-fade-bottom', viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop > 1 ? '1.5rem' : '0px');
}

/** Positions an attached drawer without changing Composer height or the conversation viewport. */
export function ComposerMenu({ anchor, items, activeId, status, onActive, onSelect }: {
  anchor: RefObject<HTMLDivElement | null>; items: ComposerMenuItem[]; activeId: string;
  status: 'loading' | 'ready' | 'error'; onActive(id: string): void; onSelect(item: ComposerMenuItem): void;
}) {
  const { t } = useTranslation();
  const [geometry, setGeometry] = useState<{ left: number; bottom: number; width: number; maxHeight: number; overlap: number }>();
  const list = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const element = anchor.current;
    if (!element) return;
    const measure = () => {
      const rect = element.getBoundingClientRect();
      const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
      const overlap = rem + 1;
      const next = { left: rect.left + rem * 1.375, bottom: innerHeight - rect.top - overlap, width: Math.max(0, rect.width - rem * 2.75), maxHeight: Math.max(0, Math.min(rem * 18, rect.top - 8 + overlap)), overlap };
      setGeometry((current) => JSON.stringify(current) === JSON.stringify(next) ? current : next);
    };
    measure();
    const observer = new ResizeObserver(measure);
    for (let node: HTMLElement | null = element; node; node = node.parentElement) observer.observe(node);
    window.addEventListener('resize', measure);
    window.addEventListener('scroll', measure, true);
    return () => { observer.disconnect(); window.removeEventListener('resize', measure); window.removeEventListener('scroll', measure, true); };
  }, [anchor]);
  useLayoutEffect(() => {
    const viewport = list.current;
    const input = anchor.current?.querySelector<HTMLElement>('[contenteditable]');
    if (!viewport) return;
    const sync = () => {
      const selected = Array.from(viewport.querySelectorAll<HTMLElement>('[cmdk-item]')).find((item) => item.dataset.value === activeId);
      if (input) {
        input.setAttribute('aria-controls', viewport.id);
        if (selected) input.setAttribute('aria-activedescendant', selected.id);
        else input.removeAttribute('aria-activedescendant');
      }
      if (selected) {
        const row = selected.getBoundingClientRect();
        const bounds = viewport.getBoundingClientRect();
        viewport.scrollTop = composerMenuScrollTop({ scrollTop: viewport.scrollTop, viewportHeight: viewport.clientHeight, scrollHeight: viewport.scrollHeight, itemTop: row.top - bounds.top - viewport.clientTop + viewport.scrollTop, itemHeight: row.height, fade: parseFloat(getComputedStyle(document.documentElement).fontSize) * 1.5 });
      }
      updateScrollFade(viewport);
    };
    sync();
    // Command registers generated option IDs during commit; synchronize again after registration.
    const frame = requestAnimationFrame(sync);
    const observer = new ResizeObserver(sync);
    observer.observe(viewport);
    if (viewport.firstElementChild) observer.observe(viewport.firstElementChild);
    return () => { cancelAnimationFrame(frame); observer.disconnect(); input?.removeAttribute('aria-controls'); input?.removeAttribute('aria-activedescendant'); };
  }, [activeId, items, geometry, anchor]);
  if (!geometry) return null;
  // The attachment overlap is outside the scroll viewport, so it can never hide an option.
  return createPortal(<div data-chat-composer-menu className="pointer-events-none fixed z-40" style={{ left: geometry.left, bottom: geometry.bottom, width: geometry.width, paddingBottom: geometry.overlap }}>
    <Command label={t('chatComposer.suggestions')} shouldFilter={false} value={activeId} onValueChange={onActive} className="pointer-events-auto h-auto rounded-t-2xl rounded-b-none border border-b-0 shadow-sm" onMouseDown={(event) => event.preventDefault()}>
      <CommandList ref={list} label={t('chatComposer.suggestions')} aria-busy={status === 'loading'} className="app-scrollbar overscroll-contain" onScroll={(event) => updateScrollFade(event.currentTarget)} style={{ maxHeight: Math.max(0, geometry.maxHeight - geometry.overlap - 10), scrollPaddingBlock: '1.5rem', maskImage: 'linear-gradient(to bottom,transparent,black var(--composer-fade-top,0px),black calc(100% - var(--composer-fade-bottom,0px)),transparent)' }}>
        <CommandGroup>
          {items.map((item) => <CommandItem key={composerMenuItemId(item)} value={composerMenuItemId(item)} onSelect={() => onSelect(item)} className="cursor-pointer">
            {item.kind === 'file' ? <FileTypeIcon path={item.label} directory={item.pathKind === 'directory'} /> : null}
            <span className="max-w-[45%] shrink-0 truncate">{item.kind === 'file' ? item.label.split('/').at(-1) : item.label}</span>
            <span className="min-w-0 flex-1 truncate text-muted-foreground">{item.description}</span>
          </CommandItem>)}
        </CommandGroup>
        {status === 'ready' ? <CommandEmpty>{t('chatComposer.noResults')}</CommandEmpty> : <div role="status" className="px-3 py-3 text-muted-foreground">{t(status === 'loading' ? 'chatComposer.searching' : 'chatComposer.searchFailed')}</div>}
      </CommandList>
    </Command>
  </div>, document.body);
}
