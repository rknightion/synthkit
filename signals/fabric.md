# Spectrum-X Ethernet fabric [slug: spectrumx]

[Cumulus Linux 5.16 Open Telemetry Export](https://docs.nvidia.com/networking-ethernet-software/cumulus-linux-516/Monitoring-and-Troubleshooting/Open-Telemetry-Export/)
is the source for every metric below. Its Static Label Format example puts the switch
name in resource attribute `net.host.name`. Each device has one resource with an
unnamed instrumentation scope. Samples are OTLP gauge doubles with `timeUnixNano`.
No start time, unit field, Prometheus metadata, gateway labels or static operator
labels are inferred. Units below describe values. Counter readings remain cumulative
even though the switch sends them as gauges.

## Attribute evidence

- Interface Statistics shows `interface` on operational state, errors, discards
  and octets. The bitmap values used here are 1 up and 2 down.
- Buffer Statistic Format shows string `tc` and `pg` with `interface` in the time
  since clear examples. This model applies the corresponding attribute shapes to
  occupancy and the Traffic Class and Priority Group counters. It uses class and
  group 3. Switch Priority names the pause counter without showing its dimension
  key. Only one priority is enabled, so the projection retains `interface` alone.
- The Environment Sensor examples supply `name` and `description` for PSU2 and
  Temp2. The fan uses the same sensor shape and the Fan1 identity from smond.
  Sensor state is 1 healthy and 3 bad. The Transceiver example associates string
  `port` and `name` with voltage. Here physical swpN maps to N and transceiverN.
- These are projections of the published examples. No complete capture of the
  optional attributes, exporter metadata or scope was available. The sample
  timestamp comes from the runner. No resource has a path or blueprint attribute.

## Selection

[NetQ 5.3 Integrate with Grafana](https://docs.nvidia.com/networking-ethernet-software/cumulus-netq-53/Installation-Management/Configure-Integrations/Integrate-with-Grafana/)
lists nine switch metrics in its default OTLP whitelist. The rows marked NetQ
below are that exact selection. Direct includes every row. One route owns all
selected resources per declaration. An outage suppresses delivery on NetQ while
switch totals and syslog continue. External TSDB filtering remains open in
[SK-141 (NetQ forwarding)](../cantfind.md).

```yaml signals
family: nvswitch
scope: substrate
sink: otlp
metrics:
  - {root: nvswitch_interface_oper_state, type: gauge, v: ok, note: "NetQ. Interface bitmap"}
  - {root: nvswitch_interface_oper_aggregate_speed, type: gauge, v: ok, note: "Bits per second"}
  - {root: nvswitch_interface_carrier_down_changes_total, type: gauge, v: ok, note: "NetQ. Carrier loss transitions"}
  - {root: nvswitch_interface_dot3_stats_symbol_errors, type: gauge, v: ok, note: "NetQ. Symbol errors"}
  - {root: nvswitch_interface_if_in_errors, type: gauge, v: ok, note: "Input errors"}
  - {root: nvswitch_interface_if_in_discards, type: gauge, v: ok, note: "Input discards"}
  - {root: nvswitch_interface_if_out_octets, type: gauge, v: ok, note: "Output bytes"}
  - {root: nvswitch_platform_transceiver_voltage, type: gauge, v: ok, note: "Volts"}
  - {root: nvswitch_platform_environment_temp_current, type: gauge, v: ok, note: "Port ambient sensor"}
  - {root: nvswitch_platform_environment_psu_state, type: gauge, v: ok, note: "Power supply state"}
  - {root: nvswitch_platform_environment_fan_state, type: gauge, v: ok, note: "Fan state"}
  # Backend ports only
  - {root: nvswitch_interface_tc_tx_octet, type: gauge, v: ok, note: "NetQ. Transmitted bytes by traffic class"}
  - {root: nvswitch_interface_pg_rx_octet, type: gauge, v: ok, note: "NetQ. Received bytes by priority group"}
  - {root: nvswitch_interface_shared_buffer_port_tc_curr_occupancy, type: gauge, v: ok, note: "Egress queue occupancy"}
  - {root: nvswitch_interface_shared_buffer_port_pg_curr_occupancy, type: gauge, v: ok, note: "Ingress buffer occupancy"}
  - {root: nvswitch_interface_tc_tx_ecn_marked_tc, type: gauge, v: ok, note: "NetQ. ECN markings"}
  - {root: nvswitch_interface_tx_wait, type: gauge, v: ok, note: "NetQ. Nanoseconds blocked"}
  - {root: nvswitch_interface_sp_rx_pause, type: gauge, v: ok, note: "Single switch priority, interface projection"}
  - {root: nvswitch_interface_dot3_in_pause_frames, type: gauge, v: ok, note: "NetQ. Received pause frames"}
  - {root: nvswitch_interface_dot3_out_pause_frames, type: gauge, v: ok, note: "NetQ. Sent pause frames"}
```

## Events

[Cumulus Linux 5.16 Monitoring Best Practices](https://docs.nvidia.com/networking-ethernet-software/cumulus-linux-516/Monitoring-and-Troubleshooting/Monitoring-Best-Practices/)
gives the switchd carrier and netlink oper forms in Layer 1, the bgpd
`%ADJCHANGE` notification in Routing Logs and the smond tray and PSU fan
state changes in Environment Monitoring. The model substitutes the fixture port
and observed states. Process numbers and ifindex are illustrative. The down
notification applies to inter-switch links only. No BGP recovery text is assumed.

The [shared syslog receiver](logs.md) projects decoded RFC3164 message text
to Loki. The operator maps site and device from the fixture and assigns the
source type. There is no parsed routing metadata or synthetic fault label.

```yaml signals
family: spectrumx_syslog
scope: substrate
sink: loki
stream_labels:
  device: switch name
  site: fabric site
  source_type: syslog
```
