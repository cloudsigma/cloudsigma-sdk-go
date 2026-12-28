"""Artifact-free tests for synthetic metadata; no live producer is represented."""
import json
import unittest
from pathlib import Path
import sys
sys.path.insert(0, str(Path(__file__).resolve().parent))
import trusted_admission as admission


def envelope():
    policy = dict(repo="cloudsigma/cloudsigma-sdk-go", repo_id=253673235,
                  app_id=1, workflow_id=2, actor_id=3, environment_id=4,
                  ruleset_id=5, workflow=".github/workflows/trusted-next-read.yml")
    before = dict(repo=policy["repo"], repo_id=policy["repo_id"], pr=17,
                  head="1" * 40, base="2" * 40, ref="refs/heads/master", default="master",
                  ruleset_id=5, environment_id=4, protected=True, open=True, draft=False,
                  approval_current=True, threads_resolved=True, observed_at=1000, run_id=22)
    after = dict(before, observed_at=1100)
    observation = dict(repo=policy["repo"], repo_id=policy["repo_id"], pr=17,
                       head=before["head"], base=before["base"], ref=before["ref"],
                       app_id=1, workflow_id=2, actor_id=3, environment_id=4, ruleset_id=5,
                       workflow=policy["workflow"], workflow_sha=before["base"], checkout_sha=before["base"],
                       event="workflow_dispatch", run_id=22, attempt=1, conclusion="success",
                       scope="read-only", candidate_executed=False, artifacts_consumed=False,
                       started_at=1050, finished_at=1080, expires_at=1900)
    return [json.dumps(v, separators=(",", ":")).encode() for v in (policy, before, after, observation)]


def call(parts, now=1100):
    return admission.compare(*parts, now=now)


class AdmissionTests(unittest.TestCase):
    def test_synthetic_consistency_only_not_authentication(self):
        self.assertEqual(call(envelope()), "offline-consistent")
        # These fabricated claims are internally consistent; this function cannot authenticate them.
        self.assertEqual(call(envelope()), "offline-consistent")

    def test_time_edges_and_expiry(self):
        parts = envelope()
        self.assertEqual(call(parts, 1160), "offline-consistent")
        self.assertEqual(call(parts, 1161), "reject")
        vals = [json.loads(x) for x in parts]
        vals[3]["expires_at"] = 1901
        vals[3]["started_at"] = 1000
        vals[3]["finished_at"] = 1000
        self.assertEqual(call([json.dumps(x).encode() for x in vals]), "reject")

    def test_strict_json_and_boundaries(self):
        for bad in (b"", b"{} {}", b"[]", b"{\"x\":1,\"x\":2}", b"\xef\xbb\xbf{}", b"{\"x\":NaN}", b"\xff", b"{" + b" " * 16384):
            self.assertEqual(call([bad, *envelope()[1:]]), "reject")
        vals = [json.loads(x) for x in envelope()]
        vals[1]["open"] = 1
        self.assertEqual(call([json.dumps(x).encode() for x in vals]), "reject")

    def test_metadata_changes_rejected(self):
        for key, value in (("event", "pull_request"), ("scope", "write"), ("checkout_sha", "3" * 40),
                           ("candidate_executed", True), ("artifacts_consumed", True), ("attempt", 2)):
            vals = [json.loads(x) for x in envelope()]
            vals[3][key] = value
            self.assertEqual(call([json.dumps(x).encode() for x in vals]), "reject", key)
        vals = [json.loads(x) for x in envelope()]
        vals[2]["head"] = "4" * 40
        self.assertEqual(call([json.dumps(x).encode() for x in vals]), "reject")


class ExactIntegerAdmissionTests(unittest.TestCase):
    def _parts(self, changes):
        values = [json.loads(item) for item in envelope()]
        for record, field, value in changes:
            values[record][field] = value
        return [json.dumps(item, separators=(",", ":")).encode() for item in values]

    def test_every_id_occurrence_rejects_equal_valued_nonintegers(self):
        # Every independently supplied identity is checked before cross-record equality.
        occurrences = {
            0: ("repo_id", "app_id", "workflow_id", "actor_id", "environment_id", "ruleset_id"),
            1: ("repo_id", "pr", "ruleset_id", "environment_id", "run_id"),
            2: ("repo_id", "pr", "ruleset_id", "environment_id", "run_id"),
            3: ("repo_id", "pr", "app_id", "workflow_id", "actor_id", "environment_id", "ruleset_id", "run_id"),
        }
        for record, fields in occurrences.items():
            for field in fields:
                with self.subTest(record=record, field=field):
                    parts = envelope()
                    values = [json.loads(item) for item in parts]
                    # Make every occurrence of this shared ID consistently equal to one.
                    shared = {"pr": (1, 2, 3), "ruleset_id": (0, 1, 2, 3),
                              "environment_id": (0, 1, 2, 3), "run_id": (1, 2, 3),
                              "app_id": (0, 3), "workflow_id": (0, 3), "actor_id": (0, 3)}
                    if field in shared:
                        for index in shared[field]:
                            values[index][field] = 1
                    elif field == "repo_id":
                        values[record][field] = 253673235
                    else:
                        values[record][field] = 1
                    correct = [json.dumps(item, separators=(",", ":")).encode() for item in values]
                    self.assertEqual(call(correct), "offline-consistent")
                    for bad in (True, 1.0):
                        changed = [dict(item) for item in values]
                        changed[record][field] = bad
                        self.assertEqual(call([json.dumps(item).encode() for item in changed]), "reject")
                    changed = [json.dumps(item, separators=(",", ":")) for item in values]
                    valid_integer = values[record][field]
                    needle = json.dumps(field) + ":" + str(valid_integer)
                    self.assertIn(needle, changed[record])
                    changed[record] = changed[record].replace(needle, json.dumps(field) + ":" + str(valid_integer) + "e0", 1)
                    self.assertEqual(call([item.encode() for item in changed]), "reject")

    def test_fixed_repository_id_requires_exact_integer_type(self):
        vals = [json.loads(item) for item in envelope()]
        for record in range(4):
            for bad in (253673235.0, 253673235e0, True):
                changed = [dict(item) for item in vals]
                changed[record]["repo_id"] = bad
                self.assertEqual(call([json.dumps(item).encode() for item in changed]), "reject")

    def test_all_timestamp_fields_require_exact_positive_integers(self):
        for record, field in ((1, "observed_at"), (2, "observed_at"),
                              (3, "started_at"), (3, "finished_at"), (3, "expires_at")):
            for bad in (True, 1050.0):
                with self.subTest(record=record, field=field, bad=repr(bad)):
                    vals = [json.loads(item) for item in envelope()]
                    vals[record][field] = bad
                    self.assertEqual(call([json.dumps(item).encode() for item in vals]), "reject")
            with self.subTest(record=record, field=field, bad="exponent"):
                vals = [json.loads(item) for item in envelope()]
                encoded = [json.dumps(item, separators=(",", ":")) for item in vals]
                needle = json.dumps(field) + ":" + str(vals[record][field])
                encoded[record] = encoded[record].replace(needle, needle + "e0", 1)
                self.assertEqual(call([item.encode() for item in encoded]), "reject")

    def test_missing_extra_and_escaped_duplicate_keys_in_every_document(self):
        parts = envelope()
        for record in range(4):
            for kind in ("missing", "extra", "duplicate"):
                with self.subTest(record=record, kind=kind):
                    vals = [json.loads(item) for item in parts]
                    if kind == "missing":
                        del vals[record][next(iter(vals[record]))]
                        changed = [json.dumps(item, separators=(",", ":")) for item in vals]
                    elif kind == "extra":
                        vals[record]["unexpected"] = 1
                        changed = [json.dumps(item, separators=(",", ":")) for item in vals]
                    else:
                        changed = [json.dumps(item, separators=(",", ":")) for item in vals]
                        changed[record] = changed[record][:-1] + ',"\\u0072epo":"cloudsigma/cloudsigma-sdk-go"}'
                    self.assertEqual(call([item.encode() for item in changed]), "reject")

    def test_protected_state_and_all_non_dispatch_events_rejected(self):
        for index, key, bad in ((1, "approval_current", False), (1, "threads_resolved", False),
                                (1, "draft", True), (1, "open", False), (1, "protected", False),
                                (1, "ref", "refs/heads/other"), (3, "event", "pull_request"),
                                (3, "event", "pull_request_target"), (3, "event", "push"),
                                (3, "event", "schedule"), (3, "event", "merge_group"),
                                (3, "event", "workflow_run")):
            with self.subTest(key=key, bad=bad):
                vals = [json.loads(item) for item in envelope()]
                vals[index][key] = bad
                self.assertEqual(call([json.dumps(item).encode() for item in vals]), "reject")


if __name__ == "__main__":
    unittest.main()
