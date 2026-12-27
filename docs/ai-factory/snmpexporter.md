---
description: Model interface traffic, rack power and failed SNMP polls by target.
kind: reference
reader: user
---

# SNMP exporter

Use `integrations.snmp_exporter` for per-device Prometheus metrics. Each device
gets one simulated scrape per minute. No SNMP connection or credentials are
needed. This example shares a switch with the topology exporter and meters a
rack power distribution unit (PDU).

```yaml
integrations:
  network_topology:
    instance: discovery:9100
    devices:
      - {id: &leaf leaf-01, vendor: arista, os_version: 4.36.0F, site: lab}
  snmp_exporter:
    devices:
      - {id: *leaf, modules: [if_mib], interfaces: 2}
      - {id: pdu-01, modules: [infrapower_pdu], location: rack-01}
```

The YAML anchor declares the switch ID once. Look for
`network_topology_device_info{instance="discovery:9100",device_id="leaf-01"}`
and `ifHCInOctets{job="snmp",instance="leaf-01"}`. Discovery reports the
exporter endpoint as its instance. SNMP reports the device itself. Each
SNMP job and device ID pair must be unique across loaded blueprints.
The job defaults to `snmp`. Environment fan-out is unavailable.

## Choose modules

* `if_mib` reports cumulative incoming and outgoing octets, packet errors
  and operational status. Set `interfaces` to the number of simulated ports
  (1 to 128, default 1). Use `8 * rate(ifHCInOctets[5m])` for bits per second.
* `infrapower_pdu` requires `location` and reports volts, amps and active
  power in watts. Use `pduMainActivePower` for rack load.

A device can select both modules. Each module has separate walk and scrape
durations, packet counts and returned object counts. Only the collection
metrics have a `module` label. See the [signal reference](https://github.com/rknightion/synthkit/blob/main/signals/snmpexporter.md)
for the full projection. This profile excludes cooling, CPU and memory.

## Model a failed poll

```yaml
incidents:
  - {kind: snmp_unreachable, target: leaf-01, at: "12:00", for: 5m}
```

An unreachable target times out after ten seconds. A `snmp_v3_auth_failure`
returns quickly. Both leave only `up=0` and `scrape_duration_seconds` for
the affected device. A `snmp_slow_walk` increases walk time while the scrape
succeeds. These incidents affect polling independently of topology discovery.
