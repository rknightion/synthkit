---
kind: reference
reader: user
---

# NVLink domain health

Select all compute trays of a GB200 NVL72 rack in [Base Command Manager](bcm.md)
to include its NVLink health in the scrape. If the rack spans several
[GPU pools](fixture.md), include each pool. A partial rack keeps its selected
node readings but contributes no NVLink counts or incident targets. HGX and
PCIe nodes also stay outside these counts.

## Read the counts

The [two-rack example](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/nvlink.yaml)
uses one head node. The following query normally returns 2.

```promql
nmxm_domain_health_count{instance="head-a:8081",name="base",parameter="healthy"}
```

Each head node reports one set of counts across its complete racks. Group by
`instance` and `parameter` to compare exporters. The `name` label identifies
the BCM partition. It cannot identify an affected rack or NVLink partition.

## Model failures

Use these targets in [incidents](../incidents.md) or live control.

| Mode | Example target | Effect |
|---|---|---|
| `gpu_nvlink_degraded` | `domain:lab/east/default` | One domain moves from healthy to degraded. Its 72 GPUs become degraded. |
| `gpu_nvlink_degraded` | `partition:lab/east/default/default` | The owning domain becomes degraded. Only GPUs in this partition become degraded. |
| `gpu_nvswitch_tray_failure` | `tray:lab/west/nvswitch/3` | Two switch chips become unhealthy. The domain becomes degraded and all its GPUs move to `degraded_bw`, even during another degradation. |

A down compute node moves from healthy to unhealthy in the compute counts.
Clear a fault to restore the affected counts on the next successful scrape.
If `up` is zero, all NetQ counts disappear until the scrape recovers.

The [signal contract](https://github.com/rknightion/synthkit/blob/main/signals/nvlink.md)
explains the model and the port inventory limits. This integration emits no
per-port counters, NMX logs or native OTLP data.
