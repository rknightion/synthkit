---
kind: reference
reader: user
description: Select Cumulus switch telemetry and model faults on a Spectrum-X Ethernet fabric.
---

# Spectrum-X fabric telemetry

Use `integrations.spectrumx` to observe the leaf and spine switches in
[GPU fabrics](fixture.md). The
[offline example](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/spectrumx.yaml)
connects compute and storage NICs to a frontend leaf. Two training NICs each
use a separate backend rail leaf with an uplink to a shared spine.

```yaml
integrations:
  spectrumx:
    gpu_fabrics: [frontend-a, backend-a]
    path: direct
```

Select fabrics explicitly. Each switch must be a `leaf` or `spine` with
`vendor: NVIDIA`, `os_version: Cumulus Linux 5.16` and physical ports named
`swp1`, `swp2` and so on. The integration consumes the resolved topology
without requiring SNMP or enabling cluster emission.

Choose one metric path for all selected fabrics. `direct` sends native switch
gauges. `netq` sends only the nine switch names on the NetQ 5.3 default
whitelist, including three available on both fabrics. Whether a real external
TSDB export applies this filter remains unverified. Both choices send
[syslog](syslog.md) separately to Loki. The
[signal reference](https://github.com/rknightion/synthkit/blob/main/signals/fabric.md)
lists every gauge and the limits of the published examples.

## Fault targets

| Mode | Example target | What changes |
|---|---|---|
| `spectrumx_link_flap` | `port:frontend-a/frontend-leaf-a/swp3` | Carrier drops until recovery. A switch link also loses its BGP neighbour. |
| `spectrumx_optic_degradation` | `port:backend-a/backend-leaf-b/swp1` | Voltage falls and symbol errors accumulate. |
| `gpu_backend_congestion` | `switch:backend-a/backend-leaf-a` | Pause, queue occupancy, discards and ECN rise on that rail. A backend port or fabric also works. |
| `spectrumx_psu_failure` | `switch:backend-a/backend-spine` | The PSU fan reports a bad state. |
| `spectrumx_fan_failure` | `switch:frontend-a/frontend-spine` | The first fan tray reports a bad state. |
| `spectrumx_netq_outage` | `fabric:backend-a` | NetQ stops forwarding this fabric. Other fabrics continue. |

Faults apply to the named observation point. A switch fault leaves the remote
end of a link unchanged. Syslog reports initial sensor state and transitions.
The first observation establishes a zero baseline for traffic totals. Later
samples use elapsed runner time and the current fault intensity for that
interval. Duplicate and earlier timestamps produce no observations. After an
outage the next sample includes traffic from the gap.

The model assumes symmetric traffic at 10% of link speed and a single lossless
traffic class. At full congestion, 1% of the interval is blocked, with 100 ECN
marks, ten received pauses and five sent pauses per second. These are synthetic
operating assumptions. No measured performance or buffer capacity is implied.
