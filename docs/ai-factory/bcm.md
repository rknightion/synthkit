---
kind: reference
reader: user
---

# Base Command Manager telemetry

Use `integrations.bcm` to model a CMDaemon exporter on one synthetic head node.
You can distinguish a failed scrape from a compute node outage or a cooling
alert. Synthkit opens no connection and needs no certificate.

## Select compute nodes

Add this block to a blueprint with a [GPU pool](fixture.md) named `compute`.
The [mixed cooling example](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/bcm.yaml)
declares the complete topology.

```yaml
integrations:
  bcm:
    gpu_pools: [compute]
    head_node: head-a
```

Give each enabled exporter a unique lowercase hostname. Its scrape identity
is `head-a:8081` in this example. Selected liquid racks need distinct names,
even across sites, because the rack series has no site label. Adding BCM leaves
cluster collection settings unchanged.

## Model failures

Use the following modes in [incidents](../incidents.md) or through live control.

| Mode | Target | Effect |
|---|---|---|
| `bcm_node_down` | Node, such as `node:worker-0000` | BCM reports the node down and stops reporting its load and blocked process count. Other consumers keep their own state. |
| `gpu_node_drain` | Node, rack or compute tray | The shared drain also appears as node loss in BCM. |
| `gpu_cooling_fault` | Rack or liquid rack cooling distribution unit | Affected nodes raise alerts while leak detectors keep their current state. |
| `gpu_leak_detected` | Liquid rack or its cooling distribution unit | Affected detectors and the rack count rise. Air racks have no leak readings. |
| `bcm_certificate_expired` | Any selected rack | The rack identifies the exporter. The whole scrape fails, including nodes in other racks. |

Check `up{job="external-bcmexporter"}` first. A zero with missing management
metrics means the simulated scrape failed. Clear the certificate failure to
restore readings on the next minute tick. For a healthy scrape, inspect
`devicestatus` and `alertlevel` by hostname.

The [signal contract](https://github.com/rknightion/synthkit/blob/main/signals/bcm.md)
distinguishes vendor examples from projected labels and synthetic values.
The lowercase `loadone` and `blockedprocesses` names and the alert count label
are projections from documented per-node samples. The exporter units for
memory readings remain unconfirmed, so BCM omits them. It also emits no
service logs or separate health check results.

## Forward synthetic alerts

Set `forward_alerts: true` under `integrations.bcm` to write Alertmanager
webhook JSON to Loki. The default is off. This option never contacts a
webhook receiver. Select a [complete NVL72 rack](nvlink.md) and use the
[forwarding example](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/forward-alerts.yaml)
to try both faults.

* Target `gpu_leak_detected` at the liquid rack `rack:lab/east` for a
  critical `RedfishEventNotification`.
* Target `gpu_nvlink_degraded` at `domain:lab/west/default` for a
  `PortDegradationLinkErrors` warning.

Query `{job=~"webhook-gateway|port_metrics_deviation"} | json` in Loki.
The stream instance identifies the exporter. The alert's `labels.instance`
identifies the affected fixture target. Each active minute produces one
firing snapshot per affected target. Clearing a fault stops its snapshots.
A failed BCM scrape leaves forwarding available. CDU, partition and tray
targets alone produce no notifications. See the
[alert contract](https://github.com/rknightion/synthkit/blob/main/signals/nvlink.md#forwarded-alerts)
for the synthetic assumptions and missing recovery data.
