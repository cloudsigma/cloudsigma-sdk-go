"""Conditional field-witness activation and fail-closed drift tests."""
import hashlib
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import fields


class FieldWitnesses(unittest.TestCase):
    def _spec(self, temp):
        root = Path(temp)
        (root / 'cloudsigma').mkdir()
        source = b'func TestReviewed(t *testing.T) {\n\tif reviewedSelector {\n}\n'
        (root / 'cloudsigma' / 'reviewed_test.go').write_bytes(source)
        return root, {
            'GET /reviewed/': {
                'methods': {'Reviewed.List'},
                'files': {'reviewed_test.go': hashlib.sha256(source).hexdigest()},
                'anchors': {('query', 'limit'): ('reviewed_test.go', 2, 2, 2, 'if reviewedSelector', 'if reviewedSelector')},
                'tests': {'TestReviewed'},
            }
        }

    def test_active_binding_links_exact_path(self):
        with tempfile.TemporaryDirectory() as temp:
            root, spec = self._spec(temp)
            with patch.dict(fields.OPTIONAL_WITNESSES, spec, clear=True):
                proof = fields.optional_witnesses(root, {('GET', '/reviewed/', ''): ['Reviewed.List']})
            self.assertEqual(proof[('GET /reviewed/', 'query', 'limit')][1], 'TestReviewed')
            self.assertEqual(proof[('GET /reviewed/', 'query', 'limit')][0], 'reviewed_test.go')

    def test_absent_binding_is_silent_and_drift_fails(self):
        with tempfile.TemporaryDirectory() as temp:
            root, spec = self._spec(temp)
            with patch.dict(fields.OPTIONAL_WITNESSES, spec, clear=True):
                self.assertEqual(fields.optional_witnesses(root, {}), {})
                (root / 'cloudsigma' / 'reviewed_test.go').write_text('func TestOther(t *testing.T) {}\n')
                with self.assertRaisesRegex(ValueError, 'changed optional witness test'):
                    fields.optional_witnesses(root, {('GET', '/reviewed/', ''): ['Reviewed.List']})

    def test_changed_anchor_fails_even_with_updated_digest(self):
        with tempfile.TemporaryDirectory() as temp:
            root, spec = self._spec(temp)
            changed = b'func TestReviewed(t *testing.T) {\n\tif unrelated {\n}\n'
            (root / 'cloudsigma' / 'reviewed_test.go').write_bytes(changed)
            spec['GET /reviewed/']['files']['reviewed_test.go'] = hashlib.sha256(changed).hexdigest()
            with patch.dict(fields.OPTIONAL_WITNESSES, spec, clear=True):
                with self.assertRaisesRegex(ValueError, 'changed optional witness assertion'):
                    fields.optional_witnesses(root, {('GET', '/reviewed/', ''): ['Reviewed.List']})


if __name__ == '__main__':
    unittest.main()
