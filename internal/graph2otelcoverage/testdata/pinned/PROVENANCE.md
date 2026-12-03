# graph2otel coverage inputs

These are exact copies from [graph2otel](https://github.com/rknightion/graph2otel) at commit `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`, under the adjacent Apache 2.0 licence. Refresh into a temporary directory, scan for private identifiers before copying into synthkit, and update the identity checks and pending baseline in the same change. Do not edit the pinned files to match synthkit's output.

```sh
pin=752c2aeca0c2d70e1e5f5db4b9557771e77f1df3
# Run from the graph2otel checkout; scratch is an already created private directory.
for path in spec/signal-catalog.json dashboards/graph2otel-teams.json dashboards/graph2otel.json LICENSE; do
  git show "$pin:$path" > "$scratch/${path##*/}"
done
# Run from the synthkit checkout before copying the refreshed files.
python3 .github/privacy/sweep --files "$scratch"
```

The catalogue's `prometheus_name` is the pinned exporter convention for Grafana Cloud's [Prometheus OTLP translation with suffixes](https://prometheus.io/docs/guides/opentelemetry/#configuration). See [graph2otel's derivation](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/signalcatalog/signalcatalog.go) and [its ingestion notes](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/signals.md#otlp--prometheus-name-normalization). Names use underscore escaping, with unit and counter suffixes; classic histogram queries use the `_bucket`, `_sum` and `_count` series. This is not a promise about backends configured for another translation strategy.
