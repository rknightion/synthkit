---
kind: explanation
reader: integrator
---

# Facility cooling telemetry through the BMS

NVIDIA Mission Control documents a collection path for rack and cooling distribution unit (CDU)
readings from a conforming building management system (BMS). Prometheus can forward the scraped
readings to Grafana Cloud Metrics.

## MQTT collection path

1. The BMS hosts the MQTT broker and publishes point values and metadata under `BCM/`. NVIDIA Base
   Command Manager (BCM) connects as an MQTT client. Each `Value` topic carries a reading and a
   timestamp. Its paired `Metadata` topic identifies the point type, equipment and engineering
   unit where applicable. [NVIDIA BMS integration guide][bms-integration]
2. BCM exposes metrics on its head node's HTTPS `/exporter` endpoint. NVIDIA's Prometheus setup
   scrapes that endpoint and uses `PushMonitoringDeviceStatusMetrics` to select
   `CDUStatus`, `CDULiquidSystemPressure` and `CDULiquidReturnTemperature` as example BMS
   measurables to export. [NVIDIA observability stack configuration][observability]
3. Prometheus sends scraped samples to the Grafana Cloud Metrics endpoint using `remote_write`.
   [Grafana Cloud Prometheus ingestion][remote-write]

## Point names and units

The [BCM MQTT Point Interface Specification, version 2][point-spec] defines the MQTT point names
and units. These examples cover rack readings and the three CDU points in NVIDIA's export example.

| MQTT point type | Reading | Engineering unit |
| --- | --- | --- |
| `RackLiquidReturnTemperature` | Rack coolant return temperature | `C` |
| `RackLiquidFlow` | Rack coolant flow | `LPM` |
| `CDULiquidReturnTemperature` | CDU secondary-loop return temperature | `C` |
| `CDULiquidSystemPressure` | CDU secondary-loop return pressure | `kPa` |
| `CDUStatus` | CDU running state (0 for non-operating, 1 for operating) | Unitless |

The point specification covers the MQTT boundary. Lowercasing cooling measurables for Prometheus
is a projection based on documented BCM examples such as `DeviceStatus` becoming `devicestatus`.
A cooling scrape is still needed to confirm the final series names, types, labels and any unit
conversions. The MQTT catalogue does not establish primary chilled-water points, valve position,
cumulative energy readings or dew-point margin for this path. [BCM exporter naming example][bcm-api]

## BACnet/IP evidence

BACnet defines how building devices exchange objects and properties. A collection path for this
facility cooling case remains unverified. It would require the facility's BACnet device and object
map with point meanings and engineering units, plus a documented collector or gateway mapping
those values to the MQTT interface or to a Prometheus endpoint with representative output.
[BACnet International FAQ][bacnet]

[bms-integration]: https://docs.nvidia.com/mission-control/docs/2.2.0/nmc-software-installation-guide/integration-of-bms-with-bcm
[observability]: https://docs.nvidia.com/mission-control/docs/2.2.0/nmc-software-installation-guide/nmc-observability-stack-configuration
[remote-write]: https://grafana.com/docs/grafana-cloud/send-data/metrics/metrics-prometheus/
[point-spec]: https://docs.nvidia.com/pdf/BCM-MQTT-Point%20Interface-Specification.pdf
[bcm-api]: https://docs.nvidia.com/base-command-manager/product-manuals/11/developer/restapi
[bacnet]: https://bacnetinternational.org/faq/
