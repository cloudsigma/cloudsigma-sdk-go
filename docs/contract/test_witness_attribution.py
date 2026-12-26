"""A passing sibling or a new lookup entry is not evidence for a selector."""
import copy
import unittest
from pathlib import Path
from unittest.mock import patch

import fields


OP = 'PUT /notification_preferences/'
KEY = ('request', '[].contact')
BINDING = {('PUT', '/notification_preferences/', ''): ['NotificationPreferences.UpdateRaw']}
ROOT = Path(__file__).resolve().parents[2]


class WitnessAttribution(unittest.TestCase):
    def reject_change(self, edit):
        spec = copy.deepcopy(fields.OPTIONAL_WITNESSES)
        edit(spec[OP])
        with patch.dict(fields.OPTIONAL_WITNESSES, spec, clear=True):
            with self.assertRaisesRegex(ValueError, 'changed reviewed witness attribution'):
                fields.optional_witnesses(ROOT, BINDING, reviewed_only=True)

    def test_wrong_case_fixture_or_call(self):
        for position, value in [(0, 'usage_test.go'), (1, 54), (2, 0), (2, -3), (2, 73), (3, 1)]:
            def move(spec):
                anchor = list(spec['anchors'][KEY])
                anchor[position] = value
                spec['anchors'][KEY] = tuple(anchor)
            with self.subTest(position=position, value=value):
                self.reject_change(move)
        for key in [KEY, ('request', '[].made_up')]:
            with self.subTest(key=key):
                self.reject_change(lambda s: s['selector_tests'].update({key: s['selector_tests']['request', 'contact']}))

    def test_missing_selector_or_replaced_method(self):
        self.reject_change(lambda s: s['anchors'].pop(KEY))
        self.reject_change(lambda s: s.update(methods={'NotificationPreferences.List'}))
        self.reject_change(lambda s: s['files'].update({'usage_test.go': '0' * 64}))

    def test_only_reviewed_operations_can_enter_ledger(self):
        for replacement in [{}, {**fields.OPTIONAL_WITNESSES, 'GET /other/': {}}]:
            with patch.dict(fields.OPTIONAL_WITNESSES, replacement, clear=True):
                with self.assertRaisesRegex(ValueError, 'unreviewed or missing'):
                    fields.optional_witnesses(ROOT, BINDING, reviewed_only=True)
        self.assertEqual(fields.optional_witnesses(ROOT, {
            ('PUT', '/notification_preferences/', ''): ['NotificationPreferences.List'],
            ('GET', '/usage/', 'other'): ['Usage.ListRaw'],
        }, reviewed_only=True), {})

    def test_duplicate_selector_is_not_overwritten(self):
        method, groups = fields._REVIEWED[OP]
        with self.assertRaisesRegex(ValueError, 'duplicate optional witness'):
            fields._selector_index(method, groups + (groups[0],))

    def test_invalid_one_based_locations(self):
        for number in (False, True, -1, 0, 2, 1.0):
            with self.subTest(number=number), self.assertRaisesRegex(ValueError, 'invalid optional witness line'):
                fields._line(['present'], number, 'fixture')

    def test_shared_helper_needs_same_table_row_assignment_and_owner(self):
        group = fields._REVIEWED[OP][1][1]
        lines = [''] * 83
        for number, value in {
            40: 'func (w *preferencesUpdateWire) RoundTrip(q *http.Request) {',
            53: 'if strings.TrimSpace(string(body)) != w.want {',
            67: 'func TestNotificationPreferencesUpdateRawPayloads(t *testing.T) {',
            73: '{"single", raw, sdk.SingleNotificationPreference},',
            74: '{"multiple", raw, sdk.MultipleNotificationPreferences},',
            77: 't.Run(tc.name, func(t *testing.T) {',
            82: 'w := &preferencesUpdateWire{want: tc.raw}',
            83: 'preferencesUpdateClient(w).NotificationPreferences.UpdateRaw(context.Background(), input)',
        }.items():
            lines[number - 1] = value
        fields._check_context(group, lines)
        for number, change in [(40, 'func other() {'), (74, lines[72]), (77, 't.Run(other,'),
                               (82, 'want: other'), (83, 'otherClient(w).UpdateRaw()')]:
            changed = lines.copy()
            changed[number - 1] = change
            with self.subTest(number=number), self.assertRaises(ValueError):
                fields._check_context(group, changed)
        with self.assertRaisesRegex(ValueError, 'wrong optional witness subtest'):
            fields._check_context(group._replace(test=group.test.replace('/multiple', '/single')), lines)


if __name__ == '__main__':
    unittest.main()
