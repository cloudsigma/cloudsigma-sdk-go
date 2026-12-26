"""Rebuild the reviewed SDK coverage ledger. No provider requests are made."""
import argparse
import csv
import io
import json
import re
from collections import Counter, defaultdict
from pathlib import Path

from lxml import html

import sources
from fields import example_fields, guide_rows, optional_witnesses, witnesses
from inventory import LOCAL_ACCESSORS, REVIEW, describe_key, discover, methods, signature, url
from traffic import TRAFFIC_BINDINGS, active_witnesses, formats_for

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
SDK_PACKAGE = 'github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma'
BASELINE = '8639e216ee0db257006ec45df715f24364e11091'
VR = '/virtual_routers/'
TESTS = {
    'GET /drives/{uuid}/download/': 'TestDriveDownload',
    'POST /accounts/action/?do=check_login': 'TestAccountCheckLoginAcknowledgment',
    'POST /accounts/action/?do=logout': 'TestAccountLogoutCallerCookie',
    'POST /drives/{uuid}/action/?do=set_scheduler': 'TestSetSchedulerPublicBinding',
    'DELETE /servers/{uuid}/': 'TestServerDeleteRecursiveWire',
    **{'POST /servers/{uuid}/action/?do=' + action: 'TestServerPowerIdentifierPolicy'
       for action in ('start', 'stop', 'shutdown')},
}
ISSUES = {
    'GET /tags/{uuid}/': 'Singular /tag/ declaration conflicts with plural /tags/ example and SDK; verify provider.',
    'GET /drives/{uuid}/download/': 'Only full 200 identity stream, standard direct host; authenticated origin must be independently approved. No range/resume.',
    'POST /drives/upload/': 'Raw stream, Basic, Content-Length; /drive/ prose conflicts with /drives/ declaration; no replay or implicit trust of supplied host.',
    'POST /drives/': 'Missing avoid placement query; distinguish absent and explicit zero.',
    'POST /drives/{uuid}/action/?do=clone': 'Missing avoid query. Wait separately for asynchronous completion.',
    'GET /usage/': 'Require exclusive poll_time bounds; the example omits the declared trailing slash.',
    'GET /remotesnapshots/': 'List uses detail only. Examples target local snapshots, not evidence of remote behavior.',
    'POST /backupschedulers/': 'Add scheduler creation for remote backups and local snapshots; preserve explicit disabled and notification flags.',
    'POST /accounts/action/?do=login': 'Cookie and CSRF lifecycle missing. Caller-managed logout does not imply login support.',
    'POST /accounts/action/?do=check_login_with_return_uuid': 'Missing leading slash in declaration; simple login check does not return UUID.',
    'POST /subscriptions/{id}/action/?do=extend': 'Calculator is not an extension. Spending authority required for live orders.',
    'POST /subscriptions/{id}/action/?do=auto_renew': 'Explicit bool vs toggle; no blind retry or unattended orders.',
    'GET /jobs/{uuid}/': 'Opaque response preserved; no terminal-state waiter.',
    'GET /logs/schema/': 'No Go NEXT evidence. Provider errors must be recorded independently.',
    'GET /discount/': 'Documentation repeats this operation; counted once.',
    'GET /ips/{address}/': 'Declaration uses UUID; examples use an address. Confirm both identifiers before tightening.',
    'GET /snapshots/detail/': 'No drive selector. Detail example and item-filter signature disagree.',
    'GET /remotesnapshots/detail/': 'No drive selector. Remote guide contains local examples.',
    'PUT /notification_preferences/': 'Single object or bare array; declaration says 200, examples show 202. No named update binding.',
    'OPTIONS /{resource}/': 'General discovery through Client.NewRequest + Do, not a named resource service.',
}


def validate_test_receipt(path, required):
    """Validate Go JSON event lifecycles; a log is not proof of provenance."""
    packages = {}

    def unique_object(pairs):
        result = {}
        for key, value in pairs:
            if key in result:
                raise ValueError('duplicate JSON key in test receipt')
            result[key] = value
        return result

    def reject_constant(_value):
        raise ValueError('invalid JSON constant in test receipt')

    with path.open(encoding='utf-8') as receipt:
        for line_number, raw in enumerate(receipt, 1):
            if not raw.strip():
                raise ValueError(f'blank line in test receipt at line {line_number}')
            try:
                event = json.loads(raw, object_pairs_hook=unique_object, parse_constant=reject_constant)
            except (json.JSONDecodeError, UnicodeDecodeError, ValueError) as exc:
                raise ValueError(f'invalid JSON in test receipt at line {line_number}') from exc
            if not isinstance(event, dict):
                raise ValueError(f'invalid event in test receipt at line {line_number}')
            action, package = event.get('Action'), event.get('Package')
            if not isinstance(action, str) or not isinstance(package, str) or not package or action not in {
                    'start', 'run', 'pause', 'cont', 'pass', 'fail', 'skip', 'output'}:
                raise ValueError(f'invalid event in test receipt at line {line_number}')
            state = packages.setdefault(package, {'started': False, 'terminal': None, 'tests': {}})
            if state['terminal'] is not None:
                raise ValueError('event after package terminal in test receipt')
            if action == 'fail':
                raise ValueError('failed Go tests; do not credit this run')
            name = event.get('Test')
            if 'Test' in event and (not isinstance(name, str) or not name):
                raise ValueError('malformed test name in test receipt')
            if action == 'start':
                if name is not None or state['started']:
                    raise ValueError('duplicate or malformed package start in test receipt')
                state['started'] = True
            elif not state['started']:
                raise ValueError('event before package start in test receipt')
            elif action in ('pass', 'fail', 'skip') and 'Test' not in event:
                if action == 'skip' and package == (
                        'github.com/cloudsigma/cloudsigma-sdk-go/docs/contract/internal/inventory'):
                    state['terminal'] = 'skip'
                elif action in ('pass', 'fail'):
                    state['terminal'] = action
                else:
                    raise ValueError('unexpected package skip in test receipt')
            elif action in ('run', 'pause', 'cont', 'pass', 'fail', 'skip'):
                if not isinstance(name, str) or not name:
                    raise ValueError('malformed test event in test receipt')
                tests = state['tests']
                previous = tests.get(name)
                if action == 'run':
                    if previous is not None:
                        raise ValueError('duplicate test event in test receipt')
                    tests[name] = 'run'
                elif action in ('pause', 'cont'):
                    if previous != ('run' if action == 'pause' else 'pause'):
                        raise ValueError('unordered test event in test receipt')
                    tests[name] = action
                else:
                    if previous not in ('run', 'cont'):
                        raise ValueError('unpaired test terminal in test receipt')
                    tests[name] = action
            elif action == 'output' and name is not None:
                if not isinstance(name, str) or state['tests'].get(name) not in ('run', 'pause', 'cont'):
                    raise ValueError('unpaired test output in test receipt')

    if SDK_PACKAGE not in packages:
        raise ValueError('SDK package missing from test receipt')
    for package, state in packages.items():
        if not state['started'] or state['terminal'] not in ('pass', 'skip'):
            raise ValueError('missing successful package terminal in test receipt')
        if package == SDK_PACKAGE and state['terminal'] != 'pass':
            raise ValueError('SDK package was skipped in test receipt')
        if state['terminal'] == 'skip' and state['tests']:
            raise ValueError('package with test events was skipped in test receipt')
        if any(terminal not in ('pass', 'fail', 'skip') for terminal in state['tests'].values()):
            raise ValueError('unterminated test in test receipt')
    sdk_tests = packages[SDK_PACKAGE]['tests']
    missing = sorted(test for test in required if sdk_tests.get(test) != 'pass')
    if missing:
        raise ValueError(('witnesses not passed', missing))


# Per-method qualifications apply only when the reviewed binding is present.
# A missing operation must not inherit the implementation notes of a proposal.
METHOD_NOTES = {
    'Jobs.Wait': 'Bounded GET polling requires success and 100% progress for the root and observed children; not resource readiness.',
    'BackupSchedulers.Create': 'Single scheduler object; distinguish backup and snapshot policies. Verify the request envelope and notifications with the provider.',
    'Usage.ListRaw': 'One page with exclusive date bounds. The example omits the declared trailing slash; no fallback or traversal.',
    'NotificationPreferences.UpdateRaw': 'Bare single object or nonempty array. The reference declares 200, but examples show 202. Neither proves delivery or completion.',
    'Snapshots.ListSummaryPage': 'One summary page with optional field projection; no automatic traversal.',
    'Snapshots.ListDetailPage': 'One detail page with optional drive filter. The item signature and filtering example disagree; verify provider behavior.',
    'RemoteSnapshots.ListSummaryPage': 'One remote summary page. Guide examples use local URLs; no fallback or remote provider proof.',
    'RemoteSnapshots.ListDetailPage': 'One remote detail page with optional drive filter. Item signature conflicts with local-route examples; verify provider behavior.',
    'Snapshots.CloneWithOptions': 'Local drive overrides and avoid hint; HTTP 202 is acceptance, not drive readiness or placement confirmation.',
    'RemoteSnapshots.CloneWithOptions': 'Remote clone has its own path. Local-route examples do not prove remote override or avoid semantics. HTTP 202 is not drive readiness.',
}


def operation_note(op, names):
    for name in names:
        if name in METHOD_NOTES:
            return METHOD_NOTES[name]
    if op == 'POST /snapshots/{uuid}/action/?do=clone':
        return 'The default clone accepts an ID only; HTTP 202 is not drive readiness.'
    return ISSUES.get(op)


def effective_formats(key, names):
    verb, path, action = key
    if path.endswith('/download/'):
        return [('application/octet-stream', 'partial', 'identity, full body only')]
    if path.endswith('/openvpn/profile/'):
        return [('application/x-openvpn-profile', 'missing', 'private attachment, JSON error is not a profile')]
    if path.startswith(VR) and '/traffic-reporting/' in path:
        active = formats_for(key, names)
        if active:
            return active
        if path.endswith('/events/'):
            return [(fmt, 'missing', 'cursor and gap fields' if fmt == 'json' else 'cursor and gap response headers')
                    for fmt in ('json', 'ndjson', 'csv')]
        return [('json', 'missing', 'Guide JSON representation; no named SDK binding')]
    if verb == 'OPTIONS':
        return [('Allow header', 'generic-only', 'resource dependent')]
    if verb == 'DELETE':
        return [('no-content', None, '204 alone is not proof of absence')]
    if path.startswith(VR):
        # Format support may inherit operation status only for a named binding;
        # an unimplemented route stays missing even though its guide says JSON.
        return [('json', None if names else 'missing', 'router guides specify JSON')]
    if path.endswith('/upload/'):
        return [('unspecified', 'missing', 'request is a raw octet stream; response needs provider evidence')]
    return [('json', None, 'default; 2xx empty bodies and action acknowledgements need separate checks')]


def variants(key, pages, names):
    verb, path, action = key
    if action == 'edit_policy_objects':
        for tr in pages['virtualrouters_policy_objects'].xpath('//table/tbody/tr'):
            columns = [' '.join(x.text_content().split()) for x in tr.xpath('./td')]
            yield 'body.operation=' + columns[0], 'missing', columns[1]
    if path == VR + '{uuid}/' and verb == 'PUT':
        for name in sorted(pages):
            if name.startswith('virtualrouters_') and name[15:] not in {'packages', 'policy_objects', 'traffic_reporting', 'backups', 'ha'}:
                yield 'configuration:' + name[15:], 'missing', sources.BASE + name + '.html'
    if path in ('/backupschedulers/', '/backupschedulers/detail/') and verb in ('GET', 'POST'):
        for kind in ('backup', 'snapshot'):
            support = 'partial' if verb == 'GET' or 'BackupSchedulers.Create' in names else 'missing'
            yield ('query.' if verb == 'GET' else 'body.') + 'type=' + kind, support, 'Remote backup vs local copy-on-write snapshot'
    if path == '/tags/{uuid}/{resource_type}/':
        for name in ('servers', 'drives', 'ips', 'vlans'):
            yield 'resource_type=' + name, 'partial', 'Named resource filter; page envelope requires verification'
    if path == '/servers/{uuid}/' and verb == 'DELETE':
        for scope in ('all_drives', 'cdroms', 'disks'):
            yield 'recurse=' + scope, 'partial', 'Destructive; offline evidence only, never apply to account collections'
    if (path, action) in [('/servers/{uuid}/action/', 'start'), ('/servers/{uuid}/action/', 'clone'),
                           ('/drives/', ''), ('/drives/{uuid}/action/', 'clone')] and verb == 'POST':
        yield 'avoid', 'partial' if path.startswith('/servers') else 'missing', 'Availability-group placement hint'
    if path in ('/snapshots/{uuid}/', '/remotesnapshots/{uuid}/') and verb == 'GET':
        yield 'drive', 'missing', 'Item signature vs detail filter example conflicts; remote guide uses local path'
    if verb == 'POST' and path in ('/servers/', '/drives/', '/tags/', '/acls/', '/subscriptions/', '/bservers/'):
        yield 'multiple objects', 'partial', 'Collection envelope; validate every member, not only first'
    if verb == 'POST' and path == '/subscriptions/{id}/action/' and action == 'auto_renew':
        for value in ('explicit true', 'explicit false', 'toggle'):
            yield value, 'missing', 'Distinguish omission; assess spending and renewal before live use'
    if path == '/servers/{uuid}/' and verb == 'PUT':
        for name in ('drive attachment', 'NIC configuration', 'KVM options', 'metadata'):
            yield name, 'partial', 'Preserve siblings and identity, verify resulting state'
    if verb == 'POST' and path == '/keypairs/':
        for name in ('generate', 'import'):
            yield name, 'partial', 'No private key material in logs or fixtures'
    if path == '/drives/upload/':
        yield 'with filename suffix', 'missing', 'Ignored filename; reconcile singular vs plural path'
    if path == '/drives/{uuid}/action/' and action == 'resize':
        yield 'ephemeral drive', 'partial', 'Separate drive type, same HTTP operation'
    if verb == 'POST' and action == 'clone' and path in ('/snapshots/{uuid}/action/', '/remotesnapshots/{uuid}/action/'):
        remote = path.startswith('/remotesnapshots/')
        method = 'RemoteSnapshots.CloneWithOptions' if remote else 'Snapshots.CloneWithOptions'
        support = 'partial' if method in names else 'missing'
        note = 'Optional drive overrides and placement hint; HTTP 202 is not completion.'
        if remote:
            note += ' Guide examples use local URLs; remote support must be verified independently.'
        yield 'clone with overrides/avoid', support, note
    if key == ('PUT', '/notification_preferences/', ''):
        support = 'partial' if 'NotificationPreferences.UpdateRaw' in names else 'missing'
        for selector in ('single object', 'array of objects'):
            yield selector, support, 'Bare JSON payload. Declaration says 200; examples show 202. No delivery inference.'


def emit(name, headers, rows, verify):
    out = io.StringIO(newline='')
    writer = csv.writer(out, lineterminator='\n')
    writer.writerow(headers.split())
    for row in rows:
        if len(row) != len(headers.split()):
            raise ValueError((name, len(row)))
        writer.writerow(row)
    path = HERE / (name + '.csv')
    if verify:
        if path.read_bytes() != out.getvalue().encode():
            raise ValueError('out of date: ' + name)
    else:
        path.write_text(out.getvalue())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('snapshot', type=Path)
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--tests', type=Path, help='go test -count=1 -json ./... output for the matching revision')
    args = parser.parse_args()
    expected = sources.load_lock()
    if sources.snapshot(lambda name: sources.read_page(args.snapshot, name)) != expected:
        raise ValueError('unreviewed docs changes; run sources.py first')
    pages = {Path(name).stem: html.parse(str(args.snapshot / name)) for name in expected}
    symbols = methods(ROOT)
    bindings, refs = discover(pages, symbols)
    examples, schemas, fragments, exclusions = example_fields(pages, bindings)
    proof = witnesses(ROOT)
    optional_proof = optional_witnesses(ROOT, bindings, reviewed_only=True)
    if proof.keys() & optional_proof.keys():
        raise ValueError('optional witness overlaps mandatory witness')
    unknown_optional = set(optional_proof) - set(examples)
    if unknown_optional:
        raise ValueError(('optional witness selector not discovered', sorted(unknown_optional)))
    proof.update(optional_proof)
    operations, reps, options = [], [], []
    linked = defaultdict(set)
    fields = []
    for (op, direction, field), (kinds, evidence) in sorted(examples.items()):
        witness = proof.get((op, direction, field))
        anchor = ''
        if witness:
            file, test, line, fixture = witness
            anchor = f'cloudsigma/{file}:{line} ({test}; fixture line {fixture})'
            linked[op].add(test)
        fields.append((op, direction, field, '|'.join(sorted(kinds)), '; '.join(sorted(evidence)), anchor, 'unverified'))
    for op, test in TESTS.items():
        linked[op].add(test)
    for key, reviewed in TRAFFIC_BINDINGS.items():
        active = set(reviewed).intersection(bindings[key])
        if active:
            linked[describe_key(key)].update(active_witnesses(active))
    if args.tests:
        validate_test_receipt(args.tests, set().union(*linked.values()))
    for key, names in sorted(bindings.items()):
        verb, path, action = key
        op = describe_key(key)
        status = 'generic-only' if verb == 'OPTIONS' else 'partial' if names else 'missing'
        evidence = refs[key]
        router = path.startswith(VR)
        note = operation_note(op, names)
        if formats_for(key, names):
            note = ('One private page per call; check cursor and gap metadata before advancing. '
                    'No automatic follow-up or continuity guarantee.' if path.endswith('/events/') else
                    'Raw traffic observation only; verify provider semantics and eligibility separately.')
        elif router and names:
            note = 'Raw modern router read; verify field semantics, readiness and eligibility separately. No legacy fallback.'
        if not note and router:
            note = ('Modern router API. Legacy paths not equivalent. Use revision guards, confirm readiness and entitlement.'
                    if verb != 'GET' else 'Modern router API not covered by historic virtualrouters/; qualify per entitlement.')
        if not note and path.startswith('/remotesnapshots/'):
            note = 'Remote guide examples use local URLs. Verify independently; do not silently substitute endpoints.'
        if not note:
            note = ('Verify field types, errors and provider behavior.' if names else 'Add scoped named method and contract tests.')
        statuses = set()
        params = set()
        for page, section, _ in evidence:
            for dt in pages[page].xpath('//section[@id=$a]//dl[starts-with(@class,"http ")]/dt', a=section):
                if signature(dt)[0] != key:
                    continue
                for field in dt.getnext().xpath('.//dl[contains(@class,"field-list")]/dt'):
                    label = field.text_content().strip()
                    if label.startswith('statuscode'):
                        statuses.update(re.findall(r'\b[1-5]\d\d\b', label))
                    if label.startswith('param '):
                        params.add(label.split()[1].rstrip(':'))
                    if 'Status' in label:
                        statuses.update(re.findall(r'\b[1-5]\d\d\b', field.getnext().text_content()))
                    if 'Parameter' in field.text_content():
                        for item in field.getnext().xpath('.//li'):
                            token = item.text_content().split('–')[0].strip()
                            if re.fullmatch('[A-Za-z_][A-Za-z0-9_.]{0,48}', token):
                                params.add(token)
        for field_op, direction, name in examples:
            if field_op == op and direction == 'query':
                params.add(name)
        request = 'application/json if body; Accept: application/json'
        if path == '/drives/upload/':
            request = 'application/octet-stream; Basic; Content-Length'
        if path.endswith('/download/'):
            request = 'Accept: application/octet-stream; identity'
        if path.endswith('/traffic-reporting/events/'):
            params.update('after limit format source application action'.split())
            if formats_for(key, names):
                request = ('One GET; format-specific Accept: application/json, application/x-ndjson or '
                           'application/ndjson, text/csv; Accept-Encoding: identity')
        if path.endswith('/traffic-reporting/summary/'):
            params.update(('since', 'until', 'top'))
        if op == 'POST /backupschedulers/':
            statuses.add('201')  # creation section uses a separate statuscode field
        if path.endswith('/openvpn/profile/'):
            request = 'owner-only profile export'
        if router and verb == 'PUT':
            statuses.update(('400', '409') if path.endswith('/{uuid}/') else ('409',))
        formats = effective_formats(key, names)
        for fmt, specific, detail in formats:
            # An inactive JSON route retains the published guide description.
            # The resolver's missing-binding reason is not a new wire contract.
            if router and '/traffic-reporting/' in path and not path.endswith('/events/') and not names:
                detail = 'router guides specify JSON'
            reps.append((op, fmt, specific or status, detail, 'unverified'))
        for variant, support, details in variants(key, pages, names):
            options.append((op, variant, support, details, 'unverified'))
        operations.append((op, verb, path, action, status, '; '.join(names),
                           '; '.join(n + symbols[n][1] for n in names), '; '.join(symbols[n][0] for n in names),
                           '; '.join(dict.fromkeys(url(p, a) for p, a, _ in evidence)), REVIEW,
                           '; '.join(dict.fromkeys(x[2] for x in evidence)), ','.join(sorted(params)), request,
                           ','.join(f[0] for f in formats), ','.join(sorted(statuses)),
                           'HTTP status + error mapping unqualified; see errors.html',
                           '; '.join(sorted(linked.get(op, ()))), 'unverified', note))
    if not set(linked) <= {r[0] for r in operations}:
        raise ValueError('evidence does not identify a documented operation')
    for table in (operations, reps, options, fields):
        n = 1 if table is operations else 3 if table is fields else 2
        if len(table) != len({tuple(r[:n]) for r in table}):
            raise ValueError('duplicate keys')
    emit('shared', 'scope selector status source rationale', [
        ('request and response', 'application/xml', 'missing', url('general', 'data-format-content-types'), 'Global XML negotiation is documented. No named XML codec; endpoint acceptance not inferred from global guidance.'),
        ('request and response', 'application/json', 'partial', url('general', 'data-format-content-types'), 'Default SDK representation, per-operation evidence in representations.csv.'),
        ('response', 'GET format=json|xml', 'generic-only', url('general', 'data-format-content-types'), 'Manual query override discouraged for programmatic requests.'),
        ('response', 'gzip', 'partial', url('general', 'content-compression'), 'Default Go HTTP transport conditional decompression; custom transports may differ.'),
        ('identity', 'Basic', 'partial', url('general', 'http-basic-auth'), 'Credential provider; no inherited NEXT authorization.'),
        ('identity', 'Digest', 'missing', url('general', 'digest-access-authentication'), 'Opt-in challenge handling not supplied.'),
        ('identity', 'sessionid and CSRF', 'partial', url('general', 'cookie-based-authentication'), 'Caller-owned client/cookie use possible; no complete login or CSRF lifecycle.'),
        ('adjacent protocol', 'websocket /2.0/websocket', 'missing', url('async', 'information'), 'Events require asynchronous authentication. Not a REST operation.'),
        ('adjacent protocol', 'VM serial context', 'out-of-scope', url('server_context', 'server-context-protocol'), 'Guest serial I/O, not the global context HTTP service.'),
        ('documentation', 'OmniFabric', 'out-of-scope', url('omni_fabric', 'omnifabric'), 'Overview and migration guide, no discrete public operation declared.'),
        ('response', 'global error fields', 'partial', url('general', 'response-status-codes'), 'Unbounded error read, provider details and URL in error string; guard/limit before release.'),
        ('list resources', 'limit offset filtering', 'partial', url('general', 'filtering'), 'Options differ by resource; traversal and cursor exhaustion are not automatic.'),
    ], args.check)
    emit('operations', 'operation verb path action disposition go_names go_signatures go_sources documentation review_date declarations parameters request_headers response_formats documented_status observed_errors reviewed_offline_tests live gap_or_next_step', operations, args.check)
    emit('representations', 'operation format disposition handling live', reps, args.check)
    emit('variants', 'operation selector disposition notes live', options, args.check)
    emit('fields', 'operation direction path sample_types evidence reviewed_assertion live', fields, args.check)
    emit('schemas', 'guide section path declared_type readonly required nullable evidence',
         (k + v for k, v in sorted(schemas.items())), args.check)
    emit('fragments', 'guide section path sample_types evidence',
         (k + ('|'.join(sorted(v[0])), '; '.join(sorted(v[1]))) for k, v in sorted(fragments.items())), args.check)
    emit('guide_rows', 'guide section table heading field_group declared_type documentation', guide_rows(pages), args.check)
    emit('exceptions', 'guide pre_index reason', exclusions, args.check)
    used = {n for names in bindings.values() for n in names}
    emit('unmapped_sdk', 'method source signature disposition',
         ((n, *symbols[n], 'local accessor only; not an HTTP operation' if n in LOCAL_ACCESSORS else 'legacy or undeclared here; preserve pending clarification') for n in sorted(set(symbols) - used)), args.check)
    print('operations', len(operations), dict(Counter(r[4] for r in operations)), 'modern routers',
          sum(r[2].startswith(VR) for r in operations), 'representations', len(reps), 'request variants', len(options))
    print('directional paths', len(fields), dict(Counter(r[1] for r in fields)), 'reviewed assertion links',
          sum(bool(r[5]) for r in fields), 'reviewed tests by operation', len(linked), 'schema paths', len(schemas),
          'fragment paths', len(fragments), 'excluded examples', len(exclusions))


if __name__ == '__main__':
    main()
