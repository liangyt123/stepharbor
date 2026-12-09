#!/usr/bin/env python3
"""Serve the same generated public site as GitHub Pages, without writing files."""
import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import mimetypes
from pathlib import Path
import runpy
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[1]
render_site = runpy.run_path(str(ROOT / "scripts/build-website.py"))["render_site"]


class PreviewHandler(BaseHTTPRequestHandler):
    def serve(self, body):
        path = urlsplit(self.path).path
        name = "index.html" if path == "/" else path.removeprefix("/")
        try:
            files = render_site(ROOT)
        except (OSError, ValueError) as exc:
            self.log_error("website generation failed: %s", exc)
            self.send_error(500, "Website generation failed")
            return
        if name not in files:
            self.send_error(404)
            return
        data = files[name]
        # Do not depend on the runner's optional MIME database for browser
        # assets: browsers reject stylesheets served as octet-stream.
        known_types = {
            ".html": "text/html",
            ".css": "text/css",
            ".js": "text/javascript",
            ".json": "application/json",
        }
        content_type = known_types.get(Path(name).suffix.lower())
        if content_type is None:
            content_type = mimetypes.guess_type(name)[0] or "application/octet-stream"
        if content_type.startswith("text/") or content_type in ("application/json", "application/javascript"):
            content_type += "; charset=utf-8"
        self.send_response(200)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        if body:
            self.wfile.write(data)

    def do_GET(self):
        self.serve(True)

    def do_HEAD(self):
        self.serve(False)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=8080,
                        help="local HTTP port (default: 8080)")
    args = parser.parse_args()
    if not 1 <= args.port <= 65535:
        parser.error("--port must be between 1 and 65535")
    try:
        render_site(ROOT)
        with ThreadingHTTPServer(("127.0.0.1", args.port), PreviewHandler) as server:
            print(f"中文 / Chinese: http://localhost:{args.port}/zh.html", flush=True)
            print(f"English:       http://localhost:{args.port}/", flush=True)
            print(f"Reference:     http://localhost:{args.port}/reference-zh.html", flush=True)
            print(f"Playground:    http://localhost:{args.port}/zh.html#playground", flush=True)
            print(f"Plugin catalog: http://localhost:{args.port}/zh.html#plugins", flush=True)
            print("Press Ctrl-C to stop. Refresh the browser to see saved changes.", flush=True)
            server.serve_forever()
    except KeyboardInterrupt:
        return 0
    except (OSError, ValueError) as exc:
        parser.exit(1, f"Cannot start preview: {exc}\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
