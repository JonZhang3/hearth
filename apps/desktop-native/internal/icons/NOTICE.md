# Hugeicons attribution

The vector paths in `hugeicons.json` are extracted from the project's existing
`@hugeicons/core-free-icons` package, version 4.3.0, authored by Hugeicons and
declared MIT-licensed in that package's `package.json`.

The generator preserves source geometry and copies only icons imported by
`apps/desktop/src/renderer` or `packages/ui/src`. It removes React-only keys and
converts attribute names to SVG spelling. Runtime emphasis changes stroke width
from 1.5 to 2 only when the caller explicitly requests it, matching Hugeicons React.

Source package: https://www.npmjs.com/package/@hugeicons/core-free-icons
