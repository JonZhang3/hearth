import { useLayoutEffect, useRef, type ComponentProps } from 'react';
import { Textarea } from '@hearth/ui/components/textarea';

type Props = Omit<ComponentProps<typeof Textarea>, 'rows' | 'value'> & { value: string };

/** Keeps annotation comments between two and six visible lines as they wrap. */
export function BrowserAnnotationCommentTextarea({ value, className, ...props }: Props) {
  const ref = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    const styles = getComputedStyle(element);
    const lineHeight =
      Number.parseFloat(styles.lineHeight) || Number.parseFloat(styles.fontSize) * 1.5;
    const chrome =
      Number.parseFloat(styles.paddingTop) +
      Number.parseFloat(styles.paddingBottom) +
      Number.parseFloat(styles.borderTopWidth) +
      Number.parseFloat(styles.borderBottomWidth);
    const minimum = lineHeight * 2 + chrome;
    const maximum = lineHeight * 6 + chrome;
    element.style.height = `${minimum}px`;
    const desired =
      element.scrollHeight +
      Number.parseFloat(styles.borderTopWidth) +
      Number.parseFloat(styles.borderBottomWidth);
    element.style.height = `${Math.min(maximum, Math.max(minimum, desired))}px`;
    element.style.overflowY = desired > maximum ? 'auto' : 'hidden';
  }, [value]);
  return (
    <Textarea
      {...props}
      ref={ref}
      rows={2}
      value={value}
      className={`min-h-0 resize-none ${className ?? ''}`}
      style={{ ...props.style, fieldSizing: 'fixed' }}
    />
  );
}
