---
kind: reference
reader: user
description: Inspect the 88-GPU AI Factory blueprint, its collection coverage and the measured cost of a minute of telemetry.
---

# AI Factory coverage

The [reference blueprint](https://github.com/rknightion/synthkit/blob/main/blueprints/ai-factory.yaml)
has three CPU controllers and 21 GPU servers or trays. The management cluster
`ai-factory-pilot` runs platform automation and an Alloy gateway pair.
The Kubernetes cluster `compute-user` runs a single chat replica on one of eight
H100 SXM GPUs. Slurm owns another 80 GPUs on two four-GPU PCIe hosts and
18 four-GPU NVL72 trays. A training job reserves two trays at a time.

## Collection matrix

| Plane | What to look for | Boundary | Signal contracts |
| --- | --- | --- | --- |
| Kubernetes and [GPU Operator](ai-factory/fixture.md#gpu-operator) | GPU capacity and operand pods on `hgx-node-0000` | The operator requires the same supported driver across its cluster. Network Operator is outside this profile. | [Cluster](https://github.com/rknightion/synthkit/blob/main/signals/k8s.md), [operator](https://github.com/rknightion/synthkit/blob/main/signals/k8s-addons.md) |
| [Run:ai](ai-factory/runai.md) and [vLLM](ai-factory/inferenceserving.md) | The `serving` queue, pod allocation and request histograms | Inference metrics depend on a held allocation. Run:ai uses remote write while its native OTLP support remains unverified. | [Scheduler](https://github.com/rknightion/synthkit/blob/main/signals/runai.md), [inference](https://github.com/rknightion/synthkit/blob/main/signals/inferenceserving.md) |
| [Slurm](ai-factory/slurm.md) | The `batch` partition, job and node counts | These 20 batch nodes have no Kubernetes worker pods. | [Slurm](https://github.com/rknightion/synthkit/blob/main/signals/slurm.md) |
| [DCGM](ai-factory/dcgm.md) and [driver journal](ai-factory/driver.md) | Stock exporter and host kernel events on the eight HGX GPUs | Only H100 SXM with driver 595.91.07 qualifies. PCIe and NVL72 have no DCGM samples. Healthy operation need not produce Xids. | [GPU](https://github.com/rknightion/synthkit/blob/main/signals/dcgm.md), [host journal](https://github.com/rknightion/synthkit/blob/main/signals/host.md) |
| [Base Command Manager](ai-factory/bcm.md) and [NVLink](ai-factory/nvlink.md) | One head polls 21 nodes and reports NVL72 partition totals | No per-port NVSwitch exporter, MIG or Grace telemetry. | [BCM](https://github.com/rknightion/synthkit/blob/main/signals/bcm.md), [NVLink](https://github.com/rknightion/synthkit/blob/main/signals/nvlink.md) |
| [Platform alerts and recovery](ai-factory/bcm.md#forward-synthetic-alerts) | Set `integrations.bcm.forward_alerts` to `true` to emit Alertmanager webhook logs for rack leaks and link degradation | The reference leaves forwarding off. No recovery service runs or emits recovery events. | [Forwarded alerts](https://github.com/rknightion/synthkit/blob/main/signals/nvlink.md) |
| [Redfish](ai-factory/redfish.md) and [syslog](ai-factory/syslog.md) | HGX chassis power, health and iDRAC events | Hardware events depend on faults. | [BMC](https://github.com/rknightion/synthkit/blob/main/signals/redfish.md), [syslog](https://github.com/rknightion/synthkit/blob/main/signals/logs.md) |
| [Power and cooling](ai-factory/rackfacility.md) and [SNMP](ai-factory/snmpexporter.md) | One liquid loop and six shelves on the NVL72 rack, two metered feeds on HGX | These meters cover different racks. | [Cooling and shelves](https://github.com/rknightion/synthkit/blob/main/signals/bcm.md), [PDU](https://github.com/rknightion/synthkit/blob/main/signals/snmpexporter.md) |
| [Spectrum-X](ai-factory/spectrumx.md) | One frontend leaf and four backend rail leaves with one spine | Direct native OTLP gauges and switch syslog. No duplicate NetQ forwarding. | [Fabric](https://github.com/rknightion/synthkit/blob/main/signals/fabric.md) |
| [VAST](ai-factory/vast.md) | A client endpoint and two data nodes in `storage-a` | External exporter profile 4.4. | [Storage](https://github.com/rknightion/synthkit/blob/main/signals/vast.md) |
| [Gateway](ai-factory/alloyhealth.md) | Receiver, queue and peer health for the Alloy pair | Gateway health alone cannot confirm delivery. | [Alloy health](https://github.com/rknightion/synthkit/blob/main/signals/fm.md) |
| [Automation](ai-factory/automation.md) | Workflow and task spans from five controllers in `platform-automation` | Sparse schedules can leave a short trace window empty. | [Traces](https://github.com/rknightion/synthkit/blob/main/signals/traces.md), [span metrics](https://github.com/rknightion/synthkit/blob/main/signals/apm.md) |

Use the [topology](ai-factory/fixture.md) to join site, rack, fabric, storage
cluster and node. Match GPU UUIDs within the [qualified profile](ai-factory/gpu-constraints.md)
and use namespace, pod and container while the worker holds its allocation.
Each source retains its own dimensions. For example, the switch resource carries
`net.host.name` and BCM reports a partition, so a filter on a Kubernetes cluster
will miss both.

## Operational dashboards

The source dashboard generator includes nine linked views for this blueprint. Generate them
offline from the checkout with the target Grafana datasource UIDs:

```sh
go run ./cmd/synthkit-dash -blueprint blueprints/ai-factory.yaml -out ./generated-ai-factory \
  -datasource prometheus='<Prometheus datasource UID>' -datasource loki='<Loki datasource UID>' </dev/null
```

See [dashboard generation](tools.md#synthkit-dash-grafana-dashboard-generator) for importing the output.
Start at `ai-factory-overview` with **All** clusters selected. The dashboard menu preserves the
time range and selections. Run:ai project and job filters do not filter Slurm scheduler totals.
The GPU view covers HGX only; use the NVL72 rack view for BCM NVLink health. Switch and support
logs can be quiet until a transition or fault occurs. Allow two samples a minute apart for
five-minute rates. Generation does not verify delivery or live panel results.

## Measure the estate

Run from the checkout with the default one-minute metric floor. Use an isolated
state path and run the dump before starting the continuous emitter.

```sh
work=$(mktemp -d)
CONFIG_SNAPSHOT_PATH="$work/state.json" DUMP_BLUEPRINTS=ai-factory just dump </dev/null > "$work/factory.dump"
just signals-conformance "$work/factory.dump" </dev/null
```

A healthy dump with the chat replica serving contained 495 Prometheus names
and 20 native OTLP names. All 515 resolved against the signal catalogue,
including the [BCM gauges](https://github.com/rknightion/synthkit/blob/main/signals/bcm.md).
The name check does not count distinct series or validate label values.

Two consecutive minutes of the continuous scheduler produced **5,934 series**
in each minute, or **67.43 series per GPU**. The measurement counted 4,252
Prometheus series by name and full label set and 1,682 native OTLP gauges with
distinct resource and point attributes. No series emitted twice within 60 seconds.
The maximum was **one point per minute**.

The count includes shared services and divides by all 88 physical GPUs. It is
below a full per-GPU collector estimate because only eight devices have DCGM,
the batch nodes have no host exporters and NVLink reports aggregate counts.
Job turnover, changing pod labels and sparse workflows can change the number
of distinct series in a longer window. This offline measurement says nothing
about backend delivery or retention.
