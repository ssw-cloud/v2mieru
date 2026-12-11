# v2mieru

`v2mieru` is a v2board node backend for [mieru](https://github.com/enfein/mieru). It keeps v2board as the user and traffic authority, then manages the local `mita` server by generating a mita server JSON config.

## Features

- Pulls v2board node config from `/api/v2/server/config`.
- Pulls users from the v2board UniProxy API.
- Writes and applies `mita` server configuration.
- Starts, stops, reloads, or restarts `mita` when needed.
- Logs patched `mita` tunnel open events with source IP, user ID, requested host, and resolved target.
- Enforces v2board user/node `speed_limit` (Mbps) via the patched `mita` per-user token bucket rate limiter with live reload.
- Reports user traffic by diffing cumulative `mita get metrics` counters.
- Reports online users based on recent traffic activity.
- Falls back to a local panel snapshot when the panel is temporarily unavailable.

## v2board Node

This backend uses v2board's `v2node` table and API. The matching panel entry should have:

- `type`: `v2node`
- `protocol`: `mieru`
- `server_port`: the `mita` listen port
- `port`: the client-visible port. A range such as `2012-2022` can be used by patched v2board subscriptions.
- `tls`: `0`
- `network`: `tcp`

Optional advanced config can be exposed by the panel in `mieru_settings`:

```json
{
  "protocol": "TCP",
  "port_bindings": [
    { "port": 2012, "protocol": "TCP" },
    { "port_range": "2020-2030", "protocol": "TCP" }
  ],
  "mtu": 1400,
  "logging_level": "INFO",
  "user_hint_is_mandatory": true,
  "allow_private_ip": false,
  "allow_loopback_ip": false
}
```

Without `mieru_settings`, v2mieru listens on `server_port` with `Runtime.Protocol`.

## Config

Copy `config.yml.example` to `/etc/v2mieru/config.yml` and set:

- `ApiHost`: your v2board API URL.
- `NodeID`: v2board node ID.
- `ApiKey`: `v2board.server_token`.
- `Runtime.MitaPath`: path to the `mita` binary.
- `Runtime.MitaService`: systemd service name for the `mita` daemon.
- `Runtime.SpeedLimitPath`: path where synced per-user Mbps limits are written for the patched `mita` runtime (default: `/etc/mita/v2mieru-speed-limits.json`).

By default, v2mieru uses the v2board UUID as both mieru username and password. This is why the panel subscription patch emits `mierus://<uuid>:<uuid>@...` links.

## Install

```sh
bash <(curl -fsSL https://raw.githubusercontent.com/ssw-cloud/v2mieru/main/script/install.sh) --api-host https://panel.example.com --node-id 1 --api-key your-token
```

Multiple node IDs are supported:

```sh
bash <(curl -fsSL https://raw.githubusercontent.com/ssw-cloud/v2mieru/main/script/install.sh) --api-host https://panel.example.com --node-id 1,2,3 --api-key your-token
```

The installer follows the same release-first pattern as v2naive: it downloads `v2mieru_linux_<arch>.tar.gz` from GitHub Releases, and falls back to building from source when no release asset exists. It also installs the patched `v2mieru_mita_linux_<arch>.tar.gz` runtime from the same release, writes a `mita.service` systemd unit, and starts the mita daemon unless `--skip-mita-install` is provided. Use `--official-mita` to install the upstream mieru `mita` binary instead, but upstream `mita` does not emit per-destination access events.

## Build

```sh
go build -o v2mieru .
```

## Run

```sh
./v2mieru -config config.yml
```

`mita` must already be installed on the node machine and the `mita` daemon must be available through systemd. v2mieru calls:

- `systemctl restart <Runtime.MitaService>`
- `mita status`
- `mita apply config <file>`
- `mita start`
- `mita reload`
- `mita stop`
- `mita delete user <user...>`
- `mita get metrics`

With the patched `mita` runtime, v2mieru also tails `journalctl -u <Runtime.MitaService>` and converts `V2MIERU_EVENT` lines into access logs such as:

```text
| node:4 | from 1.2.3.4 |accepted| tcp:github.com:443 | target:140.82.114.4:443 | user_id:7
```

If no access lines appear, first confirm that the node is using the patched runtime:

```sh
grep -a 'V2MIERU_EVENT ' /usr/local/bin/mita
journalctl -u mita -n 100 --no-pager | grep V2MIERU_EVENT
```

On startup, v2mieru also logs `patched mita access event support detected` when the configured `Runtime.MitaPath` contains access event support. If it logs a warning instead, upgrade again without `--official-mita` or `--skip-mita-install`.

Set `Runtime.ManageMita: false` if another supervisor owns `mita`; v2mieru will still apply config and read metrics.
