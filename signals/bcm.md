# NVIDIA Base Command Manager exporter

The `bcm` integration models a CMDaemon scrape. Prometheus Remote Write carries
substrate gauges without a blueprint label. The sources below identify the
documented versions. They do not establish a specific CMDaemon patch build.

## Scrape and series [slug: bcm]

[Mission Control 2.3.1 setup][setup] shows the HTTPS path `/exporter` on port
8081 and a parameterised physical node sample. [Observability][obs] identifies
the job `external-bcmexporter` and the names `devicestatus`, `alertlevel` and
`memorytotal`. [BCM 11 directives C.43 and C.44][directives] describe the disabled
exporter default and the default certificate requirement when enabled. This
integration represents an enabled exporter with certificate authentication.

Prometheus adds `job` and `instance` to each row. The latter uses the synthetic
head hostname and port 8081. See [target labels][targets] and [label names][labels].
The [scrape health gauge][health] is collector output. No HTTP request takes place.

| Gauge | Additional labels | Evidence and model |
|---|---|---|
| `up` | None | Prometheus v3.12.0 reports 1 on success and 0 on failure. |
| `devicestatus` | `hostname` | [BCM 11 enumeration][enum] maps DeviceStatus to this name, 0 up and 1 down. [Dashboard steps 4, 5 and 7][obs] query it and use the hostname legend. |
| `alertlevel` | `hostname`, `parameter="count"` | [Monitoring §10.2.3][alerts] shows Name AlertLevel, Parameter count and Cumulative no. Section 10.6.2.1 shows this count per node. Each active synthetic issue counts once. |
| `loadone` | `hostname` | Projected from [LoadOne][metrics], the one-minute load average. The quiet-node model uses the 0.04 example in [§10.6.2.1][alerts]. |
| `blockedprocesses` | `hostname` | Projected from [BlockedProcesses][metrics], a count of processes waiting for I/O. The same [node samples][alerts] show 0 processes. |
| `rf_leakdetector` | `base_type="Device"`, `category`, `hostname`, `type="PhysicalNode"`, `parameter="Chassis_0_LeakDetector_1_ColdPlate"` | [Leak example][leak] shows this gauge and value 0. The model uses 1 for detection and the [setup example][setup] category `default`. |
| `deviceswithleaks` | `base_type="Rack"`, `name` | [Leak example][leak] counts devices with a leak. The model counts selected affected nodes in this rack. |

These single-word gauge names have no wire prefix. The projected label sets
remain assumptions where the source omits a full sample.

```yaml signals
family: bcm
scope: substrate
sink: promrw
labels:
  job: external-bcmexporter
  instance: "<head_node>:8081"
  hostname: <node hostname>
metrics:
  - {root: devicestatus, type: gauge, unit: status, v: assumed}
  - {root: loadone, type: gauge, unit: load, v: assumed}
  - {root: blockedprocesses, type: gauge, unit: count, v: assumed}
```

```yaml signals
family: bcm
scope: substrate
sink: promrw
labels:
  job: external-bcmexporter
  instance: "<head_node>:8081"
  hostname: <node hostname>
  parameter: count
metrics:
  - {root: alertlevel, type: gauge, unit: count, v: assumed}
```

```yaml signals
family: bcm
scope: substrate
sink: promrw
labels:
  job: external-bcmexporter
  instance: "<head_node>:8081"
  base_type: Rack
  name: <rack name>
metrics:
  - {root: deviceswithleaks, type: gauge, unit: count, v: ok}
```

## Evidence for the projection

[Monitoring §10.6.2.1][alerts] shows the entity and parameter columns in
`samplenow -s UP` and a separate `samplenow` query for LoadOne. The selected
entity is the node hostname. The node rows distinguish the count parameter
from the maximum and sum variants. BlockedProcesses and LoadOne have no
parameter. The [setup output][setup] and [leak output][leak] show how a
physical node and a measurable parameter appear as `hostname` and `parameter`.
For example, the [GB200 measurable table][gb200] gives RF_LeakDetector a
chassis parameter and the leak output carries the same string in `parameter`.

The projection keeps those node and parameter identities. It follows the
[DeviceStatus mapping][enum] for lowercase names. The vendor examples establish
the two leak label sets directly. They do not show complete exposition lines
for the other node gauges. These omit `base_type`, `category` and `type`.
The projected rows support the documented node queries without claiming a
complete raw label inventory.

The [Grafana example][obs] shows `memorytotal` values without an exporter unit.
[Monitoring §10.2.3][alerts] gives human-readable MemoryFree values. Neither
establishes a raw byte scale. Both memory gauges are withheld.

## Synthetic behaviour

Each minute, a successful scrape emits one health sample, four samples per
healthy node, one detector per liquid-cooled node and one count per selected
liquid rack. The [mixed fixture](../e2e/fixtures/bcm.yaml) has 16 samples across
seven names. Air racks have neither leak series. The model extends the documented
GB200/GB300 leak example to synthetic liquid cooling. It makes no claim about
which sensors ship on other systems or which building management MQTT points
are exposed by CMDaemon.

Node loss removes the load and blocked process readings. Cooling trouble adds an alert without
a leak. A leak activates every selected detector in the affected rack. On client
certificate expiry, only `up=0` remains until the next successful scrape.
The [operator guide](../docs/ai-factory/bcm.md) lists the targets.
[SK-137](../cantfind.md) tracks projected fields, health checks, service logs
and cumulative measurements outside this profile.

[setup]: https://docs.nvidia.com/mission-control/docs/2.3.1/nmc-software-installation-guide/nmc-observability-stack-configuration.md
[obs]: https://docs.nvidia.com/mission-control/docs/2.3.1/systems-administration-guide/observability.md
[leak]: https://docs.nvidia.com/mission-control/docs/2.3.1/systems-administration-guide/leak-detection.md
[metrics]: https://docs.nvidia.com/base-command-manager/product-manuals/11/admin/metricshealthchecksactions.md
[alerts]: https://docs.nvidia.com/base-command-manager/product-manuals/11/admin/monitoring.md
[enum]: https://docs.nvidia.com/base-command-manager/product-manuals/11/developer/restapi.md
[directives]: https://docs.nvidia.com/base-command-manager/product-manuals/11/admin/cmdconf.md
[targets]: https://github.com/prometheus/prometheus/blob/v3.12.0/scrape/target.go
[labels]: https://github.com/prometheus/common/blob/v0.67.5/model/labels.go
[health]: https://github.com/prometheus/prometheus/blob/v3.12.0/scrape/scrape.go
[gb200]: https://docs.nvidia.com/base-command-manager/product-manuals/11/nvidia-mission-control/mcmetricshealthchecksactions.md

## Rack equipment projections

[BCM 11 Mission Control][gb200] documents these instantaneous measurables on
DGX GB200. The synthetic model also applies them to declared equipment on
other rack shapes. The [Mission Control 2.2.0 exporter setup][push] shows how
to select CDU points with `PushMonitoringDeviceStatusMetrics`. [Table 11.4][gb200]
gives a shelf power measurable with an explicit watt unit. It gives no scale
for the separate PSU input power total, which this model omits.

| Projected gauge | BCM 11 source | Value |
|---|---|---|
| `cduliquidflow` | Table 11.5, `CDULiquidFlow` | Secondary flow in litres per minute, divided equally among the rack's CDUs. |
| `cduliquidsupplytemperature` | Table 11.5, `CDULiquidSupplyTemperature` | Supply temperature in degrees Celsius. |
| `cduliquidreturntemperature` | Table 11.5, `CDULiquidReturnTemperature` | Return temperature in degrees Celsius. |
| `rf_summary_metrics_power` | Table 11.4, `RF_Summary_Metrics_Power` | Watts per shelf, assuming equal sharing and negligible conversion loss. |

```yaml signals
family: bcm
scope: substrate
sink: promrw
labels:
  job: external-bcmexporter
  instance: "<head_node>:8081"
  hostname: <CDU name>
metrics:
  - {root: cduliquidflow, type: gauge, unit: litres_per_minute, v: assumed}
  - {root: cduliquidsupplytemperature, type: gauge, unit: celsius, v: assumed}
  - {root: cduliquidreturntemperature, type: gauge, unit: celsius, v: assumed}
```

Each minute, the [DeviceStatus convention][enum] supplies lowercase spellings.
The [device example][setup] supplies the projected `hostname` label, here the
facility device name. The only other labels are the same `job` and `instance`
as the node scrape. Only complete selected racks contribute these readings.
CDU readings require liquid cooling. The [rack example](../e2e/fixtures/rackfacility.yaml)
adds four samples. [SK-145](../cantfind.md) tracks raw exposition and the
conflict between table 11.5 and the [MQTT v2 status definition][mqtt].
The simulation models pump loss through flow, supply temperature and rack
alerts. It emits neither a status code nor an energy counter.

[push]: https://docs.nvidia.com/mission-control/docs/2.2.0/nmc-software-installation-guide/nmc-observability-stack-configuration
[mqtt]: https://docs.nvidia.com/pdf/BCM-MQTT-Point%20Interface-Specification.pdf
