import json
import tempfile
import unittest
from pathlib import Path

import build


SDK = build.SDK_PACKAGE
OTHER = 'github.com/cloudsigma/cloudsigma-sdk-go/docs/contract/internal/inventory'
REQUIRED = {'TestWitness'}


def event(package, action, test=None, **extra):
    value = {'Package': package, 'Action': action}
    if test is not None:
        value['Test'] = test
    value.update(extra)
    return value


class ReceiptValidationTests(unittest.TestCase):
    def check(self, events, accepted):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'receipt.jsonl'
            path.write_text(''.join(json.dumps(item) + '\n' for item in events), encoding='utf-8')
            if accepted:
                build.validate_test_receipt(path, REQUIRED)
            else:
                with self.assertRaises(ValueError):
                    build.validate_test_receipt(path, REQUIRED)

    def valid(self):
        return [event(OTHER, 'start'), event(OTHER, 'output', Output='? no test files'),
                event(OTHER, 'skip'), event(SDK, 'start'), event(SDK, 'run', 'TestWitness'),
                event(SDK, 'output', 'TestWitness', Output='=== RUN TestWitness'),
                event(SDK, 'pass', 'TestWitness'), event(SDK, 'pass')]

    def test_realistic_interleaved_package_skip_and_paired_test(self):
        events = self.valid()
        events.insert(5, event(SDK, 'run', 'TestOther'))
        events.insert(6, event(SDK, 'pause', 'TestOther'))
        events.insert(7, event(SDK, 'cont', 'TestOther'))
        events.insert(8, event(SDK, 'pass', 'TestOther'))
        self.check(events, True)

    def test_rejects_foreign_package_test_substitution(self):
        events = self.valid()
        events[4] = event(OTHER, 'run', 'TestWitness')
        events[5] = event(OTHER, 'pass', 'TestWitness')
        self.check(events, False)

    def test_rejects_unpaired_pass_and_missing_test(self):
        events = self.valid()
        events.remove(event(SDK, 'run', 'TestWitness'))
        self.check(events, False)

    def test_rejects_skip_as_required_test_success(self):
        events = self.valid()
        events[4] = event(SDK, 'run', 'TestWitness')
        events[5] = event(SDK, 'skip', 'TestWitness')
        self.check(events, False)

    def test_rejects_events_after_terminal_and_duplicate_terminal(self):
        events = self.valid() + [event(SDK, 'pass')]
        self.check(events, False)
        events = self.valid()
        events.insert(6, event(SDK, 'pass', 'TestWitness'))
        self.check(events, False)

    def test_rejects_unrelated_test_failure_even_with_successful_package(self):
        events = self.valid()
        events.insert(7, event(SDK, 'run', 'TestUnrelated'))
        events.insert(8, event(SDK, 'fail', 'TestUnrelated'))
        self.check(events, False)

    def test_rejects_package_skip_outside_no_test_helper(self):
        self.check([event('github.com/example/no-tests', 'start'),
                    event('github.com/example/no-tests', 'skip'),
                    *self.valid()[3:]], False)

    def test_rejects_skip_after_test_events(self):
        self.check([event(OTHER, 'start'), event(OTHER, 'run', 'TestOther'),
                    event(OTHER, 'pass', 'TestOther'), event(OTHER, 'skip'), *self.valid()[3:]], False)

    def test_pause_requires_cont_before_pass(self):
        self.check([event(OTHER, 'start'), event(OTHER, 'skip'), event(SDK, 'start'),
                    event(SDK, 'run', 'TestWitness'), event(SDK, 'pause', 'TestWitness'),
                    event(SDK, 'pass', 'TestWitness'), event(SDK, 'pass')], False)

    def test_rejects_duplicate_json_keys(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'receipt.jsonl'
            path.write_text('{"Package":"x","Package":"y","Action":"start"}\n', encoding='utf-8')
            with self.assertRaises(ValueError):
                build.validate_test_receipt(path, REQUIRED)


if __name__ == '__main__':
    unittest.main()
