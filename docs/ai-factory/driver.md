---
description: Match an H100 HGX DCGM Xid burst to the GPU identity in the node journal.
kind: guide
reader: operator
---

# Find a GPU fault in the kernel journal

Start with the [driver example](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/driver-hgx.yaml).
It selects one eight-GPU H100 SXM HGX node with driver 595.91.07 and the
[DCGM fault profile](dcgm.md). The node starts with no driver errors.

## Choose the journal

For a Kubernetes node enable `k8s_monitoring.features.node_logs` on the emitting
cluster. The `otel_collector_prom` path does not emit these journal lines. For a
standalone Linux node omit `kubernetes_cluster`, declare the
matching host with the same name, address, CPU count and memory, and leave
`observability.logs` enabled. The loader rejects a node in both lanes.
DCGM's `mode` controls allocation labels. The node binding selects the journal.

## Follow one burst

1. In live control enable `gpu_xid_burst` on `gpu:hgx-node-0000/3` at intensity 1.
2. At the next DCGM observation find `DCGM_FI_DEV_XID_ERRORS` with
   `err_code="74"` and `pci_bus_id="00000000:ab:00.0"`. The example adds two
   events to `DCGM_EXP_XID_ERRORS_TOTAL{xid="74"}` per active observation.
3. In Loki query `{instance="hgx-node-0000",unit="kernel"} |= "NVRM:"`.
   Match the UUID on the GPU identity line and the shorter PCI address
   `0000:ab:00` on the Xid lines at the same timestamp.
4. Disable the burst. New lines stop even though the raw gauge retains the
   last code and the cumulative counter keeps its value.

## Reproduce the switch example

In live control select `gpu_nvlink_error_burst` on
`nvport:site-a/hgx-a/hgx/hgx-node-0000/baseboard/3/46`.
With a positive modelled link error rate, the mapped edge produces the three
lines of NVIDIA's non-fatal SXid 28006 example. Search the kernel stream for
`SXid`. The example's switch PCI address is illustrative. A GPU Xid alone
does not activate it.

The [journal contract](https://github.com/rknightion/synthkit/blob/main/signals/host.md#nvidia-kernel-observations)
records the supported formats and limits. The [reference estate](../ai-factory.md)
enables the HGX node journal with stock DCGM and no scheduled faults.
