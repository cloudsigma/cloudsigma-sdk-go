"""Offline tests of the inline GitHub guards in documentation-drift.yml."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import textwrap
import unittest

WORKFLOW = Path(__file__).parents[2] / '.github' / 'workflows' / 'documentation-drift.yml'
SHA = 'a' * 40


def guard_scripts():
    text = WORKFLOW.read_text(encoding='utf-8')
    blocks = re.findall(r'(?ms)^        run: \|\n(.*?)(?=^      - name:|\Z)', text)
    scripts = []
    for block in blocks:
        match = re.search(r"(?ms)^\s*/usr/bin/python3 -I -S -B - <<'PY'\n(.*?)^\s*PY\s*$", block)
        if match:
            scripts.append(textwrap.dedent(match.group(1)))
    return [s for s in scripts if "scheduled revision metadata rejected" in s], [s for s in scripts if "protected default branch moved or verification failed" in s]


STUB = r'''import json, urllib.request
class Response:
    status = 200
    def __init__(self, value): self.data = json.dumps(value).encode()
    def __enter__(self): return self
    def __exit__(self, *args): pass
    def read(self, size=-1): return self.data[:size]
class Opener:
    def __init__(self, routes, fail): self.routes, self.fail = routes, fail
    def open(self, request, timeout=0):
        if self.fail: raise OSError('stubbed failure')
        path = request.full_url.removeprefix('https://api.github.com')
        return Response(self.routes[path])
def install(routes, fail):
    urllib.request.build_opener = lambda *args: Opener(routes, fail)
    import sys
    sys.modules['urllib.request'].build_opener = urllib.request.build_opener
'''


def routes(sha=SHA, protected=True, admin=True):
    return {
        '/repos/cloudsigma/cloudsigma-sdk-go': {'id': 253673235, 'full_name': 'cloudsigma/cloudsigma-sdk-go', 'default_branch': 'master'},
        '/repos/cloudsigma/cloudsigma-sdk-go/branches/master': {'name': 'master', 'commit': {'sha': sha}, 'protected': protected},
        '/repos/cloudsigma/cloudsigma-sdk-go/branches/master/protection': {
            'protected_branch': True},
    }


class DriftGuardTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.pre, cls.post = guard_scripts()
        if len(cls.pre) != 1 or len(cls.post) != 1:
            raise AssertionError('could not extract exactly one actual pre/post guard')

    def execute(self, script, env, fixture=None, fail=False):
        prelude = STUB + '\ninstall(' + repr(fixture or routes()) + ', ' + repr(fail) + ')\n'
        return subprocess.run([sys.executable, '-I', '-S', '-c', prelude + script], env=env,
                              text=True, capture_output=True, timeout=3)

    def preenv(self):
        return {'PATH': '/usr/bin:/bin', 'EVENT_NAME': 'schedule', 'REPOSITORY': 'cloudsigma/cloudsigma-sdk-go',
                'REPOSITORY_ID': '253673235', 'REF': 'refs/heads/master', 'REF_TYPE': 'branch',
                'REF_PROTECTED': 'true', 'EVENT_SHA': SHA, 'WORKFLOW_SHA': SHA,
                'WORKFLOW_REF': 'cloudsigma/cloudsigma-sdk-go/.github/workflows/documentation-drift.yml@refs/heads/master',
                'GH_TOKEN': 'not-a-real-credential'}

    def postenv(self):
        return {'PATH': '/usr/bin:/bin', 'EVENT_SHA': SHA, 'GH_TOKEN': 'not-a-real-credential'}

    def test_pre_guard_accepts_only_matching_schedule_and_api_revision(self):
        self.assertEqual(self.execute(self.pre[0], self.preenv()).returncode, 0)
        for key, value in [('EVENT_NAME', 'push'), ('REPOSITORY', 'attacker/repo'),
                           ('REPOSITORY_ID', '1'), ('REF', 'refs/heads/other'),
                           ('REF_TYPE', 'tag'), ('REF_PROTECTED', 'false'),
                           ('EVENT_SHA', '0' * 40), ('WORKFLOW_SHA', 'b' * 40),
                           ('WORKFLOW_REF', 'other')]:
            env = self.preenv(); env[key] = value
            self.assertNotEqual(self.execute(self.pre[0], env).returncode, 0, key)
        self.assertNotEqual(self.execute(self.pre[0], self.preenv(), routes(sha='b' * 40)).returncode, 0)
        self.assertNotEqual(self.execute(self.pre[0], self.preenv(), fail=True).returncode, 0)

    def test_post_guard_rejects_moved_unprotected_or_incomplete_state(self):
        self.assertEqual(self.execute(self.post[0], self.postenv()).returncode, 0)
        self.assertNotEqual(self.execute(self.post[0], self.postenv(), routes(sha='b' * 40)).returncode, 0)
        self.assertNotEqual(self.execute(self.post[0], self.postenv(), routes(protected=False)).returncode, 0)
        self.assertNotEqual(self.execute(self.post[0], self.postenv(), fail=True).returncode, 0)


if __name__ == '__main__':
    unittest.main()
