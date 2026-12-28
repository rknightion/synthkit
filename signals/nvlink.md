# NVLink domain health through BCM

## NetQ counts [slug: nvlink]

[Mission Control 2.3.1][exporter] shows the exact metric names, labels and
parameter values below in the BCM exporter output for NetQ. Synthkit models
the current counts as gauges. The example omits Prometheus type declarations.
The [BCM scrape contract](bcm.md) supplies the Prometheus target labels
`job` and `instance`, the one-minute interval and the scrape failure behaviour.

The four inventory counts have no `parameter`. The other four gauges emit one
row for each listed parameter, including zero counts. Every row uses
`base_type="Partition"` and `name="base"`. This is the BCM partition.
A fixture NVLink partition can scope a fault but adds no wire label.

```yaml signals
family: nmxm
scope: substrate
sink: promrw
labels:
  job: external-bcmexporter
  instance: "<head_node>:8081"
  base_type: Partition
  name: base
metrics:
  - {root: nmxm_chassis_count, type: gauge, unit: count, v: ok}
  - {root: nmxm_compute_nodes_count, type: gauge, unit: count, v: ok}
  - {root: nmxm_gpus_count, type: gauge, unit: count, v: ok}
  - {root: nmxm_switch_nodes_count, type: gauge, unit: count, v: ok}
```

```yaml signals
family: nmxm
scope: substrate
sink: promrw
labels:
  job: external-bcmexporter
  instance: "<head_node>:8081"
  base_type: Partition
  name: base
  parameter: <health category below>
metrics:
  - {root: nmxm_domain_health_count, type: gauge, unit: count, v: ok}
  - {root: nmxm_compute_health_count, type: gauge, unit: count, v: ok}
  - {root: nmxm_gpu_health_count, type: gauge, unit: count, v: ok}
  - {root: nmxm_switch_health_count, type: gauge, unit: count, v: ok}
```

| Population | Parameters | Healthy count per rack |
|---|---|---|
| Domains | `healthy`, `degraded`, `unhealthy`, `unknown` | 1 |
| Compute nodes | `healthy`, `degraded`, `unhealthy`, `unknown` | 18 |
| GPUs | `healthy`, `degraded`, `degraded_bw`, `nonvlink`, `unknown` | 72 |
| Switch chips | `healthy`, `unhealthy`, `missing_nvlink`, `unknown` | 18 |

## Inventory and model assumptions

[BCM 11 Mission Control §7.2][hardware] specifies one GB200 NVL72 domain,
18 compute trays of four GPUs and nine switch trays of two chips. The model
counts one chassis per complete selected rack, one compute node per compute
tray and one switch node per switch tray. Switch health counts chips. This
interpretation agrees with the exporter example of seven chassis, 63 switch
nodes and 126 switch health entries. The [two-rack fixture][example] gives
2 chassis, 36 compute nodes, 144 GPUs and 18 switch nodes. It emits 21 NetQ
samples per scrape across eight names, plus 183 existing BCM samples.

[Incident effects](../docs/ai-factory/nvlink.md) are synthetic. Each member
occupies exactly one health category. A switch tray failure takes precedence
over GPU degradation in the same domain. Compute node loss changes compute
health independently of NVLink health. Inventory stays constant.

The hardware manual gives 144 switch-side ports per tray, or 1,296 per rack.
It does not establish which endpoints NetQ includes in `nmxm_ports_count`.
The exporter example gives 15,552 ports for seven chassis. Synthkit omits
this gauge, per-port measurements and allocation counts. See [SK-143 and
SK-126](../cantfind.md) for the evidence still needed.

[exporter]: https://docs.nvidia.com/mission-control/docs/2.3.1/systems-administration-guide/nvlink-management-software.md
[hardware]: https://docs.nvidia.com/base-command-manager/manuals/11/nvidia-mission-control-manual.pdf#page=64
[example]: ../e2e/fixtures/nvlink.yaml

## Forwarded alerts

With `integrations.bcm.forward_alerts: true`, complete selected NVL72 racks
also produce substrate Loki logs. The [offline fixture](../e2e/fixtures/forward-alerts.yaml)
has the same healthy metric inventory as the two-rack example and no idle
logs. Each active minute samples one firing notification per matching target.

[NetQ 5.2 Manage Alerts](https://docs.nvidia.com/networking-ethernet-software/cumulus-netq-52/NVLink-Management/Manage-Alerts/)
supplies the names, groups and severity choices. The fault mapping is a
simulation. NetQ's historical anomaly calculation and leak escalation rules
are outside the model.

| Targeted cause | alertname | job (alert group) | severity |
|---|---|---|---|
| Liquid rack leak | RedfishEventNotification | webhook-gateway | critical |
| Domain degradation modelled as link errors | PortDegradationLinkErrors | port_metrics_deviation | warning |

[NetQ 5.2 Redfish Telemetry](https://docs.nvidia.com/networking-ethernet-software/cumulus-netq-52/NVLink-Management/Redfish-Telemetry/)
shows `alertname`, the group as `job`, `sensor=LeakageDetectors`, and the
`event_type=Alert` and `message` leak annotations. The domain alert uses the
same group convention and empty annotations. The example omits severity.
We project the published level into the Alertmanager
[severity label](https://github.com/prometheus/alertmanager/blob/v0.28.1/template/template_test.go)
and use Prometheus [instance](https://github.com/prometheus/common/blob/v0.61.0/model/labels.go)
for the fixture rack or domain key. Only `job` and the [BCM instance](bcm.md)
are indexed. No endpoint, UID, port, device, URI or event UUID is inferred.

Alertmanager v0.28.1 defines the JSON body in
[Message](https://github.com/prometheus/alertmanager/blob/v0.28.1/notify/webhook/webhook.go)
and [Data and Alert](https://github.com/prometheus/alertmanager/blob/v0.28.1/template/template.go).
Version is the string `4`, `truncatedAlerts` is zero and both statuses are
`firing`. A synthetic root route groups by alert name and instance
([groupKey](https://github.com/prometheus/alertmanager/blob/v0.28.1/dispatch/dispatch.go)).
The receiver string uses the alert group. Both URL fields are empty.
The sole alert supplies all common labels and annotations, the sample
time as `startsAt`, a zero `endsAt` and the hexadecimal Prometheus
[label fingerprint](https://github.com/prometheus/common/blob/v0.61.0/model/signature.go).
These snapshots model neither repeat timers nor resolved notifications.
[SK-147](../cantfind.md) tracks deployment mappings and autonomous recovery.
