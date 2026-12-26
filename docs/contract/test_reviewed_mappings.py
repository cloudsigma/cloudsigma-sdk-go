import unittest

import inventory


class ReviewedMappingTests(unittest.TestCase):
    def test_additions_are_explicit_operation_keys(self):
        expected = {
            ('POST', '/backupschedulers/', ''),
            ('GET', '/remotesnapshots/', ''),
            ('POST', '/remotesnapshots/{uuid}/action/', 'clone'),
            ('GET', '/usage/', ''),
            ('GET', '/jobs/{uuid}/', ''),
            ('PUT', '/notification_preferences/', ''),
            ('GET', '/snapshots/', ''),
            ('GET', '/snapshots/detail/', ''),
            ('POST', '/snapshots/{uuid}/action/', 'clone'),
            ('GET', '/remotesnapshots/detail/', ''),
            ('GET', '/virtual_routers/', ''),
            ('GET', '/virtual_routers/detail/', ''),
            ('GET', '/virtual_routers/{uuid}/', ''),
            ('GET', '/virtual_routers/schema/', ''),
            ('GET', '/virtual_routers/packages/', ''),
            ('GET', '/virtual_routers/{uuid}/service-capabilities/', ''),
            ('GET', '/virtual_routers/{uuid}/resource-profile/', ''),
            ('GET', '/virtual_routers/{uuid}/application-catalogue/', ''),
            ('GET', '/virtual_routers/{uuid}/backups/', ''),
            ('GET', '/virtual_routers/{uuid}/domain-filtering/report/', ''),
            ('GET', '/virtual_routers/{uuid}/ha/', ''),
            ('GET', '/virtual_routers/{uuid}/ipsec/capabilities/', ''),
            ('GET', '/virtual_routers/{uuid}/ipsec/status/', ''),
            ('GET', '/virtual_routers/{uuid}/policy-objects/', ''),
            ('GET', '/virtual_routers/{uuid}/routing/status/', ''),
        }
        self.assertEqual(set(inventory.REVIEWED_ADDITIONS), expected)
        self.assertTrue(all(inventory.REVIEWED_ADDITIONS.values()))
        self.assertTrue(all(len(v) == 1 for v in inventory.REVIEWED_ADDITIONS.values()))

    def test_client_accessors_are_not_operation_bindings(self):
        methods = {name for names in inventory.REVIEWED_ADDITIONS.values() for name in names}
        self.assertNotIn('Client.Usage', methods)
        self.assertNotIn('Client.ModernVirtualRouters', methods)


if __name__ == '__main__':
    unittest.main()
