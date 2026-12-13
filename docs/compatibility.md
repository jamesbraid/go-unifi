# Compatibility policy

UniFi's internal APIs change fast, often, and without a backwards-
compatibility contract. This SDK targets them anyway, and this document is
the contract we offer instead.

## A floor and a captured release

Each SDK release is generated from two UniFi Network versions: the captured
release (`unifi.UnifiVersion`) and the floor (`unifi.FloorVersion`), the
oldest release it still serves. Both are named in every release's notes,
and both are tested: unit and schema tests, plus a live-controller
integration gate with a lane per release. "Supported" means "tested at that
level". Releases between the two usually work. Releases outside them are
best-effort, not a promise.

One set of Go types serves both releases, so it carries every field either
one has. Where they differ, the SDK publishes the difference rather than
picking a winner:

- `FieldLifecycle` names the fields and resources only one release defines.
- `PreferencesFor(version)` returns the auto|manual ownership measured on
  that release.
- `BehaviorFor(version)` returns that release's required-on-create fields,
  coercion floors and refused collections, with the path of its full
  measurement in the module.
- A field is always sent, zero value included, only when every release
  that serves the resource requires it on create. FirewallRule keeps
  10.6.109's `action` and `ruleset`, since 11.0.104 no longer serves
  firewall rules. The `name` field, which only Network 11 requires, keeps
  omitempty:
  10.6.109 refuses `name: ""` where it stores an omitted name, and
  11.0.104 rejects an empty name either way.

Pass `ApiClient.Version()` to the two lookups.

If you run a controller older than the floor, pin an older SDK tag. The
tag history is the multi-version story: every release names its controller
span, and old tags keep working against old controllers. Maintenance
backports are cut only on demonstrated need.

## How upstream drift is absorbed

Each of the four kinds of drift gets its own answer:

- When upstream drops a *field* the controller still tolerates, we retain
  it, generated from an explicit pin in `overrides/fields.toml` with a
  deprecation note (for example `Network.MdnsEnabled`).
  Pins are reviewed each controller train and sunset when they stop being
  harmless. A pin requires a live measurement that the controller still
  honors the field. When it does not, the removal stands. PortProfile's
  `tagged_networkconf_ids` (dropped upstream in 2023) is the measured
  counter-example. 10.4.57 strips it from every create and update shape
  (port profiles express tagged VLANs only as `tagged_vlan_mgmt` +
  `excluded_networkconf_ids`), so the SDK does not model it, and
  `TestIntegrationPortProfileTaggedNetworks` holds the measurement in
  place. (Device `port_overrides` still honors the same wire name. The two
  write paths differ.)
- When upstream removes an *endpoint or resource*, we remove it in the same
  release, after verifying it is dead against a live controller. Shipping
  API surface that errors on every current controller is worse than an
  honest removal. 10.4.57 removed HeatMap, HeatMapPoint, Map, Tag,
  VirtualDevice and the EvaluationScore setting this way.
- When upstream changes a *wire shape*, we follow the schema and add a
  tolerant decode where old payloads may still occur. For example,
  igmp_snooping `querier_addresses` accepts both the pre-10.x string form
  and the 10.x object form.
- When upstream *relocates* a setting or field, we follow the move and name
  the successor here. The old name is gone from the schema, so no pin brings
  it back, and the mapping is the only help. Both sides below are Go
  identifiers, because a build that stopped compiling is what sends you
  here. 10.4.57 moved three settings, and the table carries every
  identifier those moves renamed, child types included:

  | Removed | Replacement |
  | --- | --- |
  | `settings.RoamingAssistant` (`Enabled`, `Rssi`), one value for the site | `WLAN.RoamingAssistantNaEnabled` / `.RoamingAssistantNaRssi`, plus `WLAN.RoamingAssistant6EEnabled` / `.RoamingAssistant6ERssi` for 6 GHz. Set them on each WLAN that had the site behaviour |
  | `DeviceRadioTable.AssistedRoamingEnabled` / `.AssistedRoamingRssi`, one value per AP radio | None with the same scope. See below |
  | `settings.Ips.Suppression` (`*SettingIpsSuppression`) | `settings.IpsSuppression`, a setting in its own right (key `ips_suppression`) |
  | `settings.SettingIpsAlerts` / `SettingIpsTracking` / `SettingIpsWhitelist` | `settings.SettingIpsSuppressionAlerts` / `SettingIpsSuppressionTracking` / `SettingIpsSuppressionWhitelist` |
  | `settings.Usg.GeoIPFilteringEnabled` / `.GeoIPFilteringBlock` / `.GeoIPFilteringCountries` / `.GeoIPFilteringTrafficDirection` | `settings.UsgGeo.IPFiltering` (`*SettingUsgGeoIPFiltering`), whose members are `Enabled`, `Action`, `Countries`, `TrafficDirection` |

  Read roaming assistance carefully. Two different things were removed,
  and only one of them has a real successor.

  The site setting moved to the WLAN. Its scope narrows from one value per
  site to one per WLAN, but the behaviour is still expressible: set it on
  every WLAN that relied on the site default.

  The per-radio device fields did not move anywhere. `DeviceRadioTable`
  held a value per AP radio, and nothing in the current schema does. The
  WLAN fields are the nearest equivalent, but they are no substitute. They
  apply to every AP broadcasting that WLAN, so **a deployment that set
  different assisted-roaming values on individual APs cannot express that
  any more**, on any band. Band narrows it further. `Radio` still takes
  `ng|na|ad|6e`, but the only successors are `Na` (5 GHz) and `6E`, so a
  2.4 GHz or 60 GHz configuration has nothing to move to at all. Porting
  either onto the `Na`/`6E` fields does not preserve it. It applies a
  policy to APs and bands it was never written for.

  `geo_ip_filtering_block` is the milder case. It became `Action` and kept
  its `block|allow` values: same values, new field name, new setting.

  10.6.109 renamed the port's `ld_mode` bool to `ld_status`, also a bool.
  `ld_status` is the only spelling the 10.6.109 and 11.0.104 schemas define:

  | Removed | Replacement |
  | --- | --- |
  | `PortProfile.LdMode` (`ld_mode`) | `PortProfile.LdStatus` (`ld_status`) |
  | `DevicePortOverrides.LdMode` (`ld_mode`) | `DevicePortOverrides.LdStatus` (`ld_status`) |

## Removals we chose, not upstream

The four cases above are upstream's doing. We also drop our own surface
when nothing uses it: a type left behind by a reverted design, a helper
that never needed to be part of the contract, a parameter the
implementation ignores. A retained pin that has stopped working belongs
here too. We chose to add it, so dropping it is our call, not upstream's.
These are still breaking changes and ship like any other here, in a
documented minor under the review discipline below.

They need one thing upstream drift does not. For unused surface, the whole
justification is that nothing calls it, so every known consumer is searched
before the removal lands, and the commit names what was searched. For a
sunset pin, the justification runs the other way: the controller itself no
longer honors the field, and the commit names the measurement that showed
it.

Gone this way so far, with the successor where there is one:

- `Options`: never read by anything. `Config` configures a client.
- `FindOwnerHost`, `FindHostByHardwareID`: unexported. Each has exactly
  one caller, inside the SDK, and neither belonged in the contract.
- `(*ApiClient).GetCloudConsoleID`: no successor. The console ID is
  selected once at construction, from `Config.CloudConnector` and
  `Config.HardwareID`.
- `types.MAC`, `types.MACString`, `types.MACStrings`: no successor and no
  loss. They existed to normalise MACs on decode, and that was reverted so
  a field holds what the controller sent. `types.NormalizeMAC` survives,
  and the lookup helpers call it.
- `ListNetwork`'s trailing `params ...[]struct{key, val string}`: the body
  ignored it, and its unexported fields made a non-empty argument
  impossible to build from outside the package. Call
  `ListNetwork(ctx, site)`.
- `Device.X`, `Device.Y`, `Device.MapID`, `Device.HeightInMeters`: the
  map-placement properties, pinned when 10.x dropped them from the schema
  along with the maps feature. No successor, because this API no longer
  places a device on a floor plan. Measured on 10.6.101, a `rest/device` write carrying all four is accepted with rc: ok and
  stores none of them, and a freshly adopted device returns none of them
  either.
- `WLAN.WLANGroupID`: pinned when Network 6 removed it. The successor is
  `WLAN.ApGroupIDs`. AP groups are how a WLAN is scoped now. Measured on
  10.6.101, a WLAN create that never mentions it succeeds, and a create
  that names a real WLAN group is accepted with rc: ok and comes back
  without the key.
- `settings.Usg.MdnsEnabled`: pinned when Network 7 removed it. The
  successor is the site-level `mdns` setting. Measured on 10.6.101,
  `get/setting/usg` returns 34 keys and none of them is `mdns_enabled`,
  and a `set/setting/usg` write of it is accepted with rc: ok and does
  not come back. `Network.MdnsEnabled` is a different field and stays:
  the same measurement finds the controller storing and returning it on
  a network.
- `Cmd`, `(*ApiClient).ExecuteCmd`: no successor. They were a generic
  escape hatch for posting an arbitrary site command, added once and never
  called by anything in this SDK, its tests, or `cmd/`. Every command the
  SDK actually issues (adopt, delete-device, add/delete/update-site,
  firewall reorder) builds its own typed request and goes through the
  unexported `siteCommand`. That function decodes the command manager's
  answer and reports when a command was accepted but not acted on.
  `ExecuteCmd` discarded the response body outright
  (`var respBody struct{}`), so it could never have told a performed
  command from an ignored one, which is the exact failure mode
  `siteCommand`'s callers now guard against. Call the wrapper for the command you need instead. If none
  exists, add a typed one rather than keeping an untyped one around.
- `ClientInfoDeviceInfo`: renamed to `ClientInfoUnifiDeviceInfo`. The type
  is unchanged. Only its name moved. `ClientInfo` is now generated from the
  document the controller actually returns instead of being hand-written,
  and the generator names a nested type after the wire key that carries
  it. Here that key is `unifi_device_info`, which the hand-written name had
  shortened. The field on `ClientInfo` keeps its own name
  (`UnifiDeviceInfo`). A caller that reaches the nested value only through
  that field needs no change, and one that names the type does.

## Versioning honesty

Semantic versioning here tracks the Go API, with a deliberate,
long-standing deviation: **controller-forced breaking changes ship in minor
releases**, prominently documented. Strict-semver majors would burn a
major version per controller train (constant `/vN` import-path churn).
Documented breaking minors serve consumers better, and most vendor-API
SDKs make the same trade. In exchange:

- Every regeneration is checked with `apidiff` against the previous
  release. Breaking changes can never auto-merge. A human reviews the full
  diff and pushes every release tag by hand, and the release
  notes carry the complete incompatibility list.
- If you need Go-module-strict guarantees, **pin an exact version** and
  upgrade deliberately. Do not rely on `go get -u` being safe across
  controller trains.
- Major versions (`/v2`, ...) are reserved for deliberate redesigns of this
  SDK itself, not for upstream's schema churn.
