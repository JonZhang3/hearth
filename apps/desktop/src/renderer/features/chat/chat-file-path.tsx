/** Keeps the basename readable while long directory prefixes truncate first. */
export function ChatFilePath({ path }: { path: string }) {
  const slash = path.lastIndexOf('/');
  return (
    <span className="flex min-w-0 flex-1 items-baseline" title={path}>
      {slash >= 0 && (
        <span className="truncate text-muted-foreground">{path.slice(0, slash + 1)}</span>
      )}
      <span className="shrink-0 truncate text-foreground" style={{ maxWidth: '100%' }}>
        {path.slice(slash + 1)}
      </span>
    </span>
  );
}
