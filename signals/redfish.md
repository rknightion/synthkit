# Redfish BMC telemetry [slug: redfish]

The contract follows [sapcc/redfish-exporter at cec3d798521034113c5305b26d8cbf177555f33b](https://github.com/sapcc/redfish-exporter/tree/cec3d798521034113c5305b26d8cbf177555f33b).
This maintained exporter has a [per-endpoint reference](https://github.com/sapcc/redfish-exporter/blob/cec3d798521034113c5305b26d8cbf177555f33b/docs/redfish-metrics-reference.md)
and public collectors that settle exact label spelling, component identity and health codes.
The revision fixes fan label handling. The contract covers a subset of its Prometheus
samples. Inventory values and timings are synthetic.

## Scrape inventory

```yaml signals
family: redfish
scope: substrate
sink: promrw
labels:
  host: <BMC name>
metrics:
  - {root: redfish_up, type: gauge, unit: bool, v: ok}
  - {root: redfish_response_duration_seconds, type: gauge, unit: seconds, v: ok}
  - {root: redfish_health_scrape_duration_seconds, type: gauge, unit: seconds, v: ok}
  - {root: redfish_firmware_scrape_duration_seconds, type: gauge, unit: seconds, v: ok}
  - {root: redfish_performance_scrape_duration_seconds, type: gauge, unit: seconds, v: ok}
  - {root: redfish_powerstate, type: gauge, unit: bool, v: ok}
  - {root: redfish_power, type: gauge, unit: watts, v: ok}
  - {root: redfish_temperature, type: gauge, unit: celsius, v: ok}
  - {root: redfish_health, type: gauge, unit: status, v: ok}
  - {root: redfish_firmware, type: gauge, unit: info, v: ok}
```

[Collector](https://github.com/sapcc/redfish-exporter/blob/cec3d798521034113c5305b26d8cbf177555f33b/collector.py)
emits availability (1 for success, 0 on failure) and elapsed response seconds with
only `host`. A timeout uses the default ten seconds. Only these two samples survive
a failed poll in this subset. All remaining samples add `server_manufacturer`,
`server_model` and `server_serial`. The three scrape durations are seconds per
endpoint. The powered-on server has power state 1.

| Sample | Further labels and values |
|---|---|
| [Power](https://github.com/sapcc/redfish-exporter/blob/cec3d798521034113c5305b26d8cbf177555f33b/collectors/performance_collector.py) | `type=PowerConsumedWatts`, `id=0` for one chassis power control. The node operating point includes GPU watts and host overhead. |
| Temperature | `type=Inlet` in Celsius, modelled from ambient and the shared cooling rise. |
| [Installed firmware](https://github.com/sapcc/redfish-exporter/blob/cec3d798521034113c5305b26d8cbf177555f33b/collectors/firmware_collector.py) | `item_name`, `item_id`, `item_manufacturer`, `serial`, `version`. Value 1. |
| [Health](https://github.com/sapcc/redfish-exporter/blob/cec3d798521034113c5305b26d8cbf177555f33b/collectors/health_collector.py) | `device_type` is `system`, `chassis`, `powersupply`, `fan` or `disk`. All have `device_name`, `id`, `serial`. System uses `summary` for both name and ID. OK is 0 and critical is 1. |
| Supply health | Adds `device_model`. |
| Drive health | Adds `controller_id` (from the collector's `get_disk_labels`), `disk_type`, `device_manufacturer`, `disk_model`, `disk_capacity` in bytes and `disk_protocol`. |

The exporter uses `n/a` for absent component serials. The node serial remains
separate. The performance collector gives the temperature family unit `Celsius`
but calls `add_sample("redfish_temperature", ...)`. The
[Python client 0.23.1 text writer](https://github.com/prometheus/client_python/blob/v0.23.1/prometheus_client/exposition.py#L279-L326)
prints the sample name. The reference's `redfish_temperature_Celsius` is the family
name, so queries use `redfish_temperature`.

## Events

The public [KREONET examples](https://wiki.kreonet.net/x/goBlB) show priority
171 and the exact PSU0003 and PDR1001 critical system health messages.
[NXLog's iDRAC example](https://docs.nxlog.co/integrations/misc/dell-idrac.html)
corroborates the field order of Severity, Category, MessageID and Message.
Both are third-party examples, without a verified firmware binding. The decoded
legacy syslog path keeps those fields in the message text. The shared
[syslog contract](logs.md#shared-received-syslog-renderer-slug-logs-syslog)
owns Loki assignments `site`, `device` and `source_type`, taken here from fixture
site, BMC name and the fixed profile name. No header fields are inferred.
