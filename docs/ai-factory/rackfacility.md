---
description: Compare rack feed power, shelf watts and coolant heat, then simulate a pump failure, a leak or a heavily loaded feed.
kind: guide
reader: operator
---

# Rack power and liquid cooling

Start with the [complete HGX example](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/rackfacility.yaml).
Select every compute pool in the rack for each exporter. The example uses
one pool and two independent scrapes per minute, one from each integration.

```yaml
integrations:
  bcm:
    head_node: head-a
    gpu_pools: [hgx-pool-a]
  snmp_exporter:
    gpu_pools: [hgx-pool-a]
```

Under the rack's `facility_devices`, declare a `power_shelf` and, for liquid
cooling, a `cdu`. [BCM](bcm.md) projects both from documented GB200
measurables. Each has a distinct hostname. Multiple shelves share power
equally. Multiple CDUs share flow at the same supply and return temperatures.
Omitting the equipment leaves the existing node and leak readings unchanged.

For [SNMP](snmpexporter.md), declare one or two `pdu` devices with the sourced
`snmp` collection block in the example. Select `infrapower_pdu`. Keep the
standalone `devices` list separate from GPU selection. A partial rack
contributes no facility readings. The SNMP integration needs at least one
complete rack with a supported metered feed. Neither exporter contacts a device.

## Check the heat balance

Sum `pduMainActivePower` by `pduLocation`. Compare that number with the sum
of `rf_summary_metrics_power` for the same rack's shelves. Both read the
same load. Adding them together would count the rack twice.

In the example, eight GPUs at 700 W plus 776 W of host load, 200 W of
fixed rack overhead and 100 W for the CDU give 6,676 W. The liquid loop
removes 80% of that heat. Multiply the difference between
`cduliquidreturntemperature` and `cduliquidsupplytemperature` by the
flow in litres per second (`cduliquidflow` divided by 60), fluid density
and specific heat. With water at 1 kg/L and 4,180 J/(kg °C), expect about
5,341 W during full training.

## Exercise one fault at a time

| Mode | Example target | What to check |
|---|---|---|
| `gpu_cooling_fault` | `device:loop-a` | Loss of one redundant pump halves flow and raises supply temperature from 20 to 29 °C at full intensity. During training, [HGX DCGM](dcgm.md) reports 1,500 MHz instead of 1,980 MHz. |
| `gpu_leak_detected` | `rack:site-a/hgx-a` | Check `rf_leakdetector` by node and `deviceswithleaks` by rack. Flow stays steady. |
| `pdu_near_limit` | `feed:meter-a` | At full training load, `pduMainLoadAmp` rises to 30.4 A on the selected feed. The peer sheds the same watts. |

Clear each fault and check the next minute. A pump fault affects the whole
rack loop. The clock example applies only to the admitted H100 HGX profile.
NVL72 has no DCGM projection. The feed incident needs a pair and enough load.
Equal pressure on both feeds keeps the baseline split.

The [BCM contract](https://github.com/rknightion/synthkit/blob/main/signals/bcm.md)
identifies which names and labels are projected. [Building management](bms-spike.md)
is a separate collection path. No CDU SNMP walk, Modbus registers, pump
status code or cumulative energy readings are modelled here.
