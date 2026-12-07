#!/usr/bin/env python3
"""Serve the checked-out StepHarbor website locally without generating files."""
import argparse
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[1]
WEBSITE = ROOT / "website"
CATALOG = ROOT / "plugins" / "catalog.json"


class PreviewHandler(SimpleHTTPRequestHandler):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, directory=str(WEBSITE), **kwargs)

    def translate_path(self, path):
        # Serve the same authoritative catalog that GitHub Pages copies at
        # publication time. Other paths remain relative to website/.
        if urlsplit(path).path == "/plugin-catalog.json":
            return str(CATALOG)
        return super().translate_path(path)

    def end_headers(self):
        self.send_header("Cache-Control", "no-store")
        super().end_headers()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=8080,
                        help="local HTTP port (default: 8080)")
    args = parser.parse_args()
    if not 1 <= args.port <= 65535:
        parser.error("--port must be between 1 and 65535")
    if not (WEBSITE / "index.html").is_file() or not CATALOG.is_file():
        parser.error("website or plugin catalog missing from the checkout")
    try:
        with ThreadingHTTPServer(("127.0.0.1", args.port), PreviewHandler) as server:
            print(f"中文 / Chinese: http://localhost:{args.port}/zh.html", flush=True)
            print(f"English:       http://localhost:{args.port}/", flush=True)
            print(f"Playground:    http://localhost:{args.port}/zh.html#playground", flush=True)
            print(f"Plugin catalog: http://localhost:{args.port}/zh.html#plugins", flush=True)
            print("Press Ctrl-C to stop. Refresh the browser to see saved changes.", flush=True)
            server.serve_forever()
    except KeyboardInterrupt:
        return 0
    except OSError as exc:
        parser.exit(1, f"Cannot start preview on port {args.port}: {exc}. Try --port 8081.\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
