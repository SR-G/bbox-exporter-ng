# bbox-exporter-ng

`bbox-exporter-ng` is a Go service that collects metrics from Bouygues Telecom Bbox fiber routers and exposes them in Prometheus and JSON formats, with optional Home Assistant MQTT discovery.

- [bbox-exporter-ng](#bbox-exporter-ng)
  - [Goals](#goals)
  - [Supported routers](#supported-routers)
  - [Endpoints and metrics](#endpoints-and-metrics)
    - [JSON summary](#json-summary)
  - [Grafana dashboard](#grafana-dashboard)
  - [Router polling](#router-polling)
  - [Home Assistant](#home-assistant)
  - [Reference data](#reference-data)
  - [Configuration and local testing](#configuration-and-local-testing)
  - [Docker deployment](#docker-deployment)
  - [Configuration reference](#configuration-reference)
  - [CLI help reference](#cli-help-reference)
  - [TO-DOs](#to-dos)
  - [Developement](#developement)
    - [Local development](#local-development)
    - [Release](#release)


## Goals

- Support adaptation to different Bbox models and router API/firmware versions.
- Keep shared response structures and decoding logic reusable; isolate model- or version-specific fields and type differences in profile-specific overrides.
- Decode responses defensively: a malformed field should not prevent processing other valid fields (this is especially useful as the fields definitions have already been changed over time in the past). Log endpoint failures with their endpoint and reason, and log normalization failures with the field path and observed JSON type.
- Limit memory use and network traffic to the bare minimum
- Use a demand-driven polling loop by default, while allowing it to be disabled.


## Supported routers

This project has only been validated at this time against the following models : 

| Manufacturer | Model       | Firmware  |
| ------------ | ----------- | --------- |
| `Sagemcom`   | `F@st5688b` | `25.1.22` |

The exporter should detect the model and API profile from router metadata where possible, with an explicit profile override available when detection is not possible. Unknown or unsupported profiles should be reported clearly.

Profile selection first looks for an exact match for the router model and `device.main.version`. For an unrecognized firmware, it selects the same model's profile with the newest validated firmware not newer than the detected version, comparing dot-separated numeric components. For example, firmware `25.4.20` falls back to `sagemcom-fast5688b-25.1.22`. The fallback is best effort, not a compatibility guarantee: new fields are ignored until supported, and changed field meanings or units might not be detected.

The `profile_selection_status` enum is `exact` for a validated firmware match, `fallback` for an unvalidated newer firmware, `override` when an explicit profile was forced, `firmware_unknown` when the firmware is missing and exactly one model profile matches, or `unsupported` when no profile can be selected. Older-than-supported or non-numeric firmware, malformed firmware metadata, unknown models, and ambiguous matches are unsupported unless a known profile is explicitly forced. The selected profile name is empty when selection fails. An invalid override is also unsupported.

Profile selections are logged when they change; fallback and missing-firmware selections produce a warning that compatibility is unvalidated. Selection warnings also appear in JSON. A fallback alone does not make `bbox_up` false; endpoint failures or an unsupported profile still do. Set `--profile sagemcom-fast5688b-25.1.22` or `BBOX_EXPORTER_PROFILE=sagemcom-fast5688b-25.1.22` to force that profile regardless of detected model or firmware.


## Endpoints and metrics

Expose:

- Prometheus metrics at `/metrics` by default.
- A JSON representation of the same normalized capture at `/json`.
- A compact JSON summary at `/json?view=summary` (or `?view=summary` on the configured JSON path).
- An unprotected exporter healthcheck at `/readyz` (GET and HEAD). It returns HTTP 200 without polling the router, including before the first capture.

Authentication is disabled by default. Set `BBOX_EXPORTER_AUTH_TOKEN` (or `--auth-token`) to require `Authorization: Bearer <token>` on every endpoint except `/readyz`. The token must use visible ASCII characters without spaces.

Use a strong token, keep it private, and configure HTTPS at the reverse proxy; the exporter itself serves HTTP. Prometheus can send the token using `authorization.credentials_file`. The existing `/-/ready` endpoint instead
reports whether a capture has completed and requires authentication when enabled.

When authentication is enabled, pass the token to `curl` with the `Authorization` header:

```sh
export BBOX_EXPORTER_AUTH_TOKEN='replace-with-your-token'
curl --fail --header "Authorization: Bearer ${BBOX_EXPORTER_AUTH_TOKEN}" \
  https://bbox-exporter-ng.example.com/metrics
```

The metrics and JSON endpoints must represent the same captured data rather than performing separate router collections. The initial metric target is the full set documented by the TypeScript reference, cross-checked against the older Go implementation and verified against the test router. Where a reference and the live router differ, document the observed behavior and avoid reporting unavailable values as valid measurements.

### JSON summary

The summary uses the same capture, polling, authentication, and `Cache-Control: no-store` behavior as the full JSON endpoint. For example:

```json
{
  "captured_at": "2026-01-02T03:04:05Z",
  "up": true,
  "device": {"manufacturer": "Sagemcom", "model": "F@st5688b", "model_class": "F5688b-v2-osin", "firmware": "25.1.22", "api_version": "v1", "hardware_revision": "2", "serial_number": "example"},
  "profile": "sagemcom-fast5688b-25.1.22",
  "profile_selection_status": "exact",
  "device_status": 1,
  "uptime_seconds": 86400,
  "wan": {"received_bytes": 1000000, "transmitted_bytes": 200000, "received_bits_per_second": 12000, "transmitted_bits_per_second": 3000},
  "lan": {"received_bytes": 200000, "transmitted_bytes": 1000000, "received_bits_per_second": 3000, "transmitted_bits_per_second": 12000},
  "active_clients": 2,
  "connected_devices": 2,
  "wifi_clients": 1,
  "cpu_usage_percent": 12.5,
  "cpu_time": {"idle": 1000, "user": 100},
  "memory": {"total": 958672, "free": 469236},
  "temperature": {"main": 44167},
  "collect_errors_total": 0
}
```

`up` indicates whether the capture succeeded; `device_status` is the router's numeric status. Identity fields are included when available. Traffic totals are bytes and rates are bits per second, in the router's RX/TX directions. WAN rates are router-reported instantaneous values. LAN rates sum the reported switch-port rates; they describe switch traffic, may count traffic on multiple ports, and do not necessarily include all Wi-Fi traffic.

`active_clients` counts active entries in the router's host list; `connected_devices` is the existing active-device metric, so these normally have the same value. `wifi_clients` counts active host entries whose link starts with `Wifi` or `Wi-Fi` (case-insensitive). These counts become `null` if the host list or necessary state is unavailable; Wi-Fi count is also `null` if an active host has no link type.

`cpu_usage_percent` is calculated from changes in non-idle and idle CPU time between consecutive captures, excluding the router's separate `total` field. It is `null` on the first capture, after counter resets, or when the necessary counters are missing. `cpu_time`, `memory`, and `temperature` preserve the router's raw values by mode, kind, and sensor respectively; on the validated model the temperature is in millidegrees Celsius and memory values are reported in kilobytes. Empty objects indicate unavailable groups. Other unavailable numeric measurements are `null`, not zero. Optional `warnings` and `errors` describe partial captures.

`collect_errors_total` counts captures that ended with an error.

## Grafana dashboard

Import [`grafana/dashboard.json`](grafana/dashboard.json) into Grafana and select the Prometheus data source that scrapes this exporter. The dashboard starts with green/red service-status cards, followed by separate device identity cards, collection status/time, and WAN/LAN bandwidth. The remaining metrics are grouped by router service. The identity cards are backed by `bbox_device_info`, and collection time by `bbox_exporter_last_collect_timestamp_seconds`.

The `bbox_device_info` labels include the device identity, selected `profile`, `profile_selection_status`, API path version (`v1`), firmware from `device.main.version`, `hardware_revision`, and `serial_number`. The full JSON snapshot and summary expose the same identity, profile, and selection status. Device uptime is exposed as the `bbox_device_uptime_seconds` gauge, and boot count as `bbox_device_number_of_boots`.

![Screenshot 1](screenshot-grafana-dashboard-01.png)

![Screenshot 2](screenshot-grafana-dashboard-02.png)

![Screenshot 3](screenshot-grafana-dashboard-03.png)


## Router polling

By default, the first request to a metrics or JSON endpoint activates periodic router polling. That request waits for a fresh capture; simultaneous requests share the same in-progress capture instead of issuing duplicate router queries. While polling is active, requests use the latest completed capture. Polling pauses after a configurable period with no requests. A request after that idle period waits for a fresh capture before receiving data.

Resuming after idle emits a dedicated log message before the fresh capture.

The polling interval and idle timeout are configurable, defaulting to 60 seconds and 5 minutes. With demand-driven polling disabled, the first metrics request starts polling and it continues at the configured interval without suspending after idle.

When MQTT is enabled, polling starts immediately and runs continuously even if demand-driven polling is enabled. Every completed capture is queued for MQTT publication; MQTT connection problems do not stop router polling.

## Home Assistant

Configure Home Assistant's MQTT integration and connect it to an MQTT broker. Enable MQTT on the existing exporter process with `BBOX_EXPORTER_MQTT_ENABLED=true` and set `BBOX_EXPORTER_MQTT_BROKER` to the broker URL. For an unencrypted broker on a trusted network, for example:

```sh
export BBOX_EXPORTER_MQTT_ENABLED=true
export BBOX_EXPORTER_MQTT_BROKER=tcp://192.168.8.140:1883
bbox-exporter-ng
```

Alternatively, enable MQTT using `--mqtt-enabled --mqtt-broker tcp://192.168.8.140:1883`. The same process continues to expose Prometheus and JSON. Run **one** process per Bbox when using both outputs: separate processes collect separately and must not share the same MQTT device ID.

Each completed capture feeds the HTTP endpoints and MQTT directly from the same in-memory store. Home Assistant discovers one Bbox device with WAN rates, uptime, active and Wi-Fi client counts, CPU usage, main temperature, last capture time, and collection health. Collection health means all Bbox API endpoints succeeded, not that the router is necessarily unreachable. Missing values remain unknown; temperature is converted to °C only for the validated profile.

Set `BBOX_EXPORTER_MQTT_DEVICE_ID` to a stable, distinct ID for each Bbox; changing it creates a new Home Assistant device. The discovery prefix defaults to `homeassistant`. The publisher retains discovery and availability, sends measurements without retention, reconnects automatically, and restores discovery after reconnect. Sensors expire if updates stop. If the broker is disconnected or slow, only the newest queued capture is retained for publication rather than blocking Bbox polling.

Broker credentials can be supplied with `BBOX_EXPORTER_MQTT_USERNAME` and the secret `BBOX_EXPORTER_MQTT_PASSWORD`. Use `ssl://` and a trusted broker certificate when TLS is needed. The default `tcp://localhost:1883` is unencrypted; inside a container, `localhost` refers to that container, not the host. Do not expose an unauthenticated broker to untrusted networks.

To remove the device permanently, first stop the publisher, then publish an empty retained payload to its discovery topic (replace the broker and device ID as appropriate):

```sh
mosquitto_pub -h 192.168.8.140 -p 1883 -r -n -t homeassistant/device/bbox/config
```


Example of HomeAssistant message : 

- Topic: `homeassistant/device/bbox/config``
- Content : 
```json
{
  "availability_topic": "bbox/bbox/availability",
  "components": {
    "active_clients": {
      "expire_after": 360,
      "name": "Active clients",
      "platform": "sensor",
      "state_class": "measurement",
      "unique_id": "bbox_active_clients",
      "value_template": "{{ value_json.active_clients }}"
    },
    "capture_health": {
      "entity_category": "diagnostic",
      "expire_after": 360,
      "name": "Collection healthy",
      "platform": "binary_sensor",
      "unique_id": "bbox_capture_health",
      "value_template": "{{ 'ON' if value_json.up else 'OFF' }}"
    },
    "cpu_usage": {
      "expire_after": 360,
      "name": "CPU usage",
      "platform": "sensor",
      "state_class": "measurement",
      "unique_id": "bbox_cpu_usage",
      "unit_of_measurement": "%",
      "value_template": "{{ value_json.cpu_usage_percent }}"
    },
    "last_capture": {
      "device_class": "timestamp",
      "expire_after": 360,
      "name": "Last capture",
      "platform": "sensor",
      "unique_id": "bbox_last_capture",
      "value_template": "{{ value_json.captured_at }}"
    },
    "temperature": {
      "device_class": "temperature",
      "expire_after": 360,
      "name": "Temperature",
      "platform": "sensor",
      "state_class": "measurement",
      "unique_id": "bbox_temperature",
      "unit_of_measurement": "°C",
      "value_template": "{{ value_json.main_temperature_celsius }}"
    },
    "uptime": {
      "device_class": "duration",
      "expire_after": 360,
      "name": "Uptime",
      "platform": "sensor",
      "state_class": "measurement",
      "unique_id": "bbox_uptime",
      "unit_of_measurement": "s",
      "value_template": "{{ value_json.uptime_seconds }}"
    },
    "wan_download": {
      "device_class": "data_rate",
      "expire_after": 360,
      "name": "WAN download",
      "platform": "sensor",
      "state_class": "measurement",
      "unique_id": "bbox_wan_download",
      "unit_of_measurement": "bit/s",
      "value_template": "{{ value_json.wan_received_bits_per_second }}"
    },
    "wan_upload": {
      "device_class": "data_rate",
      "expire_after": 360,
      "name": "WAN upload",
      "platform": "sensor",
      "state_class": "measurement",
      "unique_id": "bbox_wan_upload",
      "unit_of_measurement": "bit/s",
      "value_template": "{{ value_json.wan_transmitted_bits_per_second }}"
    },
    "wifi_clients": {
      "expire_after": 360,
      "name": "Wi-Fi clients",
      "platform": "sensor",
      "state_class": "measurement",
      "unique_id": "bbox_wifi_clients",
      "value_template": "{{ value_json.wifi_clients }}"
    }
  },
  "device": {
    "identifiers": [
      "bbox"
    ],
    "manufacturer": "Sagemcom",
    "model": "F@st5688b",
    "name": "Bbox",
    "sw_version": "25.1.22"
  },
  "origin": {
    "name": "bbox-exporter-ng",
    "sw_version": "v0.0.1"
  },
  "state_topic": "bbox/bbox/state"
}
```
- Under HomeAssistant, it's then found under MQTT : 
  ![](screenshot-home-assistant-mqtt.png)

## Reference data

The examples of real responses are under [samples/](reference/samples/).

The command to manually investigate router's endpoints are : 

```bash
export BBOX_EXPORTER_BOX_PASSWORD="[REDACTED]"
export BBOX_EXPORTER_BOX_URL="https://mabbox.bytel.fr"
# Prepare login
jar="$(mktemp)" && trap 'rm -f "$jar"' EXIT && \
  curl -kfsS -c "$jar" \
   --data-urlencode "password=${BBOX_EXPORTER_BOX_PASSWORD}" \
   --data 'remember=1' "${BBOX_EXPORTER_BOX_URL}/api/v1/login" >/dev/null
# Execute some commands   
curl -kfsS -b "$jar" "${BBOX_EXPORTER_BOX_URL}/api/v1/device" | jq
```

The binary can retrieve the current metric endpoint set plus the optional `wireless/7` endpoint pair, then compare saved responses against every internal profile. The default sample root is `reference/samples`; `--samples-dir` overrides it. Retrieval creates `<manufacturer>/<model>/<firmware>/` directories and writes one pretty-printed JSON file per successful endpoint. A later capture for the same identity replaces the prior endpoint files, including removing files for endpoints that failed during the new capture.

Compare all saved captures without contacting a router or supplying its password:

```sh
bbox-exporter-ng --compare-samples
```

Retrieve responses from the configured router, then compare every capture under the sample root:

```sh
export BBOX_EXPORTER_BOX_PASSWORD='set-locally'
bbox-exporter-ng --retrieve-samples --compare-samples
```

Use another sample root with `--samples-dir /path/to/samples`. In Docker, bind-mount a writable directory and set `BBOX_EXPORTER_SAMPLES_DIR` to its container path. Retrieval requires a reachable router and administrator password; comparison is offline. The comparison table includes each captured device identity and one row per internal profile. A profile is reported as `100% compatible` for that capture when its model matches, all current metric endpoints have valid JSON samples, normalization produces no warnings, and generated metrics pass validation. Firmware versions absent from the profile are explicitly marked unvalidated. Incompatible comparisons list missing or unrecognized samples, model mismatches, normalization warnings, and metric validation errors.

These checks establish compatibility with the captured responses only; they cannot prove behavior across other firmware revisions or router states. Captures can contain hostnames, MAC/IP addresses, and serial numbers, so keep sample directories private and review them before sharing or committing.


## Configuration and local testing

Provide configuration through `argweave`. The following values describe the local test setup; set the router password privately in the environment or a local, untracked secrets file:

```env
BBOX_EXPORTER_BOX_URL=https://mabbox.bytel.fr
BBOX_EXPORTER_BOX_PASSWORD=<set locally; do not commit>
BBOX_EXPORTER_FALLBACK_ADDRESS=192.168.1.254
BBOX_EXPORTER_TLS_INSECURE=true
BBOX_EXPORTER_METRICS_ADDRESS=0.0.0.0:9100
BBOX_EXPORTER_METRICS_PATH=/metrics
BBOX_EXPORTER_JSON_PATH=/json
BBOX_EXPORTER_SCRAPE_TIMEOUT=60s
BBOX_EXPORTER_POLL_INTERVAL=60s
BBOX_EXPORTER_IDLE_TIMEOUT=5m
BBOX_EXPORTER_DEMAND_DRIVEN=true
BBOX_EXPORTER_ENDPOINT_CONCURRENCY=2
```

`BBOX_EXPORTER_TLS_INSECURE` controls certificate verification for the exporter's outbound connection to the router; it does not configure TLS for incoming metrics requests. Use it only for controlled local testing with a router certificate that cannot be verified. Traefik handles TLS for incoming requests. Never put router passwords or other credentials in tracked files, logs, or generated configuration output.

The exporter checks the Bbox hostname at startup. By default, it uses normal DNS resolution. If that startup lookup fails, it uses `BBOX_EXPORTER_FALLBACK_ADDRESS` (default `192.168.1.254`); an empty fallback disables this behavior and makes startup fail when DNS is unavailable.

`BBOX_EXPORTER_ADDRESS_OVERRIDE` has different behavior: when set, it always forces connections to the Bbox hostname to use that IP, bypassing DNS, even if DNS works. It takes precedence over the fallback. In both cases the configured hostname is retained for HTTP and TLS. DNS is checked only at startup, so the fallback does not take over if DNS starts failing later; use the explicit address override to avoid DNS dependence entirely.

`BBOX_EXPORTER_PROFILE` can force a known profile; the initial supported ID is `sagemcom-fast5688b-25.1.22`. Otherwise, the exporter detects a profile from the router response.

Run real tests against the authorized test router when it is reachable. Keep fixture-based tests as well, so model profiles and malformed or partial API responses can be tested without router access. Do not expose credentials in test output.


## Docker deployment

The Docker image is the primary distribution method. It builds the Go executable in a build stage and runs it in a minimal, non-root runtime image. Its Docker healthcheck probes `http://127.0.0.1:9100/readyz` for HTTP 200 without triggering router polling; it checks exporter liveness, not router connectivity. If the HTTP listener is changed so that this URL is no longer reachable, override the container healthcheck to use the new address and port. Tagged GitHub releases also attach standalone binaries for Linux, macOS, and Windows on amd64 and arm64, and publish a Linux amd64 image to `ghcr.io/sr-g/bbox-exporter-ng` with version and `latest` tags. The Compose file runs only the exporter and attaches it to an existing external Traefik network; it does not publish a host port or start a Traefik instance. Configure Traefik, including its entrypoint and certificate resolver, in the proxy deployment.

Create a local `.env` file (do not commit it) with the router password and deployment settings. At minimum, set `BBOX_EXPORTER_BOX_PASSWORD` and `TRAEFIK_HOST`. Set `TRAEFIK_NETWORK` if the external network is not named `traefik`; `TRAEFIK_ENTRYPOINT` defaults to `websecure`.

```sh
docker compose up --build -d
docker compose logs -f bbox-exporter
docker compose down
```

The `Makefile` also provides development and container targets. Run `make help` to list them.


## Configuration reference

<!-- weavedoc:start -->
| Long | Env | Default | Behavior | Description |
| --- | --- | --- | --- | --- |
| `--box-url` | `BBOX_EXPORTER_BOX_URL` | `https://mabbox.bytel.fr` | - | Base URL of the Bbox API. |
| `--box-password` | `BBOX_EXPORTER_BOX_PASSWORD` | - | secret | Administrator password for the Bbox. |
| `--address-override` | `BBOX_EXPORTER_ADDRESS_OVERRIDE` | - | - | Force connections to the Bbox hostname to use this IP address without DNS lookup. Overrides fallback address. |
| `--fallback-address` | `BBOX_EXPORTER_FALLBACK_ADDRESS` | `192.168.1.254` | - | Use this IP only when the Bbox hostname cannot be resolved at startup. Empty disables fallback. |
| `--tls-insecure` | `BBOX_EXPORTER_TLS_INSECURE` | `false` | - | Skip certificate verification for the outbound Bbox connection. |
| `--profile` | `BBOX_EXPORTER_PROFILE` | - | - | Optional explicit Bbox model profile ID. |
| `--samples-dir` | `BBOX_EXPORTER_SAMPLES_DIR` | `reference/samples` | - | Root directory for retrieving and comparing raw router samples. |
| `--retrieve-samples` | `BBOX_EXPORTER_RETRIEVE_SAMPLES` | `false` | - | Retrieve raw API responses from the router. |
| `--compare-samples` | `BBOX_EXPORTER_COMPARE_SAMPLES` | `false` | - | Compare saved responses against every internal profile. |
| `--metrics-address` | `BBOX_EXPORTER_METRICS_ADDRESS` | `0.0.0.0:9100` | - | HTTP listener address. |
| `--metrics-path` | `BBOX_EXPORTER_METRICS_PATH` | `/metrics` | - | Prometheus endpoint path. |
| `--json-path` | `BBOX_EXPORTER_JSON_PATH` | `/json` | - | JSON snapshot endpoint path. |
| `--auth-token` | `BBOX_EXPORTER_AUTH_TOKEN` | - | secret | Bearer token for HTTP endpoints. Empty disables authentication. |
| `--scrape-timeout` | `BBOX_EXPORTER_SCRAPE_TIMEOUT` | `60s` | - | Timeout for one router capture. |
| `--poll-interval` | `BBOX_EXPORTER_POLL_INTERVAL` | `60s` | - | Periodic router capture interval. |
| `--idle-timeout` | `BBOX_EXPORTER_IDLE_TIMEOUT` | `5m` | - | Pause polling after this much endpoint inactivity. |
| `--demand-driven` | `BBOX_EXPORTER_DEMAND_DRIVEN` | `true` | - | Only poll while a metrics endpoint is recently requested. |
| `--endpoint-concurrency` | `BBOX_EXPORTER_ENDPOINT_CONCURRENCY` | `2` | - | Maximum concurrent requests against the BBOX Router endpoints. |
| `--mqtt-enabled` | `BBOX_EXPORTER_MQTT_ENABLED` | `false` | - | Publish Home Assistant MQTT discovery and sensor states. |
| `--mqtt-broker` | `BBOX_EXPORTER_MQTT_BROKER` | `tcp://localhost:1883` | - | MQTT broker URL using tcp or ssl. |
| `--mqtt-username` | `BBOX_EXPORTER_MQTT_USERNAME` | - | - | MQTT broker username. |
| `--mqtt-password` | `BBOX_EXPORTER_MQTT_PASSWORD` | - | secret | MQTT broker password. |
| `--mqtt-device-id` | `BBOX_EXPORTER_MQTT_DEVICE_ID` | `bbox` | - | Stable unique identifier for this Bbox on the MQTT broker. |
| `--mqtt-discovery-prefix` | `BBOX_EXPORTER_MQTT_DISCOVERY_PREFIX` | `homeassistant` | - | Home Assistant MQTT discovery prefix. |
<!-- weavedoc:end -->

## CLI help reference

<!-- weavehelp:start -->
```shell
bbox-exporter-ng dev

USAGE:
    bbox-exporter-ng [OPTIONS]

OPTIONS:
    COLLECTION:
        --demand-driven                                  Only poll while a metrics endpoint is recently requested. [env: BBOX_EXPORTER_DEMAND_DRIVEN] [default: true]
        --endpoint-concurrency <ENDPOINT_CONCURRENCY>    Maximum concurrent requests against the BBOX Router endpoints. [env: BBOX_EXPORTER_ENDPOINT_CONCURRENCY] [default: 2]
        --idle-timeout <IDLE_TIMEOUT>                    Pause polling after this much endpoint inactivity. [env: BBOX_EXPORTER_IDLE_TIMEOUT] [default: 5m]
        --poll-interval <POLL_INTERVAL>                  Periodic router capture interval. [env: BBOX_EXPORTER_POLL_INTERVAL] [default: 60s]
        --scrape-timeout <SCRAPE_TIMEOUT>                Timeout for one router capture. [env: BBOX_EXPORTER_SCRAPE_TIMEOUT] [default: 60s]

    HTTP:
        --auth-token <AUTH_TOKEN>                        Bearer token for HTTP endpoints. Empty disables authentication. [env: BBOX_EXPORTER_AUTH_TOKEN] [secret]
        --json-path <JSON_PATH>                          JSON snapshot endpoint path. [env: BBOX_EXPORTER_JSON_PATH] [default: /json]
        --metrics-address <METRICS_ADDRESS>              HTTP listener address. [env: BBOX_EXPORTER_METRICS_ADDRESS] [default: 0.0.0.0:9100]
        --metrics-path <METRICS_PATH>                    Prometheus endpoint path. [env: BBOX_EXPORTER_METRICS_PATH] [default: /metrics]

    MQTT:
        --mqtt-broker <MQTT_BROKER>                      MQTT broker URL using tcp or ssl. [env: BBOX_EXPORTER_MQTT_BROKER] [default: tcp://localhost:1883]
        --mqtt-device-id <MQTT_DEVICE_ID>                Stable unique identifier for this Bbox on the MQTT broker. [env: BBOX_EXPORTER_MQTT_DEVICE_ID] [default: bbox]
        --mqtt-discovery-prefix <MQTT_DISCOVERY_PREFIX>  Home Assistant MQTT discovery prefix. [env: BBOX_EXPORTER_MQTT_DISCOVERY_PREFIX] [default: homeassistant]
        --mqtt-enabled                                   Publish Home Assistant MQTT discovery and sensor states. [env: BBOX_EXPORTER_MQTT_ENABLED] [default: false]
        --mqtt-password <MQTT_PASSWORD>                  MQTT broker password. [env: BBOX_EXPORTER_MQTT_PASSWORD] [secret]
        --mqtt-username <MQTT_USERNAME>                  MQTT broker username. [env: BBOX_EXPORTER_MQTT_USERNAME]

    ROUTER:
        --address-override <ADDRESS_OVERRIDE>            Force connections to the Bbox hostname to use this IP address without DNS lookup. Overrides fallback address. [env: BBOX_EXPORTER_ADDRESS_OVERRIDE]
        --box-password <BOX_PASSWORD>                    Administrator password for the Bbox. [env: BBOX_EXPORTER_BOX_PASSWORD] [secret]
        --box-url <BOX_URL>                              Base URL of the Bbox API. [env: BBOX_EXPORTER_BOX_URL] [default: https://mabbox.bytel.fr]
        --fallback-address <FALLBACK_ADDRESS>            Use this IP only when the Bbox hostname cannot be resolved at startup. Empty disables fallback. [env: BBOX_EXPORTER_FALLBACK_ADDRESS] [default: 192.168.1.254]
        --profile <PROFILE>                              Optional explicit Bbox model profile ID. [env: BBOX_EXPORTER_PROFILE]
        --tls-insecure                                   Skip certificate verification for the outbound Bbox connection. [env: BBOX_EXPORTER_TLS_INSECURE] [default: false]

    SAMPLES:
        --compare-samples                                Compare saved responses against every internal profile. [env: BBOX_EXPORTER_COMPARE_SAMPLES] [default: false]
        --retrieve-samples                               Retrieve raw API responses from the router. [env: BBOX_EXPORTER_RETRIEVE_SAMPLES] [default: false]
        --samples-dir <SAMPLES_DIR>                      Root directory for retrieving and comparing raw router samples. [env: BBOX_EXPORTER_SAMPLES_DIR] [default: reference/samples]

    -h, --help                                           Print help information
    -V, --version                                        Print version information
    -c, --config <PATH>                                  Path to a JSON or TOML config file (auto-detected from the binary name if omitted)
        --print-config                                   Print the resolved configuration as JSON
```
<!-- weavehelp:end -->

## TO-DOs

Ideas for future evolutions 

- [ ] Have external configuration files about JSON mappings between BBOX API and internal unmarshalling (doable to some extent)


## Developement

### Local development

Use the Go toolchain declared in `go.mod`:

```sh
make build
make binaries
make test
make vet
make generate
```

Run `bbox-exporter-ng --help` to see CLI flags. `--print-config` prints the resolved configuration with secret values redacted.

### Release

Pushing a `v`-prefixed tag triggers the release workflow:

```bash
VERSION="0.0.2"
git switch master
git pull --ff-only origin master
git tag -a "v${VERSION}" -m "Release v${VERSION}"
git push origin "v${VERSION}"
```
