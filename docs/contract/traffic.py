"""Source-bound evidence for the three optional modern traffic reads."""
from hashlib import sha256
from pathlib import Path
from typing import NamedTuple


_PREFIX = '/virtual_routers/{uuid}/traffic-reporting/'
_SETTINGS = 'ModernVirtualRouter.TrafficSettingsRaw'
_SUMMARY = 'ModernVirtualRouter.TrafficSummaryRaw'
_EVENTS = 'ModernVirtualRouter.TrafficEventsRaw'


class _Read(NamedTuple):
    suffix: str
    method: str
    location: str
    signature: str
    formats: tuple

    @property
    def key(self):
        return 'GET', _PREFIX + self.suffix, ''


# Exact source positions and signatures are emitted by the Go AST inventory.
_READS = (
    _Read('', _SETTINGS, 'cloudsigma/modern_virtual_router_traffic.go:42',
          '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)',
          ('json',)),
    _Read('summary/', _SUMMARY, 'cloudsigma/modern_virtual_router_traffic.go:51',
          '(ctx context.Context, id string, opts *ModernVirtualRouterTrafficSummaryOptions) (map[string]json.RawMessage, *Response, error)',
          ('json',)),
    _Read('events/', _EVENTS, 'cloudsigma/modern_virtual_router_traffic_events.go:41',
          '(ctx context.Context, id string, opts ModernVirtualRouterTrafficEventsOptions) (*ModernVirtualRouterTrafficPage, *Response, error)',
          ('json', 'ndjson', 'csv')),
)
TRAFFIC_BINDINGS = {read.key: (read.method,) for read in _READS}
TRAFFIC_DESCRIPTORS = {read.method: (read.location, read.signature) for read in _READS}


class _Witness(NamedTuple):
    source: str
    declaration: int
    declaration_hash: str
    call: int
    call_hash: str
    assertion: int
    assertion_hash: str
    file_hash: str
    test: str


# The test-file digest pins fixtures, table rows and helper code as well as
# the three line anchors. Digests are over the stripped UTF-8 source lines.
_REVIEW = (
    (_SETTINGS, 'json', _Witness(
        'cloudsigma/modern_virtual_router_traffic_test.go',
        51, 'ac2508b8d8c2c5110b16185c6227ace5b10398f693117da8056c1cbc38301da0',
        57, '8a56e54d92a223b7854e91e5f20284a7a55ad6da9708c95434685d4387b885d5',
        68, '6d6a1c58c2048e29f6d3da2fb7c53de6700dcc40eb24688eb8445d22f75122ef',
        'bceca39a1551a3e5a68fedae2b201a8d2d69840d94e66125db53ec3c8c2de1a2',
        'TestModernTrafficSettingsSummaryRaw/settings')),
    (_SUMMARY, 'json', _Witness(
        'cloudsigma/modern_virtual_router_traffic_test.go',
        51, 'ac2508b8d8c2c5110b16185c6227ace5b10398f693117da8056c1cbc38301da0',
        61, '98aebbb08f03d18165d0c47f4c76e3dbd057481a39f4514d279315cd2a1e17d8',
        68, '6d6a1c58c2048e29f6d3da2fb7c53de6700dcc40eb24688eb8445d22f75122ef',
        'bceca39a1551a3e5a68fedae2b201a8d2d69840d94e66125db53ec3c8c2de1a2',
        'TestModernTrafficSettingsSummaryRaw/summary')),
    (_EVENTS, 'json', _Witness(
        'cloudsigma/modern_virtual_router_traffic_events_boundary_test.go',
        10, 'faaeada1181351531a800653feccd000cf4e266f908066c09720202f380be1c1',
        13, 'f87508ce893e8eb1be472fb2c5e53bf8ceafd3604a4ecc5d6ea383907fb0cf81',
        14, 'e25333ed83c017ccba5782faf94052e1cf6118d33de5ee22aed8f68684162e08',
        'd0c741b5deef3c51538fe9cb6ec10a6b9a3e4d88e5c06af8f2e8704b186a4b92',
        'TestModernTrafficEventsJSONCursorNumberAndExactBytes')),
    (_EVENTS, 'ndjson', _Witness(
        'cloudsigma/modern_virtual_router_traffic_events_test.go',
        36, '4c6220287b70f4238599637a5181b3968f52d1a763f2bafaa392cf862dd95f7a',
        40, '59843247db2f514dd45a2a841c2098680ccad981052001da20b4efbb087a5112',
        41, '4be47efda67e8cf0964f9c5d641714ecf210b3d630ce739bcc53fd856a2b5ce1',
        'c21c6e3664464df3ff5e3eb978bb7cef20f1426f403dde4a839bfc97430863c2',
        'TestModernTrafficEventsOnePagePreservesBytes')),
    (_EVENTS, 'csv', _Witness(
        'cloudsigma/modern_virtual_router_traffic_events_boundary_test.go',
        18, 'a513079e902155bde72d7a32c72af03f259f661d25c42b6a8117e523d816ccfb',
        21, '8b2ff030b7e95c45bbd47ce3905331652314ee9d4692e52d948e13dd67ac0379',
        22, '45b57ca978a1afb6cabf23d39657d3fe143d9843c648e119e0362747b56984be',
        'd0c741b5deef3c51538fe9cb6ec10a6b9a3e4d88e5c06af8f2e8704b186a4b92',
        'TestModernTrafficEventsCSVExactAndConflictingGap')),
)


def _index():
    return {('GET ' + read.key[1], method, fmt): witness
            for method, fmt, witness in _REVIEW for read in _READS if method == read.method}


WITNESSES = _index()


def validate_cohort():
    """Guard the exact associations, not just the sets of method names."""
    if (len(TRAFFIC_BINDINGS) != len(_READS) or len(TRAFFIC_DESCRIPTORS) != len(_READS)
            or any(TRAFFIC_BINDINGS.get(r.key) != (r.method,)
                   or TRAFFIC_DESCRIPTORS.get(r.method) != (r.location, r.signature) for r in _READS)):
        raise ValueError('traffic witness route association mismatch')
    expected = _index()
    keys = {('GET ' + r.key[1], r.method, fmt) for r in _READS for fmt in r.formats}
    if set(WITNESSES) != keys or set(expected) != keys or len(keys) != len(_REVIEW):
        raise ValueError('traffic witness associations are incomplete or duplicated')
    for key, reviewed in expected.items():
        actual = WITNESSES[key]
        if actual[-1] != reviewed.test:
            raise ValueError('traffic witness test association mismatch')
        if actual != reviewed or any(type(actual[i]) is not int for i in (1, 3, 5)):
            raise ValueError(('traffic witness line changed', key))


def active_witnesses(names):
    return {w.test for (_, method, _), w in WITNESSES.items() if method in names}


def validate_witnesses(root, methods):
    """Check the exact reviewed method, file, owner, format and assertion."""
    validate_cohort()
    active = methods.keys() & TRAFFIC_DESCRIPTORS.keys()
    if any(methods[name] != TRAFFIC_DESCRIPTORS[name] for name in active):
        raise ValueError('traffic method descriptor changed')
    sources = {}
    for (_, method, fmt), w in WITNESSES.items():
        if method not in active:
            continue
        if w.source not in sources:
            try:
                data = (Path(root) / w.source).read_bytes()
            except OSError as exc:
                raise ValueError(('traffic witness source missing', w.source)) from exc
            sources[w.source] = (sha256(data).hexdigest(), data.decode('utf-8').splitlines())
        digest, lines = sources[w.source]
        if digest != w.file_hash:
            raise ValueError(('traffic witness source digest changed', method, fmt))
        for n, expected in ((w.declaration, w.declaration_hash), (w.call, w.call_hash),
                            (w.assertion, w.assertion_hash)):
            if not 1 <= n <= len(lines) or sha256(lines[n - 1].strip().encode()).hexdigest() != expected:
                raise ValueError(('traffic witness line changed', method, fmt, n))
        test, _, case = w.test.partition('/')
        if (not w.declaration < w.call < w.assertion
                or not lines[w.declaration - 1].startswith('func ' + test + '(t *testing.T) {')
                or any(line.startswith('func ') for line in lines[w.declaration:w.assertion])):
            raise ValueError(('traffic witness owner changed', method, fmt))
        call = lines[w.call - 1]
        if '.' + method.rsplit('.', 1)[1] + '(' not in call:
            raise ValueError(('traffic witness call mismatch', method, fmt))
        if case:
            # Settings and summary have distinct table rows, then share a check.
            row = next((s.strip() for s in reversed(lines[w.declaration:w.call - 1])
                        if s.strip().startswith('{"')), '')
            if not row.startswith('{"' + case + '",'):
                raise ValueError(('traffic witness subtest missing', method))
        elif 'Format: "' + fmt + '"' not in call:
            raise ValueError(('traffic witness format mismatch', method, fmt))
        check = 'string(m["count"])' if case else 'string(p.Data)'
        if check not in lines[w.assertion - 1]:
            raise ValueError(('traffic witness assertion mismatch', method, fmt))


_HANDLING = {
    (_SETTINGS, 'json'): 'One raw JSON object; preserve unknown fields. Provider semantics remain unverified.',
    (_SUMMARY, 'json'): 'One raw JSON object; selectors are documented, field semantics remain unverified.',
    (_EVENTS, 'json'): 'One page; JSON cursor and gap metadata; no automatic pagination.',
    (_EVENTS, 'ndjson'): 'One page; response headers carry cursor and gap metadata; raw bytes retained.',
    (_EVENTS, 'csv'): 'One page; response headers carry cursor and gap metadata; opaque bytes, not sanitization.',
}


def formats_for(key, names):
    for read in _READS:
        if key == read.key and read.method in names:
            return [(fmt, None, _HANDLING[read.method, fmt]) for fmt in read.formats]
    return []
