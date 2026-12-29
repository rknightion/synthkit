# synthkit blueprint schema (generated)

> **Generated** by `internal/blueprintschema` from the live Go types — do NOT edit by hand.
> Regenerate with `just gen`; the `TestSchemaCurrent` gate fails on drift.
> Every key a blueprint may contain is listed below. Strict-decoded: unknown keys fail to load.

## Blueprint document

**Location:** `(top level)`  ·  **group:** blueprint

The blueprint YAML document. Strict-decoded: any key not listed here fails to load.

| key | type | optional | description |
|---|---|---|---|
| `agent_observability` | object | yes | manual management authoring; never runtime admission |
| `agent_observability.closures[]` | object |  |  |
| `agent_observability.closures[].key` | string |  |  |
| `agent_observability.closures[].agent` | object |  |  |
| `agent_observability.closures[].agent.instance` | string |  |  |
| `agent_observability.closures[].agent.agent_name` | string |  |  |
| `agent_observability.closures[].evaluators[]` | object |  |  |
| `agent_observability.closures[].evaluators[].key` | string |  |  |
| `agent_observability.closures[].evaluators[].spec` | object |  |  |
| `agent_observability.closures[].evaluators[].spec.evaluator_id` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.version` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.kind` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.description` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.config` | object or JSON-object string |  | Regex or heuristic initial subset only; native object or bounded provider JSON-object string alias, translated once. No judge/schema/human/template/fork. |
| `agent_observability.closures[].evaluators[].spec.output_keys[]` | object |  |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].key` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].type` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].description` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].unit` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].pass_threshold` | float | yes |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].enum[]` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].min` | float | yes |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].max` | float | yes |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].pass_match[]` | string |  |  |
| `agent_observability.closures[].evaluators[].spec.output_keys[].pass_value` | bool | yes |  |
| `agent_observability.closures[].hooks[]` | object |  |  |
| `agent_observability.closures[].hooks[].key` | string |  |  |
| `agent_observability.closures[].hooks[].spec` | object |  |  |
| `agent_observability.closures[].hooks[].spec.rule_id` | string |  |  |
| `agent_observability.closures[].hooks[].spec.enabled` | bool | yes |  |
| `agent_observability.closures[].hooks[].spec.phase` | string |  |  |
| `agent_observability.closures[].hooks[].spec.priority` | int | yes |  |
| `agent_observability.closures[].hooks[].spec.selector` | string |  |  |
| `agent_observability.closures[].hooks[].spec.match` | object or JSON-object string |  | Required own literal agent_name subset; native object or bounded provider JSON-object string alias. No tool_name selector. |
| `agent_observability.closures[].hooks[].spec.evaluator_ids[]` | string |  |  |
| `agent_observability.closures[].hooks[].spec.action_on_fail` | string |  |  |
| `agent_observability.closures[].hooks[].spec.short_circuit` | bool | yes |  |
| `agent_observability.closures[].hooks[].spec.tool_filter` | object | yes |  |
| `agent_observability.closures[].hooks[].spec.tool_filter.blocked_names[]` | string |  |  |
| `agent_observability.closures[].hooks[].spec.redact` | object or ordered pattern list | yes | Canonical {patterns:[{id,regex}]} or provider repeated-block alias [{id,regex}]. Backend-owned replacement; no mixed forms. |
| `agent_observability.closures[].hooks[].spec.redact.patterns[]` | object |  |  |
| `agent_observability.closures[].hooks[].spec.redact.patterns[].id` | string |  |  |
| `agent_observability.closures[].hooks[].spec.redact.patterns[].regex` | string |  |  |
| `agent_observability.closures[].hooks[].spec.blocked_tools[]` | string | yes | Provider alias for tool_filter.blocked_names (DENY effect, not positive selection). Conflicts with tool_filter even if equal or empty. |
| `agent_observability.closures[].rules[]` | object |  |  |
| `agent_observability.closures[].rules[].key` | string |  |  |
| `agent_observability.closures[].rules[].spec` | object |  |  |
| `agent_observability.closures[].rules[].spec.rule_id` | string |  |  |
| `agent_observability.closures[].rules[].spec.enabled` | bool | yes |  |
| `agent_observability.closures[].rules[].spec.selector` | string |  |  |
| `agent_observability.closures[].rules[].spec.match` | object or JSON-object string | yes | Required own literal agent_name subset; native object or bounded provider JSON-object string alias. No tool_name selector. |
| `agent_observability.closures[].rules[].spec.sample_rate` | float | yes |  |
| `agent_observability.closures[].rules[].spec.evaluator_ids[]` | string |  |  |
| `agent_observability.closures[].rules[].spec.execution_mode` | string |  |  |
| `agent_observability.closures[].rules[].spec.alert_rule_uids[]` | string | yes |  |
| `agent_observability.closures[].rules[].spec.filterable_tag_keys[]` | string | yes |  |
| `agent_observability.closures[].rules[].spec.min_idle_seconds` | int | yes |  |
| `agent_observability.closures[].collections[]` | object |  |  |
| `agent_observability.closures[].collections[].key` | string |  |  |
| `agent_observability.closures[].collections[].spec` | object |  |  |
| `agent_observability.closures[].collections[].spec.name` | string |  |  |
| `agent_observability.closures[].collections[].spec.description` | string | yes |  |
| `agent_observability.closures[].actions[]` | object |  |  |
| `agent_observability.closures[].actions[].key` | string |  |  |
| `agent_observability.closures[].actions[].parent_rule` | string |  |  |
| `agent_observability.closures[].actions[].spec` | object |  |  |
| `agent_observability.closures[].actions[].spec.condition` | object |  |  |
| `agent_observability.closures[].actions[].spec.condition.kind` | string |  |  |
| `agent_observability.closures[].actions[].spec.action_config` | object |  |  |
| `agent_observability.closures[].actions[].spec.action_config.kind` | string |  |  |
| `agent_observability.closures[].actions[].spec.action_config.collection_ids[]` | string |  |  |
| `agent_observability.closures[].actions[].spec.enabled` | bool | yes |  |
| `agent_observability.closures[].suites[]` | object |  |  |
| `agent_observability.closures[].suites[].key` | string |  |  |
| `agent_observability.closures[].suites[].spec` | object |  |  |
| `agent_observability.closures[].suites[].spec.suite_id` | string |  |  |
| `agent_observability.closures[].suites[].spec.name` | string |  |  |
| `agent_observability.closures[].suites[].spec.description` | string | yes |  |
| `agent_observability.closures[].suites[].spec.tags[]` | string | yes |  |
| `agent_observability.closures[].suites[].draft` | object |  |  |
| `agent_observability.closures[].suites[].draft.key` | string |  |  |
| `agent_observability.closures[].suites[].draft.spec` | object |  |  |
| `agent_observability.closures[].suites[].draft.spec.changelog` | string | yes |  |
| `agent_observability.closures[].suites[].draft.cases[]` | object |  |  |
| `agent_observability.closures[].suites[].draft.cases[].key` | string |  |  |
| `agent_observability.closures[].suites[].draft.cases[].spec` | object |  |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.test_case_id` | string |  |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.name` | string | yes |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.description` | string | yes |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.tags[]` | string | yes |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.category` | string | yes |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.input` | map[string]interface |  |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.expected` | map[string]interface | yes |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.metadata` | map[string]interface | yes |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.artifact_refs[]` | object | yes |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.artifact_refs[].artifact_id` | string |  |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.artifact_refs[].name` | string |  |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.artifact_refs[].kind` | string |  |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.sanitization_reviewed` | bool | yes |  |
| `agent_observability.closures[].suites[].draft.cases[].spec.sanitization_content_digest` | string | yes |  |
| `agent_observability.closures[].suites[].draft.bindings` | object |  |  |
| `agent_observability.closures[].suites[].draft.bindings.key` | string |  |  |
| `agent_observability.closures[].suites[].draft.bindings.bindings[]` | object |  |  |
| `agent_observability.closures[].suites[].draft.bindings.bindings[].binding_id` | string |  |  |
| `agent_observability.closures[].suites[].draft.bindings.bindings[].evaluator_id` | string |  |  |
| `agent_observability.closures[].suites[].draft.bindings.bindings[].evaluator_version` | string |  |  |
| `agent_observability.closures[].suites[].draft.bindings.bindings[].input_mappings` | map[string]string |  |  |
| `agent_observability.closures[].suites[].draft.bindings.bindings[].report_role` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication` | object |  |  |
| `agent_observability.closures[].suites[].draft.publication.key` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec` | object |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[]` | object |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].test_case_id` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].suite_id` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].suite_version` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].name` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].description` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].tags[]` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].category` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].input` | map[string]interface |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].expected` | map[string]interface |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].metadata` | map[string]interface |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].artifact_refs[]` | object |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].artifact_refs[].artifact_id` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].artifact_refs[].name` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.cases[].artifact_refs[].kind` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.bindings[]` | object |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.bindings[].binding_id` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.bindings[].evaluator_id` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.bindings[].evaluator_version` | string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.bindings[].input_mappings` | map[string]string |  |  |
| `agent_observability.closures[].suites[].draft.publication.spec.bindings[].report_role` | string |  |  |
| `gpu_compute` | object | yes |  |
| `gpu_compute.racks[]` | object |  |  |
| `gpu_compute.racks[].name` | string |  |  |
| `gpu_compute.racks[].site` | string |  |  |
| `gpu_compute.racks[].shape` | string |  |  |
| `gpu_compute.racks[].cooling` | string |  |  |
| `gpu_compute.racks[].height_u` | int |  |  |
| `gpu_compute.racks[].physics` | object |  |  |
| `gpu_compute.racks[].physics.fixed_overhead_w` | float |  |  |
| `gpu_compute.racks[].physics.liquid_heat_fraction` | float |  |  |
| `gpu_compute.racks[].physics.supply_temp_c` | float |  |  |
| `gpu_compute.racks[].physics.flow_lpm` | float |  |  |
| `gpu_compute.racks[].physics.fluid_density_kg_per_l` | float |  |  |
| `gpu_compute.racks[].physics.fluid_specific_heat_j_per_kg_c` | float |  |  |
| `gpu_compute.racks[].facility_devices[]` | object |  |  |
| `gpu_compute.racks[].facility_devices[].name` | string |  |  |
| `gpu_compute.racks[].facility_devices[].kind` | string |  |  |
| `gpu_compute.racks[].facility_devices[].vendor` | string |  |  |
| `gpu_compute.racks[].facility_devices[].model` | string |  |  |
| `gpu_compute.racks[].facility_devices[].os_version` | string |  |  |
| `gpu_compute.racks[].facility_devices[].serial` | string |  |  |
| `gpu_compute.racks[].facility_devices[].management_ip` | string |  |  |
| `gpu_compute.racks[].facility_devices[].rail` | int | yes |  |
| `gpu_compute.racks[].facility_devices[].scalable_unit` | string |  |  |
| `gpu_compute.racks[].facility_devices[].static_power_w` | float | yes |  |
| `gpu_compute.racks[].facility_devices[].ports[]` | object |  |  |
| `gpu_compute.racks[].facility_devices[].ports[].name` | string |  |  |
| `gpu_compute.racks[].facility_devices[].ports[].speed_gbps` | float |  |  |
| `gpu_compute.racks[].facility_devices[].nics[]` | object |  |  |
| `gpu_compute.racks[].facility_devices[].nics[].name` | string |  |  |
| `gpu_compute.racks[].facility_devices[].nics[].ip` | string |  |  |
| `gpu_compute.racks[].facility_devices[].nics[].fabric` | string |  |  |
| `gpu_compute.racks[].facility_devices[].nics[].switch` | string |  |  |
| `gpu_compute.racks[].facility_devices[].nics[].port` | string |  |  |
| `gpu_compute.racks[].facility_devices[].nics[].speed_gbps` | float |  |  |
| `gpu_compute.racks[].facility_devices[].collection` | object | yes |  |
| `gpu_compute.racks[].facility_devices[].collection.protocol` | string |  |  |
| `gpu_compute.racks[].facility_devices[].collection.module` | string |  |  |
| `gpu_compute.racks[].facility_devices[].collection.port` | int |  |  |
| `gpu_compute.racks[].facility_devices[].collection.modbus_unit` | int | yes |  |
| `gpu_compute.racks[].facility_devices[].collection.source` | object |  |  |
| `gpu_compute.racks[].facility_devices[].collection.source.url` | string |  |  |
| `gpu_compute.racks[].facility_devices[].collection.source.revision` | string |  |  |
| `gpu_compute.racks[].facility_devices[].collection.source.sha256` | string |  |  |
| `gpu_compute.racks[].facility_devices[].collection.source.section` | string |  |  |
| `gpu_compute.racks[].nvlink` | object | yes |  |
| `gpu_compute.racks[].nvlink.domain` | string |  |  |
| `gpu_compute.racks[].nvlink.correlated` | bool |  |  |
| `gpu_compute.racks[].nvlink.links_per_gpu` | int | yes |  |
| `gpu_compute.racks[].nvlink.link_count_source` | object | yes |  |
| `gpu_compute.racks[].nvlink.link_count_source.url` | string |  |  |
| `gpu_compute.racks[].nvlink.link_count_source.revision` | string |  |  |
| `gpu_compute.racks[].nvlink.link_count_source.sha256` | string |  |  |
| `gpu_compute.racks[].nvlink.link_count_source.section` | string |  |  |
| `gpu_compute.racks[].nvlink.partitions[]` | object |  |  |
| `gpu_compute.racks[].nvlink.partitions[].name` | string |  |  |
| `gpu_compute.racks[].nvlink.partitions[].gpus[]` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[]` | object |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].ordinal` | int |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].id` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc` | object | yes |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.name` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.kind` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.vendor` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.model` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.os_version` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.serial` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.management_ip` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.rail` | int | yes |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.scalable_unit` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.static_power_w` | float | yes |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.ports[]` | object |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.ports[].name` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.ports[].speed_gbps` | float |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.nics[]` | object |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.nics[].name` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.nics[].ip` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.nics[].fabric` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.nics[].switch` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.nics[].port` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.nics[].speed_gbps` | float |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection` | object | yes |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection.protocol` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection.module` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection.port` | int |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection.modbus_unit` | int | yes |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection.source` | object |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection.source.url` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection.source.revision` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection.source.sha256` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].bmc.collection.source.section` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].switches[]` | object |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].switches[].ordinal` | int |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].switches[].name` | string |  |  |
| `gpu_compute.racks[].nvlink.switch_trays[].switches[].serial` | string |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[]` | object |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[].tray` | int |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[].switch` | int |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[].port` | int |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[].vendor_id` | string |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[].source` | object |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[].source.url` | string |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[].source.revision` | string |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[].source.sha256` | string |  |  |
| `gpu_compute.racks[].nvlink.port_mappings[].source.section` | string |  |  |
| `gpu_compute.racks[].nvlink.links[]` | object |  |  |
| `gpu_compute.racks[].nvlink.links[].gpu` | string |  |  |
| `gpu_compute.racks[].nvlink.links[].gpu_link_index` | int |  |  |
| `gpu_compute.racks[].nvlink.links[].tray` | int |  |  |
| `gpu_compute.racks[].nvlink.links[].switch` | int |  |  |
| `gpu_compute.racks[].nvlink.links[].port` | int |  |  |
| `gpu_compute.racks[].nvlink.links[].source` | object |  |  |
| `gpu_compute.racks[].nvlink.links[].source.url` | string |  |  |
| `gpu_compute.racks[].nvlink.links[].source.revision` | string |  |  |
| `gpu_compute.racks[].nvlink.links[].source.sha256` | string |  |  |
| `gpu_compute.racks[].nvlink.links[].source.section` | string |  |  |
| `gpu_compute.racks[].nvlink.entity_mappings[]` | object |  |  |
| `gpu_compute.racks[].nvlink.entity_mappings[].kind` | string |  |  |
| `gpu_compute.racks[].nvlink.entity_mappings[].key` | string |  |  |
| `gpu_compute.racks[].nvlink.entity_mappings[].vendor_id` | string |  |  |
| `gpu_compute.racks[].nvlink.entity_mappings[].source` | object |  |  |
| `gpu_compute.racks[].nvlink.entity_mappings[].source.url` | string |  |  |
| `gpu_compute.racks[].nvlink.entity_mappings[].source.revision` | string |  |  |
| `gpu_compute.racks[].nvlink.entity_mappings[].source.sha256` | string |  |  |
| `gpu_compute.racks[].nvlink.entity_mappings[].source.section` | string |  |  |
| `gpu_compute.pools[]` | object |  |  |
| `gpu_compute.pools[].name` | string |  |  |
| `gpu_compute.pools[].shape` | string |  |  |
| `gpu_compute.pools[].gpu_model` | string |  |  |
| `gpu_compute.pools[].node_count` | int |  |  |
| `gpu_compute.pools[].gpus_per_node` | int |  |  |
| `gpu_compute.pools[].hostname_prefix` | string |  |  |
| `gpu_compute.pools[].kubernetes_cluster` | string |  |  |
| `gpu_compute.pools[].scalable_unit` | string |  |  |
| `gpu_compute.pools[].node_ips` | object | yes |  |
| `gpu_compute.pools[].node_ips.cidr` | string |  |  |
| `gpu_compute.pools[].node_ips.start_offset` | int |  |  |
| `gpu_compute.pools[].hardware` | object |  |  |
| `gpu_compute.pools[].hardware.cpus` | int |  |  |
| `gpu_compute.pools[].hardware.memory_gib` | float |  |  |
| `gpu_compute.pools[].hardware.arch` | string |  |  |
| `gpu_compute.pools[].operating` | object |  |  |
| `gpu_compute.pools[].operating.constraints` | object | yes |  |
| `gpu_compute.pools[].operating.constraints.driver_version` | string |  |  |
| `gpu_compute.pools[].operating.constraints.requested_sm_clock_mhz` | float |  |  |
| `gpu_compute.pools[].operating.constraints.requested_memory_clock_mhz` | float |  |  |
| `gpu_compute.pools[].operating.constraints.full_demand_power_w` | float |  |  |
| `gpu_compute.pools[].operating.constraints.power_fault_demand_w` | float |  |  |
| `gpu_compute.pools[].operating.constraints.cooling_fault_core_temp_c` | float | yes |  |
| `gpu_compute.pools[].operating.constraints.software_thermal_clock_cap` | object | yes |  |
| `gpu_compute.pools[].operating.constraints.software_thermal_clock_cap.sm` | float |  |  |
| `gpu_compute.pools[].operating.constraints.software_thermal_clock_cap.memory` | float |  |  |
| `gpu_compute.pools[].operating.constraints.power_clock_cap` | object | yes |  |
| `gpu_compute.pools[].operating.constraints.power_clock_cap.sm` | float |  |  |
| `gpu_compute.pools[].operating.constraints.power_clock_cap.memory` | float |  |  |
| `gpu_compute.pools[].operating.power_limit_w` | float | yes |  |
| `gpu_compute.pools[].operating.idle_power_fraction` | float |  |  |
| `gpu_compute.pools[].operating.ambient_temp_c` | float |  |  |
| `gpu_compute.pools[].operating.full_power_rise_c` | float |  |  |
| `gpu_compute.pools[].operating.cooling_fault_rise_c` | float |  |  |
| `gpu_compute.pools[].operating.cooling_perf_loss` | float |  |  |
| `gpu_compute.pools[].operating.congestion_perf_loss` | float |  |  |
| `gpu_compute.pools[].operating.storage_perf_loss` | float |  |  |
| `gpu_compute.pools[].operating.node_base_power_w` | float |  |  |
| `gpu_compute.pools[].operating.node_dynamic_per_core_w` | float |  |  |
| `gpu_compute.pools[].operating.node_dynamic_per_nic_w` | float |  |  |
| `gpu_compute.pools[].operating.nvlink_errors_per_second` | float |  |  |
| `gpu_compute.pools[].bmc` | object |  |  |
| `gpu_compute.pools[].bmc.hostname_suffix` | string |  |  |
| `gpu_compute.pools[].bmc.management_ips` | object | yes |  |
| `gpu_compute.pools[].bmc.management_ips.cidr` | string |  |  |
| `gpu_compute.pools[].bmc.management_ips.start_offset` | int |  |  |
| `gpu_compute.pools[].bmc.ports[]` | object |  |  |
| `gpu_compute.pools[].bmc.ports[].name` | string |  |  |
| `gpu_compute.pools[].bmc.ports[].speed_gbps` | float |  |  |
| `gpu_compute.pools[].placements[]` | object |  |  |
| `gpu_compute.pools[].placements[].rack` | string |  |  |
| `gpu_compute.pools[].placements[].node_start` | int |  |  |
| `gpu_compute.pools[].placements[].node_count` | int |  |  |
| `gpu_compute.pools[].placements[].slot_start` | int |  |  |
| `gpu_compute.pools[].placements[].node_height_u` | int |  |  |
| `gpu_compute.pools[].nics[]` | object |  |  |
| `gpu_compute.pools[].nics[].name` | string |  |  |
| `gpu_compute.pools[].nics[].fabric` | string |  |  |
| `gpu_compute.pools[].nics[].rail` | int | yes |  |
| `gpu_compute.pools[].nics[].switch` | string |  |  |
| `gpu_compute.pools[].nics[].speed_gbps` | float |  |  |
| `gpu_compute.pools[].nics[].ips` | object | yes |  |
| `gpu_compute.pools[].nics[].ips.cidr` | string |  |  |
| `gpu_compute.pools[].nics[].ips.start_offset` | int |  |  |
| `gpu_compute.pools[].storage` | object | yes |  |
| `gpu_compute.pools[].storage.cluster` | string |  |  |
| `gpu_compute.pools[].storage.nic` | string |  |  |
| `gpu_compute.pools[].storage.role` | string |  |  |
| `gpu_compute.pools[].nodes[]` | object |  |  |
| `gpu_compute.pools[].nodes[].ordinal` | int |  |  |
| `gpu_compute.pools[].nodes[].hostname` | string |  |  |
| `gpu_compute.pools[].nodes[].ip` | string |  |  |
| `gpu_compute.pools[].nodes[].serial` | string |  |  |
| `gpu_compute.pools[].nodes[].tray_id` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc` | object | yes |  |
| `gpu_compute.pools[].nodes[].bmc.name` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.kind` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.vendor` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.model` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.os_version` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.serial` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.management_ip` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.rail` | int | yes |  |
| `gpu_compute.pools[].nodes[].bmc.scalable_unit` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.static_power_w` | float | yes |  |
| `gpu_compute.pools[].nodes[].bmc.ports[]` | object |  |  |
| `gpu_compute.pools[].nodes[].bmc.ports[].name` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.ports[].speed_gbps` | float |  |  |
| `gpu_compute.pools[].nodes[].bmc.nics[]` | object |  |  |
| `gpu_compute.pools[].nodes[].bmc.nics[].name` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.nics[].ip` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.nics[].fabric` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.nics[].switch` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.nics[].port` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.nics[].speed_gbps` | float |  |  |
| `gpu_compute.pools[].nodes[].bmc.collection` | object | yes |  |
| `gpu_compute.pools[].nodes[].bmc.collection.protocol` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.collection.module` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.collection.port` | int |  |  |
| `gpu_compute.pools[].nodes[].bmc.collection.modbus_unit` | int | yes |  |
| `gpu_compute.pools[].nodes[].bmc.collection.source` | object |  |  |
| `gpu_compute.pools[].nodes[].bmc.collection.source.url` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.collection.source.revision` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.collection.source.sha256` | string |  |  |
| `gpu_compute.pools[].nodes[].bmc.collection.source.section` | string |  |  |
| `gpu_compute.pools[].nodes[].nic_addresses[]` | object |  |  |
| `gpu_compute.pools[].nodes[].nic_addresses[].nic` | string |  |  |
| `gpu_compute.pools[].nodes[].nic_addresses[].ip` | string |  |  |
| `gpu_compute.pools[].nodes[].attachments[]` | object |  |  |
| `gpu_compute.pools[].nodes[].attachments[].nic` | string |  |  |
| `gpu_compute.pools[].nodes[].attachments[].switch` | string |  |  |
| `gpu_compute.pools[].nodes[].attachments[].port` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink` | object | yes |  |
| `gpu_compute.pools[].nodes[].nvlink.profile` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.domain` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.correlated` | bool |  |  |
| `gpu_compute.pools[].nodes[].nvlink.partitions[]` | object |  |  |
| `gpu_compute.pools[].nodes[].nvlink.partitions[].name` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.partitions[].gpus[]` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.switches[]` | object |  |  |
| `gpu_compute.pools[].nodes[].nvlink.switches[].ordinal` | int |  |  |
| `gpu_compute.pools[].nodes[].nvlink.switches[].name` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.switches[].serial` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.entity_mappings[]` | object |  |  |
| `gpu_compute.pools[].nodes[].nvlink.entity_mappings[].kind` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.entity_mappings[].key` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.entity_mappings[].vendor_id` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.entity_mappings[].source` | object |  |  |
| `gpu_compute.pools[].nodes[].nvlink.entity_mappings[].source.url` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.entity_mappings[].source.revision` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.entity_mappings[].source.sha256` | string |  |  |
| `gpu_compute.pools[].nodes[].nvlink.entity_mappings[].source.section` | string |  |  |
| `gpu_compute.pools[].gpus[]` | object |  |  |
| `gpu_compute.pools[].gpus[].node_ordinal` | int |  |  |
| `gpu_compute.pools[].gpus[].slot` | int |  |  |
| `gpu_compute.pools[].gpus[].uuid` | string |  |  |
| `gpu_compute.pools[].gpus[].board_serial` | string |  |  |
| `gpu_compute.pools[].gpus[].pci_bus_id` | string |  |  |
| `gpu_compute.pools[].gpus[].usable_memory` | object | yes |  |
| `gpu_compute.pools[].gpus[].usable_memory.bytes` | uint |  |  |
| `gpu_compute.pools[].gpus[].usable_memory.source` | object |  |  |
| `gpu_compute.pools[].gpus[].usable_memory.source.url` | string |  |  |
| `gpu_compute.pools[].gpus[].usable_memory.source.revision` | string |  |  |
| `gpu_compute.pools[].gpus[].usable_memory.source.sha256` | string |  |  |
| `gpu_compute.pools[].gpus[].usable_memory.source.section` | string |  |  |
| `gpu_compute.pools[].gpus[].hgx_module_id` | int | yes |  |
| `gpu_compute.fabrics[]` | object |  |  |
| `gpu_compute.fabrics[].name` | string |  |  |
| `gpu_compute.fabrics[].site` | string |  |  |
| `gpu_compute.fabrics[].role` | string |  |  |
| `gpu_compute.fabrics[].devices[]` | object |  |  |
| `gpu_compute.fabrics[].devices[].name` | string |  |  |
| `gpu_compute.fabrics[].devices[].kind` | string |  |  |
| `gpu_compute.fabrics[].devices[].vendor` | string |  |  |
| `gpu_compute.fabrics[].devices[].model` | string |  |  |
| `gpu_compute.fabrics[].devices[].os_version` | string |  |  |
| `gpu_compute.fabrics[].devices[].serial` | string |  |  |
| `gpu_compute.fabrics[].devices[].management_ip` | string |  |  |
| `gpu_compute.fabrics[].devices[].rail` | int | yes |  |
| `gpu_compute.fabrics[].devices[].scalable_unit` | string |  |  |
| `gpu_compute.fabrics[].devices[].static_power_w` | float | yes |  |
| `gpu_compute.fabrics[].devices[].ports[]` | object |  |  |
| `gpu_compute.fabrics[].devices[].ports[].name` | string |  |  |
| `gpu_compute.fabrics[].devices[].ports[].speed_gbps` | float |  |  |
| `gpu_compute.fabrics[].devices[].nics[]` | object |  |  |
| `gpu_compute.fabrics[].devices[].nics[].name` | string |  |  |
| `gpu_compute.fabrics[].devices[].nics[].ip` | string |  |  |
| `gpu_compute.fabrics[].devices[].nics[].fabric` | string |  |  |
| `gpu_compute.fabrics[].devices[].nics[].switch` | string |  |  |
| `gpu_compute.fabrics[].devices[].nics[].port` | string |  |  |
| `gpu_compute.fabrics[].devices[].nics[].speed_gbps` | float |  |  |
| `gpu_compute.fabrics[].devices[].collection` | object | yes |  |
| `gpu_compute.fabrics[].devices[].collection.protocol` | string |  |  |
| `gpu_compute.fabrics[].devices[].collection.module` | string |  |  |
| `gpu_compute.fabrics[].devices[].collection.port` | int |  |  |
| `gpu_compute.fabrics[].devices[].collection.modbus_unit` | int | yes |  |
| `gpu_compute.fabrics[].devices[].collection.source` | object |  |  |
| `gpu_compute.fabrics[].devices[].collection.source.url` | string |  |  |
| `gpu_compute.fabrics[].devices[].collection.source.revision` | string |  |  |
| `gpu_compute.fabrics[].devices[].collection.source.sha256` | string |  |  |
| `gpu_compute.fabrics[].devices[].collection.source.section` | string |  |  |
| `gpu_compute.fabrics[].links[]` | object |  |  |
| `gpu_compute.fabrics[].links[].a_device` | string |  |  |
| `gpu_compute.fabrics[].links[].a_port` | string |  |  |
| `gpu_compute.fabrics[].links[].b_device` | string |  |  |
| `gpu_compute.fabrics[].links[].b_port` | string |  |  |
| `gpu_compute.storage_clusters[]` | object |  |  |
| `gpu_compute.storage_clusters[].name` | string |  |  |
| `gpu_compute.storage_clusters[].site` | string |  |  |
| `gpu_compute.storage_clusters[].fabric` | string |  |  |
| `gpu_compute.storage_clusters[].devices[]` | object |  |  |
| `gpu_compute.storage_clusters[].devices[].name` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].kind` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].vendor` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].model` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].os_version` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].serial` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].management_ip` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].rail` | int | yes |  |
| `gpu_compute.storage_clusters[].devices[].scalable_unit` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].static_power_w` | float | yes |  |
| `gpu_compute.storage_clusters[].devices[].ports[]` | object |  |  |
| `gpu_compute.storage_clusters[].devices[].ports[].name` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].ports[].speed_gbps` | float |  |  |
| `gpu_compute.storage_clusters[].devices[].nics[]` | object |  |  |
| `gpu_compute.storage_clusters[].devices[].nics[].name` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].nics[].ip` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].nics[].fabric` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].nics[].switch` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].nics[].port` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].nics[].speed_gbps` | float |  |  |
| `gpu_compute.storage_clusters[].devices[].collection` | object | yes |  |
| `gpu_compute.storage_clusters[].devices[].collection.protocol` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].collection.module` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].collection.port` | int |  |  |
| `gpu_compute.storage_clusters[].devices[].collection.modbus_unit` | int | yes |  |
| `gpu_compute.storage_clusters[].devices[].collection.source` | object |  |  |
| `gpu_compute.storage_clusters[].devices[].collection.source.url` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].collection.source.revision` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].collection.source.sha256` | string |  |  |
| `gpu_compute.storage_clusters[].devices[].collection.source.section` | string |  |  |
| `gpu_compute.schedulers[]` | object |  |  |
| `gpu_compute.schedulers[].name` | string |  |  |
| `gpu_compute.schedulers[].kind` | string |  |  |
| `gpu_compute.schedulers[].pools[]` | string |  |  |
| `gpu_compute.schedulers[].projects[]` | object |  |  |
| `gpu_compute.schedulers[].projects[].name` | string |  |  |
| `gpu_compute.schedulers[].projects[].department` | string |  |  |
| `gpu_compute.schedulers[].projects[].partition` | string |  |  |
| `gpu_compute.schedulers[].projects[].gpu_quota` | int |  |  |
| `gpu_compute.schedulers[].workloads[]` | object |  |  |
| `gpu_compute.schedulers[].workloads[].name` | string |  |  |
| `gpu_compute.schedulers[].workloads[].project` | string |  |  |
| `gpu_compute.schedulers[].workloads[].role` | string |  |  |
| `gpu_compute.schedulers[].workloads[].priority` | int |  |  |
| `gpu_compute.schedulers[].workloads[].cycle` | string |  |  |
| `gpu_compute.schedulers[].workloads[].pending_for` | string |  |  |
| `gpu_compute.schedulers[].workloads[].running_min` | string |  |  |
| `gpu_compute.schedulers[].workloads[].running_max` | string |  |  |
| `gpu_compute.schedulers[].workloads[].namespace` | string |  |  |
| `gpu_compute.schedulers[].workloads[].container` | string |  |  |
| `gpu_compute.schedulers[].workloads[].demand` | object |  |  |
| `gpu_compute.schedulers[].workloads[].demand.utilization_base` | float |  |  |
| `gpu_compute.schedulers[].workloads[].demand.utilization_amplitude` | float |  |  |
| `gpu_compute.schedulers[].workloads[].demand.period` | string |  |  |
| `gpu_compute.schedulers[].workloads[].demand.memory_reserved_fraction` | float |  |  |
| `gpu_compute.schedulers[].workloads[].demand.memory_dynamic_fraction` | float |  |  |
| `gpu_compute.schedulers[].workloads[].demand.requests_per_second_at_full_utilization` | float |  |  |
| `gpu_compute.schedulers[].workloads[].workers[]` | object |  |  |
| `gpu_compute.schedulers[].workloads[].workers[].name` | string |  |  |
| `gpu_compute.schedulers[].workloads[].workers[].pool` | string |  |  |
| `gpu_compute.schedulers[].workloads[].workers[].node_ordinal` | int |  |  |
| `gpu_compute.schedulers[].workloads[].workers[].gpu_slots[]` | int |  |  |
| `name` | string |  |  |
| `label` | string |  | sink-stamped selector; defaults to Name |
| `metadata` | object |  | optional human-facing annotation (UI only) |
| `metadata.description` | string |  | free-text summary shown in the UI |
| `metadata.tags[]` | string |  | free-form labels for filtering/grouping |
| `metadata.owner` | string |  | owning team/person |
| `metadata.links` | map[string]string |  | named external references (name → url) |
| `metadata.category` | string |  | single classification (e.g. demo/reference/customer) |
| `shape` | string |  | default shape profile |
| `timezone` | string |  | business-hours anchor (default Europe/Zurich) |
| `regions[]` | object |  | follow-the-sun multi-tz composite (mutually exclusive with timezone) |
| `regions[].name` | string |  |  |
| `regions[].timezone` | string |  |  |
| `regions[].weight` | float |  |  |
| `series_budget` | int |  | fixed one-minute per-blueprint data-point allowance; <=0 is unlimited |
| `high_dpm` | object | yes | explicit opt-in to a per-blueprint metric cadence below the default floor |
| `high_dpm.metric_interval` | string |  |  |
| `environments[]` | object |  |  |
| `environments[].name` | string |  |  |
| `environments[].weight` | float | yes | default 1.0 |
| `environments[].production` | bool | yes | default: name == "prod" |
| `environments[].metadata` | object |  | optional human-facing annotation (UI only) |
| `environments[].metadata.description` | string |  | free-text summary shown in the UI |
| `environments[].metadata.tags[]` | string |  | free-form labels for filtering/grouping |
| `environments[].metadata.owner` | string |  | owning team/person |
| `environments[].metadata.links` | map[string]string |  | named external references (name → url) |
| `environments[].metadata.category` | string |  | single classification (e.g. demo/reference/customer) |
| `environments[].cloud` | object | yes |  |
| `environments[].cloud.cloudwatch_export` | string |  | CloudWatchExport selects remote_write (default) or native Metric Streams otlp. |
| `environments[].cloud.provider` | string |  | "aws" (v1) |
| `environments[].cloud.account_id` | string |  |  |
| `environments[].cloud.region` | string |  |  |
| `environments[].cloud.vpc_id` | string |  |  |
| `environments[].cloud.nat_gateways` | int |  |  |
| `environments[].cloud.cloudwatch` | raw yaml (see per-kind config sections) |  | cw_infra sub-family toggles (raw; decoded via registry) |
| `environments[].cloud.aoss` | raw yaml (see per-kind config sections) |  | OpenSearch Serverless config (collections:); absent ⇒ not emitted |
| `environments[].cloud.mwaa` | raw yaml (see per-kind config sections) |  | Managed Workflows for Apache Airflow (environments:); absent ⇒ not emitted |
| `environments[].cloud.glue` | raw yaml (see per-kind config sections) |  | AWS Glue ETL (jobs:); absent ⇒ not emitted |
| `environments[].cloud.bedrock` | raw yaml (see per-kind config sections) |  | AWS Bedrock CloudWatch (models:/sub_signals:); absent ⇒ not emitted |
| `environments[].cloud.agentcore` | raw yaml (see per-kind config sections) |  | AWS Bedrock-AgentCore CloudWatch (agents:/sub_signals:); absent ⇒ not emitted |
| `environments[].cloud.lambda` | raw yaml (see per-kind config sections) |  | FunctionName-only CloudWatch (functions:); remote-write only; absent ⇒ not emitted |
| `environments[].cloud.sqs` | raw yaml (see per-kind config sections) |  | Ordinary CloudWatch queue metrics (queues:); remote-write only; absent ⇒ not emitted |
| `environments[].cloud.dynamodb` | raw yaml (see per-kind config sections) |  | Provisioned CloudWatch table metrics (tables:); remote-write only; absent ⇒ not emitted |
| `environments[].cloud.redshift` | raw yaml (see per-kind config sections) |  | Provisioned cluster snapshots and sparse I/O (clusters:); remote-write only; absent ⇒ not emitted |
| `environments[].cloud.cloudwatch_logs` | raw yaml (see per-kind config sections) |  | Log-group intake metrics (log_groups:); remote-write only; absent ⇒ not emitted |
| `environments[].cloud.scheduler` | raw yaml (see per-kind config sections) |  | EventBridge Scheduler fixed-rate schedules (schedules:); remote-write only; absent ⇒ not emitted |
| `environments[].cloud.pipelines[]` | object |  | Pipelines declares the env's batch data pipelines once (internal/pipelinerun). The resolver hands them to every consuming cloud-service construct (glue, mwaa) and adds each stage as a pipeline_stage failure target named <pipeline>.<stage>. Pipeline names must be unique across all blueprint environments. A glue stage needs a glue block; an orchestrating environment needs an mwaa block that lists it. |
| `environments[].cloud.pipelines[].name` | string |  | Name is the pipeline identity (the Airflow DAG id when MWAA orchestrates it). It must be unique across all blueprint environments, not only this consumer's pipeline list. |
| `environments[].cloud.pipelines[].environment` | string |  | Environment is the MWAA environment orchestrating the pipeline; "" when none does. |
| `environments[].cloud.pipelines[].every` | string |  | Every is the run cadence as a Go duration, 1m to 168h. Real batch pipelines run hourly or daily; sub-hour cadences belong in e2e fixtures. |
| `environments[].cloud.pipelines[].offset` | string |  | Offset is the trigger phase inside Every; "" derives a minute-aligned phase from the seed. |
| `environments[].cloud.pipelines[].stages[]` | object |  | Stages run in order; each run passes through every stage unless one fails. |
| `environments[].cloud.pipelines[].stages[].name` | string |  | Name is the stage (Airflow task) id. |
| `environments[].cloud.pipelines[].stages[].service` | string |  | Service is glue, airflow, lambda, sqs or redshift. |
| `environments[].cloud.pipelines[].stages[].resource` | string |  | Resource is the executing resource: Glue job name, function, queue or cluster. Required except for airflow stages (which run on the orchestrating environment's workers). |
| `environments[].cloud.pipelines[].stages[].duration` | string |  | Duration is the nominal run time of the stage, a Go duration of at least 1s. |
| `environments[].cluster` | object | yes |  |
| `environments[].cluster.emit` | bool | yes | Emit gates all cluster-derived constructs (Kubernetes, EC2, profiling, addons and Fleet Management), not the declaration or workload bindings. Omitted defaults to true. False retains topology without collecting it. |
| `environments[].cluster.nodes[]` | object |  |  |
| `environments[].cluster.nodes[].hostname` | string |  |  |
| `environments[].cluster.nodes[].ip` | string |  |  |
| `environments[].cluster.nodes[].cpus` | int |  |  |
| `environments[].cluster.nodes[].memory_gib` | float |  |  |
| `environments[].cluster.nodes[].arch` | string |  |  |
| `environments[].cluster.type` | string |  | "eks" (v1) |
| `environments[].cluster.name` | string |  |  |
| `environments[].cluster.node_groups[]` | object |  |  |
| `environments[].cluster.node_groups[].name` | string |  |  |
| `environments[].cluster.node_groups[].instance_type` | string |  |  |
| `environments[].cluster.node_groups[].desired` | int |  |  |
| `environments[].cluster.node_groups[].provisioner` | string |  | "managed" (default) \| "karpenter" |
| `environments[].cluster.node_groups[].os` | string |  | ""\|linux\|windows ; "" defaults to linux |
| `environments[].cluster.k8s_monitoring` | object |  |  |
| `environments[].cluster.k8s_monitoring.enabled` | bool |  |  |
| `environments[].cluster.k8s_monitoring.chart_version` | string |  |  |
| `environments[].cluster.k8s_monitoring.alloy` | bool |  |  |
| `environments[].cluster.k8s_monitoring.alloy_version` | string |  | human form ("1.16.3"); canonicalized to "v1.16.3" |
| `environments[].cluster.k8s_monitoring.opencost` | bool |  |  |
| `environments[].cluster.k8s_monitoring.kepler` | bool |  |  |
| `environments[].cluster.k8s_monitoring.features` | map[string]bool |  | Features gates which Alloy collectors a real k8s-monitoring deploy would create. Keys: cluster_metrics, cluster_events, pod_logs, node_logs, profiling, application_observability. Absent/false ⇒ that collector role is not deployed. |
| `environments[].cluster.k8s_monitoring.metrics_replicas` | int |  | MetricsReplicas is the alloy-metrics StatefulSet replica count (does NOT scale with nodes). 0 ⇒ default 1. |
| `environments[].cluster.k8s_monitoring.receiver_as_daemonset` | bool |  | ReceiverAsDaemonset models alloy-receiver as a per-node DaemonSet instead of the synth default (a single Deployment). |
| `environments[].cluster.k8s_monitoring.fleet_management` | bool |  | FleetManagement, when true, registers this cluster's Alloy collectors with the FM API (a fleet_management construct instance is emitted from the cluster path). Requires Enabled. |
| `environments[].cluster.k8s_monitoring.control_plane` | object |  | ControlPlane gates individual control-plane component metric families. |
| `environments[].cluster.k8s_monitoring.control_plane.api_server` | bool |  |  |
| `environments[].cluster.k8s_monitoring.control_plane.kube_proxy` | bool |  |  |
| `environments[].cluster.k8s_monitoring.control_plane.kube_scheduler` | bool |  |  |
| `environments[].cluster.k8s_monitoring.control_plane.kube_controller_manager` | bool |  |  |
| `environments[].cluster.k8s_monitoring.control_plane.kubelet_probes` | bool |  |  |
| `environments[].cluster.k8s_monitoring.pod_logs_method` | string |  | PodLogsMethod selects the pod-log CHART FEATURE and therefore the TRANSPORT, cluster-wide. "opentelemetry" (the default when "" and pod_logs is on) is podLogsViaOpenTelemetry: OTLP log records to /v1/logs, with the destination promoting an allowlisted subset of the resource attributes to Loki stream labels. "kubernetes_api"/"loki" is podLogsViaLoki: a Loki-native push carrying stream labels and structured metadata on the wire. "none"/"objects" emit nothing (objects deferred). Absent pod_logs ⇒ "none". Both transports carry identical content; only the observable shape differs. See signals/k8s.md [slug: k8s-pod-logs]. |
| `environments[].cluster.k8s_monitoring.pod_logs_collector` | string |  | PodLogsCollector selects the cluster-level native-OTLP pod-log resource-attribute profile. It sits beside PodLogsMethod because transport and resource shape are one pod-log concern: a second struct would split it. ""/"k8s_monitoring" retain today's Alloy shape; "otel_collector" models the separately captured OTel-receiver shape. |
| `environments[].cluster.otel` | raw yaml (see per-kind config sections) |  | k8s_cluster receiver-native emission switches; decoded via registry |
| `environments[].cluster.otel_collector_prom` | bool |  | OTelCollectorProm selects the exclusive captured Collector Prometheus envelope. |
| `environments[].cluster.prometheus_operator_remote_write` | raw yaml (see per-kind config sections) |  | PrometheusOperatorRemoteWrite selects the observed Prometheus Operator collector envelope; decoded through the k8s_cluster registry config. |
| `environments[].cluster.default_allow_lists` | raw yaml (see per-kind config sections) |  | DefaultAllowLists selects the version-pinned k8s-monitoring chart family projection; decoded through the k8s_cluster registry config. |
| `environments[].cluster.series_churn_per_minute` | int |  | SeriesChurnPerMinute rotates bounded pod identities through the same declarative seam used by network_topology. Zero preserves the resolved cluster identity set. |
| `environments[].cluster.observability` | object | yes | gates the per-node ec2 CloudWatch lane |
| `environments[].cluster.observability.cloudwatch` | bool | yes | emit the CloudWatch lane (default true) |
| `environments[].cluster.addons[]` | object |  |  |
| `environments[].cluster.addons[].name` | string |  | add-on construct kind (registry key). Also accepts the bare-scalar form `- core_dns`. |
| `environments[].cluster.addons[].<kind config…>` | raw yaml |  | every remaining key is the add-on construct's own config — see the matching `… config` section. |
| `environments[].cluster.platform` | object | yes | node OS/runtime/k8s version (defaults applied when omitted) |
| `environments[].cluster.platform.os_image` | string |  |  |
| `environments[].cluster.platform.os_id` | string |  |  |
| `environments[].cluster.platform.container_runtime` | string |  |  |
| `environments[].cluster.platform.kubelet_version` | string |  |  |
| `environments[].cluster.platform.os` | string |  | "al2" \| "al2023" \| "bottlerocket" (default al2023) |
| `environments[].cluster.platform.kubernetes_version` | string |  | e.g. "1.31" (default) |
| `environments[].cluster.platform.kernel_version` | string |  | optional override of the node kernel string |
| `environments[].databases[]` | object |  |  |
| `environments[].databases[].engine` | string |  | "postgres" \| "mysql" |
| `environments[].databases[].version` | string |  |  |
| `environments[].databases[].name` | string |  |  |
| `environments[].databases[].instance_class` | string |  | e.g. "db.t3.medium"; empty → resolver default |
| `environments[].databases[].observability` | object | yes | nil = CloudWatch only (the defaults) |
| `environments[].databases[].observability.cloudwatch` | bool | yes | emit aws_rds_* CloudWatch family (default true) |
| `environments[].databases[].observability.dbo11y` | bool |  | emit database_observability_* lane (default false) |
| `environments[].databases[].observability.digests` | int |  | dbo11y query-catalogue size (default 40); ignored unless dbo11y |
| `environments[].databases[].resource` | string |  | Resource binds the database's CloudWatch and optional PostgreSQL/MySQL dbo11y constructs to a declared causal `dependency` or `pool` resource (environments[].resources), so they follow the shared model instead of the database-axis failure modes. Optional. A bound database is no longer a database-axis incident target (slow_query_storm, connection_saturation and the other database modes name an unknown target at load); the resource-axis modes move it. Needs the CloudWatch lane and constructs that support binding. DocumentDB/Neptune dbo11y remains unsupported. Pool connections use the trailing-minute mean busy count; dbo11y query and existing synthetic wait durations scale with mean latency, without cause attribution. |
| `environments[].caches[]` | object |  |  |
| `environments[].caches[].engine` | string |  | "redis" |
| `environments[].caches[].version` | string |  |  |
| `environments[].caches[].name` | string |  |  |
| `environments[].caches[].instance_class` | string |  | e.g. "cache.r6g.large"; empty → resolver default |
| `environments[].caches[].observability` | object | yes |  |
| `environments[].caches[].observability.cloudwatch` | bool | yes | emit the CloudWatch lane (default true) |
| `environments[].resources[]` | object |  | Resources opts the environment into the causal request model (internal/causal): the pools, concurrency limits, queues, quotas, dependencies, credentials and rules requests meet. Names are unique across the blueprint and are incident targets on the `resource` axis; a name `<base>-<lower(env)>` is also reached by the base name in every environment. The resolver hands the blueprint's whole set to every consuming construct and workload. Omitted = no causal model and unchanged output. |
| `environments[].resources[].name` | string |  | Name is the resource identity and its incident target on axis `resource`. Unique across the whole blueprint. A name of the form `<base>-<lower(env)>` is also reachable through the base name, which then targets that resource in every environment. |
| `environments[].resources[].kind` | string |  | Kind is pool, concurrency, queue, quota, dependency, credential or rule. |
| `environments[].resources[].demand` | object | yes | Demand is the offered load in requests (or messages) per second, or the upstream resource it comes from. Required for pool, concurrency, queue and quota. It must cover every request that passes through the resource; callers' retries add to it. |
| `environments[].resources[].demand.off_peak_rps` | float |  | OffPeakRPS is the rate at the bottom of the business curve. |
| `environments[].resources[].demand.peak_rps` | float |  | PeakRPS is the rate at the top of the business curve. |
| `environments[].resources[].demand.load` | string |  | Load is business (default: the environment's diurnal and weekly curve, as the app workload's traffic) or constant (peak_rps scaled by the volume multiplier). |
| `environments[].resources[].demand.from` | string |  | From names an upstream capacity resource (pool, concurrency, queue or quota) whose served rate is this resource's demand (a queue's processed rate, the others' admitted rate). With from, off_peak_rps, peak_rps and load are omitted. |
| `environments[].resources[].size` | int |  | Size is the connection count (pool), concurrency limit (concurrency) or consumer count (queue). Integer >= 1. |
| `environments[].resources[].shared_concurrency` | object | yes | SharedConcurrency optionally limits the combined occupancy of concurrency resources in this environment. Each member keeps its own size and hold. |
| `environments[].resources[].shared_concurrency.group` | string |  | Group names the shared pool. Use the same name and limit on every member. |
| `environments[].resources[].shared_concurrency.limit` | int |  | Limit is the positive number of simultaneous executions available to the group. |
| `environments[].resources[].hold_ms` | float |  | HoldMS is the mean hold, execution or processing time per request at baseline, in ms, including the held-across dependency's baseline latency, so it is at least that latency_ms. Required for pool, concurrency and queue. |
| `environments[].resources[].hold_ms_idle` | float | yes | HoldMSIdle sets the concurrency hold at zero environment load. The baseline rises linearly to hold_ms at factor 1, independently of demand.load. Must be positive, at most hold_ms and at least the held_across latency_ms. |
| `environments[].resources[].failed_hold_ms` | float | yes | FailedHoldMS is optional for pool and concurrency only. It is the holder's own work before a failed call in milliseconds, excluding acquisition wait, attempts and backoff. Must be finite and in [0, hold_ms]. Omit for 10% of the current baseline hold. |
| `environments[].resources[].held_across` | string |  | HeldAcross names a dependency resource (pool, concurrency, queue; optional). The effective hold is baseline hold + latency_ms(dependency) x (latency factor - 1), and the dependency's unavailability and its credentials' failures fail admitted work. |
| `environments[].resources[].acquire_timeout_ms` | float |  | AcquireTimeoutMS bounds how long a request waits for a pool connection before the acquisition fails. Required for pool. |
| `environments[].resources[].limit_rps` | float |  | LimitRPS is the admitted rate of a quota. Required for quota. |
| `environments[].resources[].max_depth` | float |  | MaxDepth bounds a queue's backlog in messages; arrivals beyond it are rejected. Omitted means unbounded. |
| `environments[].resources[].latency_ms` | float |  | LatencyMS is a dependency's baseline latency in ms. It is the base duration of a node bound to the dependency, and the unit by which dependency_slow stretches every pool, concurrency or queue held across it: effective hold = baseline hold + latency_ms x (latency factor - 1). Must be > 0 when any resource names the dependency in held_across. |
| `environments[].resources[].slow_factor` | float |  | SlowFactor is a dependency's latency multiplier under dependency_slow at intensity 1. Default 4, at least 1. |
| `environments[].resources[].of` | string |  | Of names the dependency a credential authenticates. Required for credential. |
| `environments[].resources[].credential_type` | string |  | CredentialType is server_certificate, client_certificate or token. Required for credential. |
| `environments[].resources[].reject_share` | float |  | RejectShare is the share of arrivals a fully regressed rule rejects, in (0,1]. Required for rule. |
| `environments[].resources[].knee` | float |  | Knee is the utilization where waiting begins (pool, queue). Default 0.8, in (0,1). |
| `environments[].resources[].error` | object | yes | Error optionally overrides the default failure status, error type, exception type and message. Values only, never names. |
| `environments[].resources[].error.status` | int |  | Status is the HTTP status of the failure, 400 to 599. Not allowed on a dependency or a certificate credential (their failures have no HTTP status). |
| `environments[].resources[].error.type` | string |  | Type is the error.type value. |
| `environments[].resources[].error.exception` | string |  | Exception is the exception.type value; empty means none unless Type is class-like. |
| `environments[].resources[].error.message` | string |  | Message is the human message naming the cause. |
| `workloads[]` | object |  |  |
| `workloads[].type` | string |  | workload kind — the registry key (e.g. web_service) |
| `workloads[].name` | string |  | unique workload instance name |
| `workloads[].runs_on` | string |  | the cluster/environment this workload runs on |
| `workloads[].replicas` | int |  | pod count driving node derivation (default 2) |
| `workloads[].calls[]` | object |  | downstream DB/cache hops this workload makes |
| `workloads[].calls[].db` | string |  | name of a declared database this workload calls |
| `workloads[].calls[].cache` | string |  | name of a declared cache this workload calls |
| `workloads[].<kind config…>` | raw yaml |  | every remaining key is the workload kind's own config — see the matching `… workload config` section. |
| `features` | map[string]raw yaml (see per-kind config sections) |  | Grafana Cloud products (sm, fleet); `enabled` reserved (default true) |
| `integrations` | map[string]raw yaml (see per-kind config sections) |  | external sources GC ingests (cloudflare, csp_*); same decode + `enabled` key |
| `incidents[]` | object |  |  |
| `incidents[].kind` | string |  |  |
| `incidents[].scenario` | string |  | if set, schedules a whole ScenarioDecl; Kind/Target must be empty |
| `incidents[].target` | string |  | workload/cluster/db/cache instance name ("" = blueprint-wide) |
| `incidents[].at` | string |  | RFC3339 or "2006-01-02T15:04[:05]" (blueprint timezone) |
| `incidents[].every` | string |  | Every, when set, makes the incident INTERVAL-RECURRING: it fires for For out of every Every (a Go duration, e.g. "10m"), repeating continuously and anchored on the Unix epoch. At is ignored and must be empty when Every is set (load rejects setting both). |
| `incidents[].for` | string |  | Go duration ("20m") |
| `incidents[].intensity` | float |  | [0,1]; scheduled default 1.0 only when omitted |
| `scenarios[]` | object |  |  |
| `scenarios[].name` | string |  |  |
| `scenarios[].title` | string |  | human display; defaults to Name |
| `scenarios[].summary` | string |  | one-line "what it causes" |
| `scenarios[].effects[]` | object |  |  |
| `scenarios[].effects[].mode` | string |  |  |
| `scenarios[].effects[].target` | string |  |  |
| `scenarios[].effects[].intensity` | float |  | [0,1]; scheduled default 1.0 only when omitted |
| `hosts[]` | object |  | traditional non-k8s machines (node/windows/macos exporter + optional docker) |
| `hosts[].name` | string |  | Name is the hostname — the `instance` label and identity. Required, unique. |
| `hosts[].os` | string |  | OS selects the exporter vocabulary: linux \| windows \| macos. Default: linux. |
| `hosts[].ip` | string |  | IP is the optional private address (node_network_info / windows). Omitted when "". |
| `hosts[].cpus` | int |  | CPUs is the logical CPU count. Default: 2. |
| `hosts[].memory_gb` | int |  | MemoryGB is total RAM in GiB. Default: 8. |
| `hosts[].metrics_profile` | string |  | MetricsProfile selects the kept metric set: integration (cost-controlled GC integration allowlist) \| full (broad default-Alloy surface). Default: integration. |
| `hosts[].os_version` | string |  | OSVersion feeds *_os_info (e.g. "22.04" / "Server 2022" / "14.5"). Optional; sensible default per OS. |
| `hosts[].kernel` | string |  | Kernel feeds node_uname_info (linux/macos, e.g. "6.8.0-40-generic"). Optional; sensible default per OS. |
| `hosts[].otel` | raw yaml (see per-kind config sections) |  | OTel carries the optional hostmetricsreceiver-shaped native OTLP metrics switch. It is decoded into the registered host construct config during resolution. |
| `hosts[].observability` | object | yes | Observability gates the docker lane and host logs. |
| `hosts[].observability.docker` | bool | yes | Docker emits the Docker cadvisor metric lane + container log streams. Default: false. |
| `hosts[].observability.logs` | bool | yes | Logs emits the host log streams (journal/winevent/file). Default: true. |

## agentcore config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_bedrock_agentcore_* CloudWatch metrics for Bedrock AgentCore (invocation-class + resource-usage families)

| key | type | optional | description |
|---|---|---|---|
| `agents[]` | string |  | Agents is the list of agent logical names rendered for resource-usage dims. Default: ["planner","retriever"] — generic, no customer/blueprint strings. |
| `sub_signals[]` | string |  | SubSignals selects which families to emit. Valid: runtime, resource_usage, usage_logs, gateway (deferred Spec 3). Empty ⇒ runtime + resource_usage + app_logs (always) emit; usage_logs is opt-in. |
| `runtimes[]` | object |  | Runtimes binds declared agents' runtimes to causal `concurrency` resources of the blueprint (environments[].resources). A bound runtime emits its own invocation-class series, named by the runtime ARN, read from the shared causal model's window: throttles are the rejected requests, invocations the admitted ones, system_errors the admitted requests that failed (held-across dependency unavailability and credential failures), total_errors their sum and latency the invocations' elapsed time: the effective hold for those that complete and, for those the model fails, the time until their failed call. Nothing is re-simulated. The other invocation-class families have no modelled source and are omitted for a bound runtime. The deployment-wide series (name `.../runtime/global`) and every other family are unchanged, and keep responding to the region-scoped agentcore_throttle mode, which a bound runtime ignores: its capacity constraint is concurrency_reduced on its resource, and a held-across dependency's faults reach it through the resource. Omitted keeps today's output byte for byte. |
| `runtimes[].agent` | string |  | Agent names an entry of Config.Agents (including the default list when agents is empty). One runtime appears at most once. |
| `runtimes[].resource` | string |  | Resource names a `concurrency` resource of environments[].resources; one resource binds at most one runtime. The runtime's request, throttle and error families are its window. |

## alloy_health config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

Alloy pipeline meta-health (otelcol_*) + content-strip sentinel

| key | type | optional | description |
|---|---|---|---|
| `syslog` | object | yes | Optional receiver shape; no logs are emitted by this addon. |
| `syslog.receiver` | string |  |  |
| `syslog.receiver_id` | string |  |  |
| `syslog.on_error` | string |  |  |
| `syslog.use_rfc5424_message` | bool |  |  |
| `syslog.rfc5424_allow_empty_msg` | bool |  |  |
| `syslog.site` | string |  |  |
| `syslog.device` | string |  |  |
| `syslog.source_type` | string |  |  |
| `syslog.severity` | string |  |  |
| `syslog.service` | string |  |  |
| `syslog.add_attributes` | bool |  |  |
| `syslog.preserve_connection_ip` | bool |  |  |
| `syslog_records_per_min` | float |  | Operator-declared aggregate healthy intake; default zero. |
| `gateway` | object | yes | Optional declared process pool; replaces legacy HA reporters when present. |
| `gateway.pool` | string |  | Bounded cluster_name for this Alloy pool. |
| `gateway.site` | string |  | Documentation-only operator site, never a vendor label. |
| `gateway.pool_size` | int |  | Must equal the declared member inventory (2..16). |
| `gateway.members[]` | object |  | Declared virtual processes, not inferred GPU hosts. |
| `gateway.members[].instance` | string |  | Explicit scrape host:port (unique in this pool). |
| `gateway.members[].job` | string |  | Bounded operator scrape job. |
| `gateway.members[].roles[]` | string |  | otlp_receive, central_scrape, syslog, cloud_forward. |
| `gateway.queue_capacity` | int |  | Requests/batches per member and signal; modeled persistence, not disk bytes. |
| `gateway.drain_requests_per_min` | float |  | Successful send service capacity per signal and member. |
| `gateway.inputs[]` | object |  | Explicit incoming batches and constant items per batch. |
| `gateway.inputs[].signal` | string |  | traces, metrics or logs. |
| `gateway.inputs[].requests_per_min` | float |  | Incoming batches per enabled input role, shaped by business factor. |
| `gateway.inputs[].items_per_request` | int |  | Spans, points or records per fixed-size modeled request. |
| `gateway.scrape_targets` | int |  | Pool-wide bounded targets divided over live scrape-role members. |
| `gateway.source_victim` | int |  | Zero-based local member for loss, reload and same-process source gap. |

## aoss config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_aoss_* CloudWatch metrics for Amazon OpenSearch Serverless (collection-scoped + OCU)

| key | type | optional | description |
|---|---|---|---|
| `collections[]` | string |  | Collections is the list of OpenSearch Serverless collection names to emit. If empty, one synthetic collection derived from fx.Seed is used. |

## argocd config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

Argo CD application-controller / server / repo-server / applicationset metrics

_(no configurable fields)_

## bcm config

**Location:** `integrations.bcm`  ·  **group:** integration

Base Command Manager CMDaemon exporter for selected GPU pools

| key | type | optional | description |
|---|---|---|---|
| `head_node` | string |  | Required synthetic hostname for the exporter instance. No connection is made. |
| `forward_alerts` | bool |  | Emit synthetic Alertmanager webhook logs for selected NVL72 rack leaks and domain degradation. |

## bedrock config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_bedrock_* CloudWatch metrics for Bedrock model invocations, agents, and guardrails

| key | type | optional | description |
|---|---|---|---|
| `models[]` | string |  | Models is the list of model IDs to emit per-model series for. Defaults to defaultModels when empty. |
| `sub_signals[]` | string |  | SubSignals selects which metric families to emit. Valid values: models, agents, guardrails, invocation_logs, application_profiles. Empty (or omitted) means all configured families are emitted. |
| `application_profiles[]` | object |  | ApplicationProfiles optionally associates each agent with a synthetic application inference profile and a separate pricing model. No declarations means no profile output. |
| `application_profiles[].id` | string |  | ID is a fictional opaque alphanumeric profile ID, not an ARN or foundation model ID. |
| `application_profiles[].agent` | string |  | Agent names the owning agent in the blueprint. It is not a wire label or a tag readback. |
| `application_profiles[].provider` | string |  | Provider is bedrock, matching the generation provider used for pricing. |
| `application_profiles[].model` | string |  | Model retains the foundation model identity separately from the profile ID. |
| `application_profiles[].requests_per_min` | float |  | RequestsPerMin is explicit constant traffic, with a real-world basis beside its YAML value. Fractional rates produce whole observations in UTC minute windows, including idle minutes. |
| `application_profiles[].input_tokens_per_request` | int |  | InputTokensPerRequest is a synthetic constant request size, not a captured production mean. |
| `application_profiles[].output_tokens_per_request` | int |  | OutputTokensPerRequest is a synthetic constant response size. |
| `application_profiles[].latency_ms_per_request` | float |  | LatencyMSPerRequest is synthetic constant per-request latency in milliseconds. |
| `application_profiles[].estimated_tpm_quota_usage_per_request` | int |  | EstimatedTPMQuotaUsagePerRequest is an explicit synthetic quota estimate; no formula relating it to token usage, maxTokens or pricing is inferred from the tiny capture. |

## beyla_agent config

**Location:** `integrations.beyla_agent`  ·  **group:** integration

Grafana Beyla agent self/internal metrics (beyla_internal_* / beyla_bpf_* from /internal/metrics; mode-aware, substrate-scoped)

| key | type | optional | description |
|---|---|---|---|
| `internal_metrics` | object | yes | InternalMetrics selects exactly one Beyla internal-metrics exporter: "prometheus" (the default), "otel", or "disabled". Beyla rejects an OTLP and Prometheus internal-metrics exporter configured together, so the construct declares only the selected signal lane. |
| `internal_metrics.exporter` | string |  |  |
| `mode` | string |  | Mode is the deployment substrate: "kubernetes" (default) \| "standalone". |
| `instrumented_processes` | int |  | InstrumentedProcesses is the count of eBPF-instrumented processes on this node (drives beyla_instrumented_processes). Default 4. |
| `version` | string |  | Version is the Beyla version stamped in the build-info gauge (default "1.9.0"). |
| `revision` | string |  | Revision is the Beyla git revision stamped in the build-info gauge (default "unknown"). |
| `cluster` | string |  | Identity — kubernetes mode: |
| `node` | string |  |  |
| `host` | string |  | Identity — standalone mode: |

## cert_manager config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

cert-manager certificate/issuer/ACME metrics

| key | type | optional | description |
|---|---|---|---|
| `job_mode` | string |  | JobMode selects the job label value. "" or "autodiscovery" → "cert-manager" (annotation-autodiscovery path, default) "integration" → "integrations/cert-manager" (chart feature-integrations path) |

## cloudflare config

**Location:** `integrations.cloudflare`  ·  **group:** integration

Cloudflare zone + tunnel metrics (lablabs exporter shape)

| key | type | optional | description |
|---|---|---|---|
| `zone` | string |  |  |
| `account` | string |  |  |
| `colocations[]` | string |  |  |
| `tunnels[]` | object |  |  |
| `tunnels[].name` | string |  |  |

## cloudwatch_logs config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

AWS/Logs intake and optional Lambda delivery observations (remote-write only)

| key | type | optional | description |
|---|---|---|---|
| `log_groups[]` | object |  |  |
| `log_groups[].name` | string |  |  |
| `log_groups[].events_per_second` | float | yes |  |
| `log_groups[].uncompressed_bytes_per_event` | float | yes |  |
| `log_groups[].subscription_filters[]` | object |  | SubscriptionFilters optionally declare independent Lambda delivery observations; omitted emits only legacy intake. At most 100 filters total across all groups. |
| `log_groups[].subscription_filters[].name` | string |  | Name is required, unpadded and unique within the owning log group. |
| `log_groups[].subscription_filters[].destination_type` | string |  | DestinationType must be exactly Lambda, the observed P21 selector literal. |
| `log_groups[].subscription_filters[].period_observation` | object |  | PeriodObservation requires all four whole finite nonnegative values, including explicit zero. Per active minute four value stats=x, sample_count=1, never x. |
| `log_groups[].subscription_filters[].period_observation.delivery_errors` | float | yes | DeliveryErrors counts errored log events, not terminal losses; maximum 60000001. |
| `log_groups[].subscription_filters[].period_observation.delivery_throttling` | float | yes | DeliveryThrottling counts throttled log events, not API requests; maximum 60000001. |
| `log_groups[].subscription_filters[].period_observation.forwarded_log_events` | float | yes | ForwardedLogEvents counts forwarded log events, not invocations; maximum 60000001. |
| `log_groups[].subscription_filters[].period_observation.forwarded_bytes` | float | yes | ForwardedBytes is already-compressed bytes, not intake bytes; maximum 3932160065536. |

## cluster_autoscaler config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

cluster-autoscaler controller metrics

| key | type | optional | description |
|---|---|---|---|
| `min_nodes` | int |  |  |
| `max_nodes` | int |  |  |

## core_dns config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

CoreDNS server/cache/forward metrics

_(no configurable fields)_

## csp_azure config

**Location:** `integrations.csp_azure`  ·  **group:** integration

Grafana CSP Azure integration: azure_* window-gauge metrics + Event Hubs log streams

| key | type | optional | description |
|---|---|---|---|
| `subscriptions` | int |  | Subscriptions is the number of synthetic Azure subscriptions to emit (default 2). |
| `company` | string |  | Company is the slug used to build subscription names (default "demo"). |
| `sub_signals[]` | string |  | SubSignals is the set of sub-signals to emit. When empty, all are enabled. Valid values: compute, databases, storage, networking, messaging, logs, ai. NOTE: "ai" is OPT-IN and is NOT included in the default set — it must be named explicitly (e.g. sub_signals: [ai]) to emit Cognitive Services / Azure OpenAI metrics. |
| `ingestion_path` | string |  | IngestionPath selects the Azure→Mimir ingestion path the estate emulates (signals/cspazure.md [slug: cspazure], SK-16): "serverless" (the GC cloud/azure managed scraper — the PREFERRED default) or "azure_exporter" (prometheus.exporter.azure). The two label the same metrics differently (job, resourceID casing, instance, interval/timespan, dimension key form, HttpStatusGroup casing). Default "serverless". |
| `credential` | string |  | Credential is the managed-scraper credential name surfaced as the `credential` label on EVERY serverless-path series (e.g. "ps_azure"). Deployment-specific (like an AWS account_id). Ignored on the azure_exporter path (which has no credential label). Defaults to "azure" on the serverless path when omitted. |
| `tags` | map[string]string |  | Tags are resource tags surfaced as `tag_<key>` labels on EVERY series, on both paths (serverless via the managed scraper's `tags` setting; azure_exporter via `included_resource_tags`). OPT-IN: when omitted, NO tag labels are emitted — matching a default managed scraper (live-confirmed: the default scraper surfaces no tags). Use lowercase CAF keys (e.g. app, env, owner, costcenter) for cross-cloud consistency. |
| `tenant_id` | string |  | TenantID is the Azure tenant identity carried by the native Azure Monitor receiver resource attributes. It is synthetic blueprint identity, not a credential. |
| `identity_prefix` | string |  | IdentityPrefix opts a blueprint into a distinct deterministic subscription identity. Empty preserves the historical fixed-by-index subscription IDs byte-for-byte. Substrate-scoped Azure blueprints that can be selected together should set this. |
| `otlp_metrics` | bool |  | OTLPMetrics enables the opt-in native Azure Monitor receiver-shaped metrics lane. The default is false so existing scrape and log output remains unchanged. |

## csp_gcp config

**Location:** `integrations.csp_gcp`  ·  **group:** integration

GCP Cloud Monitoring (stackdriver_*) metrics + logs

| key | type | optional | description |
|---|---|---|---|
| `projects` | int |  | Projects is the number of synthetic GCP projects to emit (default 2). |
| `company` | string |  | Company is the company slug for project IDs: "<company>-NN" (default "demo"). |
| `sub_signals[]` | string |  | SubSignals is the per-service-family emission switch. When empty, all families are enabled. Set to a non-empty list to emit only those families and suppress the rest. Valid values: compute, databases, storage, networking, loadbalancing, pubsub, cloudrun, bigtable, logs. OPT-IN ONLY (not in default set): vertex — Vertex AI Endpoint + Model Invocation metrics. Blueprint must list it explicitly: sub_signals: [vertex] |
| `otel` | object | yes | OTel controls the optional native Cloud Monitoring receiver-shaped metrics lane. It is opt-in so the established Prometheus scrape and log lanes remain unchanged. |
| `otel.metrics` | bool |  |  |

## cw_infra config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

AWS CloudWatch infrastructure metric-stream families (ALB/NLB/EBS/NAT/S3/EKS/Firehose)

| key | type | optional | description |
|---|---|---|---|
| `albs` | int | yes | ALBs is the number of Application Load Balancer instances to emit: nil/omitted → default 1; explicit 0 disables the ALB family entirely; N emits N. See albCount. |
| `s3_buckets` | int | yes | S3Buckets is the number of S3 buckets to emit: nil/omitted → default 2; explicit 0 disables the S3 family entirely; N emits N. See s3Count. |
| `firehose` | bool | yes | emit Firehose pipeline-health metrics (default true) |
| `nlb` | bool | yes | emit AWS/NetworkELB family (default true) |
| `ebs` | bool | yes | emit AWS/EBS family (default true) |
| `nat_gateway` | bool | yes | emit AWS/NATGateway family (default true) |
| `eks` | bool | yes | emit AWS/EKS control-plane family (default true) |
| `private_link` | bool | yes | emit AWS/PrivateLink endpoints+services families (default true) |

## datadog_receiver config

**Location:** `integrations.datadog_receiver`  ·  **group:** integration

Host or Kubernetes Datadog Agent to Alloy Datadog receiver native metric egress

| key | type | optional | description |
|---|---|---|---|
| `mode` | string |  | kubernetes (default) or host |
| `deployment_environment` | string |  | required only for the observed host example |
| `host_name` | string |  |  |
| `service_name` | string |  |  |
| `source` | string |  |  |
| `increments_per_minute` | float |  |  |
| `cpus` | int |  | host mode only, required: logical CPUs |
| `memory_gb` | int |  | host mode only, required: total RAM in GiB |

## dbo11y_mysql config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

Database Observability MySQL lane (metrics + log ops)

_(no configurable fields)_

## dbo11y_postgres config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

Database Observability Postgres lane (metrics + log ops)

_(no configurable fields)_

## dcgm config

**Location:** `integrations.dcgm`  ·  **group:** integration

Pinned H100 SXM HGX DCGM exporter telemetry

| key | type | optional | description |
|---|---|---|---|
| `profile` | string |  | stock (default), dcp, or fault-detection; H100 HGX only. |
| `mode` | string |  | host (default) or kubernetes; allocation labels are conditional. |
| `memory_temperature_offset_c` | float | yes | Explicit synthetic HBM/core offset, not a vendor temperature limit. |
| `tensor_activity_fraction` | float |  | Workload fraction using tensor pipes, 0..1. |
| `memory_copy_activity_fraction` | float |  | Workload fraction exercising device-memory copies, 0..1. |
| `encoder_activity_fraction` | float |  | Workload fraction exercising encoder engines, 0..1. |
| `decoder_activity_fraction` | float |  | Workload fraction exercising decoder engines, 0..1. |
| `pcie_rx_bytes_per_second` | float |  | Declared traffic at full workload utilization; not a hardware bandwidth claim. |
| `pcie_tx_bytes_per_second` | float |  | Declared traffic at full workload utilization. |
| `nvlink_mb_per_second` | float |  | Declared aggregate MB/s at full workload utilization. |
| `window_seconds` | int |  | Exporter event window; default 300 seconds from the pinned capture. |
| `collection_interval_ms` | int |  | Modeled field sampling interval; default 5000 ms from the pinned capture. |
| `xid_code` | int |  | Explicit sourced nonfatal event code used by gpu_xid_burst; default 48. |
| `xid_events_per_observation` | int |  | Explicit burst size per active emitter observation; default 1. |
| `ecc_errors_per_observation` | int |  | Synthetic DBE events during dcgm_ecc_error_growth; default 1. |
| `remapped_rows_per_observation` | int |  | Synthetic uncorrectable remapped rows during that event; default 1, not a vendor conversion ratio. |

## docdb config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_docdb_* CloudWatch metrics for one DocumentDB cluster (WRITER/READER role split)

_(no configurable fields)_

## dynamodb config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

Explicit provisioned DynamoDB tables (remote-write only)

| key | type | optional | description |
|---|---|---|---|
| `account` | object |  |  |
| `account.max_reads` | float |  |  |
| `account.max_writes` | float |  |  |
| `account.max_table_reads` | float |  |  |
| `account.max_table_writes` | float |  |  |
| `tables[]` | object |  |  |
| `tables[].name` | string |  |  |
| `tables[].collector_name` | string |  |  |
| `tables[].provisioned_reads` | float |  |  |
| `tables[].provisioned_writes` | float |  |  |
| `tables[].write_source` | string |  | Omitted selects TableName-only. Customer selects customer-origin writes; GlobalTable selects replicated writes, excluding customer-origin writes. The declared operation write demand belongs exclusively to that source. |
| `tables[].replication` | object | yes | Replication is required only with GlobalTable; replica writes are not successful customer PutItem API calls and produce no PutItem latency. |
| `tables[].replication.writes_per_second` | float |  |  |
| `tables[].replication.units_per_write` | float |  |  |
| `tables[].conditional_failures_per_second` | float |  |  |
| `tables[].operations[]` | object |  |  |
| `tables[].operations[].name` | string |  |  |
| `tables[].operations[].requests_per_second` | float |  |  |
| `tables[].operations[].read_units` | float |  |  |
| `tables[].operations[].write_units` | float |  |  |
| `tables[].operations[].latency_ms` | float |  |  |
| `tables[].operations[].returned_items` | float |  |  |
| `tables[].operations[].load` | string |  | Load overrides the table's load for this operation: "constant" or "business" (see Table.Load). Omitted inherits the table. |
| `tables[].operations[].latency_min_ms` | float |  | LatencyMinMS optionally declares the lower per-request latency bound around LatencyMS (the mean), as an explicit operator assumption. Declared together with LatencyMaxMS (both or neither), with LatencyMinMS <= LatencyMS <= LatencyMaxMS. Declared, the reported Minimum/Maximum differ from the Average (and the Average drifts slightly per window) instead of all three equalling LatencyMS. Omitted keeps constant latency. |
| `tables[].operations[].latency_max_ms` | float |  | LatencyMaxMS is the upper per-request latency bound; see LatencyMinMS. |
| `tables[].operations[].throttled_requests_per_second` | float |  | ThrottledRequestsPerSecond optionally declares requests of this operation rejected for exceeding provisioned throughput, an explicit operator assumption (omitted or zero: no throttling and no throttle series). Throttled requests are separate from requests_per_second: they consume no capacity and have no latency or returned items. Admitted only for GetItem and PutItem, the operations a lab capture of a provisioned table observed. Each throttled request is one sample of 1 in ThrottledRequests (TableName+Operation) and in ReadThrottleEvents (GetItem) or WriteThrottleEvents (PutItem) on TableName; unthrottled requests add no zero samples. Follows the operation's load. |
| `tables[].operations[].resource` | string |  | Resource binds the operation to a declared `quota` resource of the blueprint's causal model (environments[].resources), counted in QuotaUnit. The quota is then the operation's whole arrival declaration: its admitted volume is the successful requests (consuming capacity and observing latency) and its rejected volume the throttled requests (ThrottledRequests, and ReadThrottleEvents for GetItem or WriteThrottleEvents for PutItem), read from the shared model, never re-simulated. A bound operation omits requests_per_second, throttled_requests_per_second and load; read_units or write_units, latency and the latency bounds keep their meaning. Admitted only for GetItem and PutItem, the operations whose throttle families a lab capture observed. One resource binds at most one operation. A table whose GetItem and PutItem operations are all bound is not a table-axis target: quota_reduced on the resource throttles it instead. Omitted keeps the declared-rate behaviour, so default output is unchanged. |
| `tables[].operations[].quota_unit` | string |  | QuotaUnit is the unit the bound quota's demand and limit_rps count, per second: requests, read_units (GetItem) or write_units (PutItem). Required with resource and only with it. Capacity units convert to requests by the operation's own read_units or write_units per request, the AWS provisioned-capacity rule (https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/provisioned-capacity-mode.html): one RCU is one strongly consistent read per second, or two eventually consistent reads, of an item up to 4 KB, and one WCU is one write per second of an item up to 1 KB, item sizes rounding up to the next unit. A quota in units is the table capacity the operation draws on, so its limit_rps (with the table's other declared demand) must fit the provisioned capacity. |
| `tables[].stream` | object | yes |  |
| `tables[].stream.label` | string |  |  |
| `tables[].stream.requests_per_second` | float |  |  |
| `tables[].stream.records_per_request` | float |  |  |
| `tables[].stream.bytes_per_record` | float |  |  |
| `tables[].stream.latency_ms` | float |  |  |
| `tables[].load` | string |  | Load selects how the table's operation rates (and GlobalTable replicated writes) follow time. Omitted or "constant" keeps the fixed operator rates. "business" treats each declared rate as the PEAK (plateau) rate and scales it by the blueprint business curve (never above 1, so the provisioned-capacity guard checked at Build still holds). An operation's own load overrides this. |

## ebs_csi config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

AWS EBS CSI Driver controller metrics (aws_ebs_csi_api_request_duration_seconds, aws_ebs_csi_ec2_collector_duration_seconds, aws_ebs_csi_ec2_collector_scrapes_total); no per-volume series (SK-12)

_(no configurable fields)_

## ec2 config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_ec2_* CloudWatch metrics correlated to the cluster nodes

_(no configurable fields)_

## elasticache config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_elasticache_* CloudWatch metrics for one cache cluster

_(no configurable fields)_

## envoy_gateway config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

Envoy Gateway control-plane (xds_*/watchable_*/controller_runtime_*) and data-plane (envoy_*) metrics

| key | type | optional | description |
|---|---|---|---|
| `proxy_telemetry` | object | yes |  |
| `proxy_telemetry.otel_sink` | bool |  |  |
| `proxy_telemetry.prometheus_disable` | bool |  |  |
| `gateway_telemetry` | object | yes |  |
| `gateway_telemetry.otel_sink` | bool |  |  |
| `gateway_telemetry.prometheus_disable` | bool |  |  |

## etcd config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

etcd control-plane metrics (integrations/etcd)

_(no configurable fields)_

## external_dns config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

ExternalDNS — external_dns_controller_* / registry_* / source_* / build_info + JSON logs

_(no configurable fields)_

## fleet_management config

**Location:** `features.fleet_management`  ·  **group:** feature

fake Fleet Management collector roster (Alloy self-metrics)

| key | type | optional | description |
|---|---|---|---|
| `collectors_per_os` | map[string]int |  | CollectorsPerOS maps OS name (linux/windows/darwin) → desired fake collector count. Absent OS types emit no collectors (not an error — I13: absent ⇒ omitted). |

## glue config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_glue_* CloudWatch metrics for AWS Glue ETL jobs (namespace: Glue, no AWS/ prefix)

| key | type | optional | description |
|---|---|---|---|
| `jobs[]` | string |  | Jobs is the list of AWS Glue job names to emit. If empty, one synthetic job derived from fx.Seed is used. |
| `extended_metrics` | bool |  | ExtendedMetrics adds 25 captured Glue families, including executor, resource, throughput and successful-run metrics. Requires CloudWatch remote_write. |

## gpu_operator config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

NVIDIA GPU Operator controller and GPU-bound Kubernetes operands

_(no configurable fields)_

## graph2otel config

**Location:** `integrations.graph2otel`  ·  **group:** integration

Graph2otel exporter with a shared fictional tenant and explicitly enabled signal families

| key | type | optional | description |
|---|---|---|---|
| `tenant` | object |  |  |
| `tenant.id` | string |  | ID overrides the declaration-seeded tenant GUID. Use a synthetic UUID only. |
| `tenant.display_name` | string |  | DisplayName is the fictional tenant name. Defaults to Example Tenant. |
| `tenant.domain` | string |  | Domain overrides the synthetic verified domain with an example.com, example.net or example.org domain or subdomain. |
| `tenant.user_count` | int | yes | UserCount is the synthetic census size. Omitted models a small office with 25 people; zero is allowed. |
| `tenant.sites[]` | object |  | Sites sets the offices used for geography, time zones and local network joins. Omitted models one UK office. |
| `tenant.sites[].name` | string |  | Name is a unique synthetic site key used by trunks. Use letters, digits, dots, underscores or hyphens. |
| `tenant.sites[].country` | string |  | Country is the two-letter country code. |
| `tenant.sites[].time_zone` | string |  | TimeZone is the site's IANA time zone for business-hours arrivals. |
| `tenant.sites[].latitude` | float |  | Latitude is the office region's latitude in degrees. |
| `tenant.sites[].longitude` | float |  | Longitude is the office region's longitude in degrees. |
| `tenant.sites[].subnets[]` | string |  | Subnets are non-overlapping private or documentation CIDRs; omitted generates a private subnet. |
| `tenant.sites[].phone_count` | int |  | PhoneCount reserves fictional numbers for this site. Sites share each pool within a tenant. |
| `tenant.sites[].phone_pool` | string |  | PhonePool selects a fictional range matching the site country (GB or DE, 1,000 each, or US, 100). Omitted uses GB at any site. |
| `tenant.trunks[]` | object |  | Trunks declares calling routes by site. Omitted creates one synthetic trunk per site; an empty list creates none. |
| `tenant.trunks[].name` | string |  | Name is the unique synthetic trunk name. |
| `tenant.trunks[].site` | string |  | Site names the site attached to the trunk. |
| `tenant.trunks[].fqdn` | string |  | FQDN optionally overrides the generated hostname. It must be a subdomain of the tenant domain. |
| `device_count` | int | yes |  |
| `voice` | object | yes |  |
| `voice.numbers[]` | object |  |  |
| `voice.numbers[].site` | string |  |  |
| `voice.numbers[].slot` | int |  | Slot is a one-based YAML integer selecting an existing number at this site. |
| `voice.numbers[].route` | string |  |  |
| `voice.numbers[].subscriber` | int | yes | Subscriber is a one-based YAML integer selecting a user at this site. Omit when assigning to an app. |
| `voice.numbers[].app` | string | yes |  |
| `voice.attendants[]` | object |  |  |
| `voice.attendants[].key` | string |  |  |
| `voice.attendants[].name` | string |  |  |
| `voice.attendants[].site` | string |  |  |
| `voice.attendants[].menu[]` | string |  |  |
| `voice.queues[]` | object |  |  |
| `voice.queues[].key` | string |  |  |
| `voice.queues[].name` | string |  |  |
| `voice.queues[].site` | string |  |  |
| `voice.queues[].agents[]` | object |  |  |
| `voice.queues[].agents[].site` | string |  |  |
| `voice.queues[].agents[].user` | int |  | User is a one-based YAML integer selecting a user at the agent's site. |
| `voice.queues[].agents[].opted_in` | bool |  |  |
| `voice.sip_devices[]` | object |  |  |
| `voice.sip_devices[].key` | string |  |  |
| `voice.sip_devices[].site` | string |  |  |
| `teams_call_workload` | object | yes |  |
| `teams_call_workload.employee_starts_per_seat_busy_hour` | float |  |  |
| `teams_call_workload.offered_inbound_per_busy_hour` | float |  |  |
| `teams_call_workload.service_inbound_share` | float |  |  |
| `teams_call_workload.employee_outbound_share` | float |  |  |
| `teams_calls` | object |  |  |
| `teams_calls.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `teams_call_metrics` | object |  |  |
| `teams_call_metrics.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `teams_pstn` | object |  |  |
| `teams_pstn.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `teams_voiceapps` | object |  |  |
| `teams_voiceapps.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `teams_network` | object |  |  |
| `teams_network.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `teams_phone` | object |  |  |
| `teams_phone.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `m365_teams` | object |  |  |
| `m365_teams.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `m365_health` | object |  |  |
| `m365_health.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `selfobs_collectors` | object |  |  |
| `selfobs_collectors.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `entra_signin` | object |  |  |
| `entra_signin.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `entra_risk` | object |  |  |
| `entra_risk.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `entra_directory` | object |  |  |
| `entra_directory.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `entra_apps` | object |  |  |
| `entra_apps.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `entra_policy` | object |  |  |
| `entra_policy.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `entra_governance` | object |  |  |
| `entra_governance.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `intune_devices` | object |  |  |
| `intune_devices.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `intune_config` | object |  |  |
| `intune_config.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `intune_updates` | object |  |  |
| `intune_updates.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `intune_analytics` | object |  |  |
| `intune_analytics.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `intune_platform` | object |  |  |
| `intune_platform.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `m365_audit` | object |  |  |
| `m365_audit.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `m365_audit.transport` | string |  | Transport selects one audit feed, audit_query (default) or o365_activity. |
| `m365_audit.activity_general` | bool |  | ActivityGeneral adds Teams records from Audit.General to o365_activity. |
| `m365_audit.activity_directory` | bool |  | ActivityDirectory adds Audit.AzureActiveDirectory records to o365_activity. |
| `exchange_config` | object |  |  |
| `exchange_config.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `exchange_trace` | object |  |  |
| `exchange_trace.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `m365_sharepoint` | object |  |  |
| `m365_sharepoint.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `purview` | object |  |  |
| `purview.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `defender_device_activity` | object |  |  |
| `defender_device_activity.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `defender_device_state` | object |  |  |
| `defender_device_state.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `defender_alerts` | object |  |  |
| `defender_alerts.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `defender_office` | object |  |  |
| `defender_office.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `defender_tvm` | object |  |  |
| `defender_tvm.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `mdca` | object |  |  |
| `mdca.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |
| `selfobs_exporter` | object |  |  |
| `selfobs_exporter.enabled` | bool |  | Enabled turns on this family. Omitted or false emits nothing for this family. |

## host config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

traditional non-k8s host (node/windows/macos exporter + optional docker cadvisor), metrics + logs

| key | type | optional | description |
|---|---|---|---|
| `otel` | object | yes |  |
| `otel.metrics` | bool |  |  |

## inference_serving config

**Location:** `integrations.inference_serving`  ·  **group:** integration

vLLM v0.30.0 metrics on scheduled H100 HGX pods

| key | type | optional | description |
|---|---|---|---|
| `served_model_name` | string |  | Required vLLM model alias shared by these replicas. |

## k8s_cluster config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

k8s-monitoring substrate (KSM/cAdvisor/kubelet/node-exporter + conformance + events)

| key | type | optional | description |
|---|---|---|---|
| `otel_collector_prom` | bool |  | OTelCollectorProm selects the captured Collector Prometheus envelope, exclusive with Alloy. |
| `otel` | object | yes |  |
| `otel.metrics` | bool |  |  |
| `prometheus_operator_remote_write` | object | yes | PrometheusOperatorRemoteWrite selects the observed Prometheus Operator ServiceMonitor remote-write envelope. It is intentionally a narrow per-family projection, not a replacement k8s construct or catalogue. |
| `prometheus_operator_remote_write.prometheus` | string |  |  |
| `prometheus_operator_remote_write.prometheus_replica` | string |  |  |
| `default_allow_lists` | object | yes | DefaultAllowLists projects the k8s-monitoring chart's pinned default allow-lists at the Prometheus emission boundary. Nil preserves full emission. |
| `default_allow_lists.cluster_metrics` | bool |  |  |
| `default_allow_lists.node_exporter` | string |  |  |
| `series_churn_per_minute` | int |  | SeriesChurnPerMinute rotates this many declared application-pod identities per minute. The active set stays bounded: retired pods stop emitting and replacement identities are derived from the cluster-scoped seed. It deliberately uses the same blueprint seam shape as network_topology churn. Zero preserves the resolved pod set byte-for-byte. |

## k8s_profiling config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

k8s-monitoring continuous-profiling (Alloy eBPF process_cpu per pod)

_(no configurable fields)_

## karpenter config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

Karpenter node autoscaler metrics (karpenter_* + go_* + process_* + controller_runtime_*)

_(no configurable fields)_

## ksm_ingress config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

KSM kube_ingress_* metrics with mandatory cluster label injection (I16)

| key | type | optional | description |
|---|---|---|---|
| `ingresses[]` | object |  |  |
| `ingresses[].name` | string |  |  |
| `ingresses[].namespace` | string |  | default: first workload's namespace |
| `ingresses[].host` | string |  | default: "<name>.example.com" |
| `ingresses[].path` | string |  | default: "/" |
| `ingresses[].service_name` | string |  | required |
| `ingresses[].service_port` | int |  | default: 80 |
| `ingresses[].tls` | bool |  | default: false |

## lambda config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

Lambda CloudWatch metrics (remote-write) and optional invocation logs (Loki)

| key | type | optional | description |
|---|---|---|---|
| `functions[]` | object |  |  |
| `functions[].name` | string |  |  |
| `functions[].invocations_per_min` | float |  |  |
| `functions[].duration_ms` | float |  |  |
| `functions[].error_fraction` | float |  |  |
| `functions[].throttles_per_min` | float |  |  |
| `functions[].async_received_per_min` | float |  |  |
| `functions[].async_dropped_fraction` | float |  |  |
| `functions[].async_age_ms` | float |  |  |
| `functions[].stream_batches_per_min` | float |  |  |
| `functions[].iterator_age_ms` | float |  |  |
| `functions[].load` | string |  | Load selects how the arrival rates follow time. Empty or "constant" keeps every rate fixed (the default). "business" scales invocations_per_min, async_received_per_min, stream_batches_per_min and throttles_per_min together by the blueprint's business curve (diurnal x weekly x master volume), so the disjoint populations stay coherent and error_fraction applies to the scaled executions. The configured rates are then the rate at a curve value of 1.0 (weekday business-hours plateau). Operator assumption, not an AWS behaviour. |
| `functions[].duration_ms_min` | float |  | DurationMSMin is the lower bound of the per-execution duration distribution, in milliseconds. duration_ms stays the mean (Duration _sum and _average unchanged). Must be declared together with duration_ms_max (both zero means constant duration) and not exceed duration_ms. The observed Minimum moves from the mean toward this bound as executions per window increase and is limited so a sample set with the window's sum exists; one execution has no spread. A bound equal to duration_ms leaves no room for spread on either side. |
| `functions[].duration_ms_max` | float |  | DurationMSMax is the upper bound of the per-execution duration distribution, in milliseconds, with the same rules as duration_ms_min. It must not be below duration_ms. |
| `functions[].duration_ms_idle` | float |  | DurationMSIdle opts the function into load-following batch duration: with `load: business`, the mean per-execution duration moves with the business curve from this idle (curve value 0) duration up to duration_ms (curve value 1.0, the weekday business-hours plateau), so a scheduled batch does less work per run overnight and on weekends. The curve factor is capped at 1, so duration_ms stays the ceiling. duration_ms_min/duration_ms_max, when declared, scale with the mean so they keep bracketing it. Positive and not above duration_ms, and only valid with `load: business` or `duration_load: business`. Zero (omitted) keeps the constant duration, so default output is unchanged. Operator assumption, not an AWS behaviour. |
| `functions[].duration_load` | string |  | DurationLoad selects whether duration_ms_idle follows the business curve without the arrival rates doing so. Empty or "constant" leaves the duration switch to `load: business`. "business" makes the mean duration follow the curve (as duration_ms_idle describes) while the four arrival rates stay at their configured constants, which models a scheduled function that fires at a fixed cadence but does less work per run off-peak. It requires duration_ms_idle and is valid with any `load`; with `load: business` it changes nothing. Operator assumption, not an AWS behaviour. |
| `functions[].zero_valued_samples` | bool |  | ZeroValuedSamples makes Throttles and Errors observe every request (execution attempts plus throttled requests) with 1 for the event and 0 otherwise, as a lab capture of this service reported, instead of only the events. Throttles then has Sum = throttles and SampleCount = requests; Errors has Sum = errors and the same SampleCount, throttled requests contributing 0. A window with no request still emits neither. Omitted keeps the event-only observations, so default output is unchanged. |
| `functions[].resource` | string |  | Resource binds the function to a declared `concurrency` resource of the blueprint's causal model (environments[].resources). The resource is then the function's whole declaration: Throttles are the window's rejected requests, Invocations the admitted ones, Errors the admitted executions that failed (held-across dependency unavailability and credential failures, plus the optional error_fraction background share below), ConcurrentExecutions the in-use concurrency and Duration the executions' elapsed time: the effective hold for those that complete and, for those the model fails, the time until their failed call, so Duration agrees with ConcurrentExecutions. They are read from the shared model, never re-simulated. A bound function omits every arrival-rate and duration field (invocations_per_min, async_received_per_min, async_dropped_fraction, async_age_ms, stream_batches_per_min, iterator_age_ms, throttles_per_min, duration_ms, duration_ms_min, duration_ms_max, duration_ms_idle, duration_load, load) except error_fraction, which a bound function may declare as a background share of its admitted invocations that fail regardless of faults (an operator assumption for the captured baseline; the model fails work only through faults). Errors are that share of the admitted executions plus the model's failures, never more than the admitted executions, selected by the same fractional carry as an unbound function (deterministic, no random draw). A bound function is not a target of the function-axis modes; incidents reach it through the resource-axis modes (concurrency_reduced, dependency_slow, dependency_unavailable, credential_expired). One resource binds at most one function. Omitted keeps the function-axis behaviour, so default output is unchanged. |
| `functions[].logs` | object | yes | Logs opts into Lambda START, END and REPORT lines via the lambda-promtail label contract. Omit for metrics alone. All logged functions together must fit 45,000 lines per minute at peak, including the live volume control. |
| `functions[].logs.memory_size_mb` | int |  | MemorySizeMB is the function allocation in MB (128 to 10240). |
| `functions[].logs.max_memory_used_mb` | int |  | MaxMemoryUsedMB is the high water mark in MB (positive, at most memory_size_mb). |
| `reserved_concurrency` | float |  | ReservedConcurrency is account capacity reserved/provisioned outside these unreserved functions. Must be an integer capacity count. Claimed concurrency = this allocation + modelled activity. |

## langsmith_eval config

**Location:** `integrations.langsmith_eval`  ·  **group:** integration

LangSmith feedback API poll → langsmith_eval_* quality gauges (+ token counter)

| key | type | optional | description |
|---|---|---|---|
| `projects[]` | string |  | Projects is the list of LangSmith project names to emit (default ["assistant-prod"]). |
| `use_cases[]` | string |  | UseCases is the list of use-case dimension values (default ["assistant","summarization"]). |
| `evaluators[]` | string |  | Evaluators is the list of evaluator keys for langsmith_eval_score (default ["faithfulness","completeness","relevance"]). |
| `use_case_weights` | map[string]float |  | UseCaseWeights is an optional per-use-case relative traffic weight. Keys must match values in UseCases. A missing or zero entry defaults to 1.0 (neutral). Used to scale the langsmith_eval_token_spend_total increment: high-volume use cases produce proportionally more token spend than low-volume ones. |

## langsmith_platform config

**Location:** `integrations.langsmith_platform`  ·  **group:** integration

LangSmith platform /metrics scrape — standard process/python/ClickHouse/redis/pg/nginx exporters

| key | type | optional | description |
|---|---|---|---|
| `services[]` | string |  | Services is the list of LangSmith service names to emit metrics for. When empty, all eight default services are emitted. Valid values: backend, host-backend, platform-backend, playground, clickhouse, redis, postgres, nginx. |

## load_balancer_controller config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

AWS Load Balancer Controller — awslbc_* / aws_api_* / controller_runtime_* / workqueue_* / rest_client_*

_(no configurable fields)_

## mwaa config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_mwaa_* + aws_amazonmwaa_* CloudWatch metrics for Amazon MWAA (Managed Workflows for Apache Airflow)

| key | type | optional | description |
|---|---|---|---|
| `environments[]` | string |  | Environments is the list of MWAA environment names to emit. If empty, one synthetic environment derived from fx.Seed is used. |

## neptune config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_neptune_* CloudWatch metrics for one Neptune cluster (WRITER/READER role split)

_(no configurable fields)_

## network_topology config

**Location:** `integrations.network_topology`  ·  **group:** integration

fake network-topology-exporter (SNMP topology discovery: devices/edges + discovery health, metrics + logs)

| key | type | optional | description |
|---|---|---|---|
| `instance` | string |  | Instance is the exporter scrape endpoint (e.g. "netobs-dc1:9100"). It is the substrate disambiguator (with Job) and MUST be unique across blueprints. Required. |
| `job` | string |  | Job is the Prometheus `job` label. Default: "integrations/network-topology-exporter". |
| `role` | string |  | Role selects federation behaviour: standalone (default) \| hub \| spoke. |
| `spoke_id` | string |  | SpokeID is this spoke's identity (role=spoke); also service.instance.id. Required when role=spoke. |
| `protocols[]` | string |  | Protocols lists which discovery walkers "run". Edges are only produced for listed protocols; walker-outcome families are emitted per listed walker. Default: [lldp, bgp]. |
| `fabric` | object | yes | Fabric is the optional topology generator. |
| `fabric.kind` | string |  | spine_leaf \| clos \| linear \| star |
| `fabric.spines` | int |  | spine_leaf/clos |
| `fabric.leaves` | int |  | spine_leaf/clos |
| `fabric.hosts_per_leaf` | int |  | optional access hosts (FDB edges) |
| `fabric.vendor_mix[]` | string |  | round-robin vendor assignment; default [arista] |
| `fabric.site` | string |  | device `site` label |
| `devices[]` | object |  | Devices are explicit device declarations that augment/override the generated fabric (matched by id). |
| `devices[].id` | string |  |  |
| `devices[].vendor` | string |  |  |
| `devices[].model` | string |  | Model is accepted for back-compat parsing of existing blueprints but NOT emitted — the real exporter has no model source (no ENTITY-MIB walk). Setting this field has no effect on emitted metrics or labels. |
| `devices[].os_version` | string |  |  |
| `devices[].site` | string |  |  |
| `devices[].uptime` | duration |  |  |
| `links[]` | object |  | Links are explicit link declarations that augment/override generated links. |
| `links[].src_device` | string |  |  |
| `links[].src_port` | string |  |  |
| `links[].dst_device` | string |  |  |
| `links[].dst_port` | string |  |  |
| `links[].proto` | string |  |  |
| `links[].link_kind` | string |  |  |
| `session_pool` | bool |  | SessionPool gates the snmp_session_pool_* family. |
| `out_of_scope_neighbours` | int |  | OutOfScopeNeighbours sets the steady-state out-of-scope neighbour count (gates the OOS gauge, and the hub boundary-observation series when role=hub). |
| `otlp_output` | bool |  | OTLPOutput gates the otlp_push_total family. |
| `series_churn_per_minute` | int |  | SeriesChurnPerMinute rotates this many network_topology_edge_info identities per minute. The identities come only from the declared graph: removed series stop emitting and the replacement series reuse other stable declared edges. The rate cannot exceed half the resolved edge pool. Zero disables deliberate churn. |
| `federation` | object | yes | Federation carries hub-mode wiring (the spokes this hub aggregates). |
| `federation.spokes[]` | string |  |  |

## portkey_gateway config

**Location:** `integrations.portkey_gateway`  ·  **group:** integration

Portkey LLM gateway /metrics scrape (portkey_* custom metrics + node_* runtime subset)

| key | type | optional | description |
|---|---|---|---|
| `models[]` | string |  | Models is the list of LLM model names to spread across label values (default ["gpt-4o"]). |
| `providers[]` | string |  | Providers is the list of provider names for label spread (default ["azure-openai"]). |
| `app` | string |  | App is the service name stamped in the app= label (default "ai-gateway"). |
| `env` | string |  | Env is the environment name stamped in the env= label (default "prod"). |
| `sub_signals[]` | string |  | SubSignals gates metric families. Valid: "gateway", "runtime". Empty ⇒ both families. "gateway" = 14 custom portkey_* metrics. "runtime" = node_* runtime subset. |

## portkey_poller config

**Location:** `integrations.portkey_poller`  ·  **group:** integration

Portkey Analytics API poll → portkey_api_* windowed-aggregate gauges + poller_* self-telemetry

| key | type | optional | description |
|---|---|---|---|
| `workspace` | string |  | Workspace is the Portkey workspace identifier (default "ws-demo"). |
| `use_cases[]` | string |  | UseCases is the set of metadata_use_case values to spread over (default ["assistant","summarization"]). |
| `models[]` | string |  | Models is the set of ai_model values to spread over (default ["gpt-4o","gpt-4o-mini","gpt-4.1-mini"]). |
| `use_case_weights` | map[string]float |  | UseCaseWeights optionally sets a per-use-case volume multiplier (default 1.0 for any absent key). Higher weight ⇒ proportionally more requests/tokens/cost for that use case. |

## qualification_pipeline config

**Location:** `integrations.qualification_pipeline`  ·  **group:** integration

GitLab CI qualification/validation pipeline — gitlab_ci_pipeline_* exporter families + coined qualification_* suite signals

| key | type | optional | description |
|---|---|---|---|
| `stages[]` | string |  | Stages is the list of CI pipeline stage names to spread across label values. Default: ["verification","build","test","test-tokens-usage","autovalidate","pdf"]. |
| `jobs[]` | string |  | Jobs is the list of CI job names to spread across label values. Default: ["validation-sbom","iac-tests","functional-tests"]. |
| `suites[]` | string |  | Suites is the list of test suite names (coined qualification_* metrics only). Default: ["infra","functional"]. |
| `clouds[]` | string |  | Clouds is the list of cloud target names to fan across label spread. Default: ["aws","azure","gcp","common"]. |

## rds config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

aws_rds_* CloudWatch metrics for one database instance

_(no configurable fields)_

## redfish config

**Location:** `integrations.redfish`  ·  **group:** integration

SAPCC Redfish exporter metrics and iDRAC syslog for H100 HGX nodes

| key | type | optional | description |
|---|---|---|---|
| `profile` | string |  | idrac (default), Dell iDRAC on H100 HGX nodes. |
| `server_model` | string |  | Required synthetic server model. |
| `firmware_version` | string |  | Required installed iDRAC version. |

## redshift config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

Provisioned AWS/Redshift snapshots and sparse I/O latency (remote-write only)

| key | type | optional | description |
|---|---|---|---|
| `clusters[]` | object |  |  |
| `clusters[].name` | string |  |  |
| `clusters[].collector_name` | string |  |  |
| `clusters[].snapshot` | object | yes |  |
| `clusters[].snapshot.cpu_percent` | float | yes |  |
| `clusters[].snapshot.database_connections` | float | yes |  |
| `clusters[].snapshot.healthy` | bool | yes |  |
| `clusters[].snapshot.maintenance` | bool | yes |  |
| `clusters[].snapshot.disk_used_percent` | float | yes |  |
| `clusters[].snapshot.total_tables` | float | yes |  |
| `clusters[].read_io` | object | yes |  |
| `clusters[].read_io.operations_per_second` | float |  |  |
| `clusters[].read_io.latency_seconds` | float | yes |  |
| `clusters[].write_io` | object | yes |  |
| `clusters[].write_io.operations_per_second` | float |  |  |
| `clusters[].write_io.latency_seconds` | float | yes |  |
| `clusters[].wlm_queues[]` | object |  |  |
| `clusters[].wlm_queues[].name` | string |  |  |
| `clusters[].wlm_queues[].waiting` | float | yes |  |
| `clusters[].wlm_queues[].running` | float | yes |  |
| `clusters[].extended_metrics` | object | yes | ExtendedMetrics adds ten cluster gauges and an optional single-node projection. |
| `clusters[].extended_metrics.node_id` | string | yes | NodeID also emits the captured NodeID profiles for a single-node cluster. |
| `clusters[].extended_metrics.commit_queue_length` | float | yes |  |
| `clusters[].extended_metrics.concurrency_scaling_active_clusters` | float | yes |  |
| `clusters[].extended_metrics.max_configured_concurrency_scaling_clusters` | float | yes |  |
| `clusters[].extended_metrics.num_exceeded_schema_quotas` | float | yes |  |
| `clusters[].extended_metrics.network_receive_bytes_per_second` | float | yes |  |
| `clusters[].extended_metrics.network_transmit_bytes_per_second` | float | yes |  |
| `clusters[].extended_metrics.read_bytes_per_operation` | float | yes | ReadBytesPerOperation scales the configured read_io rate to the ReadThroughput observation. |
| `clusters[].extended_metrics.write_bytes_per_operation` | float | yes | WriteBytesPerOperation scales the configured write_io rate to the WriteThroughput observation. |

## runai config

**Location:** `integrations.runai`  ·  **group:** integration

Run:ai v2.17 scheduler allocation and project queues on Kubernetes

| key | type | optional | description |
|---|---|---|---|
| `queues[]` | object |  | One entry per project in the selected single-pool scheduler. |
| `queues[].project` | string |  | Existing project name, also used as queue_name. |
| `queues[].cpu_quota` | string |  | CPU limit as displayed by the exporter. |
| `queues[].memory_quota` | string |  | Memory limit as displayed by the exporter. |

## scheduler config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

EventBridge Scheduler fixed-rate schedule CloudWatch metrics (remote-write only)

| key | type | optional | description |
|---|---|---|---|
| `schedules[]` | object |  |  |
| `schedules[].name` | string |  | Name is the schedule name, unique within its group (1..64 letters, digits, '.', '_' or '-'). |
| `schedules[].group` | string |  | Group is the schedule group and the ScheduleGroup dimension value. Omitted means "default", the group EventBridge Scheduler uses for a schedule created without one. |
| `schedules[].rate` | string |  | Rate is an EventBridge Scheduler rate expression, rate(<value> <unit>) with a whole positive value and unit minute(s), hour(s) or day(s), for example "rate(5 minutes)". Cron and one-time at() expressions are rejected. |
| `schedules[].target_error_fraction` | float |  | TargetErrorFraction is the opt-in failure mode: the fraction of runs, in [0,1], whose target API call returns an error. Each failed run adds one TargetErrorCount and, with no retries modelled, one InvocationDroppedCount. Failed runs are evenly spaced with fractional carry. Zero (the default) emits neither metric. |

## slurm config

**Location:** `integrations.slurm`  ·  **group:** integration

Slurm 25.11 OpenMetrics gauges and controller completion logs for one GPU scheduler

_(no configurable fields)_

## snmp_exporter config

**Location:** `integrations.snmp_exporter`  ·  **group:** integration

SNMP exporter target health, interface counters and InfraPower rack metering

| key | type | optional | description |
|---|---|---|---|
| `job` | string |  | Job defaults to snmp. |
| `devices[]` | object |  | Devices lists distinct targets. Environment fan-out would duplicate their series. |
| `devices[].id` | string |  | ID is the instance label and network incident target. Reuse the topology device ID. |
| `devices[].modules[]` | string |  | Modules selects if_mib, infrapower_pdu or both. |
| `devices[].interfaces` | int |  | Interfaces sets the if_mib port count (default 1, maximum 128). |
| `devices[].location` | string |  | Location supplies the required pduLocation lookup for infrapower_pdu. |

## snowflake config

**Location:** `integrations.snowflake`  ·  **group:** integration

Snowflake account telemetry (prometheus.exporter.snowflake → 27 gauges from ACCOUNT_USAGE)

| key | type | optional | description |
|---|---|---|---|
| `account` | string |  | Account is the Snowflake account identifier (default "demo-acct"). |
| `warehouses[]` | string |  | Warehouses is the list of virtual warehouse names to emit per-warehouse metrics for. Default: ["wh_compute","wh_etl"]. |
| `databases[]` | string |  | Databases is the list of database names to emit per-database metrics for. Default: ["analytics","raw"]. |

## solace config

**Location:** `integrations.solace`  ·  **group:** integration

Solace event-broker telemetry (solace_prometheus_exporter v1.21.0: per-queue and per-VPN spool, flow, rate, discard and connection series)

| key | type | optional | description |
|---|---|---|---|
| `job` | string |  | Job is the scrape job label stamped on every series. Default "solace-prometheus-exporter" (the exporter's own name; the job value is an operator choice, not set by the exporter). |
| `targets[]` | string |  | Targets lists the exporter scrape targets to emulate, by the exporter's own case-sensitive target names: Vpn, VpnStats, VpnSpool, QueueDetails, QueueStats, QueueRates, GlobalStats, GlobalSystemInfo, Spool. Default: all except deprecated QueueRates. GlobalStats emits traffic and connected clients; GlobalSystemInfo emits uptime and declared capacities. |
| `brokers[]` | object |  | Brokers is the declared event brokers; at least one is required. |
| `brokers[].name` | string |  | Name identifies the broker; it must be unique and is the default instance host. |
| `brokers[].instance` | string |  | Instance overrides the scrape instance label. Default "<name>:9628" (9628 is the exporter's default listen port). |
| `brokers[].cpu_cores` | int |  | CPUCores is the broker's available cores (solace_system_cpu_cores). Omitted when 0. |
| `brokers[].memory_gib` | float |  | MemoryGiB is the broker's available RAM in GiB (solace_system_memory_bytes). Omitted when 0. |
| `brokers[].max_connections` | int |  | MaxConnections is the broker-wide client connection limit (solace_system_total_clients_quota). Omitted when 0. |
| `brokers[].vpns[]` | object |  | VPNs is the message VPNs on this broker; at least one is required. |
| `brokers[].vpns[].name` | string |  | Name is the message VPN name (the vpn_name label); unique within the broker. |
| `brokers[].vpns[].publishers` | int | yes | Publishers is the number of publishing client connections, one guaranteed ingress flow each. Default 1. |
| `brokers[].vpns[].max_connections` | int |  | MaxConnections is the VPN connection limit (solace_vpn_quota_connections). Omitted when 0. |
| `brokers[].vpns[].spool_quota_mb` | float |  | SpoolQuotaMB is the VPN message-spool quota in MB. Default: the sum of the queue quotas. |
| `brokers[].vpns[].queues[]` | object |  | Queues is the queues in this VPN; at least one is required. |
| `brokers[].vpns[].queues[].name` | string |  | Name is the queue name (the queue_name label); unique within the VPN. |
| `brokers[].vpns[].queues[].resource` | string |  | Resource binds the queue to a causal `queue` resource declared under environments[].resources (opt-in). A bound queue's publishes, deletes, depth and discards follow the resource's model, so a consumer slowdown or a slow held-across dependency grows the spool and it drains after the fault. The consumer count is the resource's size and the depth limit is spool_quota_mb / avg_msg_bytes, so the resource declares no max_depth. publish_msgs_per_sec, consume_msgs_per_sec, rate_scale, shape_profile and the queue-axis failure modes are rejected on a bound queue, and one resource binds one queue. |
| `brokers[].vpns[].queues[].publish_msgs_per_sec` | float | yes | PublishMsgsPerSec is the business-hours publish rate into the queue, scaled by the shape engine's business factor. Default 2: a master-data change feed is a low-volume stream (about 170k messages a day at this peak), not bulk transfer. 0 declares an idle queue. |
| `brokers[].vpns[].queues[].consume_msgs_per_sec` | float | yes | ConsumeMsgsPerSec is the consumers' maximum drain rate. Default 3x PublishMsgsPerSec so a healthy queue keeps no backlog, or 0 when Consumers is 0; set it below the publish rate (0 stalls the consumers) to model a growing backlog. With a drain_schedule it is the rate while a window is open. |
| `brokers[].vpns[].queues[].avg_msg_bytes` | int |  | AvgMsgBytes is the average message size. Default 2048 (a JSON master-data change record). |
| `brokers[].vpns[].queues[].consumers` | int | yes | Consumers is the number of bound consumer flows (solace_queue_binds). Default 1. A queue with 0 consumers drains nothing unless ConsumeMsgsPerSec is declared. |
| `brokers[].vpns[].queues[].subscriptions` | int | yes | Subscriptions is the queue's topic subscription count (solace_queue_subscriptions). Default 1. |
| `brokers[].vpns[].queues[].spool_quota_mb` | float |  | SpoolQuotaMB is the queue's maximum spool usage in MB. Default 5000, the Solace default for a queue's max spool usage. Messages arriving once it is full are discarded and counted in solace_queue_msg_spool_usage_exceeded. |
| `brokers[].vpns[].queues[].rate_scale` | float | yes | RateScale multiplies this queue's publish rate, and the default drain rate derived from it (3x the publish rate); a declared consume_msgs_per_sec is not scaled. Default 1 (omitted leaves the queue exactly as before). It lets peer queues carry different volumes without restating each rate; 0 declares an idle queue. |
| `brokers[].vpns[].queues[].shape_profile` | object | yes | ShapeProfile gives this queue its own business-hours load curve in place of the blueprint's (a queue fed by an overnight batch peaks when the rest of the estate is idle). Omitted keeps the blueprint curve. Same keys and defaults as the application workload's shape_profile. |
| `brokers[].vpns[].queues[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty uses the blueprint timezone. |
| `brokers[].vpns[].queues[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `brokers[].vpns[].queues[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `brokers[].vpns[].queues[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `brokers[].vpns[].queues[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `brokers[].vpns[].queues[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `brokers[].vpns[].queues[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Default 0.3. |
| `brokers[].vpns[].queues[].drain_schedule` | object | yes | DrainSchedule makes the queue's consumers drain on a schedule instead of continuously (opt-in): a batch consumer that wakes at fixed times. Omitted leaves the queue exactly as before. Rejected on a queue bound to a causal resource, whose drain belongs to the model. |
| `brokers[].vpns[].queues[].drain_schedule.period` | duration |  | Period is the interval between window openings (> 0), for example 1h. |
| `brokers[].vpns[].queues[].drain_schedule.window` | duration |  | Window is how long each drain window stays open (> 0 and <= period). |
| `brokers[].vpns[].queues[].drain_schedule.phase` | duration |  | Phase offsets the window opening from the epoch-aligned period boundary, in [0, period). Default 0. |

## spectrumx config

**Location:** `integrations.spectrumx`  ·  **group:** integration

Spectrum-X Cumulus 5.16 switch gauges and syslog, direct or via NetQ 5.3

| key | type | optional | description |
|---|---|---|---|
| `path` | string |  | One metric route for every selected fabric, direct or netq. |

## sqs config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

AWS/SQS ordinary queue metrics (remote-write only)

| key | type | optional | description |
|---|---|---|---|
| `queues[]` | object |  |  |
| `queues[].name` | string |  |  |
| `queues[].collector_name` | string |  | CollectorName is the stable non-global collector identity (name label), NOT an ARN inferred from the queue name. Both identities must be supplied. |
| `queues[].arrivals_per_second` | float |  |  |
| `queues[].receives_per_second` | float |  |  |
| `queues[].message_bytes` | float |  | MessageBytes is a fixed whole-byte payload, in the documented 1..1 MiB range: https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/quotas-messages.html |
| `queues[].delay_seconds` | int |  |  |
| `queues[].processing_seconds` | int |  |  |
| `queues[].load` | string |  | Load selects how the queue's traffic follows the blueprint's business curve. Empty (the default) keeps arrivals_per_second and receives_per_second constant. "business" treats arrivals_per_second as the peak-plateau arrival rate and scales it each second by the shape engine's business factor (diurnal x weekly x volume). Consumers then take what is visible, one message per receive, but never faster than receives_per_second, which becomes the maximum consumer throughput: a backlog forms only while scaled arrivals exceed it and drains once they fall back. Receives follow arrivals, so idle consumers add no empty-receive polling. Without a shape engine the factor is 1. |
| `queues[].burst` | object | yes | Burst, when declared, concentrates the queue's arrivals into the on-fraction of each period instead of spreading them evenly, as an upstream batch pipeline delivers: the same mean volume (arrivals_per_second, scaled by load when that is business) arrives in the first duty x period of each period, offset by phase, and nothing arrives in the rest. Periods are aligned to the Unix epoch on the tick wall clock, so the on-window needs no state and a restart or a master pause resumes on the same schedule. Receives are unchanged, so a backlog forms during a burst while arrivals exceed receives_per_second and drains afterwards. Omitted (the default) leaves arrivals evenly spread. A queue bound to a resource rejects it. |
| `queues[].burst.period` | string |  | Period is the repeat interval as a Go duration, 1s to 168h ("30m" gives two bursts an hour). |
| `queues[].burst.duty` | float |  | Duty is the on-fraction of each period, in (0,1]. Arrivals are concentrated into it, so the on-window rate is arrivals_per_second / duty; 1 is a continuous stream. |
| `queues[].burst.phase` | string |  | Phase offsets the start of the on-window within the period as a Go duration, 0 <= phase < period (default "": the burst starts on each epoch-aligned period boundary). |
| `queues[].enrichment` | object |  | Enrichment selects only the P2 key vocabulary. All values are declared; omitted keys stay absent. P1/P3 tag alternatives cannot be union-filled. |
| `queues[].enrichment.asserts_env` | string |  |  |
| `queues[].enrichment.asserts_site` | string |  |  |
| `queues[].enrichment.service` | string |  |  |
| `queues[].enrichment.environment` | string |  |  |
| `queues[].enrichment.owner` | string |  |  |
| `queues[].enrichment.purpose` | string |  |  |
| `queues[].enrichment.terraform` | string |  |  |
| `queues[].resource` | string |  | Resource binds the queue to a declared `queue` resource (environments[].resources). A bound queue is driven by the causal model: NumberOfMessagesSent is the window's arrivals, NumberOfMessagesReceived and NumberOfMessagesDeleted are what the consumers served, ApproximateNumberOfMessagesVisible is the backlog and ApproximateAgeOfOldestMessage the oldest message's age. The resource owns arrival rate, consumer throughput and processing time, so arrivals_per_second, receives_per_second, processing_seconds, delay_seconds, load and burst must be omitted, and the resource must not set max_depth (a standard queue is unbounded). NotVisible, Delayed and EmptyReceives are not emitted for a bound queue. |

## synthetic_monitoring config

**Location:** `features.synthetic_monitoring`  ·  **group:** feature

fake Synthetic Monitoring checks (metrics + logs)

| key | type | optional | description |
|---|---|---|---|
| `checks[]` | object |  |  |
| `checks[].type` | string |  | Type selects http (default), ping, dns, tcp or traceroute. |
| `checks[].timeout` | int |  | TimeoutMS is the check timeout in milliseconds; traceroute requires 30000. |
| `checks[].dns` | object | yes | DNS configures the resolver for a DNS check; the target is the queried name. |
| `checks[].dns.server` | string |  |  |
| `checks[].tcp` | object | yes | TCP enables TLS for a TCP host:port check. |
| `checks[].tcp.tls` | bool |  |  |
| `checks[].name` | string |  | Name is required. It becomes the Prometheus `job` label on all emitted series. |
| `checks[].target` | string |  | Target is the HTTP URL probed. Defaults to "https://<name>.example.com/health" if empty. |
| `checks[].frequency` | int |  | FrequencyMs is the check poll interval in milliseconds. Defaults to 60000 (60s). |
| `checks[].probe` | string |  | Probe is the private probe name. Defaults to "synthkit-private". |
| `checks[].region` | string |  | Region is the probe region. Defaults to defaultProbeRegion ("EMEA"). |
| `checks[].latitude` | float | yes | Latitude declares the private probe latitude in degrees [-90,90]. Supply with longitude; omitted coordinates retain Frankfurt. Explicit zero is valid. |
| `checks[].longitude` | float | yes | Longitude declares the private probe longitude in degrees [-180,180]. Supply with latitude; omitted coordinates retain Frankfurt. Explicit zero is valid. |
| `checks[].labels` | map[string]string |  | Labels is an optional map of user-defined labels. Each entry is emitted as label_<k>=<v> on every probe_* metric series, on sm_check_info, and on the Loki stream labels. Keys are sorted for deterministic output. An absent or empty map produces no label_ keys (byte-identical to a check with no labels). |

## vast config

**Location:** `integrations.vast`  ·  **group:** integration

VAST 4.2 to 4.4 external exporter. Select storage with gpu_storage_clusters.

| key | type | optional | description |
|---|---|---|---|
| `version` | string |  | External exporter profile, one of "4.2", "4.3" or "4.4". |
| `view_path` | string |  | Reserved synthetic view and quota path, exactly /tenant-01/view-01. |

## vpc_cni config

**Location:** `(config-gated by env/cloud/cluster/database declarations)`  ·  **group:** topology

AWS VPC CNI (awscni_*) metrics

_(no configurable fields)_

## ai_agent workload config

**Location:** `workloads[].config (type: ai_agent)`  ·  **group:** workload

ai_agent — agent CONVERSATIONS (coding + general archetypes); emits native sigil generation/workflow-step/score ingest + gen_ai OTLP spans + gen_ai_client_*/agento11y_eval_* metrics

| key | type | optional | description |
|---|---|---|---|
| `resource` | object |  |  |
| `resource.service_name` | string |  |  |
| `resource.service_namespace` | string |  |  |
| `resource.service_version` | string |  |  |
| `resource.deployment_environment` | string |  |  |
| `resource.k8s_cluster` | string |  |  |
| `resource.k8s_namespace` | string |  |  |
| `resource.k8s_deployment` | string |  |  |
| `resource.cloud_region` | string |  |  |
| `resource.job` | string |  |  |
| `agents[]` | object |  |  |
| `agents[].name` | string |  |  |
| `agents[].archetype` | string |  |  |
| `agents[].sdk` | string |  | sdk-go \| sdk-python \| sdk-js |
| `agents[].provider` | string |  | anthropic \| openai \| bedrock \| gemini |
| `agents[].models[]` | string |  |  |
| `agents[].tools[]` | string |  |  |
| `agents[].skill_loads` | bool |  | add a fictional skill load for supported live coding tools |
| `agents[].tool_error_rate` | float | yes | Fraction of completed Claude Code tool calls that fail, from 0 to 1. Defaults to 0. |
| `agents[].capture_mode` | string |  | full \| no_tool_content \| metadata_only \| full_with_metadata_spans |
| `agents[].version` | string |  | declared agent version (empty ⇒ omitted, e.g. codex) |
| `agents[].streaming` | bool |  | streamText + time_to_first_token |
| `agents[].agent_tool_summaries` | bool |  | Use occasional Agent tool results instead of fan-out for Claude Code subagents. |
| `agents[].subagents[]` | string |  | coding: spawns claude-code/<type> child conversations |
| `agents[].tags` | map[string]string |  | configured client tags: generation tags + agento11y.tag.<k> span/metric dimensions |
| `agents[].activity` | object |  |  |
| `agents[].activity.sessions_per_min` | float |  |  |
| `agents[].activity.turns_p50` | int |  |  |
| `agents[].activity.turns_p95` | int |  |  |
| `evaluators[]` | object |  |  |
| `evaluators[].name` | string |  |  |
| `evaluators[].kind` | string |  | llm_judge \| heuristic |
| `evaluators[].score_key` | string |  |  |
| `evaluators[].value_type` | string |  | number \| bool \| string |
| `evaluators[].threshold` | float |  |  |
| `evaluators[].judge_model` | string |  |  |
| `evaluators[].judge_provider` | string |  |  |
| `rules[]` | object |  |  |
| `rules[].name` | string |  |  |
| `rules[].selector` | string |  | e.g. all_assistant_generations \| user_visible_turn |
| `rules[].sample_rate` | float |  |  |
| `rules[].match_agent[]` | string |  |  |
| `rules[].evaluators[]` | string |  |  |
| `rules[].execution_mode` | string |  | parallel (default) \| sequential |
| `rules[].filterable_tag_keys[]` | string |  | explicit bounded metric tag projection |
| `otel` | object | yes | OTel enables the native OTLP metrics lane for the documented gen_ai client instruments. Absent (nil) or Metrics=false leaves the established promrw lane unchanged. |
| `otel.only` | bool |  | Omit direct remote write. Requires metrics and a fleet without legacy evaluation rules. |
| `otel.coding_clients` | bool |  | Emit native Claude Code and Codex counters and events alongside SDK telemetry. |
| `otel.tool_details` | bool |  | Include configured fictional MCP tool names in Claude Code events. |
| `otel.metrics` | bool |  |  |

## app workload config

**Location:** `workloads[].config (type: app)`  ·  **group:** workload

app — blueprint-declared service GRAPH; each node emits custom (DSL) metrics/logs/spans, one correlated trace across the graph

| key | type | optional | description |
|---|---|---|---|
| `agent_pipeline` | object | yes |  |
| `agent_pipeline.name` | string |  |  |
| `agent_pipeline.evaluation_mode` | string |  |  |
| `agent_pipeline.request_kinds[]` | object |  |  |
| `agent_pipeline.request_kinds[].name` | string |  |  |
| `agent_pipeline.request_kinds[].weight` | float |  |  |
| `agent_pipeline.stages[]` | object |  |  |
| `agent_pipeline.stages[].name` | string |  |  |
| `agent_pipeline.stages[].service` | string |  |  |
| `agent_pipeline.stages[].operation` | string |  |  |
| `agent_pipeline.stages[].request_kinds[]` | string |  |  |
| `agent_pipeline.stages[].caller_stage` | string |  |  |
| `agent_pipeline.review` | object |  |  |
| `agent_pipeline.review.stage` | string |  |  |
| `agent_pipeline.review.revise_stage` | string |  |  |
| `agent_pipeline.review.max_revisions` | int |  |  |
| `agent_pipeline.outcomes[]` | object |  |  |
| `agent_pipeline.outcomes[].name` | string |  |  |
| `agent_pipeline.outcomes[].weight` | float |  |  |
| `agent_pipeline.outcomes[].revisions` | int |  |  |
| `agent_pipeline.outcomes[].review_passed` | bool |  |  |
| `agent_pipeline.escalated_outcome` | string |  |  |
| `agent_pipeline.ratings` | object |  |  |
| `agent_pipeline.ratings.sample_rate` | float |  |  |
| `recorded_chats` | object | yes | RecordedChats shares fictional questions and capture mode across recorded_chat services. |
| `recorded_chats.capture_mode` | string |  | CaptureMode defaults to metadata_only. Only full sends instructions, messages and tool payloads. |
| `recorded_chats.turns[]` | object |  | Turns supplies 1 to 128 fictional exchanges, at most 1 MiB of text altogether. |
| `recorded_chats.turns[].question` | string |  | Question is shared by all services in the trace. Maximum 4096 bytes. |
| `recorded_chats.turns[].replies` | map[string]string |  | Replies maps each recorded service name to its assistant text. Maximum 4096 bytes each. |
| `recorded_chats.turns[].alternative_replies` | map[string]string |  | AlternativeReplies supplies one answer per service with an alternative version. Maximum 4096 bytes each. |
| `recorded_chats.turns[].tools` | map[string]RecordedTool |  | Tools optionally assigns one fictional tool exchange to each recorded service. |
| `automation` | object | yes | Automation optionally emits a bounded sequential approval/task/HTTP-attempt recipe. |
| `automation.name` | string |  |  |
| `automation.steps[]` | object |  |  |
| `automation.steps[].name` | string |  |  |
| `automation.steps[].approval` | object | yes |  |
| `automation.steps[].approval.duration_ms` | int |  |  |
| `automation.steps[].approval.rejection_probability` | float |  |  |
| `automation.steps[].http` | object | yes |  |
| `automation.steps[].http.method` | string |  |  |
| `automation.steps[].http.url` | string |  |  |
| `automation.steps[].http.duration_ms` | int |  |  |
| `automation.steps[].http.max_attempts` | int |  |  |
| `automation.steps[].http.failure_probability` | float |  |  |
| `automation.steps[].http.retry_success_probability` | float |  |  |
| `services[]` | object |  | Services are the graph's nodes (typed services + their call edges). |
| `services[].recorded_chat` | object | yes | RecordedChat emits one Agent Observability model call inside this service's request span. |
| `services[].recorded_chat.provider` | string |  |  |
| `services[].recorded_chat.model` | string |  |  |
| `services[].recorded_chat.version` | string |  | Version identifies the agent and defaults to the service version. |
| `services[].recorded_chat.instructions` | string |  | Instructions supplies the fictional system prompt. Required with alternative, maximum 4096 bytes. |
| `services[].recorded_chat.alternative` | object | yes | Alternative assigns half the requests to a second agent version with its own instructions and replies. |
| `services[].recorded_chat.alternative.version` | string |  | Version is a distinct agent version of 1 to 256 bytes. |
| `services[].recorded_chat.alternative.instructions` | string |  | Instructions supplies a different fictional system prompt. Maximum 4096 bytes. |
| `services[].agent_observability` | object | yes |  |
| `services[].agent_observability.name` | string |  |  |
| `services[].agent_observability.version` | string |  |  |
| `services[].agent_observability.sdk` | string |  |  |
| `services[].agent_observability.provider` | string |  |  |
| `services[].agent_observability.models[]` | string |  |  |
| `services[].agent_observability.corpus` | string |  |  |
| `services[].agent_observability.content_facets[]` | string |  |  |
| `services[].agent_observability.tools[]` | object |  |  |
| `services[].agent_observability.tools[].name` | string |  |  |
| `services[].agent_observability.tools[].kind` | string |  |  |
| `services[].agent_observability.tools[].facets[]` | string |  |  |
| `services[].agent_observability.client_tags` | map[string]string |  |  |
| `services[].agent_observability.context_tags` | map[string]string |  |  |
| `services[].agent_observability.generation_tags` | map[string]string |  |  |
| `services[].agent_observability.metadata` | map[string]interface |  |  |
| `services[].agent_observability.capture_mode` | string |  |  |
| `services[].agent_observability.hooks` | object |  |  |
| `services[].agent_observability.hooks.enabled` | bool |  |  |
| `services[].agent_observability.hooks.phases[]` | string |  |  |
| `services[].agent_observability.hooks.fail_open` | bool |  |  |
| `services[].agent_observability.hooks.timeout_ms` | int |  |  |
| `services[].name` | string |  | unique graph identity (service / service_name label) |
| `services[].type` | string |  | span semantics + profile fit (registry + default fallback) |
| `services[].runtime` | string |  | go\|jvm\|node\|python (informational; selects runtime profile) |
| `services[].entry` | bool |  | the request entry point (mints invocations) |
| `services[].namespace` | string |  | Namespace is the k8s namespace for this service. Default (empty) = node name (one namespace per service, the historic default). When set, the namespace propagates to BOTH the k8s substrate placement (fixture.Workload.Namespace → kube_pod_* kube_deployment_* namespace label) AND the app workload's own emitted telemetry (namespace / k8s_namespace_name metric labels, service.namespace / k8s.namespace.name OTLP resource attrs, Loki namespace stream label). This keeps the two signal families consistent — a real OTel-instrumented pod in namespace "datagen" emits k8s.namespace.name=datagen in both its kube-state-metrics AND its OTel resource block. |
| `services[].context` | string |  | Context / UseCase / Team are the §5 resource-attr canon (optional; AI blueprints only). Empty ⇒ OMITTED (I13). Context ∈ {Platform, ContentGen, DataGen}; Team is set per blueprint (blueprint-only identity). Emitted as bounded metric labels (context/use_case) + resource attrs (context/use_case/team). |
| `services[].use_case` | string |  |  |
| `services[].team` | string |  |  |
| `services[].version` | string |  | Version overrides the default service.version (the released image-tag intent, §5). Empty ⇒ the serviceVersion default. Stamped on service.version (resource attr) + service_version (spanmetrics). |
| `services[].routes[]` | string |  | request routes "{METHOD} {path}"; on the entry → drawn per request into r.Route (default "GET /"), on a callee → names its SERVER span (else the node name) |
| `services[].replicas` | int |  | pods for the node cascade (default 2); per-node scaling §6.6 |
| `services[].profiles[]` | string |  | catalog profile-template names (resolved at load) |
| `services[].signals` | object | yes | Signals controls this service's own telemetry; omitted block/keys leave all three enabled. |
| `services[].signals.traces` | bool | yes | This service's spans; nil = enabled. |
| `services[].signals.logs` | bool | yes | This service's log streams; nil = enabled. |
| `services[].signals.metrics` | bool | yes | This service's app metrics; nil = enabled. |
| `services[].custom_metrics[]` | object |  | CustomMetrics are blueprint-owned metric names with mandatory config-only source citations. They reuse the inline metric interpreter, state and optional native OTLP lane. |
| `services[].custom_metrics[].name` | string |  | Name is the metric family name, emitted as declared. |
| `services[].custom_metrics[].source` | string |  | Source cites where the metric's name and behaviour come from (documentation or an observed capture). It is required on a blueprint-owned custom metric and is never emitted. |
| `services[].custom_metrics[].instrument` | string |  | Instrument is the metric kind: gauge, counter or histogram. |
| `services[].custom_metrics[].unit` | string |  | Unit is the unit string carried on a native OTLP metric; it does not rename the series. |
| `services[].custom_metrics[].scope` | string |  | Scope selects whether the series carries the blueprint selector (blueprint) or is a shared substrate series with none (substrate). Omitted uses the owning node's default. |
| `services[].custom_metrics[].labels` | map[string]ValueModel |  | Labels are the series dimensions, one value model per label name. Only constant and enum values are allowed, and a label's enum expands to every value on every tick. |
| `services[].custom_metrics[].value` | object |  | Value is the value model: the reading of a gauge, the per-tick increment of a counter or one observation of a histogram. Omit it only on a stock_of gauge. |
| `services[].custom_metrics[].value.const` | float | yes | Const is a fixed numeric value. |
| `services[].custom_metrics[].value.const_str` | string | yes | ConstStr is a fixed string value. |
| `services[].custom_metrics[].value.enum[]` | object |  | Enum is a weighted categorical value drawn from a fixed set of strings. On a metric label it expands to every value on every tick. |
| `services[].custom_metrics[].value.enum[].value` | string |  | Value is the categorical value, emitted as a string. |
| `services[].custom_metrics[].value.enum[].weight` | float |  | Weight is the value's share of per-request draws (log body field, span attribute or stream label). It never divides traffic among metric series. |
| `services[].custom_metrics[].value.enum[].rate_scale` | float | yes | RateScale (metric labels only) multiplies a counter's per-tick increment or a histogram's observations per tick for series carrying this value. Rejected on a gauge. Omitted means 1. |
| `services[].custom_metrics[].value.enum[].value_scale` | float | yes | ValueScale (metric labels only) multiplies each observed histogram value or gauge reading for series carrying this value. Rejected on a counter. Omitted means 1. |
| `services[].custom_metrics[].value.enum[].shape_profile` | object | yes | ShapeProfile gives this value's series its own business clock and curve, laid field by field over the metric's and the node's profile (METRIC labels only; the metric's value must be a `shape`). The label value is unchanged, so the series set is identical. Omitted means the series follows the inherited profile. |
| `services[].custom_metrics[].value.enum[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty keeps the inherited zone. |
| `services[].custom_metrics[].value.enum[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].custom_metrics[].value.enum[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].custom_metrics[].value.enum[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].custom_metrics[].value.enum[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].custom_metrics[].value.enum[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].custom_metrics[].value.enum[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the default of the reading consumer. |
| `services[].custom_metrics[].value.enum[].stall_mode` | string |  | StallMode gives this value's series its own stall incident mode in place of the metric's (METRIC labels only; the metric's value must be a `now` or `source_read`). At most one label of a metric may declare it. Omitted means the series follows the metric's stall_mode. |
| `services[].custom_metrics[].value.int_range` | object | yes | IntRange is a bounded integer draw, with an optional probability of forcing 0. |
| `services[].custom_metrics[].value.int_range.min` | int |  | Min is the smallest value drawn. |
| `services[].custom_metrics[].value.int_range.max` | int |  | Max is the largest value drawn; at least Min. |
| `services[].custom_metrics[].value.int_range.p_zero` | float |  | PZero is the probability, in [0,1], that the draw is forced to 0. |
| `services[].custom_metrics[].value.float_range` | object | yes | FloatRange is a bounded uniform float draw. |
| `services[].custom_metrics[].value.float_range.min` | float |  | Min is the lower bound of the uniform draw. |
| `services[].custom_metrics[].value.float_range.max` | float |  | Max is the upper bound; at least Min. |
| `services[].custom_metrics[].value.normal` | object | yes | Normal is a gaussian draw; negative draws are clamped to 0. |
| `services[].custom_metrics[].value.normal.mean` | float |  | Mean is the distribution's mean. |
| `services[].custom_metrics[].value.normal.stddev` | float |  | Stddev is the standard deviation; at least 0. |
| `services[].custom_metrics[].value.bool` | object | yes | Bool is a boolean that is true with the given probability. |
| `services[].custom_metrics[].value.bool.p_true` | float |  | PTrue is the probability, in [0,1], that the value is true. |
| `services[].custom_metrics[].value.shape` | object | yes | Shape is a base value scaled by the load curve and, when a mode is named, by an incident. |
| `services[].custom_metrics[].value.shape.base` | float |  | Base is the value at full load with no incident. |
| `services[].custom_metrics[].value.shape.mode` | string |  | Mode names the incident mode whose scoped intensity moves the value; required with incident_value. Omitted means the value follows load only. |
| `services[].custom_metrics[].value.shape.incident_value` | float | yes | IncidentValue (metric values only) is the value at incident intensity 1, before load scaling; the value interpolates from base to it as intensity rises. Needs mode. |
| `services[].custom_metrics[].value.shape.incident_absolute` | bool |  | IncidentAbsolute makes the incident share of the value independent of load, so an outage reads the same at night or on a weekend. Needs incident_value. |
| `services[].custom_metrics[].value.shape.batch` | object | yes | Batch makes a counter's source deliver in batches: the per-tick arrivals accumulate and are released at the cadence (zero between releases), conserving the smooth curve's total. Counter metric values only, and not with incident_value or on a metric that declares stock_of or count_of (those follow the batched counter instead); the workload resolves the release against the series' own clock. Period is in (0, 24h] and Phase in [0, Period). |
| `services[].custom_metrics[].value.shape.batch.period` | duration |  | Period is the release cadence (for example 15m or 30m). Required, in (0, 24h]. |
| `services[].custom_metrics[].value.shape.batch.phase` | duration |  | Phase offsets the release boundaries from the epoch-aligned Period grid, in [0, Period). Default 0: releases land on the wall-clock multiples of Period. |
| `services[].custom_metrics[].value.ref` | string |  | Ref pulls a request correlation field by name (for example a trace ID, route or status). A high-cardinality ref is rejected on a metric or stream label. |
| `services[].custom_metrics[].value.lognormal` | object | yes | Lognormal is a right-skewed positive draw given its median and 95th percentile, as latency and dwell times are. |
| `services[].custom_metrics[].value.lognormal.median` | float |  | Median is the distribution's median; must be above 0. |
| `services[].custom_metrics[].value.lognormal.p95` | float |  | P95 is the 95th percentile; at least Median (equal degenerates to a constant). |
| `services[].custom_metrics[].value.now` | object | yes | Now reads the tick time in Unix seconds, for a last-success or heartbeat timestamp (gauge metric value only). |
| `services[].custom_metrics[].value.now.stall_mode` | string |  | StallMode names the incident mode that stalls the producer: while it is active for the service, the gauge holds its last reading and resumes at the tick time when it ends. Omitted means the gauge always advances. An enum label value may override it for its own series. |
| `services[].custom_metrics[].value.now.arrivals_only` | bool |  | ArrivalsOnly makes the gauge a source-event time: it advances only on a tick where the source had arrivals and holds its last reading otherwise, so a quiet source reads old. |
| `services[].custom_metrics[].value.now.period` | duration |  | Period makes the gauge the last success of a job on a schedule: the reading is the most recent epoch-aligned multiple of Period (shifted by Phase) at or before the tick time. At most 24h; omitted or 0 reads the tick time. |
| `services[].custom_metrics[].value.now.phase` | duration |  | Phase shifts the schedule boundaries from the epoch-aligned grid, in [0, Period), and needs a Period. Default 0. |
| `services[].custom_metrics[].value.resource` | object | yes | Resource reads a field of a declared resource's model state (metric value only). |
| `services[].custom_metrics[].value.resource.name` | string |  | Name is the declared resource whose model state is read. |
| `services[].custom_metrics[].value.resource.field` | string |  | Field is the state field read: a gauge field (demand_rps, capacity, utilization, in_use, waiting, wait_seconds, backlog, oldest_age_seconds, latency_factor, hold_seconds, served_rps, failed_share) on a gauge metric, or a counter field (rejected, admitted, failed) on a counter metric. |
| `services[].custom_metrics[].value.outcomes` | object | yes | Outcomes reads the service node's hop outcomes in the metric window (metric value only). |
| `services[].custom_metrics[].value.outcomes.status[]` | string |  | Status lists the hop statuses that match: success, 4xx, 5xx or an exact three-digit HTTP status such as 503. Set exactly one of status and status_label. |
| `services[].custom_metrics[].value.outcomes.status_label` | string |  | StatusLabel names an enum label of the same metric whose value selects the matching status per series. Set exactly one of status and status_label. |
| `services[].custom_metrics[].value.outcomes.measure` | string |  | Measure is count (a counter metric, the default), share (a gauge metric) or latency (a histogram metric: each matching hop duration, in seconds, is one observation). |
| `services[].custom_metrics[].value.request_draw` | object | yes | RequestDraw draws a formatted ID or an enum value once per request and repeats it on every log line of that request that names the same key (log body field only). |
| `services[].custom_metrics[].value.request_draw.key` | string |  | Key names the draw: every log line of one request that declares the same key repeats the same drawn value. Required. |
| `services[].custom_metrics[].value.request_draw.format` | string |  | Format draws a generated ID from literal text with runs written {digits:N}, {hex:N} or {upper:N}, for example ORD-{digits:10}. Set exactly one of format and enum. |
| `services[].custom_metrics[].value.request_draw.enum[]` | object |  | Enum draws one of a weighted set of values; weights select the share of requests. Set exactly one of format and enum. |
| `services[].custom_metrics[].value.request_draw.enum[].value` | string |  | Value is the categorical value, emitted as a string. |
| `services[].custom_metrics[].value.request_draw.enum[].weight` | float |  | Weight is the value's share of per-request draws (log body field, span attribute or stream label). It never divides traffic among metric series. |
| `services[].custom_metrics[].value.request_draw.enum[].rate_scale` | float | yes | RateScale (metric labels only) multiplies a counter's per-tick increment or a histogram's observations per tick for series carrying this value. Rejected on a gauge. Omitted means 1. |
| `services[].custom_metrics[].value.request_draw.enum[].value_scale` | float | yes | ValueScale (metric labels only) multiplies each observed histogram value or gauge reading for series carrying this value. Rejected on a counter. Omitted means 1. |
| `services[].custom_metrics[].value.request_draw.enum[].shape_profile` | object | yes | ShapeProfile gives this value's series its own business clock and curve, laid field by field over the metric's and the node's profile (METRIC labels only; the metric's value must be a `shape`). The label value is unchanged, so the series set is identical. Omitted means the series follows the inherited profile. |
| `services[].custom_metrics[].value.request_draw.enum[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty keeps the inherited zone. |
| `services[].custom_metrics[].value.request_draw.enum[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].custom_metrics[].value.request_draw.enum[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].custom_metrics[].value.request_draw.enum[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].custom_metrics[].value.request_draw.enum[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].custom_metrics[].value.request_draw.enum[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].custom_metrics[].value.request_draw.enum[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the default of the reading consumer. |
| `services[].custom_metrics[].value.request_draw.enum[].stall_mode` | string |  | StallMode gives this value's series its own stall incident mode in place of the metric's (METRIC labels only; the metric's value must be a `now` or `source_read`). At most one label of a metric may declare it. Omitted means the series follows the metric's stall_mode. |
| `services[].custom_metrics[].value.source_read` | object | yes | SourceRead is a collector's own read work, a counter increment that advances with reads and stops (or turns to failures) while its stall_mode incident is active (counter metric value only). |
| `services[].custom_metrics[].value.source_read.measure` | string |  | Measure selects the counter: records_inspected or checkpoint (advance while the collector is not stalled) or read_failures (advances only while it is stalled). |
| `services[].custom_metrics[].value.source_read.per_tick` | float |  | PerTick is the increment per metric tick, not per second; records_inspected and checkpoint scale it by the node's load factor. Must be finite and above 0. |
| `services[].custom_metrics[].value.source_read.stall_mode` | string |  | StallMode names the incident mode that stalls the collector, resolved per service. Required for read_failures unless an enum label value declares its own. |
| `services[].custom_metrics[].buckets[]` | float |  | Buckets are the histogram's upper bounds in increasing order (histogram only). |
| `services[].custom_metrics[].le_style` | string |  | LEStyle renders the histogram's le bucket-bound label: bare (default) or dotzero, which writes a whole bound with a trailing .0 as the OTLP to Prometheus translation does. |
| `services[].custom_metrics[].stock_of` | object | yes | StockOf makes a gauge a derived stock (a level such as items in progress or a queue depth) of a counter on the same service node, instead of reading its own value model. Gauge only; value must be omitted. Without labels the gauge inherits the counter's label combinations (across every same-named counter spec on the node); with labels it is a projection: each label must be a counter label, each value one the counter takes, and a gauge series stocks the arrivals of every counter series that matches it. Labels may not declare value_scale. |
| `services[].custom_metrics[].stock_of.metric` | string |  | Metric is the name of the counter, declared on the same service node, whose arrivals the stock holds. |
| `services[].custom_metrics[].stock_of.dwell_seconds` | float |  | DwellSeconds selects the fluid stock: the mean seconds an item stays, so the level settles at the counter rate times this value. Must be finite and above 0; set exactly one of dwell_seconds and residence. |
| `services[].custom_metrics[].stock_of.residence` | object | yes | Residence selects the item stock: each arriving item stays for its own residence draw (median and 95th percentile, in seconds), so the gauge is a whole-number count. |
| `services[].custom_metrics[].stock_of.residence.median` | float |  | Median is the distribution's median; must be above 0. |
| `services[].custom_metrics[].stock_of.residence.p95` | float |  | P95 is the 95th percentile; at least Median (equal degenerates to a constant). |
| `services[].custom_metrics[].stock_of.stall_mode` | string |  | StallMode (item stock only) names the incident mode that slows completions: at intensity i every item's residence advances at (1 - i) of real time, so intensity 1 stops completions. |
| `services[].custom_metrics[].stock_of.field` | string |  | Field (item stock only) selects the reading: count (default) or oldest_age_seconds, the seconds since the oldest item still in the stock arrived (0 when empty). |
| `services[].custom_metrics[].count_of` | string |  | CountOf makes a histogram observe, per label combination and tick, as many values as the named counter on the same service node incremented (fractions carry deterministically), so the histogram's _count tracks the counter. Histogram only; its labels must be a subset of the counter's, each value one the counter takes, and a series observes the summed increments of the counter series that match it (the whole counter when it has no labels). Its labels may not declare rate_scale (the counter owns the rate). A histogram label may select a subset of a counter label's values, so a blueprint that declares one counter spec per series can pair each histogram spec with its own counter series (every combination must match at least one counter series). The most one series can observe in a tick is bounded at load, counting a batched counter's whole-window release as one tick's increment. |
| `services[].custom_metrics[].count_of_service` | string |  | CountOfService names the service node whose counter count_of reads, for a counter declared on another node of the same app workload (for example a counter a scenario targets by its own service). Omitted reads the histogram's own node. The named service must be declared before the histogram's service in the workload, so its increments are recorded the same tick; there is no reference across workloads. Valid only with count_of. |
| `services[].custom_metrics[].shape_profile` | object | yes | ShapeProfile gives every series of this metric its own business clock and curve, laid over the node's inherited profile field by field (an enum value's shape_profile lays over this in turn). It moves only a `shape` value, so any other value model rejects it; stock_of and count_of read the counter's series and take none of their own. Omitted keeps the node's load profile and the output unchanged. |
| `services[].custom_metrics[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty keeps the inherited zone. |
| `services[].custom_metrics[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].custom_metrics[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].custom_metrics[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].custom_metrics[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].custom_metrics[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].custom_metrics[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the default of the reading consumer. |
| `services[].metrics[]` | object |  | legacy inline metrics (the DSL escape hatch) |
| `services[].metrics[].name` | string |  | Name is the metric family name, emitted as declared. |
| `services[].metrics[].source` | string |  | Source cites where the metric's name and behaviour come from (documentation or an observed capture). It is required on a blueprint-owned custom metric and is never emitted. |
| `services[].metrics[].instrument` | string |  | Instrument is the metric kind: gauge, counter or histogram. |
| `services[].metrics[].unit` | string |  | Unit is the unit string carried on a native OTLP metric; it does not rename the series. |
| `services[].metrics[].scope` | string |  | Scope selects whether the series carries the blueprint selector (blueprint) or is a shared substrate series with none (substrate). Omitted uses the owning node's default. |
| `services[].metrics[].labels` | map[string]ValueModel |  | Labels are the series dimensions, one value model per label name. Only constant and enum values are allowed, and a label's enum expands to every value on every tick. |
| `services[].metrics[].value` | object |  | Value is the value model: the reading of a gauge, the per-tick increment of a counter or one observation of a histogram. Omit it only on a stock_of gauge. |
| `services[].metrics[].value.const` | float | yes | Const is a fixed numeric value. |
| `services[].metrics[].value.const_str` | string | yes | ConstStr is a fixed string value. |
| `services[].metrics[].value.enum[]` | object |  | Enum is a weighted categorical value drawn from a fixed set of strings. On a metric label it expands to every value on every tick. |
| `services[].metrics[].value.enum[].value` | string |  | Value is the categorical value, emitted as a string. |
| `services[].metrics[].value.enum[].weight` | float |  | Weight is the value's share of per-request draws (log body field, span attribute or stream label). It never divides traffic among metric series. |
| `services[].metrics[].value.enum[].rate_scale` | float | yes | RateScale (metric labels only) multiplies a counter's per-tick increment or a histogram's observations per tick for series carrying this value. Rejected on a gauge. Omitted means 1. |
| `services[].metrics[].value.enum[].value_scale` | float | yes | ValueScale (metric labels only) multiplies each observed histogram value or gauge reading for series carrying this value. Rejected on a counter. Omitted means 1. |
| `services[].metrics[].value.enum[].shape_profile` | object | yes | ShapeProfile gives this value's series its own business clock and curve, laid field by field over the metric's and the node's profile (METRIC labels only; the metric's value must be a `shape`). The label value is unchanged, so the series set is identical. Omitted means the series follows the inherited profile. |
| `services[].metrics[].value.enum[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty keeps the inherited zone. |
| `services[].metrics[].value.enum[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].metrics[].value.enum[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].metrics[].value.enum[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].metrics[].value.enum[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].metrics[].value.enum[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].metrics[].value.enum[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the default of the reading consumer. |
| `services[].metrics[].value.enum[].stall_mode` | string |  | StallMode gives this value's series its own stall incident mode in place of the metric's (METRIC labels only; the metric's value must be a `now` or `source_read`). At most one label of a metric may declare it. Omitted means the series follows the metric's stall_mode. |
| `services[].metrics[].value.int_range` | object | yes | IntRange is a bounded integer draw, with an optional probability of forcing 0. |
| `services[].metrics[].value.int_range.min` | int |  | Min is the smallest value drawn. |
| `services[].metrics[].value.int_range.max` | int |  | Max is the largest value drawn; at least Min. |
| `services[].metrics[].value.int_range.p_zero` | float |  | PZero is the probability, in [0,1], that the draw is forced to 0. |
| `services[].metrics[].value.float_range` | object | yes | FloatRange is a bounded uniform float draw. |
| `services[].metrics[].value.float_range.min` | float |  | Min is the lower bound of the uniform draw. |
| `services[].metrics[].value.float_range.max` | float |  | Max is the upper bound; at least Min. |
| `services[].metrics[].value.normal` | object | yes | Normal is a gaussian draw; negative draws are clamped to 0. |
| `services[].metrics[].value.normal.mean` | float |  | Mean is the distribution's mean. |
| `services[].metrics[].value.normal.stddev` | float |  | Stddev is the standard deviation; at least 0. |
| `services[].metrics[].value.bool` | object | yes | Bool is a boolean that is true with the given probability. |
| `services[].metrics[].value.bool.p_true` | float |  | PTrue is the probability, in [0,1], that the value is true. |
| `services[].metrics[].value.shape` | object | yes | Shape is a base value scaled by the load curve and, when a mode is named, by an incident. |
| `services[].metrics[].value.shape.base` | float |  | Base is the value at full load with no incident. |
| `services[].metrics[].value.shape.mode` | string |  | Mode names the incident mode whose scoped intensity moves the value; required with incident_value. Omitted means the value follows load only. |
| `services[].metrics[].value.shape.incident_value` | float | yes | IncidentValue (metric values only) is the value at incident intensity 1, before load scaling; the value interpolates from base to it as intensity rises. Needs mode. |
| `services[].metrics[].value.shape.incident_absolute` | bool |  | IncidentAbsolute makes the incident share of the value independent of load, so an outage reads the same at night or on a weekend. Needs incident_value. |
| `services[].metrics[].value.shape.batch` | object | yes | Batch makes a counter's source deliver in batches: the per-tick arrivals accumulate and are released at the cadence (zero between releases), conserving the smooth curve's total. Counter metric values only, and not with incident_value or on a metric that declares stock_of or count_of (those follow the batched counter instead); the workload resolves the release against the series' own clock. Period is in (0, 24h] and Phase in [0, Period). |
| `services[].metrics[].value.shape.batch.period` | duration |  | Period is the release cadence (for example 15m or 30m). Required, in (0, 24h]. |
| `services[].metrics[].value.shape.batch.phase` | duration |  | Phase offsets the release boundaries from the epoch-aligned Period grid, in [0, Period). Default 0: releases land on the wall-clock multiples of Period. |
| `services[].metrics[].value.ref` | string |  | Ref pulls a request correlation field by name (for example a trace ID, route or status). A high-cardinality ref is rejected on a metric or stream label. |
| `services[].metrics[].value.lognormal` | object | yes | Lognormal is a right-skewed positive draw given its median and 95th percentile, as latency and dwell times are. |
| `services[].metrics[].value.lognormal.median` | float |  | Median is the distribution's median; must be above 0. |
| `services[].metrics[].value.lognormal.p95` | float |  | P95 is the 95th percentile; at least Median (equal degenerates to a constant). |
| `services[].metrics[].value.now` | object | yes | Now reads the tick time in Unix seconds, for a last-success or heartbeat timestamp (gauge metric value only). |
| `services[].metrics[].value.now.stall_mode` | string |  | StallMode names the incident mode that stalls the producer: while it is active for the service, the gauge holds its last reading and resumes at the tick time when it ends. Omitted means the gauge always advances. An enum label value may override it for its own series. |
| `services[].metrics[].value.now.arrivals_only` | bool |  | ArrivalsOnly makes the gauge a source-event time: it advances only on a tick where the source had arrivals and holds its last reading otherwise, so a quiet source reads old. |
| `services[].metrics[].value.now.period` | duration |  | Period makes the gauge the last success of a job on a schedule: the reading is the most recent epoch-aligned multiple of Period (shifted by Phase) at or before the tick time. At most 24h; omitted or 0 reads the tick time. |
| `services[].metrics[].value.now.phase` | duration |  | Phase shifts the schedule boundaries from the epoch-aligned grid, in [0, Period), and needs a Period. Default 0. |
| `services[].metrics[].value.resource` | object | yes | Resource reads a field of a declared resource's model state (metric value only). |
| `services[].metrics[].value.resource.name` | string |  | Name is the declared resource whose model state is read. |
| `services[].metrics[].value.resource.field` | string |  | Field is the state field read: a gauge field (demand_rps, capacity, utilization, in_use, waiting, wait_seconds, backlog, oldest_age_seconds, latency_factor, hold_seconds, served_rps, failed_share) on a gauge metric, or a counter field (rejected, admitted, failed) on a counter metric. |
| `services[].metrics[].value.outcomes` | object | yes | Outcomes reads the service node's hop outcomes in the metric window (metric value only). |
| `services[].metrics[].value.outcomes.status[]` | string |  | Status lists the hop statuses that match: success, 4xx, 5xx or an exact three-digit HTTP status such as 503. Set exactly one of status and status_label. |
| `services[].metrics[].value.outcomes.status_label` | string |  | StatusLabel names an enum label of the same metric whose value selects the matching status per series. Set exactly one of status and status_label. |
| `services[].metrics[].value.outcomes.measure` | string |  | Measure is count (a counter metric, the default), share (a gauge metric) or latency (a histogram metric: each matching hop duration, in seconds, is one observation). |
| `services[].metrics[].value.request_draw` | object | yes | RequestDraw draws a formatted ID or an enum value once per request and repeats it on every log line of that request that names the same key (log body field only). |
| `services[].metrics[].value.request_draw.key` | string |  | Key names the draw: every log line of one request that declares the same key repeats the same drawn value. Required. |
| `services[].metrics[].value.request_draw.format` | string |  | Format draws a generated ID from literal text with runs written {digits:N}, {hex:N} or {upper:N}, for example ORD-{digits:10}. Set exactly one of format and enum. |
| `services[].metrics[].value.request_draw.enum[]` | object |  | Enum draws one of a weighted set of values; weights select the share of requests. Set exactly one of format and enum. |
| `services[].metrics[].value.request_draw.enum[].value` | string |  | Value is the categorical value, emitted as a string. |
| `services[].metrics[].value.request_draw.enum[].weight` | float |  | Weight is the value's share of per-request draws (log body field, span attribute or stream label). It never divides traffic among metric series. |
| `services[].metrics[].value.request_draw.enum[].rate_scale` | float | yes | RateScale (metric labels only) multiplies a counter's per-tick increment or a histogram's observations per tick for series carrying this value. Rejected on a gauge. Omitted means 1. |
| `services[].metrics[].value.request_draw.enum[].value_scale` | float | yes | ValueScale (metric labels only) multiplies each observed histogram value or gauge reading for series carrying this value. Rejected on a counter. Omitted means 1. |
| `services[].metrics[].value.request_draw.enum[].shape_profile` | object | yes | ShapeProfile gives this value's series its own business clock and curve, laid field by field over the metric's and the node's profile (METRIC labels only; the metric's value must be a `shape`). The label value is unchanged, so the series set is identical. Omitted means the series follows the inherited profile. |
| `services[].metrics[].value.request_draw.enum[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty keeps the inherited zone. |
| `services[].metrics[].value.request_draw.enum[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].metrics[].value.request_draw.enum[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].metrics[].value.request_draw.enum[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].metrics[].value.request_draw.enum[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].metrics[].value.request_draw.enum[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].metrics[].value.request_draw.enum[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the default of the reading consumer. |
| `services[].metrics[].value.request_draw.enum[].stall_mode` | string |  | StallMode gives this value's series its own stall incident mode in place of the metric's (METRIC labels only; the metric's value must be a `now` or `source_read`). At most one label of a metric may declare it. Omitted means the series follows the metric's stall_mode. |
| `services[].metrics[].value.source_read` | object | yes | SourceRead is a collector's own read work, a counter increment that advances with reads and stops (or turns to failures) while its stall_mode incident is active (counter metric value only). |
| `services[].metrics[].value.source_read.measure` | string |  | Measure selects the counter: records_inspected or checkpoint (advance while the collector is not stalled) or read_failures (advances only while it is stalled). |
| `services[].metrics[].value.source_read.per_tick` | float |  | PerTick is the increment per metric tick, not per second; records_inspected and checkpoint scale it by the node's load factor. Must be finite and above 0. |
| `services[].metrics[].value.source_read.stall_mode` | string |  | StallMode names the incident mode that stalls the collector, resolved per service. Required for read_failures unless an enum label value declares its own. |
| `services[].metrics[].buckets[]` | float |  | Buckets are the histogram's upper bounds in increasing order (histogram only). |
| `services[].metrics[].le_style` | string |  | LEStyle renders the histogram's le bucket-bound label: bare (default) or dotzero, which writes a whole bound with a trailing .0 as the OTLP to Prometheus translation does. |
| `services[].metrics[].stock_of` | object | yes | StockOf makes a gauge a derived stock (a level such as items in progress or a queue depth) of a counter on the same service node, instead of reading its own value model. Gauge only; value must be omitted. Without labels the gauge inherits the counter's label combinations (across every same-named counter spec on the node); with labels it is a projection: each label must be a counter label, each value one the counter takes, and a gauge series stocks the arrivals of every counter series that matches it. Labels may not declare value_scale. |
| `services[].metrics[].stock_of.metric` | string |  | Metric is the name of the counter, declared on the same service node, whose arrivals the stock holds. |
| `services[].metrics[].stock_of.dwell_seconds` | float |  | DwellSeconds selects the fluid stock: the mean seconds an item stays, so the level settles at the counter rate times this value. Must be finite and above 0; set exactly one of dwell_seconds and residence. |
| `services[].metrics[].stock_of.residence` | object | yes | Residence selects the item stock: each arriving item stays for its own residence draw (median and 95th percentile, in seconds), so the gauge is a whole-number count. |
| `services[].metrics[].stock_of.residence.median` | float |  | Median is the distribution's median; must be above 0. |
| `services[].metrics[].stock_of.residence.p95` | float |  | P95 is the 95th percentile; at least Median (equal degenerates to a constant). |
| `services[].metrics[].stock_of.stall_mode` | string |  | StallMode (item stock only) names the incident mode that slows completions: at intensity i every item's residence advances at (1 - i) of real time, so intensity 1 stops completions. |
| `services[].metrics[].stock_of.field` | string |  | Field (item stock only) selects the reading: count (default) or oldest_age_seconds, the seconds since the oldest item still in the stock arrived (0 when empty). |
| `services[].metrics[].count_of` | string |  | CountOf makes a histogram observe, per label combination and tick, as many values as the named counter on the same service node incremented (fractions carry deterministically), so the histogram's _count tracks the counter. Histogram only; its labels must be a subset of the counter's, each value one the counter takes, and a series observes the summed increments of the counter series that match it (the whole counter when it has no labels). Its labels may not declare rate_scale (the counter owns the rate). A histogram label may select a subset of a counter label's values, so a blueprint that declares one counter spec per series can pair each histogram spec with its own counter series (every combination must match at least one counter series). The most one series can observe in a tick is bounded at load, counting a batched counter's whole-window release as one tick's increment. |
| `services[].metrics[].count_of_service` | string |  | CountOfService names the service node whose counter count_of reads, for a counter declared on another node of the same app workload (for example a counter a scenario targets by its own service). Omitted reads the histogram's own node. The named service must be declared before the histogram's service in the workload, so its increments are recorded the same tick; there is no reference across workloads. Valid only with count_of. |
| `services[].metrics[].shape_profile` | object | yes | ShapeProfile gives every series of this metric its own business clock and curve, laid over the node's inherited profile field by field (an enum value's shape_profile lays over this in turn). It moves only a `shape` value, so any other value model rejects it; stock_of and count_of read the counter's series and take none of their own. Omitted keeps the node's load profile and the output unchanged. |
| `services[].metrics[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty keeps the inherited zone. |
| `services[].metrics[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].metrics[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].metrics[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].metrics[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].metrics[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].metrics[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the default of the reading consumer. |
| `services[].logs[]` | object |  | inline custom log streams |
| `services[].logs[].source` | string |  | Source names the log line's stream within the service node; required and non-blank. |
| `services[].logs[].stream_labels` | map[string]ValueModel |  | StreamLabels are the log stream's indexed labels. Only constant and enum values are allowed, and a high-cardinality correlation ref is rejected here. |
| `services[].logs[].body` | map[string]ValueModel |  | Body holds the fields of the JSON log line, one value model per field. Any value model is allowed, including a high-cardinality correlation ref. |
| `services[].logs[].when` | object | yes | When, when set, writes this line only for the requests whose per-request draw falls in the listed values, so one bundle's line set follows a drawn route or outcome. Omitted writes the line for every request. |
| `services[].logs[].when.request_draw` | object |  | RequestDraw is the per-request enum draw the gate reads, declared exactly as the bundle's body fields declare the same key. |
| `services[].logs[].when.request_draw.key` | string |  | Key names the draw: every log line of one request that declares the same key repeats the same drawn value. Required. |
| `services[].logs[].when.request_draw.format` | string |  | Format draws a generated ID from literal text with runs written {digits:N}, {hex:N} or {upper:N}, for example ORD-{digits:10}. Set exactly one of format and enum. |
| `services[].logs[].when.request_draw.enum[]` | object |  | Enum draws one of a weighted set of values; weights select the share of requests. Set exactly one of format and enum. |
| `services[].logs[].when.request_draw.enum[].value` | string |  | Value is the categorical value, emitted as a string. |
| `services[].logs[].when.request_draw.enum[].weight` | float |  | Weight is the value's share of per-request draws (log body field, span attribute or stream label). It never divides traffic among metric series. |
| `services[].logs[].when.request_draw.enum[].rate_scale` | float | yes | RateScale (metric labels only) multiplies a counter's per-tick increment or a histogram's observations per tick for series carrying this value. Rejected on a gauge. Omitted means 1. |
| `services[].logs[].when.request_draw.enum[].value_scale` | float | yes | ValueScale (metric labels only) multiplies each observed histogram value or gauge reading for series carrying this value. Rejected on a counter. Omitted means 1. |
| `services[].logs[].when.request_draw.enum[].shape_profile` | object | yes | ShapeProfile gives this value's series its own business clock and curve, laid field by field over the metric's and the node's profile (METRIC labels only; the metric's value must be a `shape`). The label value is unchanged, so the series set is identical. Omitted means the series follows the inherited profile. |
| `services[].logs[].when.request_draw.enum[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty keeps the inherited zone. |
| `services[].logs[].when.request_draw.enum[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].logs[].when.request_draw.enum[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].logs[].when.request_draw.enum[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].logs[].when.request_draw.enum[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].logs[].when.request_draw.enum[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].logs[].when.request_draw.enum[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the default of the reading consumer. |
| `services[].logs[].when.request_draw.enum[].stall_mode` | string |  | StallMode gives this value's series its own stall incident mode in place of the metric's (METRIC labels only; the metric's value must be a `now` or `source_read`). At most one label of a metric may declare it. Omitted means the series follows the metric's stall_mode. |
| `services[].logs[].when.in[]` | string |  | In lists the drawn values for which the line is written; at least one, each one of the draw's enum values, none repeated. |
| `services[].logs[].dwell_seconds` | object | yes | DwellSeconds, when set, gives the line its own event time. It is the seconds the request spent before this line: the line's time is the previous written line's time plus its dwell, and the bundle's last written line keeps the request's completion time, so earlier lines are backdated and none is future-dated. The first written line's dwell places nothing (no line precedes it). A line without a dwell shares the time of the line before it, and a bundle with no dwell on any line keeps every line at the request's completion. A gated-out line adds no dwell. A negative or NaN draw counts as 0 and a draw above 86400 (including +Inf) is capped at 86400. The model is evaluated after the line's body, so it never shifts a body draw. Numeric models only (const, int_range, float_range, normal, lognormal); it is a separate draw from any body field that reports the same figure. A bundle is the lines of one request on the legacy path and one node's attempt on a causal request. Only log timestamps move: spans and metric durations are unchanged. The bundle's summed dwell is not validated; keep it well inside the log backend's out-of-order acceptance window (about an hour by default for Loki), since the 86400 cap only stops a runaway model. |
| `services[].logs[].dwell_seconds.const` | float | yes | Const is a fixed numeric value. |
| `services[].logs[].dwell_seconds.const_str` | string | yes | ConstStr is a fixed string value. |
| `services[].logs[].dwell_seconds.enum[]` | object |  | Enum is a weighted categorical value drawn from a fixed set of strings. On a metric label it expands to every value on every tick. |
| `services[].logs[].dwell_seconds.enum[].value` | string |  | Value is the categorical value, emitted as a string. |
| `services[].logs[].dwell_seconds.enum[].weight` | float |  | Weight is the value's share of per-request draws (log body field, span attribute or stream label). It never divides traffic among metric series. |
| `services[].logs[].dwell_seconds.enum[].rate_scale` | float | yes | RateScale (metric labels only) multiplies a counter's per-tick increment or a histogram's observations per tick for series carrying this value. Rejected on a gauge. Omitted means 1. |
| `services[].logs[].dwell_seconds.enum[].value_scale` | float | yes | ValueScale (metric labels only) multiplies each observed histogram value or gauge reading for series carrying this value. Rejected on a counter. Omitted means 1. |
| `services[].logs[].dwell_seconds.enum[].shape_profile` | object | yes | ShapeProfile gives this value's series its own business clock and curve, laid field by field over the metric's and the node's profile (METRIC labels only; the metric's value must be a `shape`). The label value is unchanged, so the series set is identical. Omitted means the series follows the inherited profile. |
| `services[].logs[].dwell_seconds.enum[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty keeps the inherited zone. |
| `services[].logs[].dwell_seconds.enum[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].logs[].dwell_seconds.enum[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].logs[].dwell_seconds.enum[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].logs[].dwell_seconds.enum[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].logs[].dwell_seconds.enum[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].logs[].dwell_seconds.enum[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the default of the reading consumer. |
| `services[].logs[].dwell_seconds.enum[].stall_mode` | string |  | StallMode gives this value's series its own stall incident mode in place of the metric's (METRIC labels only; the metric's value must be a `now` or `source_read`). At most one label of a metric may declare it. Omitted means the series follows the metric's stall_mode. |
| `services[].logs[].dwell_seconds.int_range` | object | yes | IntRange is a bounded integer draw, with an optional probability of forcing 0. |
| `services[].logs[].dwell_seconds.int_range.min` | int |  | Min is the smallest value drawn. |
| `services[].logs[].dwell_seconds.int_range.max` | int |  | Max is the largest value drawn; at least Min. |
| `services[].logs[].dwell_seconds.int_range.p_zero` | float |  | PZero is the probability, in [0,1], that the draw is forced to 0. |
| `services[].logs[].dwell_seconds.float_range` | object | yes | FloatRange is a bounded uniform float draw. |
| `services[].logs[].dwell_seconds.float_range.min` | float |  | Min is the lower bound of the uniform draw. |
| `services[].logs[].dwell_seconds.float_range.max` | float |  | Max is the upper bound; at least Min. |
| `services[].logs[].dwell_seconds.normal` | object | yes | Normal is a gaussian draw; negative draws are clamped to 0. |
| `services[].logs[].dwell_seconds.normal.mean` | float |  | Mean is the distribution's mean. |
| `services[].logs[].dwell_seconds.normal.stddev` | float |  | Stddev is the standard deviation; at least 0. |
| `services[].logs[].dwell_seconds.bool` | object | yes | Bool is a boolean that is true with the given probability. |
| `services[].logs[].dwell_seconds.bool.p_true` | float |  | PTrue is the probability, in [0,1], that the value is true. |
| `services[].logs[].dwell_seconds.shape` | object | yes | Shape is a base value scaled by the load curve and, when a mode is named, by an incident. |
| `services[].logs[].dwell_seconds.shape.base` | float |  | Base is the value at full load with no incident. |
| `services[].logs[].dwell_seconds.shape.mode` | string |  | Mode names the incident mode whose scoped intensity moves the value; required with incident_value. Omitted means the value follows load only. |
| `services[].logs[].dwell_seconds.shape.incident_value` | float | yes | IncidentValue (metric values only) is the value at incident intensity 1, before load scaling; the value interpolates from base to it as intensity rises. Needs mode. |
| `services[].logs[].dwell_seconds.shape.incident_absolute` | bool |  | IncidentAbsolute makes the incident share of the value independent of load, so an outage reads the same at night or on a weekend. Needs incident_value. |
| `services[].logs[].dwell_seconds.shape.batch` | object | yes | Batch makes a counter's source deliver in batches: the per-tick arrivals accumulate and are released at the cadence (zero between releases), conserving the smooth curve's total. Counter metric values only, and not with incident_value or on a metric that declares stock_of or count_of (those follow the batched counter instead); the workload resolves the release against the series' own clock. Period is in (0, 24h] and Phase in [0, Period). |
| `services[].logs[].dwell_seconds.shape.batch.period` | duration |  | Period is the release cadence (for example 15m or 30m). Required, in (0, 24h]. |
| `services[].logs[].dwell_seconds.shape.batch.phase` | duration |  | Phase offsets the release boundaries from the epoch-aligned Period grid, in [0, Period). Default 0: releases land on the wall-clock multiples of Period. |
| `services[].logs[].dwell_seconds.ref` | string |  | Ref pulls a request correlation field by name (for example a trace ID, route or status). A high-cardinality ref is rejected on a metric or stream label. |
| `services[].logs[].dwell_seconds.lognormal` | object | yes | Lognormal is a right-skewed positive draw given its median and 95th percentile, as latency and dwell times are. |
| `services[].logs[].dwell_seconds.lognormal.median` | float |  | Median is the distribution's median; must be above 0. |
| `services[].logs[].dwell_seconds.lognormal.p95` | float |  | P95 is the 95th percentile; at least Median (equal degenerates to a constant). |
| `services[].logs[].dwell_seconds.now` | object | yes | Now reads the tick time in Unix seconds, for a last-success or heartbeat timestamp (gauge metric value only). |
| `services[].logs[].dwell_seconds.now.stall_mode` | string |  | StallMode names the incident mode that stalls the producer: while it is active for the service, the gauge holds its last reading and resumes at the tick time when it ends. Omitted means the gauge always advances. An enum label value may override it for its own series. |
| `services[].logs[].dwell_seconds.now.arrivals_only` | bool |  | ArrivalsOnly makes the gauge a source-event time: it advances only on a tick where the source had arrivals and holds its last reading otherwise, so a quiet source reads old. |
| `services[].logs[].dwell_seconds.now.period` | duration |  | Period makes the gauge the last success of a job on a schedule: the reading is the most recent epoch-aligned multiple of Period (shifted by Phase) at or before the tick time. At most 24h; omitted or 0 reads the tick time. |
| `services[].logs[].dwell_seconds.now.phase` | duration |  | Phase shifts the schedule boundaries from the epoch-aligned grid, in [0, Period), and needs a Period. Default 0. |
| `services[].logs[].dwell_seconds.resource` | object | yes | Resource reads a field of a declared resource's model state (metric value only). |
| `services[].logs[].dwell_seconds.resource.name` | string |  | Name is the declared resource whose model state is read. |
| `services[].logs[].dwell_seconds.resource.field` | string |  | Field is the state field read: a gauge field (demand_rps, capacity, utilization, in_use, waiting, wait_seconds, backlog, oldest_age_seconds, latency_factor, hold_seconds, served_rps, failed_share) on a gauge metric, or a counter field (rejected, admitted, failed) on a counter metric. |
| `services[].logs[].dwell_seconds.outcomes` | object | yes | Outcomes reads the service node's hop outcomes in the metric window (metric value only). |
| `services[].logs[].dwell_seconds.outcomes.status[]` | string |  | Status lists the hop statuses that match: success, 4xx, 5xx or an exact three-digit HTTP status such as 503. Set exactly one of status and status_label. |
| `services[].logs[].dwell_seconds.outcomes.status_label` | string |  | StatusLabel names an enum label of the same metric whose value selects the matching status per series. Set exactly one of status and status_label. |
| `services[].logs[].dwell_seconds.outcomes.measure` | string |  | Measure is count (a counter metric, the default), share (a gauge metric) or latency (a histogram metric: each matching hop duration, in seconds, is one observation). |
| `services[].logs[].dwell_seconds.request_draw` | object | yes | RequestDraw draws a formatted ID or an enum value once per request and repeats it on every log line of that request that names the same key (log body field only). |
| `services[].logs[].dwell_seconds.request_draw.key` | string |  | Key names the draw: every log line of one request that declares the same key repeats the same drawn value. Required. |
| `services[].logs[].dwell_seconds.request_draw.format` | string |  | Format draws a generated ID from literal text with runs written {digits:N}, {hex:N} or {upper:N}, for example ORD-{digits:10}. Set exactly one of format and enum. |
| `services[].logs[].dwell_seconds.request_draw.enum[]` | object |  | Enum draws one of a weighted set of values; weights select the share of requests. Set exactly one of format and enum. |
| `services[].logs[].dwell_seconds.request_draw.enum[].value` | string |  | Value is the categorical value, emitted as a string. |
| `services[].logs[].dwell_seconds.request_draw.enum[].weight` | float |  | Weight is the value's share of per-request draws (log body field, span attribute or stream label). It never divides traffic among metric series. |
| `services[].logs[].dwell_seconds.request_draw.enum[].rate_scale` | float | yes | RateScale (metric labels only) multiplies a counter's per-tick increment or a histogram's observations per tick for series carrying this value. Rejected on a gauge. Omitted means 1. |
| `services[].logs[].dwell_seconds.request_draw.enum[].value_scale` | float | yes | ValueScale (metric labels only) multiplies each observed histogram value or gauge reading for series carrying this value. Rejected on a counter. Omitted means 1. |
| `services[].logs[].dwell_seconds.request_draw.enum[].shape_profile` | object | yes | ShapeProfile gives this value's series its own business clock and curve, laid field by field over the metric's and the node's profile (METRIC labels only; the metric's value must be a `shape`). The label value is unchanged, so the series set is identical. Omitted means the series follows the inherited profile. |
| `services[].logs[].dwell_seconds.request_draw.enum[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty keeps the inherited zone. |
| `services[].logs[].dwell_seconds.request_draw.enum[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].logs[].dwell_seconds.request_draw.enum[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].logs[].dwell_seconds.request_draw.enum[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].logs[].dwell_seconds.request_draw.enum[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].logs[].dwell_seconds.request_draw.enum[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].logs[].dwell_seconds.request_draw.enum[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the default of the reading consumer. |
| `services[].logs[].dwell_seconds.request_draw.enum[].stall_mode` | string |  | StallMode gives this value's series its own stall incident mode in place of the metric's (METRIC labels only; the metric's value must be a `now` or `source_read`). At most one label of a metric may declare it. Omitted means the series follows the metric's stall_mode. |
| `services[].logs[].dwell_seconds.source_read` | object | yes | SourceRead is a collector's own read work, a counter increment that advances with reads and stops (or turns to failures) while its stall_mode incident is active (counter metric value only). |
| `services[].logs[].dwell_seconds.source_read.measure` | string |  | Measure selects the counter: records_inspected or checkpoint (advance while the collector is not stalled) or read_failures (advances only while it is stalled). |
| `services[].logs[].dwell_seconds.source_read.per_tick` | float |  | PerTick is the increment per metric tick, not per second; records_inspected and checkpoint scale it by the node's load factor. Must be finite and above 0. |
| `services[].logs[].dwell_seconds.source_read.stall_mode` | string |  | StallMode names the incident mode that stalls the collector, resolved per service. Required for read_failures unless an enum label value declares its own. |
| `services[].spans[]` | object |  | inline custom spans (extra attrs on this node's span) |
| `services[].spans[].name_template` | string |  | NameTemplate is the span name; {{attr.key}} placeholders are filled from the span's own evaluated attributes. Required and non-blank. When the span merges into the node's own span (see Kind) a non-empty result renames that span. |
| `services[].spans[].kind` | string |  | Kind is the span kind: server, client or internal. Omitted, or the node's own span kind, merges this declaration's name and attributes into the node's own span; any other kind adds a child span. |
| `services[].spans[].attributes` | map[string]ValueModel |  | Attributes are extra span attributes, one value model per key. Any value model is allowed, including a high-cardinality correlation ref; keys the workload stamps itself are rejected. |
| `services[].calls[]` | string |  | downstream node names (the graph edges / propagation) |
| `services[].add_call_time` | bool |  | AddCallTime adds sequential calls (including retries and backoff) to this service's own work on completion. Requires causal resources. A hold that already covers a called dependency cannot also add its duration. |
| `services[].db_instance` | string |  | DBInstance identifies the database or cache represented by this leaf. A base name resolves to the same environment's suffixed fixture first, then the exact name. The caller's CLIENT span carries the resolved identity (postgresql, mysql, redis or mongodb for DocumentDB). |
| `services[].pages[]` | object |  | RUM navigation inventory (frontend entry only; empty ⇒ single-page behavior). RUM-only page-views, never backend-traced. |
| `services[].pages[].path` | string |  | SPA route → page_id / view_name / page_url (e.g. /document-library) |
| `services[].pages[].name` | string |  | human view name (e.g. "Document Library") |
| `services[].pages[].actions[]` | string |  | slash-free user-action intents on this page (e.g. ["search documents","open document"]) |
| `services[].external` | bool |  | remote/managed service in another team's estate (e.g. a SaaS gateway): still appears as a connected span/hop in the trace, but is NOT placed as a k8s deployment on the caller's cluster |
| `services[].agentic_flow` | object | yes | in-process LangGraph orchestration → nested gen_ai span subtree (invoke_workflow→invoke_agent→execute_tool*→chat) on this node's SERVER span; nil = no agentic flow |
| `services[].agentic_flow.workflow` | string |  | Workflow is the LangGraph graph name → span "invoke_workflow <Workflow>" (gen_ai.workflow.name). |
| `services[].agentic_flow.agents[]` | object |  | Agents is the pool of agents the workflow can invoke; one fires per request (deterministic draw). |
| `services[].agentic_flow.agents[].name` | string |  |  |
| `services[].agentic_flow.agents[].tools[]` | string |  |  |
| `services[].agentic_flow.omit_chat` | bool |  | OmitChat drops the chat <model> leaf — set where a CONNECTED gateway/llm hop already models the LLM call (WS2/WS3 Path-B gateway span) so the LLM hop is not double-counted. WS1 (API-poll, no connected gateway) leaves it false: the in-process chat span IS the observed LLM call. |
| `services[].pyroscope` | object | yes | per-node Pyroscope SDK-push profiling (nil = disabled) |
| `services[].pyroscope.enabled` | bool |  |  |
| `services[].pyroscope.mode` | string |  |  |
| `services[].pyroscope.runtime` | string |  |  |
| `services[].pyroscope.types[]` | string |  |  |
| `services[].pyroscope.span_profiles` | bool |  |  |
| `services[].resources` | object | yes | Resources optionally pins this service's container CPU/memory requests/limits + cAdvisor usage base on the cluster (kube_pod_container_resource_*). nil ⇒ the k8scluster construct's deterministic per-workload size-class defaults apply (back-compatible). It is a placement fact: the blueprint resolver copies it onto fixture.Workload.Resources, so the value only affects the k8s substrate lane, never this workload's own emitted telemetry. |
| `services[].resources.cpu_request` | float |  |  |
| `services[].resources.cpu_limit` | float |  |  |
| `services[].resources.mem_request` | float |  |  |
| `services[].resources.mem_limit` | float |  |  |
| `services[].resources.cpu_usage_base` | float |  |  |
| `services[].controller` | string |  | Controller/HasHPA/VolumeClaims are placement facts (like Resources): the blueprint resolver copies them onto fixture.Workload so this node is modelled as the right k8s controller kind (Deployment default \| StatefulSet) with optional HPA/PVC. They affect ONLY the k8s substrate lane (KSM family, pod naming, PVC/HPA), never this workload's own emitted telemetry. `controller: daemonset` is rejected on an app service node at resolve time (DaemonSets don't emit app traces — spec Q4); declare a DaemonSet via a `runs_in_cluster` integration instead. |
| `services[].hpa` | bool |  | opt-in kube_horizontalpodautoscaler_* (Deployment/StatefulSet) |
| `services[].volume_claims[]` | string |  | PVC template names → kube_persistentvolumeclaim_*/kubelet_volume_stats_*/pv cost |
| `services[].error_rate` | float | yes | ErrorRate is the service's own failure fraction in [0,1]. On the entry it is the baseline share of requests with a non-success outcome (split 50% 5xx, 30% 4xx, 20% 429, as before), replacing the default 0.01; error_spike still raises from it. On a downstream service it is opt-in: that service's hop fails (server span and span metrics included) on this fraction of requests, independently of the entry, so a request fails with 1-(1-entry)(1-this) overall; a request only the hop failed is an upstream 5xx. The build rejects it on a service the entry cannot reach. |
| `services[].shape_profile` | object | yes | ShapeProfile overrides the workload's shape_profile for this service's metrics (and, on the entry, the request volume). Each field it sets replaces the workload's; omitted fields keep the workload's, then the blueprint default. Omitted keeps the workload's profile. |
| `services[].shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty uses the blueprint timezone (the first region's when the blueprint declares regions). |
| `services[].shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `services[].shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `services[].shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `services[].shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `services[].shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `services[].shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the blueprint defaults: 0.3 for metrics, 0.2 (production) or 0.02 (non-production) for request volume. |
| `services[].uses[]` | string |  | Uses names the declared environments[].resources a request meets on arrival at this service, in order (resolved as "<name>-<lower(env)>" first, then the exact name). A capacity resource (pool, concurrency, quota) or a rule applies at this service; a dependency (and every credential of it, applied after it) applies to the call into this service, so the entry may not use one. A service bound to a pool or concurrency resource takes its duration from the resource's effective hold, one bound to a dependency from its latency; a queue here is the producer side (an enqueue that fails only when the queue is full). Requires resources. |
| `services[].rule_after_calls` | string |  | RuleAfterCalls names one rule in uses to evaluate only after all calls succeed. Omit it to evaluate every rule on arrival in uses order. |
| `services[].call_policies` | map[string]CallPolicy |  | CallPolicies is this service's per-callee client policy, keyed by names in calls: timeout_ms (0 = none), retries (0..3), backoff_ms (doubled per resend), retry_on (5xx, throttle, timeout, connect) and propagate_throttle (pass a callee 429 on as 429, not 503). timeout_ms and backoff_ms are at most 600000. The service that calls the target never resends a rule rejection or a credential failure. A rule rejection slower than timeout_ms reaches the caller as a timeout (the client cannot know the cause), which retry_on timeout resends. An upstream caller sees only the mapped status of an unabsorbed credential failure (a 502) and resends it under retry_on 5xx. Requires resources. |
| `services[].worker` | bool |  | Worker marks the entry as a message consumer of traffic.from_resource: its root span is a CONSUMER span and each request records the queue's backlog wait. Entry only. |
| `traffic` | object |  | Traffic shapes the entry node's invocation volume (the correlated narrative sample). |
| `traffic.shape` | string |  | shape profile name (informational) |
| `traffic.off_peak_rps` | float |  | trough rate (default 5) |
| `traffic.peak_rps` | float |  | plateau rate (default 50) |
| `traffic.request_latency_p95_ms` | float |  | RequestLatencyP95Ms is the entry request's base end-to-end latency p95 (lognormal; the per-hop budget + agentflow span windows derive from it). Default 0 ⇒ 200ms (plain HTTP). LLM/agentic apps should set this to seconds (e.g. 9000) so http_server_request_duration + the in-process invoke_workflow/agent/chat span latencies reflect real LLM-wait time, not HTTP speed. |
| `traffic.calls_per_path` | bool |  | CallsPerPath visits a shared service once per caller path in a causal request. Back edges are skipped. Omitted keeps the first caller only. |
| `traffic.from_resource` | string |  | FromResource names a declared queue resource whose served (processed) rate is this app's request rate, replacing off_peak_rps and peak_rps (which are then ignored); the entry is typically a worker. Requires resources. |
| `traffic.synchronous` | bool |  | Synchronous marks each from_resource request as a request/response invocation by the hop that published it (an API calling a function and waiting for its answer), not a message consumed later. The entry's root is a SERVER span; a request that takes a published message continues the caller's trace under the caller's CLIENT span and is laid inside that span's window. Requires from_resource; the entry may not also be a worker. |
| `traffic.success_status` | int |  | SuccessStatus is the HTTP status of a successful entry request, 200 to 299. Omitted is 200. |
| `traffic.error_mix[]` | object |  | ErrorMix is the weighted set of statuses and codes a failed entry request draws from. Omitted keeps 50% 500 upstream_5xx, 30% 400 bad_request and 20% 429 rate_limited. |
| `traffic.error_mix[].status` | int |  | Status is the HTTP status of the failed request, 400 to 599 (429 is a throttle). |
| `traffic.error_mix[].code` | string |  | Code is the error code recorded on the request (log detail); empty records the status. |
| `traffic.error_mix[].weight` | float |  | Weight is this entry's relative share of failed requests, > 0. |
| `traffic.client_retry` | object | yes | ClientRetry re-sends a failed entry request as a new request of the same logical request, which repeats that logical request's per-request draws. Omitted re-sends nothing. Graph apps only: rejected with an automation or agent_pipeline workload and with from_resource. Re-sends add to the declared request rate, a paused workload drops its due re-sends, and scheduled re-sends are in memory only (a restart forgets them). It is separate from call_policies. |
| `traffic.client_retry.retries` | int |  | Retries is the number of re-sends after the first attempt, 1 to 3. |
| `traffic.client_retry.backoff_seconds` | float |  | BackoffSeconds is the delay before re-send 1, (0, 600], doubled per further re-send (backoff x 2^k). A re-send is minted on the first tick at or after its due time. |
| `traffic.client_retry.retry_on[]` | string |  | RetryOn lists the failure classes that are re-sent: 5xx (any 5xx status), throttle (429). At least one, no repeats; any other status (such as a 400) is never re-sent. |
| `otel` | object | yes | OTel enables the native OTLP metrics lane for inline service-node DSL instruments. Absent (nil) or Metrics=false leaves the established promrw path unchanged. Catalog profiles remain on promrw; they are not re-spelled into the native envelope. |
| `otel.metrics` | bool |  |  |
| `models[]` | object |  | Models is the set of valid (model, provider) routings this app's requests draw from. The minter picks ONE pair per request and stamps it into the correlation, so the gen_ai spans + gateway export logs of every gen_ai-composed node carry the REAL model AND provider (the names-are-law value behind the gen_ai_client / gateway_export_log profiles). Pairing them (vs two independent lists) prevents impossible combinations like a Claude model on the Azure-OpenAI provider. Empty ⇒ a non-AI app. These feed body/attr FIELDS only (never labels), so the per-request draw does not affect the -dump inventory (I32). Values are blueprint-declared (customer model lists stay out of the catalog). |
| `models[].model` | string |  | gen_ai.request.model (e.g. gpt-4o, claude-3.5-sonnet) |
| `models[].provider` | string |  | gen_ai.provider.name (e.g. azure-openai, bedrock) |
| `shape_profile` | object | yes | ShapeProfile optionally gives this workload its own daily load curve (timezone, business hours, weekend factor) instead of the blueprint's shared curve. It drives entry request volume and every shape-scaled metric of the workload. Omitted keeps the blueprint curve. |
| `shape_profile.timezone` | string |  | Timezone is the IANA zone the hours are read in. Empty uses the blueprint timezone (the first region's when the blueprint declares regions). |
| `shape_profile.floor` | float | yes | Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1. |
| `shape_profile.ramp_up_start_hour` | float | yes | RampUpStartHour is the local hour the morning ramp starts. Default 6. |
| `shape_profile.plateau_start_hour` | float | yes | PlateauStartHour is the local hour full load is reached. Default 10. |
| `shape_profile.plateau_end_hour` | float | yes | PlateauEndHour is the local hour the evening ramp starts. Default 16. |
| `shape_profile.ramp_down_end_hour` | float | yes | RampDownEndHour is the local hour the floor is reached again. Default 20. |
| `shape_profile.weekend_factor` | float | yes | WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the blueprint defaults: 0.3 for metrics, 0.2 (production) or 0.02 (non-production) for request volume. |

## web_service workload config

**Location:** `workloads[].config (type: web_service)`  ·  **group:** workload

web_service — browser→backend→DB request-correlation workload (APM span-metrics, traces, app logs, optional Faro/RUM)

| key | type | optional | description |
|---|---|---|---|
| `tracing` | bool |  | Tracing enables the OTLP trace lane. Default true (see NewConfig). |
| `rum` | bool |  | RUM enables the Faro/RUM lane (also requires the binding to carry a Faro sink). |
| `traffic` | object |  | Traffic shapes the metric-lane request VOLUME (not the ledger sample). |
| `traffic.shape` | string |  | shape profile name (informational; engine carries the curve) |
| `traffic.off_peak_rps` | float |  | trough request rate (default 5) |
| `traffic.peak_rps` | float |  | plateau request rate (default 50) |
| `endpoints[]` | object |  | Endpoints is the route catalogue; requests are drawn uniformly across it. |
| `endpoints[].route` | string |  | e.g. "GET /v1/items" |
| `endpoints[].error_rate` | float |  | [0,1] base error fraction |
| `endpoints[].p95_ms` | float |  | p95 latency target in ms (drives the lognormal draw) |
| `observability` | object | yes | Observability is the additive emission-switch for the Beyla observation lane. Absent (nil) ⇒ the workload keeps its existing source="tempo" behavior unchanged. When .Beyla is set, the Beyla lane renders this workload's ledger traffic in Beyla's surface (mode + context discriminated). Strict yaml decoding rejects unknown keys. |
| `observability.beyla` | object | yes |  |
| `observability.beyla.mode` | string |  | "kubernetes" \| "standalone" (default kubernetes) |
| `observability.beyla.context` | string |  | "ebpf_only" \| "coexist_sdk" (default ebpf_only) |
| `observability.beyla.features[]` | string |  | empty ⇒ beyla.DefaultFeatures(mode) |
| `pyroscope` | object | yes | Pyroscope enables the SDK-push continuous-profiling lane. Absent (nil) or Enabled=false ⇒ no profiling emission. Mode="scraped" ⇒ Alloy scrapes the service; we do not push profiles ourselves (Signals() omits PyroscopeProfiles so the runner never wires the sink). |
| `pyroscope.enabled` | bool |  |  |
| `pyroscope.mode` | string |  |  |
| `pyroscope.runtime` | string |  |  |
| `pyroscope.types[]` | string |  |  |
| `pyroscope.span_profiles` | bool |  |  |
| `otel` | object | yes | OTel enables the native OTLP application-metrics lane (http.server.* via /v1/metrics). Absent (nil) or Metrics=false ⇒ no OTLP-metrics emission (the workload keeps promrw span-metrics). |
| `otel.metrics` | bool |  | Metrics enables native OTLP application-metrics emission (http.server.* via /v1/metrics); false (default) ⇒ no OTLP-metrics emission. |
| `otel.mode` | string |  | "naked" (default) \| "k8s_monitoring" |
| `context` | string |  | Context / UseCase / Team are the §5 resource-attr canon (optional; AI blueprints only). Empty ⇒ OMITTED (I13). Context ∈ {Platform, ContentGen, DataGen}; Team is set per blueprint (blueprint-only identity). ⚠ This is the TOP-LEVEL context (the §5 canon) — distinct from BeylaObs.Context (ebpf_only\|coexist_sdk). |
| `use_case` | string |  |  |
| `team` | string |  |  |
| `version` | string |  | Version overrides the default service.version (released image-tag intent, §5). Empty ⇒ serviceVersion default. |

## Failure modes

**Location:** `incidents[].mode / scenarios[].effects[].mode`  ·  **group:** failure_modes

The valid `mode:` values an incident or scenario effect may reference (union across all registered kinds).

| key | type | optional | description |
|---|---|---|---|
| `agentcore_throttle` | axis: cloud |  | AgentCore request throttles + system_errors spike (region-scoped capacity constraint) |
| `bcm_certificate_expired` | axis: gpu_rack |  | A selected rack identifies the exporter whose client certificate expired |
| `bcm_node_down` | axis: gpu_node |  | CMDaemon reports the selected node down |
| `bedrock_throttle` | axis: cloud |  | Bedrock invocation throttling climbs |
| `concurrency_reduced` | axis: resource |  | concurrency: effective limit shrinks to size x (1 - intensity) |
| `connection_saturation` | axis: database |  | active connections climb toward max |
| `consumer_slowdown` | axis: resource |  | queue: service rate scales by (1 - intensity); backlog and oldest-message age grow |
| `cpu_hotspot` | axis: cluster |  | elevated CPU concentrated in a hot frame on the cluster's profiled pods |
| `cpu_hotspot` | axis: service |  | elevated CPU concentrated in a hot frame on the targeted service node |
| `cpu_hotspot` | axis: workload |  | elevated CPU concentrated in a hot frame (visible in process_cpu flamegraph) |
| `credential_expired` | axis: resource |  | credential: share intensity of calls to its dependency fail at handshake or authentication |
| `dcgm_ecc_error_growth` | axis: gpu |  | Declared ECC and row-remap collection events |
| `dcgm_health_failure` | axis: gpu |  | Source-supported memory health failure |
| `dependency_slow` | axis: resource |  | dependency: latency factor 1 + (slow_factor - 1) x intensity; held resources stretch with it |
| `dependency_unavailable` | axis: resource |  | dependency: share intensity of calls fail to connect |
| `error_burst` | axis: workload |  | elevated 5xx error rate |
| `error_spike` | axis: service |  | elevated 5xx error rate on the targeted service node |
| `eval_quality_degraded` | axis: cloud |  | LangSmith eval quality regresses — faithfulness/completeness/relevance and retrieval scores drop while retry/fallback/HITL rates and error/pending run-outcomes climb |
| `eval_quality_regression` | axis: workload |  | online-eval quality regresses on the targeted ai_agent fleet — agento11y_eval_scores_total{passed=false} rate rises |
| `fallback_storm` | axis: service |  | elevated gateway fallback rate on the targeted service node |
| `function_duration_storm` | axis: function |  | function duration rises up to 4x at full intensity, raising concurrency |
| `function_error_spike` | axis: function |  | function executions fail: Errors over Invocations rises toward 1 (fraction of successful executions failing = intensity) |
| `function_throttle_storm` | axis: function |  | function requests are throttled on top of admitted executions (extra Throttles = intensity x executions) |
| `gateway_cloud_credential_expired` | axis: cluster |  | Cloud send attempts fail (generic authentication failure, no expiry-specific series) |
| `gateway_config_reload_failure` | axis: cluster |  | Configured member remote configuration load fails |
| `gateway_instance_loss` | axis: cluster |  | Configured member unavailable; live scrape members redistribute targets |
| `gateway_queue_overflow` | axis: cluster |  | Unavailable egress fills bounded queues; excess requests rejected |
| `gateway_source_gap` | axis: cluster |  | Omit configured member's same-process remotecfg data, retain healthy component observations |
| `gateway_wan_outage` | axis: cluster |  | Send attempts fail; retained request queues grow and later drain |
| `goroutine_leak` | axis: service |  | goroutine accumulation on the targeted service node |
| `goroutine_leak` | axis: workload |  | goroutine accumulation — raises goroutines/goroutine profile sample values |
| `gpu_backend_congestion` | axis: gpu_fabric |  | slowdown |
| `gpu_backend_congestion` | axis: gpu_port |  | slowdown |
| `gpu_backend_congestion` | axis: gpu_switch |  | slowdown |
| `gpu_cooling_fault` | axis: gpu_device |  | cooling |
| `gpu_cooling_fault` | axis: gpu_rack |  | cooling |
| `gpu_fallen_off_bus` | axis: gpu |  | unavailable |
| `gpu_fallen_off_bus` | axis: gpu_node |  | unavailable |
| `gpu_fallen_off_bus` | axis: gpu_tray |  | unavailable |
| `gpu_job_failure` | axis: gpu |  | fail the job holding this GPU without losing device telemetry |
| `gpu_leak_detected` | axis: gpu_device |  | health event |
| `gpu_leak_detected` | axis: gpu_rack |  | health event |
| `gpu_node_drain` | axis: gpu_node |  | unavailable |
| `gpu_node_drain` | axis: gpu_rack |  | unavailable |
| `gpu_node_drain` | axis: gpu_tray |  | unavailable |
| `gpu_nvlink_degraded` | axis: nvlink_domain |  | slowdown |
| `gpu_nvlink_degraded` | axis: nvlink_partition |  | slowdown |
| `gpu_nvlink_error_burst` | axis: gpu |  | confirmed edge errors |
| `gpu_nvlink_error_burst` | axis: nvlink_domain |  | confirmed edge errors |
| `gpu_nvlink_error_burst` | axis: nvlink_partition |  | confirmed edge errors |
| `gpu_nvlink_error_burst` | axis: nvlink_port |  | confirmed edge errors |
| `gpu_nvlink_error_burst` | axis: nvlink_switch |  | confirmed edge errors |
| `gpu_nvswitch_tray_failure` | axis: gpu_tray |  | slowdown |
| `gpu_operand_unavailable` | axis: gpu_node |  | unavailable |
| `gpu_power_constraint` | axis: gpu |  | Declared workload demand exceeds the configured GPU power budget |
| `gpu_power_constraint` | axis: gpu_node |  | Declared workload demand exceeds the configured GPU power budget |
| `gpu_preemption_storm` | axis: gpu_project |  | preemption |
| `gpu_preemption_storm` | axis: gpu_scheduler |  | preemption |
| `gpu_preemption_storm` | axis: gpu_workload |  | preemption |
| `gpu_quota_exhaustion` | axis: gpu_project |  | quota |
| `gpu_storage_latency` | axis: gpu_storage |  | slowdown |
| `gpu_xid_burst` | axis: gpu |  | nonfatal event |
| `gpu_xid_burst` | axis: gpu_node |  | nonfatal event |
| `gpu_xid_burst` | axis: gpu_rack |  | nonfatal event |
| `gpu_xid_burst` | axis: gpu_tray |  | nonfatal event |
| `latency_spike` | axis: workload |  | elevated request latency (up to 4× at full intensity) |
| `latency_storm` | axis: service |  | elevated request latency on the targeted service node |
| `lock_contention` | axis: database |  | lock waits climb |
| `lock_contention` | axis: service |  | elevated mutex/block contention on the targeted service node |
| `lock_contention` | axis: workload |  | elevated mutex/block contention — raises mutex and block profile sample values |
| `memory_leak` | axis: service |  | growing heap on the targeted service node — raises memory inuse/alloc profile values |
| `memory_leak` | axis: workload |  | growing heap — raises memory inuse/alloc profile sample values |
| `nettopo_auth_failures` | axis: network |  | SNMP credential trials fail (credential_trials_total error rate rises) |
| `nettopo_devices_unreachable` | axis: network |  | SNMP polling fails for a fraction of devices (walk errors spike, device discovery drops) |
| `nettopo_discovery_slow` | axis: network |  | discovery cycle duration inflates (cycle_duration_seconds and module walk times rise) |
| `nettopo_spoke_down` | axis: network |  | a federation spoke goes offline (spoke_status=down, hub/spoke session metrics degrade) |
| `nettopo_walker_degraded` | axis: network |  | walker outcome errors climb; edge count under-reports (partial topology visibility) |
| `node_not_ready` | axis: cluster |  | a node flips NotReady; its pods go Pending |
| `oom_kill` | axis: cluster |  | containers OOM-killed; intensity selects fraction of pods affected (low intensity ⇒ a few pods); restart count climbs, status reason OOMKilled |
| `pdu_near_limit` | axis: pdu |  | Shift rack load towards one of two metered feeds |
| `pod_crashloop` | axis: cluster |  | pods crash-looping; intensity selects fraction of pods affected (low intensity ⇒ a few pods); restarts climb, phase Pending not Running |
| `pool_exhausted` | axis: resource |  | pool: effective size shrinks to size x (1 - intensity) (connections leaked or held elsewhere) |
| `portkey_scrape_degraded` | axis: cloud |  | Portkey Analytics scrape degrades — API error_rate and 4xx/5xx share climb, latency rises, and the poller falls behind (poller errors + window lag grow) |
| `provider_call_error` | axis: workload |  | elevated provider/LLM call-error rate on the targeted ai_agent fleet — call_error generations, ERROR spans, error_type/error_category on operation_duration |
| `queue_consumer_stall` | axis: queue |  | the queue's consumers stop draining (rate x (1-intensity)): depth and spool usage grow until the spool quota discards |
| `queue_publish_drop` | axis: queue |  | publishes into the queue stop (rate x (1-intensity)): spooled messages flatten and the backlog drains |
| `quota_reduced` | axis: resource |  | quota: admitted rate shrinks to limit_rps x (1 - intensity) |
| `redfish_drive_fault` | axis: gpu_node |  | Fault detected on the first drive |
| `redfish_fan_failure` | axis: gpu_node |  | Critical cooling fan health |
| `redfish_psu_failure` | axis: gpu_node |  | Loss of input power on the first supply |
| `redfish_unreachable` | axis: gpu_node |  | BMC poll failed |
| `replication_lag` | axis: database |  | replica falls behind primary |
| `retry_storm` | axis: service |  | elevated gateway retry rate on the targeted service node |
| `rule_regression` | axis: resource |  | rule: share intensity x reject_share of arrivals fail validation |
| `run_failure` | axis: pipeline_stage |  | runs completing the stage fail (fraction = intensity) and end with a FAILED outcome |
| `site_network_degraded` | axis: site |  | Degrade synthetic call network quality at the selected tenant site |
| `slow_query_storm` | axis: database |  | query latency right-tail spikes |
| `snmp_slow_walk` | axis: network |  | SNMP walks slow down but succeed |
| `snmp_unreachable` | axis: network |  | SNMP target times out |
| `snmp_v3_auth_failure` | axis: network |  | SNMPv3 target rejects authentication |
| `spectrumx_fan_failure` | axis: gpu_switch |  | Fan tray failure |
| `spectrumx_link_flap` | axis: gpu_port |  | Carrier loss and recovery |
| `spectrumx_netq_outage` | axis: gpu_fabric |  | NetQ forwarding gap, switch continues sampling |
| `spectrumx_optic_degradation` | axis: gpu_port |  | Low transceiver voltage and symbol errors |
| `spectrumx_psu_failure` | axis: gpu_switch |  | PSU fan failure |
| `stage_stall` | axis: pipeline_stage |  | stage starts nothing: arriving runs wait and age, later stages complete nothing until cleared |
| `table_throttle_storm` | axis: table |  | table GetItem and PutItem requests are throttled on top of admitted requests (extra ThrottledRequests, ReadThrottleEvents and WriteThrottleEvents = intensity x requests) |
| `throughput_drop` | axis: service |  | reduced throughput on the targeted service node |
| `trunk_sip_failure` | axis: trunk |  | Increase synthetic SIP failures on the selected Direct Routing trunk |
| `vast_capacity_near_full` | axis: gpu_storage |  | Raise storage utilisation towards 98 percent |
| `vast_dnode_failure` | axis: gpu_storage |  | Fail the first DNode in canonical order |
| `vast_quota_limit` | axis: gpu_storage |  | Fill the synthetic view to its hard quota |
| `vllm_kv_cache_exhaustion` | axis: gpu_workload |  | KV cache pressure on a serving pod |
| `web_vitals_degraded` | axis: service |  | browser web-vitals degrade on the targeted frontend node — LCP/INP/TTFB/FCP and CLS spike |

