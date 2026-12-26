import hashlib
import importlib.util
import io
import json
from email.message import Message
import tempfile
import unittest
from pathlib import Path
from urllib.error import HTTPError

PATH = Path(__file__).with_name('sources.py')
spec = importlib.util.spec_from_file_location('contract_sources_drift_test', PATH)
sources = importlib.util.module_from_spec(spec)
spec.loader.exec_module(sources)


class Response:
    def __init__(self, data, status=200, headers=None):
        self.data, self.status = data, status
        self.headers = Message()
        for key, value in (headers or {}).items(): self.headers[key] = value
        self.pos = 0
    def getcode(self): return self.status
    def read(self, size=-1):
        part = self.data[self.pos:self.pos + size]
        self.pos += len(part)
        return part
    def __enter__(self): return self
    def __exit__(self, *_): return False


class Opener:
    def __init__(self, response): self.response, self.request, self.timeout = response, None, None
    def open(self, request, timeout):
        self.request, self.timeout = request, timeout
        if isinstance(self.response, Exception): raise self.response
        return self.response


class SourceDriftTests(unittest.TestCase):
    def test_index_framing_and_schema(self):
        valid = b' Search.setIndex({"docnames":["index"," okay"]});\n'
        self.assertEqual(sources.index(valid), ['%20okay.html', 'index.html'])
        bad = [
            b'Search.setIndex({"docnames":["index"]}',
            b'Search.setIndex({"docnames":["index"]});;',
            b'Search.setIndex({"docnames":["index"],"docnames":["index"]})',
            b'Search.setIndex({"meta":{"x":0,"x":1},"docnames":["index"]})',
            b'Search.setIndex({"meta":NaN,"docnames":["index"]})',
            b'Search.setIndex({"docnames":{"index":0}})', b'Search.setIndex({})',
            b'Search.setIndex(["index"])',
            b'Search.setIndex({"docnames":["index",27]})',
            b'Search.setIndex({"docnames":["index","index"]})',
            b'Search.setIndex({"docnames":["index","../bad"]})',
            b'Search.setIndex({"docnames":["index","a%2Fb"]})',
            ('Search.setIndex(' + json.dumps({'docnames': ['index', 'a' * 251]}) + ')').encode(),
            b'Search.setIndex({"docnames":["index"]});evil()',
        ]
        for raw in bad:
            with self.subTest(raw=raw):
                with self.assertRaises(ValueError): sources.index(raw)

    def test_lock_strictness(self):
        digest = 'a' * 64
        self.assertEqual(sources.validate_lock_bytes(json.dumps({'index.html': digest}).encode()), {'index.html': digest})
        large_legal = {'index.html': digest}
        large_legal.update({f'p{i:03d}' + 'a' * 205 + '.html': digest for i in range(299)})
        self.assertEqual(len(sources.validate_lock_bytes(json.dumps(large_legal).encode())), 300)
        for raw in (b'{"index.html":"' + digest.encode() + b'","index.html":"' + digest.encode() + b'"}',
                    b'{"../index.html":"' + digest.encode() + b'"}', b'{"index.html":"bad"}',
                    b'{"index.html":NaN}', b'{"' + b'a' * 252 + b'.html":"' + digest.encode() + b'"}', b'[]', b'{}'):
            with self.subTest(raw=raw), self.assertRaises(ValueError): sources.validate_lock_bytes(raw)

    def test_fetch_success_policy_and_bounds(self):
        opener = Opener(Response(b'<h1>safe</h1>', headers={'Content-Length': '13', 'Content-Encoding': 'identity'}))
        with self.assertRaises(ValueError): # Avoid pacing delay in this test while exercising actual validation.
            sources.fetch('../index.html', opener=opener)
        import unittest.mock as mock
        with mock.patch.object(sources.time, 'sleep'):
            data = sources.fetch('index.html', opener=opener, deadline=sources.time.monotonic() + 10)
        self.assertEqual(data, b'<h1>safe</h1>')
        self.assertEqual(opener.request.full_url, sources.BASE + 'index.html')
        self.assertEqual(opener.request.get_header('Accept-encoding'), 'identity')
        self.assertLessEqual(opener.timeout, sources.REQUEST_TIMEOUT)
        duplicate_transfer = Response(b'<h1>bad</h1>')
        duplicate_transfer.headers.add_header('Transfer-Encoding', 'chunked')
        duplicate_transfer.headers.add_header('Transfer-Encoding', 'gzip')
        for response in (duplicate_transfer, Response(b'<h1>redirect body</h1>', 302),
                         Response(b'<h1>compressed</h1>', headers={'Content-Encoding': 'gzip'}),
                         Response(b'<h1>oversize</h1>', headers={'Content-Length': str(sources.MAX_HTML_BYTES + 1)}),
                         Response(b'x' * (sources.MAX_HTML_BYTES + 1))):
            with mock.patch.object(sources.time, 'sleep'), self.assertRaises(ValueError):
                sources.fetch('index.html', opener=Opener(response), deadline=sources.time.monotonic() + 10)
        with mock.patch.object(sources.time, 'sleep'), self.assertRaises(ValueError):
            sources.fetch('index.html', opener=Opener(HTTPError('https://docs.cloudsigma.com/', 302, 'redirect', {}, io.BytesIO(b'body'))))

    def test_snapshot_and_offline_cli_change_statuses(self):
        raw = b'Search.setIndex({"docnames":["index","new"]})'
        page = b'<html><h1>doc</h1></html>'
        self.assertEqual(sources.snapshot(lambda name: raw if name == 'searchindex.js' else page),
                         {'index.html': hashlib.sha256(page).hexdigest(), 'new.html': hashlib.sha256(page).hexdigest()})
        # Verify CLI's exact added/removed/changed classification against a temporary lock.
        import contextlib, sys
        from io import StringIO
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); snap = root / 'snap'; snap.mkdir()
            (snap / 'searchindex.js').write_bytes(raw); (snap / 'index.html').write_bytes(page); (snap / 'new.html').write_bytes(page)
            lock = root / 'lock.json'; original_lock = sources.LOCK; original_loader = sources.load_lock
            try:
                sources.LOCK = lock
                sources.load_lock = lambda path=lock: original_loader(lock)
                lock.write_text(json.dumps({'gone.html': '0' * 64, 'index.html': '1' * 64}))
                old_argv, sys.argv = sys.argv, ['sources.py', '--offline', str(snap)]
                output = StringIO()
                try:
                    with contextlib.redirect_stdout(output):
                        self.assertEqual(sources.main(), 1)
                finally:
                    sys.argv = old_argv
                self.assertIn('added new.html', output.getvalue())
                self.assertIn('removed gone.html', output.getvalue())
                self.assertIn('changed index.html', output.getvalue())
                (snap / 'searchindex.js').write_bytes(b'bad framing')
                old_argv, sys.argv = sys.argv, ['sources.py', '--offline', str(snap)]
                try:
                    with self.assertRaises(ValueError): sources.main()
                finally:
                    sys.argv = old_argv
                ticks = iter([0.0, 0.0, sources.TOTAL_TIMEOUT + 1])
                with unittest.mock.patch.object(sources.time, 'monotonic', side_effect=lambda: next(ticks)):
                    with self.assertRaises(ValueError):
                        sources.snapshot(lambda name: raw if name == 'searchindex.js' else page)
            finally:
                sources.LOCK = original_lock
                sources.load_lock = original_loader


if __name__ == '__main__': unittest.main()
