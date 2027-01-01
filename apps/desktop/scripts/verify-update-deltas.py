"""Install a signed Hearth update twice on macOS using disposable bundles and keys."""
import functools
import gzip
import hashlib
import http.server
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile
import threading
import time

ROOT = Path(__file__).resolve().parents[3]
SCRIPTS = "./apps/desktop/scripts"


def run(*args, **kwargs):
    return subprocess.run(args, cwd=ROOT, check=True, **kwargs)


def verify(work):
    feed = work / "feed"
    feed.mkdir()
    requests = []
    damage = False

    class Handler(http.server.SimpleHTTPRequestHandler):
        def do_GET(self):
            requests.append(self.path)
            if damage and self.path.endswith(".delta"):
                data = bytearray(Path(self.translate_path(self.path)).read_bytes())
                data[0] ^= 1
                self.send_response(200)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)
            else:
                super().do_GET()

    handler = functools.partial(Handler, directory=str(feed))
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        base = "http://127.0.0.1:" + str(server.server_port)
        keys = work / "keys"
        run("go", "tool", "mygo", "keygen", "-o", keys)
        env = os.environ.copy()
        env.update(MYGO_UPDATER_PRIVATE_KEY=(keys / "mygo-update.key").read_text().strip(),
                   HEARTH_UPDATE_PUBLIC_KEY=(keys / "mygo-update.pub").read_text().strip())
        old = (ROOT / "apps/desktop/VERSION").read_text().strip()
        major, minor, patch = old.split(".")
        new = f"{major}.{minor}.{int(patch) + 1}"
        target = "darwin-" + {"arm64":"arm64","x86_64":"amd64"}[platform.machine()]
        for version in (old, new):
            out = work / version
            run("go", "run", SCRIPTS, "rehearse-release", version, out, base, env=env)
            for src in (out / target).iterdir():
                if src.name.endswith((".tar.gz", ".delta", ".json")):
                    shutil.copy2(src, feed)
        manifest = json.loads((feed / f"update-{target}.json").read_text())
        delta, = [d for d in manifest["deltas"] if d["from"] == old]
        archive = manifest["url"].removeprefix(base)
        patch_path = delta["url"].removeprefix(base)
        for damage in (False, True):
            folder = work / ("fallback" if damage else "incremental")
            folder.mkdir()
            bundle = folder / "Hearth.app"
            run("ditto", work / old / target / bundle.name, bundle)
            exe = bundle / "Contents/MacOS/Hearth"

            def version():
                """Return the installed version, or "" while the update replaces the bundle."""
                try:
                    return run(exe, "--rehearsal-version", capture_output=True, text=True).stdout.strip()
                except FileNotFoundError:
                    # The bundle can be moved away at any moment, so checking
                    # that the file exists first would not be enough.
                    return ""

            if version() != old:
                raise RuntimeError("installed baseline version mismatch")
            requests.clear()
            run(exe, "--rehearsal-install", timeout=360)
            deadline = time.monotonic() + 45
            while version() != new:
                if time.monotonic() >= deadline:
                    raise RuntimeError("installed app did not switch versions")
                time.sleep(.25)
            run("codesign", "--verify", "--deep", "--strict", bundle)
            # Signing and installing the desktop must preserve the remote
            # binaries covered by the SSH deployment manifest.
            assets = bundle / "Contents/Resources/relay"
            for artifact in json.loads((assets / "manifest.json").read_text())["artifacts"]:
                with gzip.open(assets / artifact["file"], "rb") as stream:
                    if hashlib.sha256(stream.read()).hexdigest() != artifact["sha256"]:
                        raise RuntimeError(f"relay checksum mismatch: {artifact['file']}")
            downloads = [r for r in requests if r.endswith((".delta", ".tar.gz"))]
            expected = [patch_path, archive] if damage else [patch_path]
            if downloads != expected:
                raise RuntimeError(f"expected {expected}, received {downloads}")
            print(f"{folder.name}: {old} -> {new}, downloads {downloads}, "
                  f"delta={delta['size']} bytes, archive={manifest['size']} bytes", flush=True)
        server.shutdown()


if __name__ == "__main__":
    if os.environ.get("HEARTH_RUN_WINDOW_TESTS") != "1":
        sys.exit("Set HEARTH_RUN_WINDOW_TESTS=1 to run the installation rehearsal.")
    if sys.platform != "darwin":
        sys.exit("The bundle installation rehearsal requires macOS.")
    with tempfile.TemporaryDirectory(prefix="hearth-delta-") as directory:
        verify(Path(directory))
