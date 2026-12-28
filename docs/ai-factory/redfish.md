---
kind: reference
reader: user
---

# Redfish hardware health

Use `integrations.redfish` to follow a server fault from its iDRAC event to
chassis health and power. The integration simulates a poll every minute and
requires no network access or BMC credentials.

```yaml
integrations:
  redfish:
    gpu_pools: [hgx-pool-a]
    profile: idrac
    server_model: PowerEdge XE9680
    firmware_version: "7.00.00.00"
```

Select explicit [GPU pools](fixture.md) of eight-GPU H100 SXM HGX servers with
[driver 595.91.07 constraints](gpu-constraints.md). Supply the model and firmware
as strings. The default and only profile is `idrac`. A BMC override must agree
with Dell, iDRAC and the declared version when supplied. Leave SNMP and Modbus
collection settings off these BMCs.

The [worked fixture](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/redfish-hgx.yaml)
pairs Redfish with [DCGM](dcgm.md). Match the event's `device` to the metric's
`host`, then use the fixture node's BMC name to find its rack, server serial and
DCGM hostname. The chassis reading includes power for the host and all GPUs.
Compare it with the sum of `DCGM_FI_DEV_POWER_USAGE` on that host at the same time.

## Faults

Target the `gpu_node` axis, for example `node:hgx-node-0000`. A positive intensity
activates the fault. Check `redfish_health == 1` for the affected component.

| Mode | What you see |
|---|---|
| `redfish_psu_failure` | Supply, chassis and system turn critical. Loki receives PSU0003. |
| `redfish_fan_failure` | Fan, chassis and system turn critical. |
| `redfish_drive_fault` | Disk and system turn critical. Loki receives PDR1001. |
| `redfish_unreachable` | `redfish_up` falls to zero. Only poll status and response duration remain. |

A sustained power supply or drive fault sends one [syslog](syslog.md) event at onset.
Fan faults emit health metrics without an event. Recovery clears the health state
and allows a new onset. A failed API poll leaves remote syslog
independent. Shared cooling faults raise inlet temperature. See the
[signal contract](https://github.com/rknightion/synthkit/blob/main/signals/redfish.md)
for the modelled inventory subset and event provenance.
