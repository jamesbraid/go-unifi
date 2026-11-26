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

"?" means not measured.

## ID format and old-id lookup

Every object in every collection below has a UUID `_id` on the UDM. None
still has a 24-hex one.

| Collection | `legacy_id` | GET by old id | Natural key (unique) | Source |
|---|---|---|---|---|
| networkconf | yes (12/12) | 200, returns the new UUID `_id` | not `name` (a corporate and a remote-user-vpn share one); `legacy_id`, or `name`+`purpose` | UDM |
| wlanconf | yes (4/4) | ? | ? | UDM |
| sites (`api/self/sites`) | yes, plus `external_id`, `anonymous_id` | ? | `name` (unchanged by the upgrade) | UDM |
| portconf | no | ? | ? | UDM |
| portforward | no | ? | ? | UDM |
| user (clients) | no | ? | `mac` (`name` is not unique) | UDM |
| usergroup | no | ? | ? | UDM |
| firewallgroup | no | ? | ? | UDM |
| radiusprofile | no | ? | ? | UDM |
| dynamicdns | no | ? | ? | UDM |
| stat/device | no | ? | `mac` | UDM |
| v2 firewall/zone | no | no per-id GET (405); the old id appears in no field of any zone | `name` (10/10 unique); built-in zones also carry `zone_key` (internal, external, gateway, vpn, hotspot, dmz), custom zones have it null | UDM |
| v2 firewall-policies | no | ? | not `name` (68 x "Block All Traffic"; custom names repeat across zones and even within the same zones) and not `index` alone; smallest working key on the UDM is (`name`, `source.zone_id`, `destination.zone_id`, `index`), which needs zones re-homed first | UDM |
| v2 apgroups | no | ? | ? | UDM |
| v2 static-dns | no | ? | `key`+`record_type` (`key` alone is shared by A and AAAA) | UDM |
| v2 nat | no | ? | ? | UDM |
| v2 power-supervisors | no | ? | client MAC (no name) | UDM |

## Site identity and version detection

- The Integration API site id is not the site `_id`. On the UDM,
  `GET /proxy/network/integration/v1/sites` answers an
  id (internalReference `default`, name `Default`) that differs from the
  same site's `_id`. Both are UUIDs, so a format check
  cannot tell them apart. Map between them through `internalReference` =
  site `name`. Source: UDM.
- `GET /proxy/network/status` with an API key carries no `server_version`
  (its meta has only `rc` and `uuid`). go-unifi then falls back to
  `stat/sysinfo` on the site named `default`. `New` discards that error, so
  if the fallback fails, `Version()` returns "" and nothing reports why.
  Source: UDM for the status shape; the error handling is from the go-unifi
  code (`unifi/unifi.go`, `setServerVersion`). Whether sysinfo itself
  answers on 11.x is not yet measured.

## References inside other objects

On the UDM every reference examined points at the new UUIDs; no hex
reference is left: firewall-policies `source.zone_id`,
`destination.zone_id` and `network_ids`, and zone `network_ids`.

Not yet checked: wlan `networkconf_id`, `usergroup_id`, `ap_group_ids`,
portconf `native_networkconf_id`, device `port_overrides`, and whether lists
such as zone `network_ids` keep their order across the upgrade (needs the
fixture, which has a before).

Public reports (terraform-provider-unifi issues #715, #716, #742, #743)
also say the upgrade cleared `network_ids` on some firewall policies and
disabled them. Not reproduced yet.

## New fields seen on the UDM, and whether go-unifi models them

go-unifi's types come from the 10.6.101 controller's own definitions, so
none of the 11.x-only fields are modelled yet. They arrive with an 11.x
schema capture.

| Collection | Field | Modelled at 10.6.101 |
|---|---|---|
| networkconf | `legacy_id`, `routing_table_id`, `wireguard_id` | no |
| networkconf | `firewall_zone_id` | yes |
| wlanconf | `legacy_id`, `short_id` | no |
| wlanconf | `ap_group_ids` | yes |
| firewall-policies | `origin_id` (and, per public reports, `origin_type`, `report_flow`, `report_flow_supported`) | no |
| devices | `anon_id`, `hash_id`, `setup_id`, `device_id`, `connection_network_id` | no |
| sites | `legacy_id`, `external_id`, `anonymous_id` | no |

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
