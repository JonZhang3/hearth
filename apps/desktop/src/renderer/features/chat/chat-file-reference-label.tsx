import { FileTypeIcon } from '../../components/file-type-icon';

/** Shares the compact visual label without changing the serialized reference or file target. */
export function ChatFileReferenceLabel({ path, directory }: { path: string; directory?: boolean }) {
  return (
    <span
      title={path}
      className="not-prose inline-flex max-w-full items-center gap-1 align-[-0.125em] font-mono text-[length:var(--ui-font-size)] font-normal leading-none text-primary"
    >
      <FileTypeIcon path={path} directory={directory} className="size-[1em] shrink-0" />
      <span className="min-w-0 max-w-[30ch] truncate">{path.split(/[\\/]/).at(-1) || path}</span>
    </span>
  );
}
