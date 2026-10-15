import type { TurnChangesResult } from '@hearth/contracts';

type ChangedFile = TurnChangesResult[number]['files'][number];
export interface TurnChangeNode {
  path: string;
  name: string;
  file?: ChangedFile;
  children: TurnChangeNode[];
  additions?: number;
  deletions?: number;
}

/** Groups changed paths and compresses single-directory chains for compact chat summaries. */
export function buildTurnChangesTree(files: ChangedFile[]): TurnChangeNode[] {
  const roots: TurnChangeNode[] = [];
  for (const file of files) {
    const parts = file.path.replaceAll('\\', '/').split('/').filter(Boolean);
    let siblings = roots;
    for (let index = 0; index < parts.length; index++) {
      const path = parts.slice(0, index + 1).join('/');
      let node = siblings.find((item) => item.path === path);
      if (!node) {
        node = { path, name: parts[index]!, children: [] };
        siblings.push(node);
      }
      if (index === parts.length - 1) node.file = file;
      siblings = node.children;
    }
  }
  const finish = (nodes: TurnChangeNode[]): TurnChangeNode[] =>
    nodes
      .map((node) => {
        node.children = finish(node.children);
        for (const key of ['additions', 'deletions'] as const)
          node[key] = node.file
            ? node.file[key]
            : node.children.every((child) => child[key] !== undefined)
              ? node.children.reduce((sum, child) => sum + child[key]!, 0)
              : undefined;
        while (!node.file && node.children.length === 1 && !node.children[0]!.file) {
          const child = node.children[0]!;
          node = { ...child, name: `${node.name}/${child.name}` };
        }
        return node;
      })
      .sort(
        (a, b) =>
          Number(!!a.file) - Number(!!b.file) ||
          a.name.localeCompare(b.name, undefined, { numeric: true }),
      );
  return finish(roots);
}
