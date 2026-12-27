#!/usr/bin/env python3
"""Run the exact-checkout API contract gate using only reviewed local inputs."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import resource
import signal
import subprocess
import sys
import tempfile
import lxml

ROOT = Path(__file__).resolve().parent.parent
CONTRACT = ROOT / 'docs' / 'contract'
MAX_SNAPSHOT_BYTES = 128 * 1024 * 1024
MAX_CAPTURE = 1024 * 1024
TIMEOUT = 300
SDK_PACKAGE = 'github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma'
HELPER_PACKAGE = 'github.com/cloudsigma/cloudsigma-sdk-go/docs/contract/internal/inventory'



class GateError(Exception):
    pass


class InputChanged(GateError):
    """The checkout or documentation changed during a verification run."""


class PrivateArgumentParser(argparse.ArgumentParser):
    def error(self, message):
        # argparse embeds raw argv tokens and values in its default diagnostic.
        self.exit(2, 'api contract gate: invalid arguments\n')


def run(argv, *, cwd, env, timeout=TIMEOUT, stdout=None):
    # Output is always private and bounded while the child is running.
    with tempfile.TemporaryFile() as out, tempfile.TemporaryFile() as err:
        child = None
        try:
            child = subprocess.Popen(argv, cwd=cwd, env=env, stdin=subprocess.DEVNULL,
                                     stdout=stdout if stdout is not None else out, stderr=err,
                                     start_new_session=True,
                                     preexec_fn=lambda: resource.setrlimit(resource.RLIMIT_FSIZE, (64 * 1024 * 1024, 64 * 1024 * 1024)))
            code = child.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            if child is not None:
                try: os.killpg(child.pid, signal.SIGKILL)
                except ProcessLookupError: pass
                child.wait()
            raise GateError('command timed out') from None
        except OSError as exc:
            raise GateError(f'command did not complete ({type(exc).__name__})') from None
        result = subprocess.CompletedProcess(argv, code)
        err.seek(0, os.SEEK_END)
        if err.tell() > MAX_CAPTURE:
            raise GateError('command emitted excessive diagnostics')
        if result.returncode:
            raise GateError(f'command failed (exit {result.returncode})')
        if stdout is not None:
            return b''
        out.seek(0, os.SEEK_END)
        if out.tell() > MAX_CAPTURE:
            raise GateError('command emitted excessive output')
        out.seek(0)
        err.seek(0)
        return out.read(MAX_CAPTURE + 1), err.read(MAX_CAPTURE + 1)


def git(root, *args, env):
    return run(['git', *args], cwd=root, env=env, timeout=30)[0].decode('utf-8', 'strict').strip()


def regular_file(path):
    return path.is_file() and not path.is_symlink()


def tree_fingerprint(root):
    paths = ['go.mod', 'go.sum']
    for base in ('cloudsigma', 'docs/contract', 'tools'):
        start = root / base
        if not start.is_dir() or start.is_symlink():
            raise GateError('required source directory is missing or unsafe')
        for p in start.rglob('*'):
            if p.is_symlink():
                raise GateError('symlink in source or contract inputs')
            if p.is_file():
                paths.append(str(p.relative_to(root)))
            elif not p.is_dir():
                raise GateError('non-regular source or contract input')
    paths = sorted(set(paths))
    digest = hashlib.sha256()
    for rel in paths:
        path = root / rel
        if not regular_file(path):
            raise GateError('required local contract input is missing or unsafe')
        digest.update(rel.encode()); digest.update(b'\0'); digest.update(path.read_bytes()); digest.update(b'\0')
    return digest.hexdigest()


def check_index_flags(root, env):
    flags = git(root, 'ls-files', '-v', '-z', env=env).split('\0')
    if any(entry and not entry.startswith('H ') for entry in flags):
        raise GateError('Git index has hidden or unmerged source entries')
    tracked = {entry[2:] for entry in flags if entry}
    required = {'tools/check-api-contract.py', 'tools/test_check_api_contract.py',
                'docs/contract/build.py', 'docs/contract/sources.py', 'docs/contract/sources.json'}
    if not required.issubset(tracked):
        raise GateError('required verifier inputs are not tracked')


def ignored_untracked(root, env):
    return git(root, 'ls-files', '-oi', '--exclude-standard', env=env)


def check_snapshot(directory):
    if not directory.is_absolute() or directory.is_symlink() or not directory.is_dir():
        raise GateError('snapshot must be an absolute, existing regular directory')
    if directory.resolve() == ROOT or ROOT in directory.resolve().parents:
        raise GateError('snapshot must be outside the checkout')
    if not regular_file(CONTRACT / 'sources.json'):
        raise GateError('local source lock is missing or unsafe')
    lock = json.loads((CONTRACT / 'sources.json').read_text(encoding='utf-8'))
    expected = set(lock) | {'searchindex.js'}
    entries = list(directory.iterdir())
    if {p.name for p in entries} != expected:
        raise GateError('snapshot has missing or extra entries')
    total = 0
    for p in entries:
        if p.is_symlink() or not p.is_file():
            raise GateError('snapshot entries must be regular files')
        total += p.stat().st_size
        if total > MAX_SNAPSHOT_BYTES:
            raise GateError('snapshot exceeds size limit')
    digest = hashlib.sha256()
    for p in sorted(entries, key=lambda p: p.name):
        digest.update(p.name.encode('utf-8') + b'\0')
        with p.open('rb') as stream:
            while True:
                block = stream.read(65536)
                if not block: break
                digest.update(block)
    digest.update(hashlib.sha256((CONTRACT / 'sources.json').read_bytes()).digest())
    return digest.hexdigest()


def validate_head(value):
    if not re.fullmatch(r'[0-9a-f]{40}', value):
        raise GateError('expected-head must be a full lowercase Git SHA-1')


def contract_test_count(stdout, stderr):
    # Default unittest discovery writes one dot per success and one final
    # summary to stderr. Do not join an unrelated OK to a later skipped run.
    summary = re.fullmatch(
        rb'(\.+)\n-{70}\nRan ([1-9][0-9]{0,6}) (test|tests) in [0-9]+\.[0-9]+s\n\nOK\n',
        stderr,
    )
    if stdout or not summary:
        raise GateError('contract unit-test suite was empty, skipped or incomplete')
    count = int(summary[2])
    if count != len(summary[1]) or (summary[3] == b'test') != (count == 1):
        raise GateError('contract unit-test count does not match progress')
    return count


def main():
    parser = PrivateArgumentParser(prog='check-api-contract.py',
                                   description='Verify a local API contract checkout', allow_abbrev=False)
    parser.add_argument('--snapshot', required=True, type=Path)
    parser.add_argument('--expected-head', required=True)
    args = parser.parse_args()
    validate_head(args.expected_head)
    root = Path.cwd().resolve()
    if root != ROOT.resolve():
        raise GateError('run from the checkout root')
    if Path(__file__).resolve().parent != root / 'tools':
        raise GateError('verifier is not located in the checkout tools directory')
    temporary = Path(tempfile.gettempdir()).resolve()
    if temporary.is_relative_to(root) or temporary.is_relative_to(args.snapshot.resolve()):
        raise GateError('temporary output must be outside the checkout and snapshot')
    py_path = Path(lxml.__file__).resolve().parent.parent
    env = {'PATH': os.environ.get('PATH', os.defpath), 'HOME': os.environ.get('HOME', '/nonexistent'), 'LC_ALL': 'C',
           'GOWORK': 'off', 'GOPROXY': 'off', 'GOTOOLCHAIN': 'local', 'GOENV': 'off', 'GOFLAGS': '',
           'PYTHONDONTWRITEBYTECODE': '1', 'PYTHONNOUSERSITE': '1', 'PYTHONPATH': str(py_path)}
    for key in ('GOMODCACHE', 'GOCACHE', 'GOPATH', 'TMPDIR', 'CGO_ENABLED', 'GOMAXPROCS'):
        if key in os.environ: env[key] = os.environ[key]
    head = git(root, 'rev-parse', 'HEAD', env=env)
    if head != args.expected_head:
        raise GateError('checkout HEAD does not match expected-head')
    tree = git(root, 'rev-parse', 'HEAD^{tree}', env=env)
    top = git(root, 'rev-parse', '--show-toplevel', env=env)
    if Path(top).resolve() != root:
        raise GateError('Git checkout root mismatch')
    status = git(root, 'status', '--porcelain=v1', '--untracked-files=all', env=env)
    if status:
        raise GateError('checkout is not clean')
    check_index_flags(root, env)
    if ignored_untracked(root, env):
        raise GateError('ignored untracked files exist')
    source_digest = tree_fingerprint(root)
    source_lock_digest = hash_file(CONTRACT / 'sources.json')
    snapshot_lock = check_snapshot(args.snapshot)
    lockfile = CONTRACT / 'sources.json'
    if not regular_file(lockfile):
        raise GateError('source lock is unsafe')
    run([sys.executable, '-B', str(CONTRACT / 'sources.py'), '--offline', str(args.snapshot)], cwd=root, env=env)
    if check_snapshot(args.snapshot) != snapshot_lock:
        raise GateError('snapshot or source lock changed during validation')
    version_go = run(['go', 'version'], cwd=root, env=env)[0].decode().strip()
    version_py = sys.version.split()[0]
    with tempfile.TemporaryDirectory(prefix='api-contract-gate-') as temp:
        receipt = Path(temp) / 'tests.jsonl'
        with receipt.open('wb') as stream:
            run(['go', 'test', '-count=1', '-json', '-mod=readonly', './...'], cwd=root, env=env,
                timeout=TIMEOUT, stdout=stream)
        receipt_digest = hash_file(receipt)
        run([sys.executable, '-B', str(CONTRACT / 'build.py'), str(args.snapshot), '--check', '--tests', str(receipt)], cwd=root, env=env)
        receipt_counts = validate_receipt(receipt)
        if hash_file(receipt) != receipt_digest:
            raise GateError('test receipt changed during verification')
    unit_count = contract_test_count(*run(
        [sys.executable, '-B', '-m', 'unittest', 'discover', '-s', str(CONTRACT), '-p', 'test_*.py'],
        cwd=root, env=env,
    ))
    lxml_version = run([sys.executable, '-B', '-c', 'import lxml;print(lxml.__version__)'], cwd=root, env=env)[0].decode().strip()
    if (git(root, 'rev-parse', 'HEAD', env=env) != head
            or git(root, 'rev-parse', 'HEAD^{tree}', env=env) != tree
            or git(root, 'status', '--porcelain=v1', '--untracked-files=all', env=env)):
        raise InputChanged()
    check_index_flags(root, env)
    if ignored_untracked(root, env):
        raise GateError('ignored untracked files appeared during verification')
    if tree_fingerprint(root) != source_digest or check_snapshot(args.snapshot) != snapshot_lock or hash_file(CONTRACT / 'sources.json') != source_lock_digest:
        raise InputChanged()
    print(json.dumps({'result': 'pass', 'head': head, 'tree': tree,
                      'source_lock_sha256': source_lock_digest, 'snapshot_sha256': snapshot_lock, 'go_test_jsonl_sha256': receipt_digest,
                      'go': version_go, 'python': version_py, 'lxml': lxml_version, 'contract_tests': unit_count,
                      'sdk_test_count': receipt_counts['sdk_tests'], 'sdk_subtest_count': receipt_counts['sdk_subtests'],
                      'sdk_package': SDK_PACKAGE, 'test_receipt': 'fresh; all SDK tests passed; no SDK skips/failures',
                      'scope': 'local-only; unauthenticated; no live provider requests; not hosted-CI evidence'},
                     sort_keys=True, separators=(',', ':')))


def hash_file(path):
    digest = hashlib.sha256()
    with path.open('rb') as stream:
        while True:
            block = stream.read(65536)
            if not block: break
            digest.update(block)
    return digest.hexdigest()


def validate_receipt(path):
    packages = {}
    total = 0
    with path.open('rb') as stream:
        for raw in stream:
            total += len(raw)
            if total > 64 * 1024 * 1024:
                raise GateError('Go test event stream exceeds limit')
            try:
                event = json.loads(raw, object_pairs_hook=lambda pairs: unique_pairs(pairs))
            except (ValueError, UnicodeError):
                raise GateError('Go test event stream is invalid') from None
            action, package = event.get('Action'), event.get('Package')
            if action not in {'start', 'run', 'pause', 'cont', 'pass', 'fail', 'skip', 'output'} or not isinstance(package, str):
                raise GateError('Go test event is malformed')
            state = packages.setdefault(package, {'started': False, 'terminal': None, 'tests': {}})
            if state['terminal']:
                raise GateError('Go test event followed package completion')
            name = event.get('Test')
            if action == 'start':
                if state['started'] or name is not None: raise GateError('duplicate package start')
                state['started'] = True; continue
            if not state['started']: raise GateError('event before package start')
            if action == 'fail': raise GateError('Go test failure')
            if action in {'pass', 'skip'} and name is None:
                if action == 'skip' and package == HELPER_PACKAGE: state['terminal'] = 'skip'
                elif action == 'pass': state['terminal'] = 'pass'
                else: raise GateError('unexpected package skip')
            elif action in {'run', 'pause', 'cont', 'pass', 'skip'}:
                if not isinstance(name, str) or not name: raise GateError('malformed test event')
                prev = state['tests'].get(name)
                if action == 'run' and prev is None: state['tests'][name] = 'run'
                elif action == 'pause' and prev == 'run': state['tests'][name] = 'pause'
                elif action == 'cont' and prev == 'pause': state['tests'][name] = 'cont'
                elif action in {'pass', 'skip'} and prev in {'run', 'cont'}: state['tests'][name] = action
                else: raise GateError('unordered or duplicate test event')
    if SDK_PACKAGE not in packages: raise GateError('SDK package absent from Go test run')
    if HELPER_PACKAGE not in packages: raise GateError('contract inventory helper absent from Go test run')
    for package, state in packages.items():
        if not state['started'] or state['terminal'] not in {'pass', 'skip'}: raise GateError('package incomplete')
        if state['terminal'] == 'skip' and (package != HELPER_PACKAGE or state['tests']): raise GateError('unexpected skipped package')
        if any(x not in {'pass'} for x in state['tests'].values()): raise GateError('test-level skip or unfinished test')
    sdk = packages[SDK_PACKAGE]
    top_tests = sum(1 for name, value in sdk['tests'].items() if '/' not in name and value == 'pass')
    if sdk['terminal'] != 'pass' or not top_tests: raise GateError('SDK top-level tests missing or skipped')
    return {'sdk_tests': top_tests,
            'sdk_subtests': sum(1 for name, value in sdk['tests'].items() if '/' in name and value == 'pass')}


def unique_pairs(pairs):
    result = {}
    for key, value in pairs:
        if key in result: raise ValueError('duplicate key')
        result[key] = value
    return result


if __name__ == '__main__':
    try:
        sys.exit(main())
    except InputChanged:
        print('api contract gate failed: source or snapshot changed during verification', file=sys.stderr)
        sys.exit(2)
    except (GateError, OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        # Exception messages may contain private filesystem paths or input text.
        print('api contract gate failed', file=sys.stderr)
        sys.exit(2)
