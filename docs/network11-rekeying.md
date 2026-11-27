# Network 11 re-keying: per-collection facts

Network 11 moves the controller database to PostgreSQL and replaces 24-hex
ObjectId `_id`s with UUIDs. This table records what an upgraded (not fresh)
controller does, per collection, so the SDK, terraform-provider-unifi and
ubitofu cite one source.

## Provenance

- **UDM**: a production UDM on Network 11.0.104 (`atag_11.0.104_37279`),
  upgraded in place from 10.x. Read-only GETs, measured 2026-11-26.
- **Fixture**: not yet measured. Needs a UniFi OS Server 6 image running
  Network 10.6.109, seeded, then upgraded in place to 11.0.104. There is no
  standalone Network 11 package, so the standalone `unifi-network` images
  stop at 10.6.109. Every UDM row must be re-measured there before it
  becomes a test.
- **Dev upgrade**: a development build of UniFi OS Server 6.0.21 RC, seeded
  on Network 10.6.109 with a small site created through the API, then
  upgraded in place to 11.0.104. Measured 2026-11-26 by the unifi-containers
  work. It had no firewall zones before the upgrade.
- **Dev fresh**: a fresh 6.0.21 RC / 11.0.104 seeded image, API key only,
  measured 2026-11-26.
- **Device upgrade**: the same in-place 10.6.109 to 11.0.104 upgrade with
  emulated devices adopted before it, measured by the unifi-emu work.

"?" means not measured.

## ID format and old-id lookup

Every object in every collection below has a UUID `_id` on the UDM. None
still has a 24-hex one.

| Collection | `legacy_id` | GET by old id | Natural key (unique) | Source |
|---|---|---|---|---|
| networkconf | yes (12/12) | 200, returns the new UUID `_id` | not `name` (a corporate and a remote-user-vpn share one); `legacy_id`, or `name`+`purpose` | UDM |
| wlanconf | yes (4/4) | 200, under the new UUID | ? | UDM, dev upgrade |
| sites (`api/self/sites`) | yes, plus `external_id`, `anonymous_id` | ? | `name` (unchanged by the upgrade) | UDM |
| portconf | no | 200, under the new UUID, with no `legacy_id` to show for it | ? | UDM, dev upgrade |
| portforward | no | ? | ? | UDM |
| user (clients) | no | ? | `mac` (`name` is not unique) | UDM |
| usergroup | no | 200, under the new UUID | ? | UDM, dev upgrade |
| firewallgroup | no | ? | ? | UDM |
| radiusprofile | no | ? | ? | UDM |
| dynamicdns | no | ? | ? | UDM |
| stat/device | present but null | no: `GET rest/device/<old id>` is 404 and `GET stat/device/<old id>` is 400 `UnknownDevice`; `GET stat/device/<mac>` and `POST stat/device {"macs":[...]}` resolve to the new UUID | `mac` | UDM, device upgrade |
| v2 firewall/zone | no | no per-id GET (405); the old id appears in no field of any zone | `name` (10/10 unique); built-in zones also carry `zone_key` (internal, external, gateway, vpn, hotspot, dmz), custom zones have it null | UDM |
| v2 firewall-policies | no | ? | not `name` (68 x "Block All Traffic"; custom names repeat across zones and even within the same zones) and not `index` alone; smallest working key on the UDM is (`name`, `source.zone_id`, `destination.zone_id`, `index`), which needs zones re-homed first | UDM |
| v2 apgroups | no | ? | ? | UDM |
| v2 static-dns | no | no per-id GET (405) | `key`+`record_type` (`key` alone is shared by A and AAAA) | UDM |
| v2 nat | no | ? | ? | UDM |
| v2 power-supervisors | no | ? | client MAC (no name) | UDM |
| wlangroup | ? | ? | ? | dev upgrade: `_id` became the literal `000000000000000000000001`, not a UUID |

The old-to-new mapping lives in a database table. On UniFi OS it is in the
console's PostgreSQL (port 5434, database `unifi-network`):
`config.id_mapping(id uuid, source varchar = old ObjectId, type varchar,
target uuid)`, unique on (source, type) and on (target, type). On the dev
upgrade it held 21 types, among them networkconf, wlanconf, portconf,
usergroup, apgroup, static_dns, site, setting, firewall_zone, admin, api_key,
radiusprofile and scheduletask. The API exposes it only through the GET-by-old-id
fallback on the collections marked above, but it means a mapping exists for
apgroups and static DNS even though their APIs never surface it.

Zones that did not exist before the upgrade are created by it: the
migration's first step converts the site to the zone-based firewall. Their
mapping rows map ObjectIds the old API never exposed, which is consistent
with the UDM finding that nothing maps old zone ids to new ones.

The migration writes `11.0.104` to `/data/unifi/data/db_migrator/version`
when it completes, and `migration.log` ends with "Embedded db-migrator
finished". On the dev upgrade it took 14.2s.

## Site identity and version detection

- The Integration API site id is not the site `_id`. On the UDM,
  `GET /proxy/network/integration/v1/sites` answers an
  id (internalReference `default`, name `Default`) that differs from the
  same site's `_id`. Both are UUIDs, so a format check
  cannot tell them apart. Map between them through `internalReference` =
  site `name`. Source: UDM.
- The UDM's Integration API site id is byte-for-byte the `external_id` that
  `api/self/sites` reports for the `default` site on the dev fresh
  controller. It is a version-3 (name-based) UUID, so it is derived from
  the site and is the same on every controller. That makes it likely the
  Integration API site id is the site's `external_id`, but it is an
  inference: `integration/v1/sites` on the dev fresh controller failed with
  HTTP 500 before it could be compared directly, because the test VM ran out
  of memory.
- `GET /proxy/network/status` with an API key carries no `server_version`
  (its meta has only `rc` and `uuid`). go-unifi then falls back to
  `stat/sysinfo` on the site named `default`. `New` discards that error, so
  if the fallback fails, `Version()` returns "" and nothing reports why.
  Source: UDM for the status shape; the error handling is from the go-unifi
  code (`unifi/unifi.go`, `setServerVersion`). Source: UDM and dev fresh,
  both the same shape.
- `GET /proxy/network/api/s/default/stat/sysinfo` with an API key answers
  200 with `version` "11.0.104" and `build` "atag_11.0.104_37279", so the
  fallback works on 11.x for a site named `default`.
  `GET /proxy/network/integration/v1/info` answers
  `{"applicationVersion":"11.0.104"}`, which needs no site name. Source:
  dev fresh.

## References inside other objects

The migration does not rewrite every reference. Most move to the new
UUIDs, but at least one keeps the old ObjectId:

| Reference | After the upgrade | Source |
|---|---|---|
| firewall-policies `source.zone_id`, `destination.zone_id` | new zone UUID | UDM |
| firewall-policies `source.network_ids`, `destination.network_ids` | new networkconf UUIDs | UDM |
| zone `network_ids` | new networkconf UUIDs | UDM |
| wlanconf `networkconf_id` | new UUID | dev upgrade |
| wlanconf `usergroup_id` | new UUID | dev upgrade |
| wlanconf `ap_group_ids` | new UUIDs | dev upgrade |
| portconf `native_networkconf_id` | new UUID | dev upgrade |
| user (client) `network_id` | **old ObjectId, not rewritten**; it still resolves, through networkconf `legacy_id` | dev upgrade |

A consumer cannot assume a reference field holds a UUID after the upgrade.
A client's `network_id` has to be matched against networkconf `legacy_id`
as well as `_id`.

Other client state measured across the dev upgrade: `use_fixedip` and
`fixed_ip` survive unchanged, and a client with no reservation gains
`use_fixedip: false`, a default the migration writes out. A disabled second
WAN stays disabled.

The unifi-containers upgrade fixture (6.0.21-rc-upgrade, seeded on 10.6.109
with one object of each re-keyed type, then upgraded) confirms this across
16 `id_mapping` types: networkconf, wlanconf, usergroup, portconf,
firewallgroup, portforward, user, apgroup, static_dns, traffic_route,
nat_rule, firewall_zone, firewall_policy, device, site and setting. Every
seeded object maps to its new id, and every reference is rewritten except
the client `network_id` above. Absent fields are written out on the way: a
WAN with no `enabled` key becomes `enabled: true`, a gateway's own
"Internet 1" included. Explicit values survive. Source: the fixture report
in the `-rc-migrated` images.

Dynamic DNS `options` changes shape. 10.6.109 stores it as the list it was
given. 11.0.104 stores and returns it as the string Java's `List.toString`
renders, `"[opt1=val1, opt2=val2]"`, and the upgrade rewrites existing lists
into that string: measured in 4 of 4 fixture builds (unifi-containers PR
#55). Fresh writes on 11.0.104 come back as the string too. go-unifi
decodes both shapes, and writes a list, which 11.0.104 accepts.

Adopted devices survive the upgrade without being adopted again: they keep
their authkey and the controller pushes them a new `mgmt_cfg`. Device
`port_overrides` that reference a networkconf UUID are rendered to VLAN
numbers in the `system_cfg` the device receives, so no UUID reaches the
device. PoE mode was not rendered for the emulated USW-Ultra, which may be
the emulator rather than the controller. Source: device upgrade.

On 11.0.104 `device.serial` is `varchar(12)` in the Postgres schema, so a
device reporting a longer serial cannot be stored. Emulated devices must use
serials of 12 characters or fewer.

Not yet checked: whether lists
such as zone `network_ids` keep their order across the upgrade (needs the
fixture, which has a before).

Public reports (terraform-provider-unifi issues #715, #716, #742, #743)
also say the upgrade cleared `network_ids` on some firewall policies and
disabled them. Not reproduced yet.

## New fields seen on the UDM, and whether go-unifi models them

go-unifi's types come from the 10.6.101 controller's own definitions, so
none of the 11.x-only fields are modelled yet. They arrive with an 11.x
schema capture.

`legacy_id` is the exception: the 11.0.104 API returns it on networkconf,
wlanconf and sites, but the controller's own field definitions do not
declare it, so a capture cannot add it. go-unifi does not model it. Re-homing
networkconf and wlanconf works through the GET by old id, and every other
collection through its natural key.

| Collection | Field | Modelled at 10.6.101 |
|---|---|---|
| networkconf | `legacy_id`, `routing_table_id`, `wireguard_id` | no |
| networkconf | `firewall_zone_id` | yes |
| wlanconf | `legacy_id`, `short_id` | no |
| wlanconf | `ap_group_ids` | yes |
| firewall-policies | `origin_id` (and, per public reports, `origin_type`, `report_flow`, `report_flow_supported`) | no |
| devices | `anon_id`, `hash_id`, `setup_id`, `device_id`, `connection_network_id` | no |
| sites | `legacy_id`, `external_id`, `anonymous_id` | no |

## Device credentials in stat/device

`GET /proxy/network/api/s/<site>/stat/device` returned three message-bus
credential fields on the device document: `rabbitmq_client_certificate`,
`rabbitmq_client_private_key` and `rabbitmq_root_certificate`. The second is
a private key.

Where they were seen, exactly: UniFi OS Server 6.0.21 RC
(`unifi-os-server:6.0.21-rc-seeded`, build -2,
`sha256:67c45ed8023c286c62670d6e03b32785ca045a8218c532bdcc9f8bd2c0d2dc0c`)
running Network 11.0.104. The request was authenticated with the console's
X-API-KEY, and the device was an emulated UXGENT gateway (unifi-emu-herder
v0.6.0) adopted fresh on that console. Measured 2026-11-27 by go-unifi's
device drift probe.

Where they were not: a saved `stat/device` read from the production UDM on
11.0.104, also with API-key auth, carried none of them. So this is either
specific to UniFi OS Server or to a freshly adopted emulated device; which
one is not measured.

go-unifi does not model these fields, so no SDK type carries the key. Raw
device JSON from an affected console does, and a consumer that logs it
records a device private key.

## Which writes lose fields the SDK does not model

Measured on 10.6.101, still to re-measure on 11.x:

- **v1 REST collections** (networkconf, wlanconf, portconf, device, and the
  rest under `api/s/<site>/rest/`) merge a PUT body into the stored object
  (`TestIntegrationPartialWriteMerges`). A key the body leaves out keeps
  its stored value, so an unmodelled field survives both `Update<T>` and
  `Update<T>Fields`.
- **v2 collections** (firewall-policies, static-dns, and by the same
  validation pattern apgroups, traffic routes, network members groups)
  replace the stored object (`TestIntegrationV2PartialWriteReplaces`).
  - `Update<T>` encodes the Go struct, so **every unmodelled field is
    erased**. On 11.x that includes the firewall-policy fields above.
  - `Update<T>Fields` now reads the stored object, overlays the named
    fields on its raw JSON and writes the whole object back, so unmodelled
    fields survive. Before this change it sent the mask alone, which the
    controller refused with HTTP 400.
- **WireGuard peers, BGP, power supervisors**: already read-overlay.
- **Site settings** (`set/setting/<key>`): merge.

Consumers writing v2 objects on 11.x should use `Update<T>Fields`, not
`Update<T>`.

## Writing fields that only 11.x has

Planned for when go-unifi generates from an 11.x controller while still
supporting 10.6. It does not apply to the current 10.6.101 types.

Each field that exists on 11.x but not on 10.6 will be marked as such and
encoded with omitempty. A full `Update<T>` then never sends an unset 11-only
field, so a 10.6 controller never sees it. A 10.6 endpoint with a strict
write DTO, such as firewall zones, would answer HTTP 400 "Unrecognized
field". Other endpoints ignore unknown keys: the v1 REST collections strip
them, and a 10.6.101 firewall-policy PUT accepted one and dropped it.

The cost is on 11.x. A full `Update<T>` cannot set an 11-only field to
false, 0 or "", because omitempty drops the zero value. To clear an 11-only
field, name it in `Update<T>Fields`, which sends every named field whatever
its value.
