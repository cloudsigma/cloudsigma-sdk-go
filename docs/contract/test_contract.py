"""Offline guardrails for the audit tooling; no network or provider calls."""
import csv
import json
import unittest
from pathlib import Path

from lxml import html

import sources
from fields import example_fields, flatten, request_key, schema_paths
from inventory import canonical, describe_key, methods

HERE = Path(__file__).resolve().parent


def rows(name):
    with (HERE / (name + '.csv')).open(newline='') as f:
        return list(csv.DictReader(f))


class ContractChecks(unittest.TestCase):
    def test_distinct_selectors(self):
        keys = [canonical('POST', '/servers/{server_uuid}/action/?do=' + action) for action in ('start', 'stop')]
        self.assertNotEqual(*keys)
        self.assertEqual(keys[0], canonical('POST', '/servers/{uuid}/action/?do=start&avoid={id}'))
        self.assertEqual(request_key('GET', '/api/2.0/ips/192.0.2.1/'), ('GET', '/ips/{address}/', ''))
        self.assertEqual(canonical('GET', '/tag/(uuid:tag_uuid)/'), ('GET', '/tags/{uuid}/', ''))
        self.assertNotEqual(canonical('GET', '/virtualrouters/'), canonical('GET', '/virtual_routers/'))

    def test_manifest_is_data_not_code(self):
        for names in (['index', '../outside'], ['index', 'https://example.org'], ['index', 'index'], []):
            with self.assertRaises(ValueError):
                sources.index(('Search.setIndex(' + json.dumps({'docnames': names}) + ')').encode())
        docs = {'searchindex.js': b'Search.setIndex({"docnames":["index"]})', 'index.html': b'old'}
        original = sources.snapshot(docs.get)
        docs['index.html'] = b'changed'
        self.assertNotEqual(original, sources.snapshot(docs.get))

    def test_field_shapes(self):
        self.assertEqual(list(flatten({'items': [{'x': False}, {'x': None}], 'zero': 0})),
                         [('items', 'array'), ('items[].x', 'boolean'), ('items[].x', 'null'), ('zero', 'integer')])
        schema = {'disk': [{'fields': {'name': {'type': 'string'}}}]}
        self.assertEqual([path for path, _ in schema_paths(schema)], ['disk', 'disk[].name'])

    def test_no_field_credit_for_unrelated_or_malformed_data(self):
        fixture = html.fromstring('''<html><section id="sample">
        <pre>GET /jobs/ HTTP/1.1</pre><pre>HTTP/1.1 200 OK\n\n{"a":false}</pre>
        <pre>HTTP/1.1 200 OK\n\n{"unrelated":42}</pre><pre>{"bad":}</pre>
        <pre>DELETE /drives/ HTTP/1.1</pre><pre>HTTP/1.1 200 OK\n\n{"objects":[]}</pre>
        </section></html>''')
        fields, _, fragments, exclusions = example_fields({'sample': fixture}, {('GET', '/jobs/', ''), ('DELETE', '/drives/', '')})
        self.assertEqual(set(fields), {('GET /jobs/', 'response', 'a')})
        self.assertIn(('sample', 'sample', 'unrelated'), fragments)
        self.assertEqual(len(exclusions), 2)

    def test_matrix_invariants(self):
        ops = rows('operations')
        names = {r['operation'] for r in ops}
        self.assertEqual(len(ops), len(names))
        self.assertEqual(names, {r['operation'] for r in rows('representations')})
        self.assertTrue({r['operation'] for r in rows('variants') + rows('fields')} <= names)
        for r in ops:
            self.assertEqual(r['operation'], describe_key((r['verb'], r['path'], r['action'])))
            self.assertTrue(r['documentation'].startswith(sources.BASE))
            self.assertTrue(r['gap_or_next_step'])
            self.assertIn(r['disposition'], ('complete', 'partial', 'missing', 'generic-only', 'retired'))
            if r['path'].startswith('/virtual_routers/'):
                self.assertNotIn('VirtualRouters.GetRaw', r['go_names'])
        package = methods(HERE.parents[1])
        bound = {n for r in ops for n in r['go_names'].split('; ') if n}
        rest = {r['method'] for r in rows('unmapped_sdk')}
        self.assertFalse(bound & rest)
        self.assertEqual(bound | rest, set(package))
        self.assertEqual({r['format'] for r in rows('representations') if r['operation'].endswith('traffic-reporting/events/')},
                         {'csv', 'ndjson', 'json'})
        self.assertEqual({r['selector'] for r in rows('variants') if r['operation'].endswith('do=edit_policy_objects')},
                         {'body.operation=' + x for x in ('create', 'replace', 'clone', 'import', 'delete', 'bindings')})


if __name__ == '__main__':
    unittest.main()
