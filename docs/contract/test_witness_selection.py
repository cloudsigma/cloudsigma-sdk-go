"""Fail-closed tests for conditional witness selector resolution."""
import hashlib
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import fields


class WitnessSelection(unittest.TestCase):
    def test_multiple_tests_require_exact_selector_mapping(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / 'cloudsigma').mkdir()
            data = b'func TestOne(t *testing.T) {}\nfunc TestTwo(t *testing.T) {}\n'
            (root / 'cloudsigma' / 't.go').write_bytes(data)
            spec = {'GET /x/': {
                'methods': {'X.List'}, 'files': {'t.go': hashlib.sha256(data).hexdigest()},
                'anchors': {('query', 'a'): ('t.go', 1, 1, 1, 'func TestOne', 'func TestOne')},
                'tests': {'TestOne', 'TestTwo'}, 'selector_tests': {},
            }}
            with patch.dict(fields.OPTIONAL_WITNESSES, spec, clear=True):
                with self.assertRaisesRegex(ValueError, 'missing optional selector test'):
                    fields.optional_witnesses(root, {('GET', '/x/', ''): ['X.List']})
                spec['GET /x/']['selector_tests'] = {('query', 'a'): 'TestTwo'}
                proof = fields.optional_witnesses(root, {('GET', '/x/', ''): ['X.List']})
            self.assertEqual(proof[('GET /x/', 'query', 'a')][1], 'TestTwo')

    def test_active_missing_selector_fails(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            spec = {'GET /x/': {'methods': {'X.List'}, 'files': {'t.go': '0' * 64}, 'anchors': {('query', 'a'): ('t.go', 1, 1, 1, 'x', 'x')}, 'tests': {'TestOne'}, 'selector_tests': {('query', 'a'): 'TestOne'}}}
            with patch.dict(fields.OPTIONAL_WITNESSES, spec, clear=True):
                with self.assertRaisesRegex(ValueError, 'missing optional witness test'):
                    fields.optional_witnesses(root, {('GET', '/x/', ''): ['X.List']})


if __name__ == '__main__':
    unittest.main()
