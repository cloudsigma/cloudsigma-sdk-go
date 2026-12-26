import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import build
import inventory
import traffic


class TrafficBindingTests(unittest.TestCase):
    def baseline(self):
        methods = {name: inventory.REVIEWED_DESCRIPTORS[name]
                   for name in inventory.LOCAL_ACCESSORS | {
                       name for names in inventory.REVIEWED_ADDITIONS.values() for name in names}}
        methods.update({name: ('cloudsigma/legacy.go:1', '()') for name in inventory.LEGACY_UNMATCHED})
        methods.update({name: ('cloudsigma/base.go:1', '()') for names in inventory.BINDINGS.values() for name in ()})
        # Minimal baseline symbols only need satisfy the unconditional baseline gate.
        for names in inventory.REVIEWED_ADDITIONS.values():
            pass
        return methods

    def test_exact_cohort_and_partial_binding(self):
        self.assertEqual(len(traffic.TRAFFIC_BINDINGS), 3)
        self.assertEqual(len(traffic.WITNESSES), 5)
        events_key = ('GET', '/virtual_routers/{uuid}/traffic-reporting/events/', '')
        bindings = {key: [] for key in traffic.TRAFFIC_BINDINGS}
        active = {'ModernVirtualRouter.TrafficEventsRaw': traffic.TRAFFIC_DESCRIPTORS['ModernVirtualRouter.TrafficEventsRaw']}
        with patch.object(inventory, 'validate_witnesses', lambda *_: None):
            resolved = inventory.apply_reviewed_bindings({
                **{key: [] for key in inventory.REVIEWED_ADDITIONS}, **bindings,
            }, {**{name: inventory.REVIEWED_DESCRIPTORS[name] for name in inventory.REVIEWED_DESCRIPTORS},
                **{name: ('cloudsigma/base.go:1', '()') for name in inventory.LEGACY_UNMATCHED}, **active})
        self.assertEqual(resolved[events_key], ['ModernVirtualRouter.TrafficEventsRaw'])
        self.assertEqual(list(build.effective_formats(events_key, resolved[events_key])), [
            ('json', None, 'One page; JSON cursor and gap metadata; no automatic pagination.'),
            ('ndjson', None, 'One page; response headers carry cursor and gap metadata; raw bytes retained.'),
            ('csv', None, 'One page; response headers carry cursor and gap metadata; opaque bytes, not sanitization.'),
        ])
        self.assertEqual(list(build.effective_formats(('GET', '/virtual_routers/{uuid}/traffic-reporting/', ''), [])),
                         [('json', 'missing', 'Guide JSON representation; no named SDK binding')])

    def test_rejects_swapped_method_descriptor_and_missing_documented_key(self):
        methods = {**inventory.REVIEWED_DESCRIPTORS,
                   **{name: ('cloudsigma/legacy.go:1', '()') for name in inventory.LEGACY_UNMATCHED},
                   **traffic.TRAFFIC_DESCRIPTORS}
        a, b = list(traffic.TRAFFIC_DESCRIPTORS)[:2]
        methods[a], methods[b] = methods[b], methods[a]
        with self.assertRaisesRegex(ValueError, 'traffic method descriptor changed'):
            inventory.apply_reviewed_bindings(
                {**{key: [] for key in inventory.REVIEWED_ADDITIONS}, **{key: [] for key in traffic.TRAFFIC_BINDINGS}}, methods)
        with self.assertRaisesRegex(ValueError, 'active traffic cohort targets undocumented'):
            inventory.apply_reviewed_bindings(
                {**{key: [] for key in inventory.REVIEWED_ADDITIONS}, **{key: [] for key in list(traffic.TRAFFIC_BINDINGS)[:-1]}},
                {**inventory.REVIEWED_DESCRIPTORS,
                 **{name: ('cloudsigma/legacy.go:1', '()') for name in inventory.LEGACY_UNMATCHED},
                 **traffic.TRAFFIC_DESCRIPTORS})

    def test_witness_validation_rejects_missing_or_drifted_source(self):
        with tempfile.TemporaryDirectory() as tmp:
            with self.assertRaisesRegex(ValueError, 'source missing'):
                traffic.validate_witnesses(Path(tmp), traffic.TRAFFIC_DESCRIPTORS)
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for source, *_ in traffic.WITNESSES.values():
                target = root / source
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text('changed\n')
            with self.assertRaisesRegex(ValueError, 'source digest changed'):
                traffic.validate_witnesses(root, traffic.TRAFFIC_DESCRIPTORS)

    def test_witness_associations_reject_swaps_and_invalid_locations(self):
        original = dict(traffic.WITNESSES)
        keys = list(original)
        swapped = dict(original)
        value = list(swapped[keys[0]])
        value[-1] = original[keys[1]][-1]
        swapped[keys[0]] = tuple(value)
        with patch.object(traffic, 'WITNESSES', swapped):
            with self.assertRaisesRegex(ValueError, 'test association mismatch'):
                traffic.validate_witnesses(Path('/unused'), traffic.TRAFFIC_DESCRIPTORS)
        bad = dict(original)
        value = list(bad[keys[0]])
        value[1] = 0
        bad[keys[0]] = tuple(value)
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            with patch.object(traffic, 'WITNESSES', bad):
                with self.assertRaisesRegex(ValueError, 'line changed'):
                    traffic.validate_witnesses(root, traffic.TRAFFIC_DESCRIPTORS)
        with patch.object(traffic, 'WITNESSES', {keys[0]: original[keys[0]]}):
            with self.assertRaisesRegex(ValueError, 'associations'):
                traffic.validate_witnesses(Path('/unused'), traffic.TRAFFIC_DESCRIPTORS)

    def test_each_active_format_has_its_exact_required_test(self):
        names = {name for name in traffic.TRAFFIC_DESCRIPTORS}
        required = traffic.active_witnesses(names)
        self.assertEqual(required, {
            'TestModernTrafficSettingsSummaryRaw/settings',
            'TestModernTrafficSettingsSummaryRaw/summary',
            'TestModernTrafficEventsJSONCursorNumberAndExactBytes',
            'TestModernTrafficEventsOnePagePreservesBytes',
            'TestModernTrafficEventsCSVExactAndConflictingGap',
        })
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'receipt.jsonl'
            events = [{'Package': build.SDK_PACKAGE, 'Action': 'start'}]
            for test_name in sorted(required)[:-1]:
                events.extend([
                    {'Package': build.SDK_PACKAGE, 'Action': 'run', 'Test': test_name},
                    {'Package': build.SDK_PACKAGE, 'Action': 'pass', 'Test': test_name},
                ])
            events.append({'Package': build.SDK_PACKAGE, 'Action': 'pass'})
            path.write_text(''.join(__import__('json').dumps(event) + '\n' for event in events), encoding='utf-8')
            with self.assertRaisesRegex(ValueError, 'witnesses not passed'):
                build.validate_test_receipt(path, required)


if __name__ == '__main__':
    unittest.main()
