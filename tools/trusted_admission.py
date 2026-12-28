"""Offline consistency checks for independently authenticated admission metadata.

This module rejects inconsistent claims; it does not authenticate their source.
"""
import json
import re

_REPO = "cloudsigma/cloudsigma-sdk-go"
_REPO_ID = 253673235
_MAX = 16384
_MAX_INT = 2**53 - 1
_SHA = re.compile(r"[0-9a-f]{40}\Z", re.ASCII)
_POLICY = {"repo", "repo_id", "app_id", "workflow_id", "actor_id", "environment_id", "ruleset_id", "workflow"}
_SNAPSHOT = {"repo", "repo_id", "pr", "head", "base", "ref", "default", "ruleset_id", "environment_id", "protected", "open", "draft", "approval_current", "threads_resolved", "observed_at", "run_id"}
_OBSERVATION = {"repo", "repo_id", "pr", "head", "base", "ref", "app_id", "workflow_id", "actor_id", "environment_id", "ruleset_id", "workflow", "workflow_sha", "checkout_sha", "event", "run_id", "attempt", "conclusion", "scope", "candidate_executed", "artifacts_consumed", "started_at", "finished_at", "expires_at"}


def _unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate key")
        result[key] = value
    return result


def _load(raw):
    if type(raw) is not bytes or not raw or len(raw) > _MAX:
        raise ValueError("input boundary")
    text = raw.decode("utf-8", "strict")
    if text.startswith("\ufeff"):
        raise ValueError("BOM")

    def bad_constant(_):
        raise ValueError("nonfinite")

    obj = json.loads(text, object_pairs_hook=_unique_object,
                     parse_constant=bad_constant)
    if type(obj) is not dict:
        raise ValueError("object required")
    return obj


def _keys(obj, expected):
    if set(obj) != expected:
        raise ValueError("schema")


def _int(value):
    return type(value) is int and 1 <= value <= _MAX_INT


def _sha(value):
    return type(value) is str and _SHA.fullmatch(value) is not None and value != "0" * 40


def _literal(value, expected):
    return type(value) is str and value == expected


def _bool(value, expected):
    return type(value) is bool and value is expected


def compare(policy: bytes, before: bytes, after: bytes, observation: bytes, *, now: int) -> str:
    """Return only offline-consistent or reject; never authenticate the claims."""
    try:
        if not _int(now):
            return "reject"
        p, b, a, o = map(_load, (policy, before, after, observation))
        _keys(p, _POLICY)
        _keys(b, _SNAPSHOT)
        _keys(a, _SNAPSHOT)
        _keys(o, _OBSERVATION)
        integer_fields = (
            (p, ("repo_id", "app_id", "workflow_id", "actor_id", "environment_id", "ruleset_id")),
            (b, ("repo_id", "pr", "ruleset_id", "environment_id", "observed_at", "run_id")),
            (a, ("repo_id", "pr", "ruleset_id", "environment_id", "observed_at", "run_id")),
            (o, ("repo_id", "pr", "app_id", "workflow_id", "actor_id", "environment_id",
                 "ruleset_id", "run_id", "attempt", "started_at", "finished_at", "expires_at")),
        )
        if any(not _int(item[key]) for item, keys in integer_fields for key in keys):
            return "reject"
        for item in (p, b, a, o):
            if not _literal(item["repo"], _REPO) or item["repo_id"] != _REPO_ID:
                return "reject"
        for key in ("app_id", "workflow_id", "actor_id", "environment_id", "ruleset_id"):
            if not _int(p[key]):
                return "reject"
        if not _literal(p["workflow"], ".github/workflows/trusted-next-read.yml"):
            return "reject"
        if b["run_id"] != a["run_id"]:
            return "reject"
        for snap in (b, a):
            if not _sha(snap["head"]) or not _sha(snap["base"]) or snap["head"] == snap["base"]:
                return "reject"
            if (not _literal(snap["ref"], "refs/heads/master") or not _literal(snap["default"], "master")
                or not _bool(snap["protected"], True) or not _bool(snap["open"], True)
                or not _bool(snap["draft"], False) or not _bool(snap["approval_current"], True)
                or not _bool(snap["threads_resolved"], True)):
                return "reject"
            if snap["ruleset_id"] != p["ruleset_id"] or snap["environment_id"] != p["environment_id"]:
                return "reject"
        if any(b[k] != a[k] for k in _SNAPSHOT - {"observed_at"}):
            return "reject"
        for key in ("pr", "head", "base", "ref"):
            if o[key] != b[key]:
                return "reject"
        for key in ("app_id", "workflow_id", "actor_id", "environment_id", "ruleset_id"):
            if o[key] != p[key]:
                return "reject"
        if (not _literal(o["workflow"], p["workflow"]) or not _sha(o["workflow_sha"])
            or not _sha(o["checkout_sha"]) or o["workflow_sha"] != b["base"]
            or o["checkout_sha"] != b["base"] or o["run_id"] != b["run_id"]
            or o["attempt"] != 1
            or not _literal(o["event"], "workflow_dispatch")
            or not _literal(o["conclusion"], "success") or not _literal(o["scope"], "read-only")
            or not _bool(o["candidate_executed"], False) or not _bool(o["artifacts_consumed"], False)):
            return "reject"
        if not (b["observed_at"] <= o["started_at"] <= o["finished_at"] <= a["observed_at"] <= now < o["expires_at"]):
            return "reject"
        if o["expires_at"] - b["observed_at"] > 900 or now - a["observed_at"] > 60:
            return "reject"
        return "offline-consistent"
    except (ValueError, UnicodeError, json.JSONDecodeError, RecursionError, TypeError, KeyError):
        return "reject"
