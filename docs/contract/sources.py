"""Check CloudSigma's public documentation or cache an exact copy for review.

No authentication, arbitrary origin, external link traversal or API calls. A
changed or unavailable page is never a successful verification. Refresh is an
explicit local review action, not part of the network check.
"""
import argparse
import hashlib
import json
import re
import subprocess
import sys
import time
from pathlib import Path
from urllib.parse import quote

BASE = 'https://docs.cloudsigma.com/en/latest/'
LOCK = Path(__file__).with_name('sources.json')


def index(data):
    text = data.decode('utf-8').strip()
    if not text.startswith('Search.setIndex('):
        raise ValueError('unexpected Sphinx manifest')
    names = json.loads(text[len('Search.setIndex('):].rstrip(';').removesuffix(')'))['docnames']
    if not names or len(names) > 300 or not all(re.fullmatch(r' ?[a-zA-Z0-9_-]+', k) for k in names):
        raise ValueError('unexpected Sphinx document names or count: review manually')
    pages = sorted(quote(k) + '.html' for k in names)
    if len(set(pages)) != len(names) or 'index.html' not in pages:
        raise ValueError('missing index or duplicate documents')
    return pages


def fetch(name):
    time.sleep(0.25)
    data = subprocess.check_output(['curl', '-q', '--fail', '--silent', '--show-error',
                                    '--proto', '=https', '--max-time', '25', '--max-filesize',
                                    '8388608', '--', BASE + name])
    if name.endswith('.html') and b'<h1' not in data:
        raise ValueError('unexpected response: ' + name)
    return data


def snapshot(read):
    manifest = read('searchindex.js')
    files = index(manifest)
    return {name: hashlib.sha256(read(name)).hexdigest() for name in files}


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

    def read(name):
        if args.offline:
            return (args.offline / name).read_bytes()
        data = fetch(name)
        if args.cache:
            (args.cache / name).write_bytes(data)
        return data

    current = snapshot(read)
    if args.record_reviewed:
        LOCK.write_text(json.dumps(current, indent=2, sort_keys=True) + '\n')
        print('Recorded', len(current), 'reviewed pages')
        return 0
    expected = json.loads(LOCK.read_text())
    changes = sorted(k for k in set(current) | set(expected) if current.get(k) != expected.get(k))
    for k in changes:
        print('added' if k not in expected else 'removed' if k not in current else 'changed', k)
    print(f'{len(current)} pages; {len(changes)} differences')
    return int(bool(changes))


if __name__ == '__main__':
    sys.exit(main())
