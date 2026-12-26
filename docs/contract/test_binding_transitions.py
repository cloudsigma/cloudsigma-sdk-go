"""Test source-aware transitions, not just the membership of an allowlist."""
import unittest
from unittest.mock import patch

import build
import inventory


class BindingTransitions(unittest.TestCase):
    def setUp(self):
        self.key = ('GET', '/jobs/{uuid}/', '')
        self.original = {key: [] for key in inventory.REVIEWED_ADDITIONS}
        self.original[self.key] = ['Jobs.Get']
        self.methods = dict.fromkeys(inventory.LEGACY_UNMATCHED, ('unused.go:1', '()'))
        self.methods['Jobs.Get'] = ('cloudsigma/jobs.go:19', '(id string)')

    def resolve(self, *extra):
        active = {name: inventory.REVIEWED_DESCRIPTORS[name] for name in extra}
        return inventory.apply_reviewed_bindings(self.original, {**self.methods, **active})

    def test_baseline_mixed_and_repeated_runs(self):
        self.assertEqual(self.resolve(), self.original)
        mixed = self.resolve('Jobs.Wait', 'Client.Usage', 'Usage.ListRaw')
        self.assertEqual(mixed[self.key], ['Jobs.Get', 'Jobs.Wait'])
        self.assertEqual(mixed[('GET', '/usage/', '')], ['Usage.ListRaw'])
        self.assertEqual(mixed[('GET', '/virtual_routers/', '')], [])
        self.assertFalse(any('Client.Usage' in names for names in mixed.values()))
        self.assertEqual(self.resolve()[self.key], ['Jobs.Get'])
        self.assertEqual(self.original[self.key], ['Jobs.Get'])

    def test_unknown_missing_and_changed_descriptors_fail(self):
        for name in ('Jobs.Get', 'VirtualRouters.GetRaw'):
            with self.subTest(missing=name), self.assertRaisesRegex(ValueError, 'missing baseline'):
                inventory.apply_reviewed_bindings(
                    self.original, {k: v for k, v in self.methods.items() if k != name})
        with self.assertRaisesRegex(ValueError, 'unreviewed exported'):
            inventory.apply_reviewed_bindings(
                self.original, {**self.methods, 'Future.Read': ('cloudsigma/other.go:1', '()')})
        for name in ('Client.Usage', 'Jobs.Wait'):
            source, signature = inventory.REVIEWED_DESCRIPTORS[name]
            for change in [('cloudsigma/other.go:1', signature), (source, '() error')]:
                with self.subTest(method=name, change=change), self.assertRaisesRegex(ValueError, 'descriptor'):
                    inventory.apply_reviewed_bindings(self.original, {**self.methods, name: change})

    def test_reviewed_key_must_exist_and_cannot_double_count(self):
        with self.assertRaisesRegex(ValueError, 'undocumented operation'):
            inventory.apply_reviewed_bindings({self.key: ['Jobs.Get']}, self.methods)
        with patch.dict(inventory.REVIEWED_ADDITIONS, {self.key: ['Usage.ListRaw']}):
            with self.assertRaisesRegex(ValueError, 'classifications'):
                self.resolve('Usage.ListRaw')

    def test_preexisting_avoid_variants_and_clone_isolation(self):
        for resource, expected in [('servers', 'partial'), ('drives', 'missing')]:
            key = ('POST', '/' + resource + '/{uuid}/action/', 'clone')
            self.assertEqual([(k, v) for k, v, _ in build.variants(key, {}, [])], [('avoid', expected)])
        for target, other in [('Snapshots', 'RemoteSnapshots'), ('RemoteSnapshots', 'Snapshots')]:
            key = ('POST', '/' + target.lower() + '/{uuid}/action/', 'clone')
            for name, result in [(target + '.CloneWithOptions', 'partial'),
                                 (other + '.CloneWithOptions', 'missing'), ('Snapshots.CloneRaw', 'missing')]:
                self.assertEqual([(k, v) for k, v, _ in build.variants(key, {}, [name])],
                                 [('clone with overrides/avoid', result)])

    def test_notes_and_variants_follow_actual_source(self):
        self.assertNotIn('100%', build.operation_note('GET /jobs/{uuid}/', ['Jobs.Get']))
        self.assertIn('100%', build.operation_note('GET /jobs/{uuid}/', ['Jobs.Get', 'Jobs.Wait']))
        for verb, path, method, selectors in [
            ('PUT', '/notification_preferences/', 'NotificationPreferences.UpdateRaw',
             {'single object', 'array of objects'}),
            ('POST', '/backupschedulers/', 'BackupSchedulers.Create',
             {'body.type=backup', 'body.type=snapshot'}),
        ]:
            for names, result in [([], 'missing'), ([method], 'partial')]:
                observed = {k: v for k, v, _ in build.variants((verb, path, ''), {}, names)}
                self.assertEqual(observed, dict.fromkeys(selectors, result))
        key = ('GET', '/virtual_routers/', '')
        self.assertEqual(build.effective_formats(key, [])[0][1], 'missing')
        self.assertIsNone(build.effective_formats(key, ['ModernVirtualRouter.ListRaw'])[0][1])
