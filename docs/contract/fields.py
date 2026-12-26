"""Contract evidence: store field paths and types, never example values."""
import json
import hashlib
import re
from collections import defaultdict
from urllib.parse import parse_qsl

from inventory import canonical, describe_key, url


def typename(value):
    return {dict: 'object', list: 'array', str: 'string', bool: 'boolean', int: 'integer',
            float: 'number', type(None): 'null'}[type(value)]


def flatten(value, prefix=''):
    if isinstance(value, dict):
        for key, item in value.items():
            # Object keys can be user-controlled identifiers, not schema fields.
            if not re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]{0,60}', key):
                key = '{key}'
            if prefix.split('.')[-1] in ('context', 'metadata', 'user_data'):
                key = '{key}'
            field = prefix + ('.' if prefix else '') + key
            yield field, typename(item)
            yield from flatten(item, field)
    elif isinstance(value, list):
        for item in value:
            yield from flatten(item, prefix + '[]')


def schema_paths(fields, prefix=''):
    for name, info in fields.items():
        path = prefix + name
        if isinstance(info, list):
            yield path, {'type': 'array'}
            for item in info:
                yield from schema_paths(item.get('fields', {}), path + '[].')
            continue
        yield path, info
        yield from schema_paths(info.get('fields', {}), path + '.')


def request_key(verb, raw):
    raw = re.sub(r'[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}', '{uuid}', raw)
    raw = re.sub(r'(?<=/ips/)[0-9.]+/', '{address}/', raw)
    raw = re.sub(r'(?<=/subscriptioncalculator/)\d+/', '{id}/', raw)
    raw = re.sub(r'(?<=/tags/\{uuid\}/)\w+/', '{resource_type}/', raw)
    if verb == 'OPTIONS':
        return 'OPTIONS', '/{resource}/', ''
    verb, path, action = canonical(verb, raw)
    if path == '/usage':
        path += '/'
    return verb, path, action


def example_fields(pages, bindings):
    evidence, bad = defaultdict(lambda: (set(), set())), []
    general = defaultdict(lambda: (set(), set()))
    schemas = {}
    for page, tree in sorted(pages.items()):
        previous = None
        for index, node in enumerate(tree.xpath('//section//pre'), 1):
            text = node.text_content().strip()
            section = (node.xpath('ancestor::section[1]/@id') or [''])[0]
            source = url(page, section) + ' pre:' + str(index)
            # Match at most one immediate HTTP response to a request. A further
            # provider snapshot in the same section can be an unrelated read.
            if not text.startswith('HTTP/'):
                previous = None
            pair = previous
            previous = None
            req = re.match(r'^(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)\s+(\S+)', text)
            if req:
                key = request_key(*req.groups())
                if key not in bindings:
                    raise ValueError(('unmapped example', page, index, key))
                pair = previous = key, section
                if page == 'remote_snapshots' and key[1].startswith('/snapshots/'):
                    bad.append((page, index, 'remote guide shows local route; no cross-credit'))
                    continue
                for name, _ in parse_qsl(req[2].partition('?')[2], keep_blank_values=True):
                    if re.fullmatch('[a-zA-Z_][a-zA-Z0-9_]*', name):
                        t, refs = evidence[describe_key(key), 'query', name]
                        t.add('parameter')
                        refs.add(source)
            headers = re.split(r'\r?\n\s*\r?\n', text, maxsplit=1)
            is_http = req or text.startswith('HTTP/')
            if is_http and len(headers) == 1 and '{' not in text and '[' not in text:
                continue
            body = headers[-1].strip() if is_http else text
            if not body.startswith(('{', '[')):
                if is_http and '{' in body:
                    bad.append((page, index, 'nonstandard HTTP framing'))
                continue
            try:
                obj = json.loads(body)
            except ValueError:
                bad.append((page, index, 'not strict JSON'))
                continue
            if isinstance(obj, dict) and 'allowed_detail_http_methods' in obj and 'fields' in obj:
                for path, info in schema_paths(obj['fields']):
                    schemas[page, section, path] = (info.get('type', ''), info.get('readonly'),
                                                   info.get('required'), info.get('nullable'), source)
                continue
            if not is_http or not pair or pair[1] != section:
                # A detached fragment does not prove the direction or dispatch.
                for field, kind in flatten(obj):
                    t, refs = general[page, section, field]
                    t.add(kind)
                    refs.add(source)
                continue
            key = pair[0]
            if not req and key[0] == 'DELETE':
                bad.append((page, index, 'post-delete inventory, not a deletion result'))
                continue
            if page == 'remote_snapshots' and key[1].startswith('/snapshots/'):
                bad.append((page, index, 'remote guide shows local route; no cross-credit'))
                continue
            direction = 'request' if req else 'response'
            if not req and not re.match(r'HTTP/[\d.]+\s+2\d\d', text):
                direction = 'error'
            for field, kind in flatten(obj):
                if key[1] == '/pricing/':
                    field = re.sub(r'^(current|next)\.[^.]+', r'\1.{resource}', field)
                if key[1] == '/currentusage/':
                    field = re.sub(r'^usage\.[^.]+', 'usage.{resource}', field)
                t, refs = evidence[describe_key(key), direction, field]
                t.add(kind)
                refs.add(source)
    return evidence, schemas, general, bad


# Contexts are separate from formal REST operations. A table row may describe
# several fields; keep its exact group label rather than fabricate JSON paths.
def guide_rows(pages):
    for page, tree in sorted(pages.items()):
        if not page.startswith(('virtualrouters', 'backup_schedulers')):
            continue
        for number, table in enumerate(tree.xpath('//section//table'), 1):
            section = table.xpath('ancestor::section[1]/@id')[0]
            heading = ' '.join(table.xpath('./thead/tr/th[1]')[0].text_content().split())
            if heading in ('Method', 'Result', 'Operation', 'Property'):
                continue
            for row in table.xpath('./tbody/tr'):
                cells = [' '.join(cell.text_content().split()) for cell in row.xpath('./td')]
                if cells:
                    yield (page, section, number, heading, cells[0],
                           cells[1] if page == 'backup_schedulers_field_reference' and len(cells) == 3 else '',
                           url(page, section))


# Manually reviewed assertions with precise executable anchors, not generic
# coverage inferred from a field's spelling in a JSON tag, mock or filename.
WITNESSES = '''
POST /accounts/action/?do=create request email accounts_create_test.go TestAccountCreatePresenceAndRaw 43 64
POST /accounts/action/?do=create request promo accounts_create_test.go TestAccountCreatePresenceAndRaw 43 65
POST /accounts/action/?do=create response success accounts_create_test.go TestAccountCreatePresenceAndRaw 75 67
POST /accounts/action/?do=create response uuid accounts_create_test.go TestAccountCreatePresenceAndRaw 75 67
GET /jobs/{uuid}/ response uuid jobs_test.go TestJobsGetPublicResponse 70 61
GET /jobs/{uuid}/ response children jobs_test.go TestJobsGetPublicResponse 70 61
GET /jobs/{uuid}/ response children[].operation jobs_test.go TestJobsGetPublicResponse 70 61
GET /jobs/{uuid}/ response data.progress jobs_test.go TestJobsGetPresenceAndInvalidIDs 91 88
GET /jobs/{uuid}/ response state jobs_test.go TestJobsGetPresenceAndInvalidIDs 91 88
GET /tags/ response objects[].name tags_test.go TestTags_List 30 23
GET /tags/ response meta.total_count tags_test.go TestTags_List 31 19
GET /tags/{uuid}/ response name tags_test.go TestTags_Get 74 67
POST /tags/ request objects[].name tags_test.go TestTags_Create 102 96
POST /tags/ response objects[].name tags_test.go TestTags_Create 114 108
POST /tags/ response objects[].uuid tags_test.go TestTags_Create 114 108
PUT /tags/{uuid}/ request name tags_test.go TestTags_Update 180 174
PUT /tags/{uuid}/ response name tags_test.go TestTags_Update 192 185
'''


def witnesses(root):
    proof = {}
    for row in WITNESSES.strip().splitlines():
        verb, route, direction, field, file, test, line, fixture = row.split()
        proof[verb + ' ' + route, direction, field] = (file, test, int(line), int(fixture))
    for suffix in ('', 'detail/'):
        op = 'GET /backupschedulers/' + suffix
        for direction, fields, line, fixture in [
                ('query', ['type', 'limit', 'offset'], 37, 65 if suffix else 63),
                ('response', ['meta.limit', 'meta.offset', 'meta.total_count'], 84, 68),
                ('response', ['objects[].is_enabled', 'objects[].initial_backup',
                              'objects[].incremental_backup.minute', 'objects[].retention_policy'], 81, 68)]:
            for field in fields:
                proof[op, direction, field] = ('backup_schedulers_test.go', 'TestBackupSchedulerReadLists', line, fixture)
    for file, test, line, fixture in proof.values():
        text = (root / 'cloudsigma' / file).read_text()
        if 'func ' + test + '(' not in text or not re.search(r'if |assert\.', text.splitlines()[line - 1]):
            raise ValueError(('check assertion', file, test, line, text.splitlines()[line - 1][:75]))
    return proof


# Optional additions are deliberately separate from the immutable baseline
# anchors above.  These digests bind the reviewed test contexts, not fixtures
# (which remain only in the upstream SDK tests).
OPTIONAL_WITNESSES = {
    'GET /usage/': {
        'methods': {'Usage.ListRaw'},
        'files': {
            'usage_test.go': '4c32bd38ad81838de799d05e5262086e6e59be0302d7075369a8996d556c2a10',
            'usage_boundary_test.go': '3febba3fd75f9afced58d9b4745d225f69da3ee1e10a996109a2db4fb763932c',
        },
        'anchors': {
            ('query', 'limit'): ('usage_test.go', 45, 53, 53, 'q.Get("limit") != "0"', 'ListRaw(context.Background(), UsageListOptions{'),
            ('query', 'poll_time__gt'): ('usage_test.go', 45, 53, 53, 'q.Get("poll_time__gt") != "2024-04-01"', 'ListRaw(context.Background(), UsageListOptions{'),
            ('query', 'poll_time__lt'): ('usage_test.go', 45, 53, 53, 'q.Get("poll_time__lt") != "2024-04-02"', 'ListRaw(context.Background(), UsageListOptions{'),
            **{('response', 'meta' + ('.' + x if x else '')): ('usage_test.go', 60, 35, 53, 'string((*page)["meta"])', 'ListRaw(context.Background(), UsageListOptions{')
               for x in ('', 'limit', 'offset', 'total_count')},
            **{('response', 'objects[].' + x): ('usage_test.go', 67, 35, 53, 'string(records[0]["' + x + '"])', 'ListRaw(context.Background(), UsageListOptions{')
               for x in ('amount', 'poll_time', 'resource', 'uuid')},
            ('response', 'objects'): ('usage_boundary_test.go', 127, 111, 126, 'string((*p)["objects"])', 'ListRaw(context.Background(), opts)'),
        },
        'tests': {'TestUsageListRawDocumentedContract', 'TestUsagePositiveLimitAndConcurrentOwnership'},
        'selector_tests': {
            **{('query', name): 'TestUsageListRawDocumentedContract' for name in ('limit', 'poll_time__gt', 'poll_time__lt')},
            **{('response', 'meta' + ('.' + name if name else '')): 'TestUsageListRawDocumentedContract' for name in ('', 'limit', 'offset', 'total_count')},
            **{('response', 'objects[].' + name): 'TestUsageListRawDocumentedContract' for name in ('amount', 'poll_time', 'resource', 'uuid')},
            ('response', 'objects'): 'TestUsagePositiveLimitAndConcurrentOwnership',
        },
    },
    'PUT /notification_preferences/': {
        'methods': {'NotificationPreferences.UpdateRaw'},
        'files': {
            'notification_preferences_update_test.go': 'c2830b42a0dbd73aca198f23e03ea8dc369d9e5c2f9761bbcbd48914d6d53ba8',
            'notification_preferences_update_safety_test.go': '8d54ba6872342b8de4db3d508f9e896b2a32caed860d45eb631ab1a4173096bd',
        },
        'anchors': {
            **{('request', x): ('notification_preferences_update_test.go', 53, 73, 83, 'strings.TrimSpace(string(body)) != w.want', 'NotificationPreferences.UpdateRaw(context.Background(), input)')
               for x in ('contact', 'medium', 'type', 'value')},
            **{('request', '[].' + x): ('notification_preferences_update_test.go', 53, 74, 83, 'strings.TrimSpace(string(body)) != w.want', 'NotificationPreferences.UpdateRaw(context.Background(), input)')
               for x in ('contact', 'medium', 'type', 'value')},
            **{('response', 'objects' + ('[].' + x if x else '')):
               ('notification_preferences_update_safety_test.go', 76, 71, 72, 'string((*got)["objects"])', 'NotificationPreferences.UpdateRaw(context.Background(), input)')
               for x in ('', 'contact', 'medium', 'type', 'value')},
        },
        'tests': {'TestNotificationPreferencesUpdateRawPayloads/single', 'TestNotificationPreferencesUpdateRawPayloads/multiple', 'TestNotificationPreferencesUpdateRequestAndResponseSelectors/single'},
        'selector_tests': {
            **{('request', name): 'TestNotificationPreferencesUpdateRawPayloads/single' for name in ('contact', 'medium', 'type', 'value')},
            **{('request', '[].' + name): 'TestNotificationPreferencesUpdateRawPayloads/multiple' for name in ('contact', 'medium', 'type', 'value')},
            **{('response', 'objects' + ('[].' + name if name else '')): 'TestNotificationPreferencesUpdateRequestAndResponseSelectors/single' for name in ('', 'contact', 'medium', 'type', 'value')},
        },
    },
}


def optional_witnesses(root, bindings):
    """Return reviewed optional anchors, failing closed on present-method drift."""
    proof = {}
    for operation, spec in OPTIONAL_WITNESSES.items():
        verb, path = operation.split(' ', 1)
        key = (verb, path, '')
        active = set(bindings.get(key, ())) & spec['methods']
        if not active:
            continue
        for filename, expected in spec['files'].items():
            path_on_disk = root / 'cloudsigma' / filename
            try:
                data = path_on_disk.read_bytes()
            except OSError as exc:
                raise ValueError(('missing optional witness test', filename)) from exc
            if hashlib.sha256(data).hexdigest() != expected:
                raise ValueError(('changed optional witness test', filename))
            lines = data.decode('utf-8').splitlines()
            for (direction, field), (anchor_file, line, input_line, call_line, expected_text, call_text) in spec['anchors'].items():
                if anchor_file == filename:
                    if line > len(lines) or expected_text not in lines[line - 1]:
                        raise ValueError(('changed optional witness assertion', filename, line, field))
                    if input_line > len(lines) or not lines[input_line - 1].strip():
                        raise ValueError(('changed optional witness input', filename, input_line, field))
                    if call_line > len(lines) or call_text not in lines[call_line - 1]:
                        raise ValueError(('changed optional witness call', filename, call_line, field))
        declared_tests = spec.get('tests', set())
        selector_tests = spec.get('selector_tests', {})
        for (direction, field), (filename, line, input_line, call_line, _text, _call_text) in spec['anchors'].items():
            selector = (direction, field)
            test = selector_tests.get(selector)
            if not test and len(declared_tests) == 1:
                test = next(iter(declared_tests))
            if not test or test not in declared_tests:
                raise ValueError(('missing optional selector test', operation, selector))
            if filename not in spec['files']:
                raise ValueError(('unreviewed optional witness file', filename))
            text = (root / 'cloudsigma' / filename).read_text(encoding='utf-8')
            base_test = test.split('/', 1)[0]
            if not re.search(r'^\s*func\s+' + re.escape(base_test) + r'\(t \*testing\.T\)', text, re.M):
                raise ValueError(('missing optional test function', filename, test))
            proof[operation, direction, field] = (filename, test, line, input_line)
    return proof
