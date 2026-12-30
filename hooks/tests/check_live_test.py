"""How check_live.py treats an edge that is still taking a deploy.

A real HTTP fetch, against a server that behaves like the site's edge just after
a deploy: it answers with the previous site for a while, and it caches by the
whole address, so asking the same one twice gives the same answer twice. Seven
deploys were marked failed for a site that was right a few seconds later, and
each of them skipped telling search engines which pages had changed.

Run with: python3 hooks/tests/check_live_test.py (internal/docs runs it with the Go tests).
"""

from __future__ import annotations

import contextlib
import gzip
import http.server
import io
import os
import sys
import tempfile
import threading
import unittest
import unittest.mock
from pathlib import Path

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import check_live  # noqa: E402

PAGES = ["", "start-here/", "guides/", "runners-without-kubernetes/", "quickstart/", "alternatives/", "faq/"]


def build(origin, words):
    """The files check_live.py reads, in a site whose pages say these words."""
    files = {}
    for path in PAGES:
        files[path] = f'''<title>{path}</title><link rel="canonical" href="{origin}{path}"><h1>{path}</h1>
<script type="application/ld+json">{{"description": "{words}"}}</script>'''.encode()
    rows = "".join(f"<url><loc>{origin}{path}</loc></url>" for path in PAGES)
    files["sitemap.xml"] = f'<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">{rows}</urlset>'.encode()
    files["sitemap.xml.gz"] = gzip.compress(files["sitemap.xml"])
    files["robots.txt"] = f"Sitemap: {origin}sitemap.xml".encode()
    files["brand/social-card.png"] = b"a picture"
    return files


class Edge(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        cache = self.server.cache
        if self.path not in cache:
            files = self.server.new if self.server.deployed else self.server.old
            cache[self.path] = files.get(self.path.partition("?")[0].lstrip("/"))
        body = cache[self.path]
        self.send_response(200 if body is not None else 404)
        self.end_headers()
        self.wfile.write(body or b"")

    def log_message(self, *args):
        pass


class CheckLive(unittest.TestCase):
    def setUp(self):
        proxy = unittest.mock.patch.dict(os.environ, {"no_proxy": "127.0.0.1"})
        proxy.start()
        self.addCleanup(proxy.stop)
        self.edge = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Edge)
        self.addCleanup(self.edge.server_close)
        self.addCleanup(self.edge.shutdown)
        threading.Thread(target=self.edge.serve_forever, daemon=True).start()
        origin = f"http://127.0.0.1:{self.edge.server_port}/"
        self.edge.old, self.edge.new = build(origin, "before"), build(origin, "after")
        self.edge.cache, self.edge.deployed = {}, False

        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        for path, body in self.edge.new.items():
            file = Path(folder.name, "site", path, "index.html" if path in PAGES else "")
            file.parent.mkdir(parents=True, exist_ok=True)
            file.write_bytes(body)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(folder.name)

    def run_check(self, deployed_after=None):
        """Run the check against an edge that has the deploy after so many waits, and count the waits."""
        waits = []

        def wait(seconds):
            waits.append(seconds)
            self.edge.deployed = len(waits) == deployed_after or self.edge.deployed

        with unittest.mock.patch.object(check_live.time, "sleep", wait):
            with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
                try:
                    check_live.main()
                    return len(waits), None
                except Exception as problem:
                    return len(waits), problem

    def test_a_site_that_is_right_is_checked_once(self):
        self.edge.deployed = True
        self.assertEqual(self.run_check(), (0, None))

    def test_an_edge_that_still_has_the_last_site_is_asked_again(self):
        self.assertEqual(self.run_check(deployed_after=2), (2, None))

    def test_a_file_the_edge_does_not_have_yet_is_asked_for_again(self):
        self.edge.old = {}
        self.assertEqual(self.run_check(deployed_after=1), (1, None))

    def test_a_site_that_stays_wrong_fails(self):
        waits, problem = self.run_check()
        self.assertEqual(waits, check_live.ATTEMPTS - 1)
        self.assertIn("published structured data differs", str(problem))


if __name__ == "__main__":
    unittest.main()
