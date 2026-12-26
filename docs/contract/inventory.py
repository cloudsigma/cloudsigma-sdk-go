"""Reviewed public HTTP bindings. Fail on any new, undisposed declaration."""
import json
import os
import re
import subprocess
from collections import defaultdict
from pathlib import Path
from urllib.parse import parse_qs

from sources import BASE
from traffic import TRAFFIC_BINDINGS, TRAFFIC_DESCRIPTORS, validate_cohort, validate_witnesses

REVIEW = '2026-12-25'
ROOT = Path(__file__).resolve().parents[2]
# Keys are wire operations, NOT Go method names. A dash is an explicit gap.
# 'Raw' in an endpoint-specific service is still a named operation.
BINDINGS = '''
GET /acls/ ACLs.List,ListRaw
GET /acls/{uuid}/ ACLs.Get,GetRaw
POST /acls/ ACLs.Create,CreateDefinition
PUT /acls/{uuid}/ ACLs.Update,UpdateDefinition
DELETE /acls/{uuid}/ ACLs.Delete
POST /accounts/action/ create Client.CreateAccountRaw
POST /accounts/action/ login -
POST /accounts/action/ logout Client.Logout
POST /accounts/action/ check_login Client.CheckLogin
POST /accounts/action/ check_login_with_return_uuid -
POST /accounts/action/ authenticate_asynchronous -
GET /logs/ AuditLogs.ListRaw
GET /logs/schema/ AuditLogs.SchemaRaw
GET /servers/availability_groups/ Servers.ListAvailabilityGroups
GET /servers/availability_groups/{uuid}/ Servers.GetAvailabilityGroup
GET /drives/availability_groups/ Drives.ListAvailabilityGroups
GET /drives/availability_groups/{uuid}/ Drives.GetAvailabilityGroup
GET /backupschedulers/ BackupSchedulers.List
GET /backupschedulers/detail/ BackupSchedulers.ListDetail
GET /backupschedulers/{uuid}/ BackupSchedulers.Get
POST /backupschedulers/ -
PUT /backupschedulers/{uuid}/ BackupSchedulers.Update
DELETE /backupschedulers/{uuid}/ BackupSchedulers.Delete
DELETE /backupschedulers/ BackupSchedulers.DeleteMany
POST /drives/{uuid}/action/ set_scheduler Drives.SetScheduler
GET /balance/ Balance.Get
GET /pricing/ Pricing.Get,GetPage
GET /discount/ Discount.ListRaw
GET /ledger/ Ledger.Get,GetPage
GET /licenses/ Licenses.List,ListRaw
GET /burstusage/ BurstUsage.ListRaw
GET /dailyburstusage/ DailyBurstUsage.ListRaw
GET /capabilities/ Capabilities.Get,GetRaw
GET /currentusage/ CurrentUsage.GetRaw
GET /drives/ Drives.ListSummary
GET /drives/detail/ Drives.List
GET /drives/{uuid}/ Drives.Get,GetRaw
POST /drives/ Drives.Create
PUT /drives/{uuid}/ Drives.Update
POST /drives/{uuid}/action/ resize Drives.Resize,ResizeDefinition
DELETE /drives/{uuid}/ Drives.Delete
DELETE /drives/ Drives.DeleteMany
POST /drives/{uuid}/action/ clone Drives.Clone,CloneWithOptions
GET /driveusers/ DriveUsers.ListRaw
GET /driveusers/{uuid}/ DriveUsers.GetRaw
POST /driveusers/ DriveUsers.Create
PUT /driveusers/{uuid}/ DriveUsers.UpdateAmount
DELETE /driveusers/{uuid}/ DriveUsers.Delete
GET /jobs/ Jobs.ListRaw
GET /jobs/{uuid}/ Jobs.Get
POST /keypairs/ Keypairs.Create,Generate
GET /keypairs/ Keypairs.List,ListRaw
GET /keypairs/{uuid}/ Keypairs.Get,GetRaw
PUT /keypairs/{uuid}/ Keypairs.Update
DELETE /keypairs/{uuid}/ Keypairs.Delete
GET /pubkeys/{uuid}/ Pubkeys.Get,GetRaw
GET /libdrives/ LibraryDrives.List
GET /libdrives/{uuid}/ LibraryDrives.Get,GetRaw
POST /libdrives/{uuid}/action/ clone LibraryDrives.Clone
GET /locations/ Locations.List,ListRaw
GET /vlans/ VLANs.ListSummary,ListSummaryRaw
GET /vlans/detail/ VLANs.List,ListDetail,ListDetailRaw
GET /vlans/{uuid}/ VLANs.Get,GetRaw
PUT /vlans/{uuid}/ VLANs.Update,UpdateMetadata
GET /ips/ IPs.ListSummary,ListSummaryRaw
GET /ips/detail/ IPs.List,ListDetail,ListDetailRaw
GET /ips/{address}/ IPs.Get,GetRaw,GetWithSubscription
PUT /ips/{address}/ IPs.Update
GET /notification_contacts/ NotificationContacts.ListRaw
POST /notification_contacts/ NotificationContacts.CreateRaw
PUT /notification_contacts/{uuid}/ NotificationContacts.UpdateRaw
DELETE /notification_contacts/{uuid}/ NotificationContacts.Delete
GET /notification_preferences/ NotificationPreferences.ListRaw
PUT /notification_preferences/ -
GET /profile/ Profile.Get
PUT /profile/ Profile.Update,UpdateMailingList
GET /remotesnapshots/ -
GET /remotesnapshots/detail/ RemoteSnapshots.List
GET /remotesnapshots/{uuid}/ RemoteSnapshots.Get
POST /remotesnapshots/ RemoteSnapshots.Create,CreateDefinitions
PUT /remotesnapshots/{uuid}/ RemoteSnapshots.Update
DELETE /remotesnapshots/{uuid}/ RemoteSnapshots.Delete
DELETE /remotesnapshots/ RemoteSnapshots.DeleteMany
POST /remotesnapshots/{uuid}/action/ clone -
GET /global_context/ GlobalContext.GetRaw
POST /global_context/ GlobalContext.Update
GET /servers/ Servers.ListSummary
GET /servers/detail/ Servers.List,ListDetail
POST /servers/ Servers.Create,CreateDefinition
PUT /servers/{uuid}/ Servers.Update,UpdateDefinition,UpdateDriveOptions,UpdateKVMOptions
DELETE /servers/{uuid}/ Servers.Delete,DeleteRecursive
GET /servers/{uuid}/ Servers.Get
POST /servers/{uuid}/action/ start Servers.Start,StartWithAvoid
POST /servers/{uuid}/action/ stop Servers.Stop
POST /servers/{uuid}/action/ shutdown Servers.Shutdown
POST /servers/{uuid}/action/ open_console Servers.OpenConsole
POST /servers/{uuid}/action/ close_console Servers.CloseConsole
POST /servers/{uuid}/action/ clone Servers.Clone,CloneWithAvoid
POST /servers/{uuid}/action/ open_vnc Servers.OpenVNC
POST /servers/{uuid}/action/ close_vnc Servers.CloseVNC
GET /vmware_servers/ VMwareServers.List,ListPage
GET /snapshots/ Snapshots.ListSummaryRaw,ListSummaryPageRaw
GET /snapshots/detail/ Snapshots.List,ListDetailRaw
GET /snapshots/{uuid}/ Snapshots.Get,GetRaw
POST /snapshots/ Snapshots.Create
PUT /snapshots/{uuid}/ Snapshots.Update
DELETE /snapshots/{uuid}/ Snapshots.Delete
DELETE /snapshots/ Snapshots.DeleteMany
POST /snapshots/{uuid}/action/ clone Snapshots.CloneRaw
GET /subscriptions/ Subscriptions.List,ListWithOptions,ListRaw,ListRawPage
POST /subscriptions/ Subscriptions.Create
POST /subscriptions/{id}/action/ extend -
POST /subscriptions/{id}/action/ auto_renew -
GET /groupedsubscriptions/ GroupedSubscriptions.ListRaw
POST /subscriptioncalculator/ Subscriptions.Calculate
POST /subscriptioncalculator/{id}/action/ extend Subscriptions.CalculateExtension
GET /tags/ Tags.List,ListRaw
GET /tags/{uuid}/ Tags.Get
POST /tags/ Tags.Create
PUT /tags/{uuid}/ Tags.Update
DELETE /tags/{uuid}/ Tags.Delete
GET /tags/{uuid}/{resource_type}/ Tags.ListResourcesRaw,ListResourcesPageRaw
POST /drives/upload/ -
GET /drives/{uuid}/download/ Drives.Download
GET /usage/ -
GET /bservers/ BServers.ListRaw
GET /bservers/detail/ BServers.ListDetailRaw
POST /bservers/ BServers.CreateMinimalRaw
PUT /bservers/{uuid}/ -
DELETE /bservers/{uuid}/ BServers.Delete
GET /bservers/{uuid}/ BServers.GetRaw
POST /bservers/{uuid}/action/ start BServers.Start
POST /bservers/{uuid}/action/ stop BServers.Stop
OPTIONS /{resource}/ Client.NewRequest,Do
'''
# Additional public contracts that Sphinx's http domain does not declare.
SUPPLEMENTS = '''
jobs list-all-jobs GET /jobs/
jobs drive-cloning GET /jobs/{uuid}/
keypairs pubkeys-resource GET /pubkeys/{uuid}/
subscriptions calculator POST /subscriptioncalculator/{id}/action/ extend
async authentication POST /accounts/action/ authenticate_asynchronous
general request-methods OPTIONS /{resource}/
'''
# All router URLs are relative to /virtual_routers/. The scoped action list
# includes prose-only removals/edits. The catalogue operation is a body selector.
ROUTERS = '''
- listing GET /
- detailed-listing GET /detail/
- list-single-virtual-router GET /{uuid}/
- creating POST /
- editing PUT /{uuid}/
- deleting DELETE /{uuid}/
- start-and-stop POST /{uuid}/action/ start stop
- schema GET /schema/
packages discover-packages-and-available-slots GET /packages/
packages read-effective-capabilities-and-resource-profile GET /{uuid}/service-capabilities/
packages read-effective-capabilities-and-resource-profile GET /{uuid}/resource-profile/
packages bind-an-eligible-subscription-to-an-existing-router POST /{uuid}/action/ bind_subscription
address_forwarding creating POST /{uuid}/action/ add_nat_address_forward
address_forwarding editing-and-deleting POST /{uuid}/action/ remove_nat_address_forward
application_control reading-and-configuring GET /{uuid}/application-catalogue/
backups list-and-create-backups GET /{uuid}/backups/
backups list-and-create-backups POST /{uuid}/action/ create_backup
backups restore-and-delete-backups POST /{uuid}/action/ restore_backup delete_backup
domain_filtering verify-the-result GET /{uuid}/domain-filtering/report/
ha read-ha-status GET /{uuid}/ha/
ha recheck-an-interrupted-operation POST /{uuid}/ha/ reconcile
openvpn add-or-update-a-user POST /{uuid}/action/ add_openvpn_user remove_openvpn_user
openvpn download-a-client-profile GET /{uuid}/openvpn/profile/
policy_objects list-and-create GET /{uuid}/policy-objects/
policy_objects supported-operations POST /{uuid}/action/ edit_policy_objects
routes read-running-routing-state GET /{uuid}/routing/status/
traffic_reporting retention-settings GET /{uuid}/traffic-reporting/
traffic_reporting retention-settings PUT /{uuid}/traffic-reporting/
traffic_reporting read-events-and-export GET /{uuid}/traffic-reporting/events/
traffic_reporting read-a-summary GET /{uuid}/traffic-reporting/summary/
vpn_tunnels read-capabilities GET /{uuid}/ipsec/capabilities/
vpn_tunnels creating-a-policy-based-tunnel POST /{uuid}/action/ add_ipsec_tunnel
vpn_tunnels editing-and-deleting POST /{uuid}/action/ edit_ipsec_tunnel remove_ipsec_tunnel
vpn_tunnels runtime-status GET /{uuid}/ipsec/status/
'''


def table(text):
    return [line.split() for line in text.strip().splitlines()]


def canonical(verb, literal):
    path, _, query = literal.partition('?')
    path = re.sub('^https://direct[.]{loc}[.]cloudsigma[.]com', '', path)
    path = '/' + re.sub('^/(?:api/)?2[.]0/', '', path).lstrip('/')
    path = re.sub(r'\(uuid:\w+\)|\{\w*uuid\}', '{uuid}', path)
    path = path.replace('/tag/{uuid}/', '/tags/{uuid}/').replace('/ips/{uuid}/', '/ips/{address}/')
    action = parse_qs(query).get('do', [''])[0]
    return (verb, path, action)


def signature(dt):
    sig = ''.join(dt.text_content().split()).rstrip('¶')
    verb, url = re.fullmatch('(POST|GET|PUT|DELETE|OPTIONS|PATCH|HEAD)(.*)', sig).groups()
    return canonical(verb, url), sig


# Reviewed endpoint-specific additions. Keys remain explicit wire operations.
# Exact descriptors prevent a same-named, moved, or signature-changed method
# from silently inheriting reviewed credit on another source tree.
REVIEWED_ADDITIONS = {
    ('POST', '/backupschedulers/', ''): ['BackupSchedulers.Create'],
    ('GET', '/remotesnapshots/', ''): ['RemoteSnapshots.ListSummaryPage'],
    ('POST', '/remotesnapshots/{uuid}/action/', 'clone'): ['RemoteSnapshots.CloneWithOptions'],
    ('GET', '/usage/', ''): ['Usage.ListRaw'],
    ('GET', '/jobs/{uuid}/', ''): ['Jobs.Wait'],
    ('PUT', '/notification_preferences/', ''): ['NotificationPreferences.UpdateRaw'],
    ('GET', '/snapshots/', ''): ['Snapshots.ListSummaryPage'],
    ('GET', '/snapshots/detail/', ''): ['Snapshots.ListDetailPage'],
    ('POST', '/snapshots/{uuid}/action/', 'clone'): ['Snapshots.CloneWithOptions'],
    ('GET', '/remotesnapshots/detail/', ''): ['RemoteSnapshots.ListDetailPage'],
    ('GET', '/virtual_routers/', ''): ['ModernVirtualRouter.ListRaw'],
    ('GET', '/virtual_routers/detail/', ''): ['ModernVirtualRouter.ListDetailRaw'],
    ('GET', '/virtual_routers/{uuid}/', ''): ['ModernVirtualRouter.GetRaw'],
    ('GET', '/virtual_routers/schema/', ''): ['ModernVirtualRouter.SchemaRaw'],
    ('GET', '/virtual_routers/packages/', ''): ['ModernVirtualRouter.PackagesRaw'],
    ('GET', '/virtual_routers/{uuid}/service-capabilities/', ''): ['ModernVirtualRouter.ServiceCapabilitiesRaw'],
    ('GET', '/virtual_routers/{uuid}/resource-profile/', ''): ['ModernVirtualRouter.ResourceProfileRaw'],
    ('GET', '/virtual_routers/{uuid}/application-catalogue/', ''): ['ModernVirtualRouter.ApplicationCatalogueRaw'],
    ('GET', '/virtual_routers/{uuid}/backups/', ''): ['ModernVirtualRouter.BackupsRaw'],
    ('GET', '/virtual_routers/{uuid}/domain-filtering/report/', ''): ['ModernVirtualRouter.DomainFilteringReportRaw'],
    ('GET', '/virtual_routers/{uuid}/ha/', ''): ['ModernVirtualRouter.HARaw'],
    ('GET', '/virtual_routers/{uuid}/ipsec/capabilities/', ''): ['ModernVirtualRouter.IPSecCapabilitiesRaw'],
    ('GET', '/virtual_routers/{uuid}/ipsec/status/', ''): ['ModernVirtualRouter.IPSecStatusRaw'],
    ('GET', '/virtual_routers/{uuid}/policy-objects/', ''): ['ModernVirtualRouter.PolicyObjectsRaw'],
    ('GET', '/virtual_routers/{uuid}/routing/status/', ''): ['ModernVirtualRouter.RoutingStatusRaw'],
}

# Explicit non-operation dispositions for the reviewed baseline. Newly exported
# methods must be reviewed here or bound above; they are never silently called
# legacy. Client accessors are handled separately when present.
LEGACY_UNMATCHED = frozenset({
    'CloudStatus.Get', 'FirewallPolicies.Create', 'FirewallPolicies.Delete',
    'FirewallPolicies.Get', 'FirewallPolicies.List', 'FirewallPolicies.Update',
    'Pubkeys.List', 'Tunnels.Delete', 'VirtualRouterIPAliases.GetRaw',
    'VirtualRouterPolicies.GetRaw', 'VirtualRouterRoutes.GetRaw',
    'VirtualRouters.GetRaw', 'VirtualRouters.ListDetailRaw',
    'VirtualRouters.ListSummaryRaw',
})
LOCAL_ACCESSORS = frozenset({'Client.Usage', 'Client.ModernVirtualRouters'})


REVIEWED_DESCRIPTORS = {
    'Client.Usage': ('cloudsigma/usage.go:77', '() *UsageService'),
    'Client.ModernVirtualRouters': ('cloudsigma/modern_virtual_routers.go:35', '() *ModernVirtualRouterService'),
    'BackupSchedulers.Create': ('cloudsigma/backup_scheduler_create.go:124', '(ctx context.Context, input *BackupSchedulerCreateRequest) (BackupScheduler, *Response, error)'),
    'RemoteSnapshots.ListSummaryPage': ('cloudsigma/snapshot_reads_page_raw.go:216', '(ctx context.Context, opts *SnapshotSummaryPageOptions) (*SnapshotCollectionRaw, *Response, error)'),
    'RemoteSnapshots.CloneWithOptions': ('cloudsigma/snapshot_clone_options.go:38', '(ctx context.Context, id string, options *SnapshotCloneOptions) (map[string]json.RawMessage, *Response, error)'),
    'Usage.ListRaw': ('cloudsigma/usage.go:83', '(ctx context.Context, opts UsageListOptions) (*UsagePage, *Response, error)'),
    'Jobs.Wait': ('cloudsigma/jobs_wait.go:72', '(ctx context.Context, id string, opts JobsWaitOptions) (map[string]json.RawMessage, *Response, error)'),
    'NotificationPreferences.UpdateRaw': ('cloudsigma/notification_preferences_update.go:136', '(ctx context.Context, input NotificationPreferencesUpdateRequest) (*NotificationPreferences, *Response, error)'),
    'Snapshots.ListSummaryPage': ('cloudsigma/snapshot_reads_page_raw.go:188', '(ctx context.Context, opts *SnapshotSummaryPageOptions) (*SnapshotCollectionRaw, *Response, error)'),
    'Snapshots.ListDetailPage': ('cloudsigma/snapshot_reads_page_raw.go:202', '(ctx context.Context, opts *SnapshotDetailPageOptions) (*SnapshotCollectionRaw, *Response, error)'),
    'Snapshots.CloneWithOptions': ('cloudsigma/snapshot_clone_options.go:31', '(ctx context.Context, id string, options *SnapshotCloneOptions) (map[string]json.RawMessage, *Response, error)'),
    'RemoteSnapshots.ListDetailPage': ('cloudsigma/snapshot_reads_page_raw.go:230', '(ctx context.Context, opts *SnapshotDetailPageOptions) (*SnapshotCollectionRaw, *Response, error)'),
    'ModernVirtualRouter.ListRaw': ('cloudsigma/modern_virtual_routers.go:45', '(ctx context.Context, opts *ModernVirtualRouterPageOptions) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.ListDetailRaw': ('cloudsigma/modern_virtual_routers.go:50', '(ctx context.Context, opts *ModernVirtualRouterPageOptions) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.GetRaw': ('cloudsigma/modern_virtual_routers.go:100', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.SchemaRaw': ('cloudsigma/modern_virtual_routers.go:129', '(ctx context.Context) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.PackagesRaw': ('cloudsigma/modern_virtual_routers.go:134', '(ctx context.Context) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.ServiceCapabilitiesRaw': ('cloudsigma/modern_virtual_routers.go:139', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.ResourceProfileRaw': ('cloudsigma/modern_virtual_routers.go:144', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.ApplicationCatalogueRaw': ('cloudsigma/modern_virtual_router_status.go:10', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.BackupsRaw': ('cloudsigma/modern_virtual_router_status.go:15', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.DomainFilteringReportRaw': ('cloudsigma/modern_virtual_router_status.go:20', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.HARaw': ('cloudsigma/modern_virtual_router_status.go:25', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.IPSecCapabilitiesRaw': ('cloudsigma/modern_virtual_router_status.go:30', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.IPSecStatusRaw': ('cloudsigma/modern_virtual_router_status.go:35', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.PolicyObjectsRaw': ('cloudsigma/modern_virtual_router_status.go:40', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
    'ModernVirtualRouter.RoutingStatusRaw': ('cloudsigma/modern_virtual_router_status.go:45', '(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error)'),
}


def apply_reviewed_bindings(bindings, available):
    """Keep the baseline mandatory. Only opt in exact, reviewed additions."""
    required = {name for names in bindings.values() for name in names}
    absent = (required | LEGACY_UNMATCHED) - available.keys()
    if absent:
        raise ValueError(('missing baseline methods', sorted(absent)))
    additions = [name for names in REVIEWED_ADDITIONS.values() for name in names]
    reviewed = set(additions)
    validate_cohort()
    traffic_names = set(TRAFFIC_DESCRIPTORS)
    traffic_active = available.keys() & traffic_names
    if (TRAFFIC_BINDINGS.keys() & REVIEWED_ADDITIONS.keys()
            or traffic_names & (reviewed | required | LOCAL_ACCESSORS | LEGACY_UNMATCHED)):
        raise ValueError('inconsistent traffic cohort classification')
    if traffic_active and not TRAFFIC_BINDINGS.keys() <= bindings.keys():
        raise ValueError('active traffic cohort targets undocumented operation')
    if traffic_active:
        validate_witnesses(ROOT, available)
    if (len(reviewed) != len(additions) or reviewed & (required | LEGACY_UNMATCHED | LOCAL_ACCESSORS)
            or required & (LEGACY_UNMATCHED | LOCAL_ACCESSORS) or LEGACY_UNMATCHED & LOCAL_ACCESSORS
            or reviewed | LOCAL_ACCESSORS != REVIEWED_DESCRIPTORS.keys()):
        raise ValueError('inconsistent reviewed method classifications')
    if not REVIEWED_ADDITIONS.keys() <= bindings.keys():
        raise ValueError('reviewed addition targets an undocumented operation')
    unknown = available.keys() - required - LEGACY_UNMATCHED - REVIEWED_DESCRIPTORS.keys() - traffic_names
    if unknown:
        raise ValueError(('unreviewed exported methods', sorted(unknown)))
    for name in available.keys() & REVIEWED_DESCRIPTORS.keys():
        if available[name] != REVIEWED_DESCRIPTORS[name]:
            raise ValueError(('reviewed method descriptor changed', name))
    # Return new lists; repeated calls with different inputs cannot leak credit.
    return {key: names + [name for name in REVIEWED_ADDITIONS.get(key, ()) if name in available]
            + [name for name in TRAFFIC_BINDINGS.get(key, ()) if name in traffic_active]
            for key, names in bindings.items()}


def discover(pages, available=None):
    references = defaultdict(list)
    bindings = {}
    for verb, path, *rest in table(BINDINGS):
        method_list = rest[-1]
        key = verb, path, rest[0] if len(rest) == 2 else ''
        names = []
        if method_list != '-':
            prefix, names_list = method_list.split('.')
            names = [prefix + '.' + n for n in names_list.split(',')]
        if key in bindings:
            raise ValueError('duplicate binding ' + str(key))
        bindings[key] = names
    for page, tree in pages.items():
        for dt in tree.xpath('//dl[starts-with(@class,"http ")]/dt'):
            key, literal = signature(dt)
            section = dt.xpath('ancestor::section[1]/@id')[0]
            references[key].append((page, section, literal))
    for page, section, verb, path, *action in table(SUPPLEMENTS):
        references[(verb, path, ''.join(action))].append((page, section, 'prose/example'))
    router_actions = set()
    for guide, section, verb, path, *actions in table(ROUTERS):
        page = 'virtualrouters' + ('_' + guide if guide != '-' else '')
        for action in actions or ['']:
            key = verb, '/virtual_routers' + path, action
            if key in bindings:
                raise ValueError('duplicate router key ' + str(key))
            if action and action != 'reconcile':
                router_actions.add(action)
            bindings[key] = []
            references[key].append((page, section, 'guide/table'))
    symbols = methods(ROOT) if available is None else available
    if not set(TRAFFIC_BINDINGS) <= set(bindings):
        raise ValueError('documented traffic cohort is incomplete')
    bindings = apply_reviewed_bindings(bindings, symbols)
    observed = set()
    for name, tree in pages.items():
        if name.startswith('virtualrouters'):
            observed.update(re.findall(r'\bdo=([a-z_]+)', tree.getroot().text_content()))
    if observed != router_actions:
        raise ValueError(('router actions changed', observed ^ router_actions))
    if set(references) != set(bindings):
        raise ValueError(('review these operations', set(references) ^ set(bindings)))
    for refs in references.values():
        for page, anchor, _ in refs:
            if not pages[page].xpath('//*[@id=$key]', key=anchor):
                raise ValueError(('missing reference', page, anchor))
    return bindings, references


def methods(root):
    root = Path(root).resolve()
    helper = Path(__file__).parent / 'internal' / 'inventory' / 'main.go'
    completed = subprocess.run(
        ['go', 'run', str(helper), str(root)], cwd=helper.parents[4],
        env={**os.environ, 'GOWORK': 'off', 'GOPROXY': 'off', 'GOTOOLCHAIN': 'local', 'GOENV': 'off', 'GOFLAGS': ''},
        check=True, capture_output=True, text=True,
    )
    return {name: (item['source'], item['signature'])
            for name, item in json.loads(completed.stdout).items()}


def describe_key(key):
    verb, path, action = key
    return verb + ' ' + path + ((' body.action=' if action == 'reconcile' else '?do=') + action if action else '')


def url(page, anchor):
    return BASE + page + '.html#' + anchor
