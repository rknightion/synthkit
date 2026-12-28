# SNMP exporter

The `snmp_exporter` integration models one Prometheus target scrape each minute.
All blocks use [snmp_exporter v0.30.1 target relabelling](https://github.com/prometheus/snmp_exporter/blob/v0.30.1/README.md#prometheus-configuration).
Prometheus assigns the configured `job` (default `snmp`) and the polled device
as `instance`. The topology exporter uses that ID as `device_id` instead.
These are substrate metrics. No blueprint label, logs or native OTLP.
The following projections specify names and dimensions. Traffic, walk sizes,
timings and electrical loads are synthetic operating assumptions.

## Target reports [slug: snmp-target]

[Prometheus v3.12.0 scrape reports](https://github.com/prometheus/prometheus/blob/v3.12.0/scrape/scrape.go#L1915-L1940)
supply both names. One report covers all selected modules. A timeout or
SNMPv3 authentication rejection produces only these two samples with `up=0`.
The exporter sends an invalid metric to signal a gather error, so there is
no successful `snmp_error` sample or fabricated reason label.

```yaml signals
family: snmp_target
scope: substrate
sink: promrw
labels:
  job: scrape job
  instance: device ID
metrics:
  - {root: up, type: gauge, unit: bool, v: ok}
  - {root: scrape_duration_seconds, type: gauge, unit: seconds, v: ok}
```

## Completed walks [slug: snmp-walk]

[Collector v0.30.1](https://github.com/prometheus/snmp_exporter/blob/v0.30.1/collector/collector.go#L346-L400)
defines the five gauges and the `module` label. Packet counts are per scrape.
Returned protocol data units include walked objects outside this projection.
The serial model adds module processing and HTTP overhead to walk time.

```yaml signals
family: snmp_scrape
scope: substrate
sink: promrw
labels:
  job: scrape job
  instance: device ID
  module: if_mib|infrapower_pdu
metrics:
  - {root: snmp_scrape_walk_duration_seconds, type: gauge, unit: seconds, v: ok}
  - {root: snmp_scrape_duration_seconds, type: gauge, unit: seconds, v: ok}
  - {root: snmp_scrape_packets_sent, type: gauge, unit: count, v: ok}
  - {root: snmp_scrape_packets_retried, type: gauge, unit: count, v: ok}
  - {root: snmp_scrape_pdus_returned, type: gauge, unit: count, v: ok}
```

## Interfaces [slug: snmp-if]

The [generated if_mib module](https://github.com/prometheus/snmp_exporter/blob/v0.30.1/snmp.yml#L22938-L23530)
pins the names, index, types and three string lookups. The [exporter example](https://github.com/prometheus/snmp_exporter/blob/v0.30.1/README.md#mapping)
shows the resulting counter without a suffix. This subset models healthy links
(`ifOperStatus=1`, zero errors), with cumulative traffic through missed polls.

```yaml signals
family: if_mib
scope: substrate
sink: promrw
labels:
  job: scrape job
  instance: device ID
  ifIndex: one-based interface number
  ifAlias: interface alias
  ifDescr: interface description
  ifName: interface name
metrics:
  - {root: ifHCInOctets, type: counter, unit: bytes, v: ok}
  - {root: ifHCOutOctets, type: counter, unit: bytes, v: ok}
  - {root: ifInErrors, type: counter, unit: count, v: ok}
  - {root: ifOutErrors, type: counter, unit: count, v: ok}
  - {root: ifOperStatus, type: gauge, unit: enum, v: ok}
```

## InfraPower PDU [slug: snmp-pdu]

The [generated infrapower_pdu module](https://github.com/prometheus/snmp_exporter/blob/v0.30.1/snmp.yml#L23734-L23812)
pins the index, lookups and three readings. Its [generator overrides](https://github.com/prometheus/snmp_exporter/blob/v0.30.1/generator/generator.yml#L1021-L1061)
convert tenths of volts and amps to decimal values. The active power string
represents hundred-thousandths of a kilowatt. Moving the decimal point two
places left yields watts. The model uses one single-phase PDU per target.

```yaml signals
family: infrapower_pdu
scope: substrate
sink: promrw
labels:
  job: scrape job
  instance: device ID
  pduIndex: "1"
  pduName: device ID
  pduLocation: declared location
metrics:
  - {root: pduMainLoadVoltage, type: gauge, unit: volts, v: ok}
  - {root: pduMainLoadAmp, type: gauge, unit: amperes, v: ok}
  - {root: pduMainActivePower, type: gauge, unit: watts, v: ok}
```

### Rack feeds

With GPU pool selection, one sourced `infrapower_pdu` walk per declared
meter uses the same [v0.30.1 readings and lookups](https://github.com/prometheus/snmp_exporter/blob/v0.30.1/snmp.yml#L23734-L23812).
Both `instance` and `pduName` take the equipment name. The rack key supplies
`pduLocation`. One feed meters the full rack. Two split its active power
equally at baseline. Watts round to hundredths and amps to tenths, using
230 V and a synthetic power factor of 0.95. The [rack example](../e2e/fixtures/rackfacility.yaml)
has two meters, each with three readings and seven scrape samples per minute.

The `pdu_near_limit` scenario transfers existing load towards one feed,
up to 95% of an illustrative 32 A rating when the rack draws enough power.
The two incoming feeds model separate branches. There are no circuit-table
objects or additional labels. See [SK-135](../cantfind.md) for those gaps.
