# What is known of DSM's API

DSM's API for these settings is undocumented. This page collects what is known
for the ten resources of 1.0.0, before any of it was tried by this project. It
is evidence for the client, not a contract: `docs/SPEC.md` holds the rules.

## Grades

| Grade | Meaning |
| --- | --- |
| `recorded` | this project's own recording of a DSM answer, on a DSM 7.4.1 set up by its owner; the cleaned answers are under `internal/fakedsm/testdata/` |
| `observed` | seen in use on DSM 7.4.1, by this project where it says so, else through another provider |
| `documented` | Synology's own guide states it; not confirmed on DSM 7.4.1 |
| `reported` | another project states it confirmed it on DSM; the version is given where known |
| `inferred` | put together from other clients or DSM's files; not confirmed |

A fact moves to `recorded` when a cleaned recording proves it. A request built
on an `inferred` fact goes to Virtual DSM first.

Credit: most `reported` and `inferred` facts come from the development notes
of [batonogov/terraform-provider-synology-dsm](https://github.com/batonogov/terraform-provider-synology-dsm)
(MIT, read at commit `24a3453`, 2026-12-24), whose authors name acme.sh, the
Python `synology-api`, Tailscale's test data and DSM's own web client among their
sources. The facts are restated here; no code was copied. The `documented` facts
come from Synology's [DSM Login Web API Guide](https://global.download.synology.com/download/Document/Software/DeveloperGuide/Os/DSM/All/enu/DSM_Login_Web_API_Guide_enu.pdf)
(2023-04-19).

## Transport and session

| Fact | Grade |
| --- | --- |
| Login is `SYNO.API.Auth` `login`, versions 3 to 7, with `account`, `passwd`, `enable_syno_token=yes` and `format=sid`; it returns `sid` and `synotoken` | documented; version 7 reported |
| The guide shows login as a GET, with the password in the URL | documented |
| Login as a form POST with every parameter in the body and none in the URL works like the GET; a wrong password answers 400 there too. The client uses it | observed by this project, 7.4.1; reported, 7.1, 7.2.2 and one NAS of unnamed version ([issue](https://github.com/cmeans/mcp-synology/issues/235), [change](https://github.com/cmeans/mcp-synology/pull/236)) |
| Logout is `SYNO.API.Auth` `logout` with `_sid` | documented |
| The APIs on this page answer at `/webapi/entry.cgi` | documented for `SYNO.API.Auth`, reported for the rest |
| `_sid` and `SynoToken` go in the query string, for POST too; in the body DSM does not see them | reported |
| A form POST names `api`, `version` and `method` in its body; with them only in the query DSM answers 101 | the 101 observed by this project, 7.4.1 |
| User and group calls are GET; shared folder, reverse proxy, firewall profile and container project writes are POST | reported |
| `SYNO.API.Info` lists each API with its path and versions | reported |
| Some values must be JSON-quoted strings and others raw, differently per API and even per parameter | reported |
| DSM answers with an HTML error page when its handler crashes | reported, 7.2.2 |
| With a customized domain and the redirect to HTTPS, DSM answers at that name on port 443, and with a 404 page on 5000 and 5001 | observed, 7.4.1 |
| Login takes a one-time code as `otp_code`; with `enable_device_token=yes` and `device_name` it returns a device id that skips the code later | documented |

Common codes:

| Code | Meaning | Grade |
| --- | --- | --- |
| 101 | the request names no API, method or version | observed by this project, 7.4.1 |
| 102 | the API does not exist here | reported |
| 103 | the method does not exist; for certificates also a missing SynoToken | reported |
| 105 | no permission; often the wrong HTTP method or a missing SynoToken | reported |
| 106 | the session timed out | documented |
| 107 | the session was ended by another login of the same account | documented |
| 109, 110, 111, 117, 118 | the network is unstable or the system is busy | documented |
| 119 | the session is unknown or expired | reported |

Codes of `SYNO.API.Auth`, all `documented`:

| Code | Meaning |
| --- | --- |
| 400 | no such account, or a wrong password |
| 401 | the account is disabled |
| 402 | permission denied |
| 403 | a two-factor code is required |
| 404 | the two-factor code was refused |
| 406 | two-factor sign-in is enforced |
| 407 | the source address is blocked |
| 408, 409, 410 | the password expired or must be changed |

## Users and groups

`SYNO.Core.User`, `SYNO.Core.Group`, `SYNO.Core.Group.Member`.

| Fact | Grade |
| --- | --- |
| A user is updated with `set`; there is no `update` | reported |
| An account is disabled through `expired` (`normal`, `now` or a date), not `disabled`, which is accepted and ignored | reported |
| Dates come back without leading zeros | reported |
| `get` returns an array, and for a user only `name` and `uid`; the rest needs `list` with `additional` | reported |
| The user list leaves out the groups even when asked for them; `SYNO.Core.Group.Member` `list` with `group=<name>` and `ingroup=true` returns a group's members | observed, 7.4.1 |
| User writes in parallel fail with code 3112: of five, four failed. That 3112 means "busy" is likely, not confirmed | observed, 7.4.1 |
| `delete` takes the names as a JSON array | reported |
| `cannot_chg_passwd` and `allow_ip` are accepted but never returned; `passwd_never_expire` is ignored | reported |
| Code 3106: the user does not exist | reported |
| A group that does not exist has no code of its own; absence is confirmed with `list` | reported |

## Shared folders and permissions

`SYNO.Core.Share` and its permission API.

| Fact | Grade |
| --- | --- |
| `create` and `set` take `shareinfo` as JSON in a POST body; an update is `set`, and `create` with `name_org` is refused with 3301 | reported |
| The quota is written as `share_quota` in GB and read back as `quota_value` in MB: a 2000 GB quota reads 2048000 | observed, 7.4.1 |
| `enable_share_cow` (checksums) and `enable_share_compress` take effect only at creation; a later `set` succeeds and changes nothing; compression needs checksums | reported |
| `hide_unreadable` is never returned; `unite_permission` is ignored | reported |
| Shared folder writes must not overlap: 3328 for overlapping calls, 3300 while an earlier one settles | reported |
| Code 3301: the name already exists | reported |
| A folder that does not exist has no code of its own; absence is confirmed with `list` | reported |
| A `none` permission for a group is an explicit deny and overrides every allow its members have, administrators included | observed, 7.4.1 |
| POSIX mode and owner can be read through File Station and written by no API | reported |

## Certificates

`SYNO.Core.Certificate`, `SYNO.Core.Certificate.CRT`, `SYNO.Core.Certificate.Service`.

| Fact | Grade |
| --- | --- |
| `import` is on `SYNO.Core.Certificate`; `list`, `set` and `delete` are on `.CRT`; all are version 1 | reported |
| `import` is multipart: the files `key`, `cert` and `inter_cert` first, then `id`, `desc` and `as_default` | inferred |
| An empty `id` creates; an existing `id` replaces the certificate in place and keeps the services bound to it | reported |
| `CRT.set` takes `id` and `desc` JSON-quoted and `as_default` raw; `CRT.delete` takes `ids` as a JSON array | reported |
| DSM restarts its web server after an import, so the next requests fail for a while | reported |
| `subject` and `issuer` are objects; dates look like `May  6 00:00:00 2024 GMT`, with the day padded by a space. An issuer holds only the names it has; `subject` also has `sub_alt_name`, a list | recorded |
| `CRT.list` has no field for "self-signed" and no fingerprint | recorded |
| `CRT.list` names in `services` what uses a certificate, DSM's own desktop included; each has `display_name`, `isPkg`, `owner`, `service` and `subscriber`, and some have `display_name_i18n`, `multiple_cert` and `user_setable` | recorded |
| `Certificate.Service` `list` answers code 103 | observed, 7.4.1 |
| Codes 5510 to 5519 and 5534 are import failures: 5514 the key does not match, 5517 the chain does not verify | reported |
| `CRT.list` as a POST answers `certificates` | recorded |
| A certificate has `id`, `desc`, `is_default`, `is_broken`, `valid_from`, `valid_till`, `subject`, `issuer`, `services`, `key_types`, `signature_algorithm`, `renewable` and `user_deletable` | recorded |
| `CRT.set` works with one `id`, `desc` and `as_default=true`; `ids` without `desc` answers 5503 | reported ([homelab](https://github.com/julienbardi/homelab/pull/189)) |
| `CRT.delete` of the default certificate answers 5501 | reported ([homelab](https://github.com/julienbardi/homelab/pull/189)) |
| The import's answer holds `restart_httpd` | reported |
| Whether `subject.sub_alt_name` lists the addresses of a certificate, and in which form, is not known: the client passes over an address that is missing | inferred |
| An import whose file parts had no `Content-Length` was once refused with 108 | reported ([acme.sh](https://github.com/acmesh-official/acme.sh/issues/2727)) |

A PEM bundle may hold its certificates in any order. The leaf is the one that
issued none of the others, not the first.

## Reverse proxy

`SYNO.Core.AppPortal.ReverseProxy` version 1, POST.

| Fact | Grade |
| --- | --- |
| `list` returns `entries` | recorded |
| `create` and `update` take the whole rule as JSON in `entry`; `delete` takes `uuids` as a JSON array | inferred |
| The identity is `UUID`; there is no name, and the UI's description is `description` | recorded |
| The protocol is a number: 0 is HTTP, 1 is HTTPS | recorded |
| `create` returns no usable UUID, so the new entry is found by listing before and after | inferred |
| Whether a write restarts or only reloads the web server is not known; the client waits after it as after a certificate | inferred |
| All entries are in one store that DSM rewrites, so writes must not overlap | inferred |
| Entries can hold a `_key`, which must survive an update; the recording has none | inferred |
| HTTP/2 is `frontend.https.http2`, absent in an entry that serves HTTP; `frontend.https.hsts` is there in both | recorded |
| Code 4151: `entry` is missing or is not a JSON string. Code 4154: the description already exists | reported |
| An entry has `UUID`, `description`, `frontend` and `backend` (`fqdn`, `port`, `protocol`), `frontend.acl` (null without an access profile), `frontend.https`, `customize_headers`, `proxy_connect_timeout`, `proxy_read_timeout`, `proxy_send_timeout` (60), `proxy_http_version` (1) and `proxy_intercept_errors` (false) | recorded |
| `customize_headers` is a list of `name` and `value` | recorded |
| WebSocket is two custom headers: `Upgrade` with `$http_upgrade`, then `Connection` with `$connection_upgrade` | recorded |

## Packages

`SYNO.Core.Package` and its `Server`, `Installation` and `Control` APIs.

| Fact | Grade |
| --- | --- |
| Installed packages come from `SYNO.Core.Package` `list` version 2, with their state under `additional` | reported |
| An installation is `Server` `list`, `Installation` `get_queue`, `install`, then polling | reported |
| Start and stop are on `SYNO.Core.Package.Control` | reported |

## Container projects

`SYNO.Docker.Project` version 1, POST.

| Fact | Grade |
| --- | --- |
| `list` returns an object keyed by project id | inferred |
| Creation is: make the folder with File Station, create an empty project, `update` with the compose document, `build`, then `start` | inferred |
| `name`, `share_path` and `content` are JSON-quoted; an unquoted document is cut or crashes the handler | reported |
| The `id` of a direct action stays raw | inferred |
| `share_path` is a File Station path such as `/containers/app`, without the volume | reported |
| `WARNING` is a lasting state: some containers run and some do not, as with a one-shot container. No wait may need it to clear | reported |
| `build` can answer code 1202 although the log ends in `Exit Code: 0` and the containers are healthy. What 1202 means is unknown, so the project's state is polled after it | observed, 7.4.1 |
| `delete` takes `preserve_content=true` to keep the files | inferred |
| Container Manager does not run in Virtual DSM | reported |

## Firewall

`SYNO.Core.Security.Firewall` and its `Profile` and `Profile.Apply` APIs, version 1.

| Fact | Grade |
| --- | --- |
| `Firewall` has only `get` and `set`; `get` answers `enable_firewall` and `profile_name` | reported |
| What `Firewall` `set` takes, and whether `profile_name` is quoted there | inferred |
| `Firewall.Profile` `get` with `name=<profile>` returns the rules | observed, 7.4.1 |
| The separate rule list is refused | observed, 7.4.1 |
| `Profile` `set` takes the whole profile as JSON in `profile`, with `profile_applying=false`; `true` answers 117 | reported |
| A stored profile is live only after `Profile.Apply` `start`, polling `status`, then `stop` | reported |
| `Profile` `set` merges: an adapter left out stays as it was. Clearing one needs `"rules": []` | reported |
| Reloading the filter drops live connections, so nothing is written when nothing differs | reported |
| Open vSwitch names the interfaces `ovs_eth0` and so on | observed, 7.4.1 |

A profile is an object with one key per adapter, beside `name`:

```json
{
  "name": "custom",
  "global": {"policy": "none", "rules": []},
  "eth0": {"policy": "drop", "rules": []}
}
```

`policy` is `none`, `allow` or `drop`. A rule has ten fields (`reported`, from
DSM's web client and round trips on a physical DSM 7):

| Field | Values |
| --- | --- |
| `enable` | true or false |
| `log` | accepted, always read back as false |
| `name` | text |
| `policy` | `allow` or `drop`; `deny` is stored as `none` and matches nothing |
| `port_group` | `all`, `service` or `custom` |
| `ports` | `all`, `443`, `443,8000-8100`; DSM's UI writes ranges as `20000:20010` |
| `port_direction` | `destination` or `src` |
| `protocol` | `all`, `tcp`, `udp`, `icmp`, `igmp`, `gre` or `esp` |
| `source_ip` | `all`, an address, `a-b`, `net/prefix` or a country code |
| `source_ip_group` | `all`, `ip`, `ipset`, `iprange`, `netmask` or `geoip` |

Four traps, all `reported`:

- **The wrong field names crash DSM's web service.** The files under
  `/usr/syno/etc/firewall.d/` use other names (`ruleIndex`, `ipType`,
  `portGroup`), which the API does not accept. Encodings are never guessed on a
  device.
- **DSM answers `success` to a profile in the wrong shape and stores nothing**,
  or takes its keys for adapters. A profile damaged that way shows adapters named
  `rules` and `adapterPolicyMap`.
- **Empty fields are normalised**: `ports` to `all`, `port_direction` to
  `destination`.
- **Two published clients describe firewall calls that do not exist**: the
  firewall part of the Python `synology-api` and `ansible-synology-dsm`. Neither
  is a source.
