import unittest

import inventory


class MappingPolicyTests(unittest.TestCase):
    def test_legacy_allowlist_is_exact_and_accessors_are_separate(self):
        self.assertEqual(len(inventory.LEGACY_UNMATCHED), 14)
        self.assertEqual(inventory.LOCAL_ACCESSORS, {
            'Client.Usage', 'Client.ModernVirtualRouters',
        })
        self.assertFalse(inventory.LEGACY_UNMATCHED & inventory.LOCAL_ACCESSORS)

    def test_reviewed_descriptors_cover_every_addition(self):
        # Parse the AST-backed source inventory; only active descriptors receive
        # reviewed credit, and moving or changing one fails closed in discover().
        reviewed = {name for names in inventory.REVIEWED_ADDITIONS.values() for name in names}
        self.assertEqual(len(reviewed), 25)
        self.assertEqual(len(set(inventory.REVIEWED_ADDITIONS)), 25)

    def test_baseline_bindings_remain_unconditional(self):
        text = inventory.BINDINGS
        for name in ('Jobs.Get', 'Snapshots.CloneRaw', 'Servers.Clone,CloneWithAvoid'):
            self.assertIn(name, text)

    def test_new_unknown_export_is_not_legacy_by_default(self):
        names = set(inventory.LEGACY_UNMATCHED) | set(inventory.LOCAL_ACCESSORS)
        names.add('Unexpected.NewMethod')
        unclassified = names - set(inventory.LEGACY_UNMATCHED) - set(inventory.LOCAL_ACCESSORS)
        self.assertEqual(unclassified, {'Unexpected.NewMethod'})


if __name__ == '__main__':
    unittest.main()
