"""Package the same pinned PDF.js reader used by the desktop renderer."""
import base64
import gzip
import json
from pathlib import Path

root = Path(__file__).resolve().parent
package = root.parents[2] / "desktop/node_modules/pdfjs-dist"
assets = {}
for name, filename in {"library": "build/pdf.min.mjs", "viewer": "web/pdf_viewer.mjs", "worker": "build/pdf.worker.min.mjs", "style": "web/pdf_viewer.css"}.items():
    assets[name] = base64.b64encode((package / filename).read_bytes()).decode("ascii")
(root / "assets.gz").write_bytes(gzip.compress(json.dumps(assets).encode(), mtime=0))
(root / "LICENSE.pdfjs").write_bytes((package / "LICENSE").read_bytes())
