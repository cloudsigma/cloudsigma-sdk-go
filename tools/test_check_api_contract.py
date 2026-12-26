import importlib.util
import json
import tempfile
import unittest
import sys
from pathlib import Path

SCRIPT = Path(__file__).with_name('check-api-contract.py')
spec = importlib.util.spec_from_file_location('check_api_contract', SCRIPT)
gate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gate)

SDK = gate.SDK_PACKAGE
HELPER = gate.HELPER_PACKAGE


class GateTests(unittest.TestCase):
    def test_expected_head_requires_full_lowercase_sha(self):
        for value in ('abc', 'A' * 40, 'g' * 40):
            with self.subTest(value=value), self.assertRaises(gate.GateError):
                gate.validate_head(value)

    def test_snapshot_requires_exact_regular_entries_and_absolute_path(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp) / 'snapshot'
            directory.mkdir()
            (directory / 'index.html').write_bytes(b'x')
            (directory / 'searchindex.js').write_bytes(b'x')
            (directory / 'extra.html').write_bytes(b'x')
            with self.assertRaisesRegex(gate.GateError, 'missing or extra'):
                gate.check_snapshot(directory)
            with self.assertRaises(gate.GateError):
                gate.check_snapshot(Path('relative'))

    def test_receipt_requires_real_sdk_tests_and_no_test_skips(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / 'r.jsonl'
            def write(events):
                path.write_text(''.join(json.dumps(e) + '\n' for e in events))
            events = [
                {'Action': 'start', 'Package': HELPER}, {'Action': 'skip', 'Package': HELPER},
                {'Action': 'start', 'Package': SDK}, {'Action': 'run', 'Package': SDK, 'Test': 'T'},
                {'Action': 'pass', 'Package': SDK, 'Test': 'T'}, {'Action': 'pass', 'Package': SDK},
            ]
            write(events)
            gate.validate_receipt(path)
            events[4]['Action'] = 'skip'
            write(events)
            with self.assertRaises(gate.GateError):
                gate.validate_receipt(path)
            events[4]['Action'] = 'pass'
            events[3]['Test'] = 'not-run'
            write(events)
            with self.assertRaises(gate.GateError):
                gate.validate_receipt(path)

    def test_receipt_requires_helper_and_nonzero_sdk_top_level_tests(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / 'r.jsonl'
            def write(events): path.write_text(''.join(json.dumps(e) + '\n' for e in events))
            write([{'Action':'start','Package':SDK}, {'Action':'run','Package':SDK,'Test':'T'},
                   {'Action':'pass','Package':SDK,'Test':'T'}, {'Action':'pass','Package':SDK}])
            with self.assertRaises(gate.GateError): gate.validate_receipt(path)
            write([{'Action':'start','Package':HELPER}, {'Action':'skip','Package':HELPER},
                   {'Action':'start','Package':SDK}, {'Action':'run','Package':SDK,'Test':'T/sub'},
                   {'Action':'pass','Package':SDK,'Test':'T/sub'}, {'Action':'pass','Package':SDK}])
            with self.assertRaises(gate.GateError): gate.validate_receipt(path)

    def test_git_index_flags_and_ignored_untracked_probe(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            env = {'PATH':'/usr/bin:/bin'}
            result = gate.run(['git','init','-q'], cwd=root, env=env)
            self.assertEqual(result[0], b'')
            (root / '.gitignore').write_text('private-cache\n')
            (root / 'private-cache').write_text('x')
            self.assertTrue(gate.ignored_untracked(root, env))

    def test_receipt_rejects_duplicate_keys_and_failures(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / 'r.jsonl'
            path.write_text('{"Action":"start","Action":"pass","Package":"x"}\n')
            with self.assertRaises(gate.GateError):
                gate.validate_receipt(path)
            path.write_text(json.dumps({'Action':'start','Package':SDK})+'\n'+json.dumps({'Action':'fail','Package':SDK})+'\n')
            with self.assertRaises(gate.GateError):
                gate.validate_receipt(path)

    def test_runner_sanitizes_real_failure_and_bounds_output(self):
        with tempfile.TemporaryDirectory() as temp:
            marker = Path(temp) / 'child-finished'
            code = ("import pathlib,sys;print('PRIVATE_STDOUT_CANARY');print('PRIVATE_STDERR_CANARY',file=sys.stderr);"
                    "pathlib.Path(sys.argv[1]).write_text('done');sys.exit(7)")
            with self.assertRaises(gate.GateError) as caught:
                gate.run([sys.executable, '-I', '-S', '-c', code, str(marker)], cwd=Path(temp),
                         env={'PATH': '/usr/bin:/bin'}, timeout=10)
            self.assertEqual(marker.read_text(), 'done')
            self.assertNotIn('CANARY', str(caught.exception))
            self.assertNotIn(temp, str(caught.exception))

    def test_snapshot_digest_changes_for_same_size_content(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp) / 'snapshot'
            directory.mkdir()
            lock = json.loads((gate.CONTRACT / 'sources.json').read_text())
            for name in lock:
                (directory / name).write_bytes(b'x')
            (directory / 'searchindex.js').write_bytes(b'a')
            first = gate.check_snapshot(directory)
            (directory / 'searchindex.js').write_bytes(b'b')
            self.assertEqual((directory / 'searchindex.js').stat().st_size, 1)
            self.assertNotEqual(first, gate.check_snapshot(directory))


class PrivateCliTests(unittest.TestCase):
    def invoke(self, *args):
        import subprocess
        return subprocess.run([sys.executable, '-B', str(SCRIPT), *args], cwd=gate.ROOT,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)

    def assert_private_failure(self, result, *private_values):
        self.assertEqual(result.returncode, 2)
        combined = result.stdout + result.stderr
        self.assertEqual(result.stdout, b'')
        for value in private_values:
            self.assertNotIn(value.encode(), combined)

    def test_unknown_flag_and_private_values_are_not_echoed(self):
        private_path = '/tmp/private-contract-canary/unknown'
        result = self.invoke('--tests', private_path, '--secret-value', 'PRIVATE_TOKEN_CANARY')
        self.assert_private_failure(result, private_path, 'PRIVATE_TOKEN_CANARY', '--tests')
        self.assertIn(b'invalid arguments', result.stderr)

    def test_missing_argument_is_controlled_and_help_is_preserved(self):
        result = self.invoke('--snapshot')
        self.assert_private_failure(result, '--snapshot')
        self.assertIn(b'invalid arguments', result.stderr)
        help_result = self.invoke('--help')
        self.assertEqual(help_result.returncode, 0)
        self.assertIn(b'--snapshot', help_result.stdout)
        self.assertIn(b'--expected-head', help_result.stdout)
        self.assertEqual(help_result.stderr, b'')

    def test_handled_filesystem_failure_does_not_expose_exception_text(self):
        private_path = '/tmp/PRIVATE_FS_CANARY/snapshot'
        result = self.invoke('--snapshot', private_path, '--expected-head', '0' * 40)
        self.assert_private_failure(result, private_path, 'PRIVATE_FS_CANARY')
        self.assertEqual(result.stderr, b'api contract gate failed\n')


if __name__ == '__main__':
    unittest.main()
