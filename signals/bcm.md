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
| `devicestatus` | Device | [BCM 11 enumeration][enum] maps DeviceStatus to this name, 0 up and 1 down. |
| `alertlevel` | Device, `parameter="count"` | [BCM 11 measurables][metrics] and [monitoring §10.2.8][alerts] define the count variant. Each active synthetic issue counts once. |
| `memorytotal` | Device | [MemoryTotal][metrics] represents system memory. The model uses declared node capacity in bytes. |
| `memoryfree` | Device | Projected lowercase spelling of [MemoryFree][metrics]. The model assumes half of system memory is free. |
| `rf_leakdetector` | Device, `parameter="Chassis_0_LeakDetector_1_ColdPlate"` | [Leak example][leak] shows this gauge and value 0. The model uses 1 for detection. |
| `deviceswithleaks` | `base_type="Rack"`, `name` | [Leak example][leak] counts devices with a leak. The model counts selected affected nodes in this rack. |

Device means `base_type="Device"`, `type="PhysicalNode"`, `category="default"`
and `hostname` from the GPU fixture. The setup example shows these labels on
`writetime_total`. The leak example shows the detector labels with another
category. Reusing the device labels, omitting an absent parameter, representing
the count variant with `parameter` and using byte gauges are projections.
Only the two leak rows have complete exporter examples here. The lowercase
projection follows the documented DeviceStatus mapping. No cumulative metric
is inferred from it.

## Synthetic behaviour

Each minute, a successful scrape emits one health sample, four samples per
healthy node, one detector per liquid-cooled node and one count per selected
liquid rack. The [mixed fixture](../e2e/fixtures/bcm.yaml) has 16 samples across
seven names. Air racks have neither leak series. The model extends the documented
GB200/GB300 leak example to synthetic liquid cooling. It makes no claim about
which sensors ship on other systems or which building management MQTT points
are exposed by CMDaemon.

Node loss removes both memory readings. Cooling trouble adds an alert without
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
