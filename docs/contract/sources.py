"""Check CloudSigma's public documentation or cache an exact copy for review.

No authentication, arbitrary origin, external link traversal or API calls. A
changed or unavailable page is never a successful verification. Refresh is an
explicit local review action, not part of the network check.
"""
import argparse
import hashlib
import http.client
import json
import re
import signal
import sys
import time
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.parse import quote
from urllib.request import HTTPSHandler, HTTPRedirectHandler, ProxyHandler, Request, build_opener

BASE = 'https://docs.cloudsigma.com/en/latest/'
LOCK = Path(__file__).with_name('sources.json')
MAX_INDEX_BYTES = 1_048_576
MAX_HTML_BYTES = 8_388_608
MAX_TOTAL_BYTES = 128 * 1024 * 1024
MAX_LOCK_BYTES = 128 * 1024
REQUEST_TIMEOUT = 15
TOTAL_TIMEOUT = 180
MAX_PAGES = 300


class _NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _pairs_no_duplicates(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError('duplicate JSON object key')
        result[key] = value
    return result


def _reject_constant(_value):
    raise ValueError('non-JSON numeric constant')


def _valid_name(name):
    return (isinstance(name, str) and re.fullmatch(r' ?[a-zA-Z0-9_-]+', name)
            and not name.startswith('/') and '..' not in name)


def index(data):
    if not isinstance(data, bytes) or len(data) > MAX_INDEX_BYTES:
        raise ValueError('invalid or oversized Sphinx manifest')
    try:
        text = data.decode('utf-8').strip()
        prefix = 'Search.setIndex('
        if not text.startswith(prefix):
            raise ValueError('unexpected Sphinx manifest')
        body = text[len(prefix):]
        # Exactly one closing call paren and at most one optional statement semicolon.
        if body.endswith(';'):
            body = body[:-1]
        if not body.endswith(')'):
            raise ValueError('malformed Sphinx manifest framing')
        payload = body[:-1].strip()
        obj = json.loads(payload, object_pairs_hook=_pairs_no_duplicates,
                         parse_constant=_reject_constant)
    except (UnicodeError, json.JSONDecodeError) as exc:
        raise ValueError('invalid Sphinx manifest JSON') from exc
    if type(obj) is not dict or 'docnames' not in obj:
        raise ValueError('Sphinx manifest must be an object with docnames')
    names = obj['docnames']
    if (type(names) is not list or not names or len(names) > MAX_PAGES
            or any(not _valid_name(name) for name in names)):
        raise ValueError('unexpected Sphinx document names or count')
    pages = [quote(name, safe='') + '.html' for name in names]
    if any(len(page.encode('ascii')) > 255 for page in pages):
        raise ValueError('documentation filename too long')
    if len(set(pages)) != len(names) or 'index.html' not in pages:
        raise ValueError('missing index or duplicate documents')
    return sorted(pages)


def validate_lock_bytes(raw):
    try:
        lock = json.loads(raw.decode('utf-8'), object_pairs_hook=_pairs_no_duplicates,
                          parse_constant=_reject_constant)
    except (UnicodeError, json.JSONDecodeError) as exc:
        raise ValueError('invalid source lock JSON') from exc
    if type(lock) is not dict or not lock:
        raise ValueError('source lock must be a nonempty object')
    for name, digest in lock.items():
        if (not isinstance(name, str) or len(name.encode('ascii', errors='ignore')) > 255
                or not re.fullmatch(r'(?:%20)?[a-zA-Z0-9_-]+\.html', name)):
            raise ValueError('unsafe source lock path')
        if name.startswith('/') or '..' in name or '/' in name or '\\' in name:
            raise ValueError('unsafe source lock path')
        if not isinstance(digest, str) or not re.fullmatch(r'[0-9a-f]{64}', digest):
            raise ValueError('invalid source lock digest')
    if len(lock) > MAX_PAGES or 'index.html' not in lock:
        raise ValueError('invalid source lock page count or missing index')
    return lock


def _read_limited(path, limit):
    path = Path(path)
    try:
        if path.stat().st_size > limit:
            raise ValueError('local documentation input exceeds size limit')
        with path.open('rb') as stream:
            data = stream.read(limit + 1)
    except OSError:
        raise ValueError('local documentation input unavailable') from None
    if len(data) > limit:
        raise ValueError('local documentation input exceeds size limit')
    return data


def load_lock(path=None):
    return validate_lock_bytes(_read_limited(LOCK if path is None else path, MAX_LOCK_BYTES))


def read_page(directory, name):
    if name == 'searchindex.js':
        limit = MAX_INDEX_BYTES
    elif (isinstance(name, str) and len(name.encode('ascii', errors='ignore')) <= 255
          and re.fullmatch(r'(?:%20)?[a-zA-Z0-9_-]+\.html', name)):
        limit = MAX_HTML_BYTES
    else:
        raise ValueError('unsafe documentation filename')
    return _read_limited(Path(directory) / name, limit)


def fetch(name, *, opener=None, deadline=None):
    if not (name == 'searchindex.js' or (isinstance(name, str) and re.fullmatch(r'(?:%20)?[a-zA-Z0-9_-]+\.html', name)
                                          and '/' not in name and '..' not in name)):
        raise ValueError('unsafe documentation filename')
    if name.endswith('.html') and len(name.encode('ascii')) > 255:
        raise ValueError('documentation filename too long')
    time.sleep(0.25)
    if deadline is not None and time.monotonic() >= deadline:
        raise ValueError('documentation retrieval deadline exceeded')
    if opener is None:
        opener = build_opener(ProxyHandler({}), HTTPSHandler(), _NoRedirect())
    url = BASE + name
    request = Request(url, headers={'Accept-Encoding': 'identity', 'User-Agent': 'CloudSigma-contract-drift/1'})
    timeout = REQUEST_TIMEOUT if deadline is None else min(REQUEST_TIMEOUT, max(0.001, deadline-time.monotonic()))
    try:
        response = opener.open(request, timeout=timeout)
        with response:
            status = response.getcode()
            if status != 200:
                raise ValueError('documentation server returned non-200 status')
            headers = response.headers
            if len(headers.get_all('Content-Length', [])) > 1 or len(headers.get_all('Content-Encoding', [])) > 1:
                raise ValueError('ambiguous documentation response headers')
            encoding = headers.get('Content-Encoding', 'identity').lower().strip()
            if encoding not in ('', 'identity'):
                raise ValueError('compressed documentation response refused')
            transfer_encodings = headers.get_all('Transfer-Encoding', [])
            if len(transfer_encodings) > 1 or (transfer_encodings and transfer_encodings[0].lower().strip() != 'chunked'):
                raise ValueError('ambiguous documentation transfer encoding')
            if headers.get('Content-Length') is not None and transfer_encodings:
                raise ValueError('ambiguous documentation response framing')
            limit = MAX_INDEX_BYTES if name == 'searchindex.js' else MAX_HTML_BYTES
            length = headers.get('Content-Length')
            if length is not None and (not length.isdigit() or int(length) > limit):
                raise ValueError('documentation response exceeds size limit')
            chunks, total = [], 0
            while True:
                if deadline is not None and time.monotonic() >= deadline:
                    raise ValueError('documentation retrieval deadline exceeded')
                chunk = response.read(min(65536, limit + 1 - total))
                if not chunk:
                    break
                total += len(chunk)
                if total > limit:
                    raise ValueError('documentation response exceeds size limit')
                chunks.append(chunk)
            if deadline is not None and time.monotonic() >= deadline:
                raise ValueError('documentation retrieval deadline exceeded')
            if length is not None and total != int(length):
                raise ValueError('truncated documentation response')
            data = b''.join(chunks)
    except HTTPError as exc:
        exc.close()
        raise ValueError('documentation request failed') from None
    except (URLError, OSError, TimeoutError, http.client.HTTPException):
        raise ValueError('documentation request failed') from None
    if name.endswith('.html') and b'<h1' not in data:
        raise ValueError('unexpected documentation body')
    return data


def snapshot(read):
    started = time.monotonic()
    deadline = started + TOTAL_TIMEOUT
    manifest = read('searchindex.js')
    files = index(manifest)
    result, total = {}, len(manifest)
    if total > MAX_TOTAL_BYTES:
        raise ValueError('documentation snapshot exceeds total size limit')
    for name in files:
        if time.monotonic() >= deadline:
            raise ValueError('documentation snapshot deadline exceeded')
        data = read(name)
        if time.monotonic() >= deadline:
            raise ValueError('documentation snapshot deadline exceeded')
        if not isinstance(data, bytes) or len(data) > MAX_HTML_BYTES:
            raise ValueError('invalid or oversized documentation page')
        total += len(data)
        if total > MAX_TOTAL_BYTES:
            raise ValueError('documentation snapshot exceeds total size limit')
        result[name] = hashlib.sha256(data).hexdigest()
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--offline', type=Path, help='verify existing local input directory')
    mode.add_argument('--cache', type=Path, help='save fetched docs to a NEW directory')
    parser.add_argument('--record-reviewed', action='store_true', help='replace the lock only from reviewed offline input')
    args = parser.parse_args()
    if args.record_reviewed and not args.offline:
        parser.error('--record-reviewed requires --offline')
    if args.cache:
        args.cache.mkdir(exist_ok=False)
    deadline = time.monotonic() + TOTAL_TIMEOUT

    def read(name):
        limit = MAX_INDEX_BYTES if name == 'searchindex.js' else MAX_HTML_BYTES
        data = (_read_limited(args.offline / name, limit) if args.offline else fetch(name, deadline=deadline))
        if args.cache:
            (args.cache / name).write_bytes(data)
        return data

    if not args.offline and hasattr(signal, 'SIGALRM'):
        old_handler = signal.signal(signal.SIGALRM, lambda *_: (_ for _ in ()).throw(ValueError('documentation snapshot deadline exceeded')))
        signal.setitimer(signal.ITIMER_REAL, TOTAL_TIMEOUT)
    try:
        current = snapshot(read)
    finally:
        if not args.offline and hasattr(signal, 'SIGALRM'):
            signal.setitimer(signal.ITIMER_REAL, 0)
            signal.signal(signal.SIGALRM, old_handler)
    if args.record_reviewed:
        LOCK.write_text(json.dumps(current, indent=2, sort_keys=True) + '\n')
        print('Recorded', len(current), 'reviewed pages')
        return 0
    expected = load_lock()
    changes = sorted(k for k in set(current) | set(expected) if current.get(k) != expected.get(k))
    for k in changes:
        print('added' if k not in expected else 'removed' if k not in current else 'changed', k)
    print(f'{len(current)} pages; {len(changes)} differences')
    return int(bool(changes))


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (ValueError, OSError) as exc:
        print('documentation drift check failed:', type(exc).__name__, file=sys.stderr)
        sys.exit(2)
