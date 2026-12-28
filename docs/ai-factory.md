---
kind: reference
reader: user
---

# AI Factory coverage

The reference estate is assembled incrementally. The shipped `ai-factory` blueprint
currently emits its CPU management substrate and sparse platform automation. GPU
inventory is declarable but its compute cluster remains `emit: false`; declaring
hardware does not establish a collection adapter or vendor telemetry profile.

## Available building blocks

- [Shared syslog mechanic](ai-factory/syslog.md): source-shaped decoded records and
  the real Alloy receiver-health surfaces. The library is not a raw network listener
  or parser. Receiver-health metrics do not imply that device logs are CLI-wired.
- [GPU topology](https://github.com/rknightion/synthkit/blob/main/ARCHITECTURE.md): PCIe, NVL72 and additive eight-GPU H100 SXM HGX
  inventory. The HGX switch/link map and qualified hardware limits are sourced;
  other product capabilities remain nullable where unconfirmed. Physical inventory
  alone does not establish DCGM or NVSwitch exporter support.
- [GPU clock constraints](ai-factory/gpu-constraints.md): shared requested/achieved clocks and
  active synthetic thermal/power causes for the exact H100 SXM/595.91.07 profile. Unsupported
  profiles retain absent achieved clocks; this is not a vendor telemetry adapter.
- [Base Command Manager](ai-factory/bcm.md) models a CMDaemon scrape, node outages,
  cooling alerts, liquid rack leaks and client certificate expiry.
- [NVLink domain health](ai-factory/nvlink.md) reports counts for complete NVL72 racks.
- [SNMP exporter](ai-factory/snmpexporter.md) models target and interface health and rack metering.
- [Rack power and liquid cooling](ai-factory/rackfacility.md) connects metered feeds, shelf power and coolant heat to the same GPU load.
- [H100 HGX DCGM](ai-factory/dcgm.md): pinned stock/DCP/fault profiles, shared clock constraints,
  allocation-safe pod labels and source-supported collection events. Other products remain unsupported.
- [GPU driver logs](ai-factory/driver.md) join fresh H100 HGX Xids to the node journal and cover one NVSwitch kernel example.
- [Redfish](ai-factory/redfish.md) joins chassis power and component health to iDRAC hardware events.
- [GPU Operator](ai-factory/fixture.md#gpu-operator) models controller gauges and Kubernetes GPU resources for supported pools.
- [Run:ai](ai-factory/runai.md) reports project queues and GPU ownership.
- [vLLM inference serving](ai-factory/inferenceserving.md) joins serving pod metrics to GPU allocations.
- [VAST storage](ai-factory/vast.md) models the external 4.2 to 4.4 exporter for selected storage clusters.
- [Slurm telemetry](ai-factory/slurm.md) reports queue, node and partition gauges and logs job completions.
- [Gateway pools](ai-factory/alloyhealth.md): an optional declared Alloy process pool
  with role-specific receiver, queue, peer, scrape and remote-configuration health.
  The pilot uses a two-member HA pool. Queues retain synthetic requests for the
  emitter lifetime, not an actual disk WAL; generic send failures do not uniquely
  identify expired credentials. Member-local remote-configuration data can be omitted
  while independent component health and the other member remain observable.
- [Platform automation](ai-factory/automation.md): low-frequency operational runs,
  with the real-world basis beside each rate. A short live window can legitimately
  contain no trace arrival; do not raise those rates to force readiness.

The gateway's health instruments are Prometheus Remote-Write metrics describing
modeled intake and forwarding. Their presence is not proof of native OTLP metrics,
OTLP logs or a real forwarded trace payload.

## Source and implementation barriers

The following consumers are not enabled in this reference estate:

| Consumer | Barrier and resume boundary |
| --- | --- |
| DCGM | The narrowed H100 HGX consumer is available, but it is not enabled in the shipped reference estate. NVSwitch, Grace, MIG and other product profiles remain deferred. |
| GPU driver logs | The reference estate has no active compute DCGM integration or compute journal. |
| GPU and Network Operator adapters | The GPU Operator profile is available for supported H100 HGX pools, but is not enabled in the reference estate. Network Operator metrics remain unavailable. |
| Full GPU reference blueprint | Its remaining vendor consumers and compute collection adapters are not admitted. The current increment is not completion of the GPU reference estate. |

Unconfirmed NVSwitch exposition, Grace profiles and absolute HBM thermal limits remain
explicit source barriers. No unsupported metric or hardware envelope is emitted to
fill them.

## Verification limits

Local public-loader/runner checks, source-inventory comparisons and integrated CI
cover the shipped building blocks. A partial historical backend readback found the
receiver-health metrics and CPU node/event data, but the deployment's configured OTLP
lane had no attempt and global readiness was not green. A later final-candidate live
run was blocked before startup by expired operator authentication. Neither is a full
live verification of the current gateway estate; repeat the exact-source build and
backend readback after restoring the authorized credential access.
