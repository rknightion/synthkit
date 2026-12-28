# VAST external exporter [slug: vast-storage]

The [version contract](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/README.md)
limits this Prometheus profile to 4.2 through 4.4. The built-in VMS exporter
starts at 4.5. This subset uses source inspection at `ee0f604a425fbd37d1062909ce804f826717ea43`.
No appliance was queried.

[WrappedMetric](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L385-L399)
applies the `vast_` prefix and `cluster` label to every row below. The
[factory](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L443-L452)
and [performance collector](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L473-L546)
turn `__num_samples` and `__sum` into histogram samples ending in `_count`
and `_sum`, without buckets. Case matters. The first scrape contributes one
minute of activity. Later scrapes add the elapsed seconds since the latest
scrape times the rates below. The latency multiplier at the end of each
interval applies to that interval's observations. Repeated or earlier
timestamps leave cumulative totals and the accounting clock unchanged.
Capacity and latency use raw values with
no asserted physical unit, pending SK-142 (capacity and latency units).

## Cluster

[Source](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L548-L565)
Version packs four two-digit parts, using zero for patch and build. The
synthetic cluster uses 2:1 data reduction. RAID remains healthy during a single
node outage. All state flags use 1 for true and 0 for false.

```yaml signals
family: vast_cluster
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
metrics:
  - {root: vast_cluster_version, type: gauge, unit: version, v: ok}
  - {root: vast_cluster_physical_space, type: gauge, unit: raw, v: assumed}
  - {root: vast_cluster_logical_space, type: gauge, unit: raw, v: assumed}
  - {root: vast_cluster_physical_space_in_use, type: gauge, unit: raw, v: assumed}
  - {root: vast_cluster_logical_space_in_use, type: gauge, unit: raw, v: assumed}
  - {root: vast_cluster_auxiliary_space_in_use, type: gauge, unit: raw, v: assumed}
  - {root: vast_cluster_drr, type: gauge, unit: ratio, v: ok}
  - {root: vast_cluster_online, type: gauge, unit: boolean, v: ok}
  - {root: vast_nvram_raid_healthy, type: gauge, unit: boolean, v: ok}
  - {root: vast_ssd_raid_healthy, type: gauge, unit: boolean, v: ok}
  - {root: vast_memory_raid_healthy, type: gauge, unit: boolean, v: ok}
```

## Node and component state

[Source](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L566-L651)
The node inventory follows the declared CNodes and DNodes. IDs follow canonical
order. A failed node is neither active nor inactive. Each cluster models one
representative of each drive type, one fan and one power supply. Only declared
node interfaces produce NIC samples.

```yaml signals
family: vast_node
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
  name: <device>
  guid: <synthetic-guid>
  hostname: <device>
  id: <ordinal>
metrics:
  - {root: vast_cnode_active, type: gauge, unit: boolean, v: ok}
  - {root: vast_cnode_inactive, type: gauge, unit: boolean, v: ok}
  - {root: vast_cnode_failed, type: gauge, unit: boolean, v: ok}
  - {root: vast_dnode_active, type: gauge, unit: boolean, v: ok}
  - {root: vast_dnode_inactive, type: gauge, unit: boolean, v: ok}
  - {root: vast_dnode_failed, type: gauge, unit: boolean, v: ok}
```

```yaml signals
family: vast_drive
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
  guid: <synthetic-guid>
  title: <drive>
  sn: <synthetic-serial>
metrics:
  - {root: vast_ssd_active, type: gauge, unit: boolean, v: ok}
  - {root: vast_ssd_inactive, type: gauge, unit: boolean, v: ok}
  - {root: vast_ssd_failed, type: gauge, unit: boolean, v: ok}
  - {root: vast_nvram_active, type: gauge, unit: boolean, v: ok}
  - {root: vast_nvram_inactive, type: gauge, unit: boolean, v: ok}
  - {root: vast_nvram_failed, type: gauge, unit: boolean, v: ok}
```

```yaml signals
family: vast_nic
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
  hostname: <device>
  display_name: <nic>
metrics:
  - {root: vast_nic_active, type: gauge, unit: boolean, v: ok}
```

```yaml signals
family: vast_box
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
  box: dbox-01
  location: "1"
  title: <component>
metrics:
  - {root: vast_fan_active, type: gauge, unit: boolean, v: ok}
  - {root: vast_psu_active, type: gauge, unit: boolean, v: ok}
```

## Top user bandwidth

[Source](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L652-L699)
The optional upstream top user collector supplies the total, its compatibility
alias and read and write components in MB/s. This profile always includes one
fictional user with an 80/20 split of 100 MB/s.

```yaml signals
family: vast_user
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
  name: user-01
  uid: "1001"
  more_info: tenant-01
metrics:
  - {root: vast_user_total_bw, type: gauge, unit: MB/s, v: ok}
  - {root: vast_user_bw, type: gauge, unit: MB/s, v: ok}
  - {root: vast_user_read_bw, type: gauge, unit: MB/s, v: ok}
  - {root: vast_user_write_bw, type: gauge, unit: MB/s, v: ok}
```

## View and quota

[Source](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L735-L781)
The same fixed path identifies both objects. The synthetic view occupies
half its hard quota until a quota incident. Other views account for the
remaining cluster use. No per-user quota is exceeded.

```yaml signals
family: vast_view
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
  path: /tenant-01/view-01
  name: view-01
  guid: <synthetic-guid>
metrics:
  - {root: vast_view_logical_capacity, type: gauge, unit: raw, v: assumed}
  - {root: vast_view_physical_capacity, type: gauge, unit: raw, v: assumed}
```

```yaml signals
family: vast_quota
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
  path: /tenant-01/view-01
  title: quota-01
  guid: <synthetic-guid>
metrics:
  - {root: vast_quota_used_capacity, type: gauge, unit: raw, v: assumed}
  - {root: vast_quota_soft_limit, type: gauge, unit: raw, v: assumed}
  - {root: vast_quota_hard_limit, type: gauge, unit: raw, v: assumed}
  - {root: vast_quota_used_inodes, type: gauge, unit: count, v: ok}
  - {root: vast_quota_soft_limit_inodes, type: gauge, unit: count, v: ok}
  - {root: vast_quota_hard_limit_inodes, type: gauge, unit: count, v: ok}
  - {root: vast_quota_num_exceeded_users, type: gauge, unit: count, v: ok}
  - {root: vast_quota_num_blocked_users, type: gauge, unit: count, v: ok}
  - {root: vast_quota_ok, type: gauge, unit: boolean, v: ok}
```

## Protocol and metadata

[Source](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L131-L145)
Only NFS contributes traffic, so the aggregate matches NFS. The workload
models 800 reads and 200 writes per second, plus 80 metadata reads and 20
metadata writes per second. The [view descriptors](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L354-L363)
supply the metadata latency pair. Compare interval increases in sum and
count to obtain a mean in raw latency units.

```yaml signals
family: vast_protocol
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
  proto_name: <NFSCommon or ProtoAll>
metrics:
  - {root: vast_cluster_metrics_ProtoMetrics_rd_md_iops, type: gauge, unit: iops, v: ok}
  - {root: vast_cluster_metrics_ProtoMetrics_wr_md_iops, type: gauge, unit: iops, v: ok}
  - {root: vast_cluster_metrics_ProtoMetrics_md_iops, type: gauge, unit: iops, v: ok}
  - {root: vast_cluster_metrics_ProtoMetrics_read_latency_sum, type: histogram, unit: raw, v: assumed}
  - {root: vast_cluster_metrics_ProtoMetrics_write_latency_sum, type: histogram, unit: raw, v: assumed}
  - {root: vast_cluster_metrics_ProtoMetrics_read_latency_count, type: histogram, unit: count, v: ok}
  - {root: vast_cluster_metrics_ProtoMetrics_write_latency_count, type: histogram, unit: count, v: ok}
```

```yaml signals
family: vast_view_latency
scope: substrate
sink: promrw
labels:
  cluster: <selected-storage-name>
  path: /tenant-01/view-01
  name: view-01
  guid: <synthetic-guid>
metrics:
  - {root: vast_view_metrics_ViewMetrics_read_md_latency_sum, type: histogram, unit: raw, v: assumed}
  - {root: vast_view_metrics_ViewMetrics_write_md_latency_sum, type: histogram, unit: raw, v: assumed}
  - {root: vast_view_metrics_ViewMetrics_read_md_latency_count, type: histogram, unit: count, v: ok}
  - {root: vast_view_metrics_ViewMetrics_write_md_latency_count, type: histogram, unit: count, v: ok}
```

[VIP and VIP pool collectors](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py#L725-L734)
require 5.1. This profile excludes those metrics, appliance events, alarms
and client-to-GPU labels. See the [integration guide](../docs/ai-factory/vast.md).
