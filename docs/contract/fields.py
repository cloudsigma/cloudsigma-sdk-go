"""Contract evidence: store field paths and types, never example values."""
import hashlib
import json
import re
from collections import defaultdict
from typing import NamedTuple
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


# A group is one manual review of an assertion, its input, the SDK call and
# the exact passing case. Pin the entire file, including shared helper code.
class _Group(NamedTuple):
    file: str
    test: str
    assertion: int
    fixture: int
    call: int
    check: str
    invoke: str
    direction: str
    paths: tuple
    input_marker: str
    case_line: int = 0
    helper_line: int = 0


_DIGESTS = {
    'usage_test.go': '4c32bd38ad81838de799d05e5262086e6e59be0302d7075369a8996d556c2a10',
    'usage_boundary_test.go': '3febba3fd75f9afced58d9b4745d225f69da3ee1e10a996109a2db4fb763932c',
    'notification_preferences_update_test.go': 'c2830b42a0dbd73aca198f23e03ea8dc369d9e5c2f9761bbcbd48914d6d53ba8',
    'notification_preferences_update_safety_test.go': '8d54ba6872342b8de4db3d508f9e896b2a32caed860d45eb631ab1a4173096bd',
}
_USAGE_TEST = 'TestUsageListRawDocumentedContract'
_USAGE_CALL = 'Usage().ListRaw(context.Background(), UsageListOptions{'
_PREF_CALL = 'NotificationPreferences.UpdateRaw(context.Background(), input)'
_PREF_KEYS = ('contact', 'medium', 'type', 'value')
_REVIEWED = {
    'GET /usage/': ('Usage.ListRaw', (
        _Group('usage_test.go', _USAGE_TEST, 45, 53, 53, 'q.Get("{key}") != ', _USAGE_CALL,
               'query', ('limit', 'poll_time__gt', 'poll_time__lt'), _USAGE_CALL),
        _Group('usage_test.go', _USAGE_TEST, 60, 35, 53, 'string((*page)["meta"])', _USAGE_CALL,
               'response', ('meta', 'meta.limit', 'meta.offset', 'meta.total_count'), 'body := `'),
        _Group('usage_test.go', _USAGE_TEST, 67, 35, 53, 'string(records[0]["{key}"])', _USAGE_CALL,
               'response', ('objects[].amount', 'objects[].poll_time', 'objects[].resource', 'objects[].uuid'),
               'body := `'),
        _Group('usage_boundary_test.go', 'TestUsagePositiveLimitAndConcurrentOwnership', 127, 111, 126,
               'string((*p)["objects"])', 'Usage().ListRaw(context.Background(), opts)', 'response',
               ('objects',), 'const fixture = `'),
    )),
    'PUT /notification_preferences/': ('NotificationPreferences.UpdateRaw', (
        _Group('notification_preferences_update_test.go', 'TestNotificationPreferencesUpdateRawPayloads/single',
               53, 73, 83, 'strings.TrimSpace(string(body)) != w.want', _PREF_CALL, 'request', _PREF_KEYS,
               'sdk.SingleNotificationPreference', case_line=73, helper_line=82),
        _Group('notification_preferences_update_test.go', 'TestNotificationPreferencesUpdateRawPayloads/multiple',
               53, 74, 83, 'strings.TrimSpace(string(body)) != w.want', _PREF_CALL, 'request',
               tuple('[].' + name for name in _PREF_KEYS), 'sdk.MultipleNotificationPreferences',
               case_line=74, helper_line=82),
        _Group('notification_preferences_update_safety_test.go',
               'TestNotificationPreferencesUpdateRequestAndResponseSelectors/single',
               76, 71, 72, 'string((*got)["objects"])', _PREF_CALL, 'response',
               ('objects',) + tuple('objects[].' + name for name in _PREF_KEYS),
               'w := &notificationPreferencesSafetyWire{', case_line=62),
    )),
}


def _selector_index(method, groups):
    anchors, cases = {}, {}
    for g in groups:
        for path in g.paths:
            key = (g.direction, path)
            if key in anchors:
                raise ValueError(('duplicate optional witness', method, key))
            check = g.check.replace('{key}', path.rsplit('.', 1)[-1])
            anchors[key] = (g.file, g.assertion, g.fixture, g.call, check, g.invoke)
            cases[key] = g.test
    return {'methods': {method}, 'files': {g.file: _DIGESTS[g.file] for g in groups},
            'anchors': anchors, 'selector_tests': cases, 'tests': set(cases.values())}


OPTIONAL_WITNESSES = {op: _selector_index(*review) for op, review in _REVIEWED.items()}


def _line(lines, n, filename):
    if type(n) is not int or not 1 <= n <= len(lines):
        raise ValueError(('invalid optional witness line', filename, n))
    return lines[n - 1]


def _check_context(g, lines):
    # These are landmarks in digest-pinned files, not a general Go parser.
    def owner(n):
        _line(lines, n, g.file)
        return next((s for s in reversed(lines[:n]) if s.startswith('func ')), '')

    base, _, case = g.test.partition('/')
    test_func = 'func ' + base + '(t *testing.T) {'
    if owner(g.fixture) != test_func or owner(g.call) != test_func:
        raise ValueError(('wrong optional witness call or input owner', g.test))
    if g.input_marker not in _line(lines, g.fixture, g.file):
        raise ValueError(('wrong optional witness fixture', g.test))
    if case:
        # The response test shares a response fixture, not a request table row.
        row = g.case_line
        if (owner(row) != test_func or not _line(lines, row, g.file).strip().startswith('{"' + case + '",')
                or not any('t.Run(tc.name,' in s for s in lines[row:g.call - 1])):
            raise ValueError(('wrong optional witness subtest', g.test))
    if g.direction == 'request':
        if (g.fixture != g.case_line
                or not owner(g.assertion).startswith('func (w *preferencesUpdateWire) RoundTrip(')
                or owner(g.helper_line) != test_func or 'want: tc.raw' not in _line(lines, g.helper_line, g.file)
                or 'preferencesUpdateClient(w).' not in _line(lines, g.call, g.file)):
            raise ValueError(('wrong optional witness helper', g.test))
    elif owner(g.assertion) != test_func:
        raise ValueError(('wrong optional witness assertion owner', g.test))


def optional_witnesses(root, bindings, *, reviewed_only=False):
    """Resolve selectors. The ledger accepts only the complete reviewed index."""
    if reviewed_only and OPTIONAL_WITNESSES.keys() != _REVIEWED.keys():
        raise ValueError('unreviewed or missing optional witness operation')
    proof, sources = {}, {}
    for operation, spec in OPTIONAL_WITNESSES.items():
        review = _REVIEWED.get(operation)
        if review and spec != _selector_index(*review):
            raise ValueError(('changed reviewed witness attribution', operation))
        verb, path = operation.split(' ', 1)
        if not set(bindings.get((verb, path, ''), ())) & spec['methods']:
            continue
        for filename, digest in spec['files'].items():
            if filename in sources:
                if sources[filename][0] != digest:
                    raise ValueError(('conflicting optional witness digests', filename))
                continue
            try:
                data = (root / 'cloudsigma' / filename).read_bytes()
            except OSError as exc:
                raise ValueError(('missing optional witness test', filename)) from exc
            if hashlib.sha256(data).hexdigest() != digest:
                raise ValueError(('changed optional witness test', filename))
            sources[filename] = (digest, data.decode('utf-8').splitlines())
        if review:
            for group in review[1]:
                _check_context(group, sources[group.file][1])
        tests = spec['tests']
        cases = spec.get('selector_tests', {})
        if cases.keys() - spec['anchors'].keys():
            raise ValueError(('undeclared optional selector', operation))
        for selector, anchor in spec['anchors'].items():
            filename, line, fixture, call, check, invoke = anchor
            test = cases.get(selector, next(iter(tests)) if len(tests) == 1 else None)
            if not test or test not in tests:
                raise ValueError(('missing optional selector test', operation, selector))
            if filename not in spec['files']:
                raise ValueError(('unreviewed optional witness file', filename))
            lines = sources[filename][1]
            if not check or check not in _line(lines, line, filename):
                raise ValueError(('changed optional witness assertion', filename, line, selector))
            if not _line(lines, fixture, filename).strip():
                raise ValueError(('changed optional witness input', filename, fixture, selector))
            if not invoke or invoke not in _line(lines, call, filename):
                raise ValueError(('changed optional witness call', filename, call, selector))
            base = test.split('/', 1)[0]
            if not any(s.startswith('func ' + base + '(t *testing.T)') for s in lines):
                raise ValueError(('missing optional test function', filename, test))
            proof[(operation, *selector)] = (filename, test, line, fixture)
    return proof
