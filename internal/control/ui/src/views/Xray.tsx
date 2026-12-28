import { createMemo, createSignal, createUniqueId, For, onCleanup, Show, type JSX } from "solid-js";
import { useStore } from "../store/store";
import { fmtNum } from "../utils/fmt";
import type { ConstructInventory } from "../api/types";

const DRILLS = [
  ["metric_names", "metric names"],
  ["metric_label_keys", "metric label keys"],
  ["log_sources", "log sources"],
  ["log_label_keys", "log label keys"],
  ["span_services", "span services"],
  ["span_names", "span names"],
  ["span_attr_keys", "span attr keys"],
] as const;

type SortOrder = "Name" | "Series (highest first)" | "Kind";

const SORTS: Record<SortOrder, (a: ConstructInventory, b: ConstructInventory) => number> = {
  Name: (a, b) => a.name.localeCompare(b.name) || a.kind.localeCompare(b.kind),
  "Series (highest first)": (a, b) => (b.distinct_series ?? 0) - (a.distinct_series ?? 0) || SORTS.Name(a, b),
  Kind: (a, b) => a.kind.localeCompare(b.kind) || SORTS.Name(a, b),
};

function identityLabels(cst: ConstructInventory): string[] {
  return Object.entries(cst.identity?.labels ?? {})
    .map(([key, value]) => `${key}=${value}`)
    .sort();
}

function matchesText(blueprint: string, cst: ConstructInventory, query: string): boolean {
  const includesQuery = (value: string) => value.toLowerCase().includes(query);
  return [blueprint, cst.kind, cst.name, ...identityLabels(cst)].some(includesQuery) ||
    DRILLS.some(([field]) => cst[field]?.some(includesQuery));
}

function Drill(props: { label: string; items: string[]; copyId: string }): JSX.Element {
  const [feedback, setFeedback] = createSignal<"Copied" | "Copy failed">();
  let request = 0;
  let resetFeedback: ReturnType<typeof setTimeout> | undefined;

  onCleanup(() => {
    request++;
    clearTimeout(resetFeedback);
  });

  async function copyAll() {
    const attempt = ++request;
    clearTimeout(resetFeedback);
    setFeedback(undefined);
    let outcome: "Copied" | "Copy failed" = "Copy failed";
    try {
      const clipboard = navigator.clipboard;
      if (clipboard) {
        await clipboard.writeText(props.items.join("\n"));
        outcome = "Copied";
      }
    } catch {
      // Restricted browser contexts can expose the API but reject the write.
    }
    if (attempt !== request) return;
    setFeedback(outcome);
    resetFeedback = setTimeout(() => setFeedback(undefined), 2000);
  }

  return (
    <div class="xr-drill">
      <details data-testid={`drill-${props.copyId}`}>
        <summary class="xr-drill-sum">
          {props.label}
          <span class="xr-drill-count">({props.items.length})</span>
        </summary>
        <pre class="xr-drill-pre">{props.items.join("\n")}</pre>
      </details>
      <button
        type="button"
        class="xr-copy-btn"
        aria-label={`Copy all ${props.label}`}
        title={`Copy all ${props.label} to clipboard`}
        onClick={copyAll}
        data-testid={`copy-${props.copyId}`}
      >
        {feedback() ?? "Copy"}
      </button>
      <span class="xr-copy-status" role="status">{feedback()}</span>
    </div>
  );
}

// Per-construct card: kind/name header, series count, capped badge, drills.
function ConstructCard(props: { cst: ConstructInventory; bpKey: string }): JSX.Element {
  const cst = props.cst;
  const keyPrefix = `${props.bpKey}:${cst.kind}:${cst.name}`;

  const drills = DRILLS.flatMap(([field, label]) => {
    const items = cst[field];
    return items?.length ? [{ label, items, id: `${keyPrefix}:${field.replaceAll("_", "-")}` }] : [];
  });
  const selector = identityLabels(cst);

  return (
    <div class="xr-cst" data-testid={`cst-card-${cst.kind}-${cst.name}`}>
      <div class="xr-cst-head">
        <span class="xr-kind">{cst.kind}</span>
        <span class="xr-name">{cst.name}</span>
        <Show when={cst.identity}>
          <span class="xr-scope" data-testid={`identity-scope-${cst.kind}-${cst.name}`}>{cst.identity?.scope}</span>
        </Show>
        <span class="xr-series">
          {fmtNum(cst.distinct_series ?? 0)} series
          <Show when={cst.capped}>
            {" "}
            <span
              class="xr-badge-capped"
              title="Cardinality cap hit — this construct's series count is limited by the configured cap."
              data-testid={`capped-badge-${cst.kind}-${cst.name}`}
            >
              capped
            </span>
          </Show>
        </span>
      </div>
      <Show when={selector.length > 0}>
        <div class="xr-identity" data-testid={`identity-${cst.kind}-${cst.name}`}>
          query identity: {selector.join(", ")}
        </div>
      </Show>
      <Show when={drills.length > 0}>
        <div class="xr-drills">
          <For each={drills}>
            {(d) => <Drill label={d.label} items={d.items} copyId={d.id} />}
          </For>
        </div>
      </Show>
    </div>
  );
}

export function Xray(): JSX.Element {
  const store = useStore();
  const s = () => store.state;

  const inventory = () => s().inventory;
  const totals = () => inventory()?.totals;
  const blueprints = () => inventory()?.blueprints ?? [];
  const [filter, setFilter] = createSignal("");
  const [cappedOnly, setCappedOnly] = createSignal(false);
  const [sort, setSort] = createSignal<SortOrder>("Name");
  const [collapsed, setCollapsed] = createSignal(new Set<string>());
  let searchInput!: HTMLInputElement;

  const query = () => filter().trim().toLowerCase();
  const filtering = () => query() !== "" || cappedOnly();
  const matches = createMemo(() => {
    const search = query();
    const capped = cappedOnly();
    const compare = SORTS[sort()];
    const byBlueprint = new Map<string, ConstructInventory[]>();
    let count = 0;
    for (const bp of blueprints()) {
      const rows = (bp.constructs ?? []).filter(
        (cst) => (!capped || cst.capped) && (!search || matchesText(bp.blueprint, cst, search)),
      );
      byBlueprint.set(bp.blueprint, rows.sort(compare));
      count += rows.length;
    }
    return { byBlueprint, count };
  });

  function clearFilters() {
    setFilter("");
    setCappedOnly(false);
    setSort("Name");
    searchInput.focus();
  }

  function toggleBlueprint(name: string) {
    setCollapsed((previous) => {
      const next = new Set(previous);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  }

  return (
    <section>
      <style>{VIEW_CSS}</style>
      <div class="pane-head">
        <h1>X-ray</h1>
        <span class="sub">per-construct emission inventory</span>
      </div>
      <p class="pane-lead">
        Cardinality, metric names, label keys, log sources, and span shapes per construct.
        Internal bookkeeping only — nothing here is emitted on the wire.
      </p>

      <div role="alert" aria-atomic="true">
        <Show when={!s().loading && s().errors["inventory"]}>
          {(message) => (
            <div class="xr-fetch-err" data-testid="xray-error">
              Failed to load inventory: {message()}
            </div>
          )}
        </Show>
      </div>
      <Show
        when={!s().loading}
        fallback={
          <div class="xr-loading" data-testid="xray-loading" role="status">
            <span class="xr-spinner" />
            Loading inventory…
          </div>
        }
      >
        <Show when={!s().errors["inventory"]}>
          <Show
            when={blueprints().length > 0}
            fallback={
              <div class="empty" data-testid="xray-empty">
                No inventory data yet — wait for the first tick cycle.
              </div>
            }
          >
            <Show when={(totals()?.blueprints ?? 0) > 0}>
              <section class="sec" data-testid="xray-totals">
                <h2 class="sec-label">Totals</h2>
                <div class="xr-totals">
                  <div class="proc-stat">
                    <div class="pval">{fmtNum(totals()?.distinct_series ?? 0)}</div>
                    <div class="plbl">total series</div>
                  </div>
                  <div class="proc-stat">
                    <div class="pval">{fmtNum(totals()?.constructs ?? 0)}</div>
                    <div class="plbl">total constructs</div>
                  </div>
                  <div class="proc-stat">
                    <div class="pval">{fmtNum(totals()?.blueprints ?? 0)}</div>
                    <div class="plbl">blueprints</div>
                  </div>
                </div>
              </section>
            </Show>

            <div class="xr-filterbar">
              <input
                ref={searchInput}
                class="xr-filter"
                type="search"
                aria-label="Filter constructs"
                placeholder="Filter by blueprint, construct or signal…"
                value={filter()}
                onInput={(e) => setFilter(e.currentTarget.value)}
              />
              <label class="xr-filter-option">
                <input
                  type="checkbox"
                  checked={cappedOnly()}
                  onChange={(e) => setCappedOnly(e.currentTarget.checked)}
                />
                Capped only
              </label>
              <label class="xr-filter-option">
                Sort by
                <select value={sort()} onChange={(e) => setSort(e.currentTarget.value as SortOrder)}>
                  <For each={Object.keys(SORTS)}>{(option) => <option>{option}</option>}</For>
                </select>
              </label>
              <button
                type="button"
                class="xr-filter-reset"
                disabled={!filter() && !cappedOnly() && sort() === "Name"}
                onClick={clearFilters}
              >
                Clear filters
              </button>
              <span class="xr-match-count" role="status">
                <Show when={filtering()}>
                  {matches().count} matching {matches().count === 1 ? "construct" : "constructs"}
                </Show>
              </span>
            </div>

            <Show when={filtering() && matches().count === 0}>
              <div class="empty">
                <p>No constructs match these filters.</p>
                <button type="button" class="xr-filter-reset" onClick={clearFilters}>Reset filters</button>
              </div>
            </Show>

            <For each={blueprints()}>
              {(bp) => {
                const rows = () => matches().byBlueprint.get(bp.blueprint) ?? [];
                const expanded = () => !collapsed().has(bp.blueprint);
                const contentId = createUniqueId();
                return (
                  <Show when={!filtering() || rows().length > 0}>
                    <section class="sec" data-testid={`bp-section-${bp.blueprint}`}>
                      <h2 class="sec-label">
                        <button
                          type="button"
                          class="xr-blueprint-toggle"
                          aria-expanded={expanded()}
                          aria-controls={contentId}
                          onClick={() => toggleBlueprint(bp.blueprint)}
                        >
                          <span class="xr-chevron" aria-hidden="true" />
                          {bp.blueprint}
                          <span class="meta">
                            {fmtNum(bp.distinct_series)} series ·{" "}
                            {(bp.constructs ?? []).length} constructs ·{" "}
                            {fmtNum(bp.metric_names)} metrics
                          </span>
                        </button>
                      </h2>
                      <div id={contentId} hidden={!expanded()}>
                        <Show when={expanded()}>
                          <Show
                            when={rows().length > 0}
                            fallback={<div class="empty">No constructs in this blueprint yet.</div>}
                          >
                            <div class="xr-cards">
                              <For each={rows()}>
                                {(cst) => <ConstructCard cst={cst} bpKey={bp.blueprint} />}
                              </For>
                            </div>
                          </Show>
                        </Show>
                      </div>
                    </section>
                  </Show>
                );
              }}
            </For>
          </Show>
        </Show>
      </Show>
    </section>
  );
}

const VIEW_CSS = `
.xr-loading { display:flex; align-items:center; gap:10px; color:var(--dim); font-size:13px;
  padding:18px; border:1px dashed var(--bd2); border-radius:12px; background:var(--panel2); }
.xr-spinner { width:14px; height:14px; border-radius:50%; border:2px solid var(--bd2);
  border-top-color:var(--acc); animation:xr-spin .7s linear infinite; flex:none; }
@keyframes xr-spin { to { transform:rotate(360deg); } }

.xr-fetch-err { font-size:13px; font-weight:600; color:var(--err);
  background:var(--crit); border:1px solid var(--critbd); border-radius:12px;
  padding:14px 18px; text-align:center; }

.sec { margin-bottom:26px; }
.sec-label { display:flex; align-items:baseline; gap:8px; font:700 11px system-ui; letter-spacing:.8px;
  text-transform:uppercase; color:var(--dim); margin:0 0 12px; }
.sec-label .meta { font-weight:500; text-transform:none; letter-spacing:0; font-size:11.5px; }

.empty { color:var(--dim); font-size:13px; padding:18px; text-align:center;
  border:1px dashed var(--bd2); border-radius:12px; background:var(--panel2); }

.pane-lead { color:var(--dim); font-size:13px; margin:0 0 22px; line-height:1.5; }

.xr-filterbar { display:flex; flex-wrap:wrap; align-items:center; gap:8px 12px; margin-bottom:16px; }
.xr-filter { flex:1 1 16rem; min-width:0; }
.xr-filter-option { display:flex; align-items:center; gap:6px; font-size:var(--fs-md); color:var(--tx); }
.xr-filter-option input { accent-color:var(--acc); }
.xr-filter, .xr-filter-option select, .xr-filter-reset {
  min-height:var(--sk-input-min-height); border:1px solid var(--bd); border-radius:var(--r-control);
  background:var(--panel2); color:var(--tx); padding:6px 10px;
}
.xr-filter-reset:hover:not(:disabled) { border-color:var(--acc); }
.xr-filter-reset:disabled { color:var(--dim); }
.xr-match-count { color:var(--dim); font-size:var(--fs-sm); }
.xr-match-count:empty { position:absolute; }

.xr-blueprint-toggle {
  display:flex; align-items:center; flex-wrap:wrap; gap:8px; width:100%; text-align:start;
  background:var(--panel2); color:inherit; border:1px solid var(--bd); padding:6px 12px;
}
.xr-blueprint-toggle:hover { background:var(--hover); }
.xr-chevron { flex:none; width:6px; height:6px; color:var(--dim);
  border-block-end:1px solid; border-inline-end:1px solid; transform:rotate(-45deg); }
.xr-blueprint-toggle[aria-expanded="true"] .xr-chevron { transform:rotate(45deg); }

/* ── construct cards ──────────────────────────────────────────────────────── */
.xr-cards { display:flex; flex-direction:column; gap:8px; }

.xr-cst { background:var(--panel2); border:1px solid var(--bd); border-radius:10px;
  overflow:hidden; }
.xr-cst-head { display:flex; align-items:baseline; gap:10px; padding:10px 14px;
  flex-wrap:wrap; }
.xr-kind { font:600 11px var(--mono); letter-spacing:.04em; text-transform:uppercase;
  color:var(--acc); background:color-mix(in srgb, var(--acc) 12%, transparent);
  border:1px solid color-mix(in srgb, var(--acc) 25%, transparent);
  border-radius:5px; padding:2px 6px; }
.xr-name { font:700 13.5px var(--mono); color:var(--tx); flex:1; }
.xr-scope { font:600 11px var(--mono); color:var(--dim); background:var(--panel);
  border:1px solid var(--bd2); border-radius:5px; padding:2px 6px; }
.xr-identity { padding:7px 14px; border-top:1px solid var(--bd2);
  font:12px/1.5 var(--mono); color:var(--dim); overflow-wrap:anywhere; }
.xr-series { font:13px system-ui; color:var(--dim); display:flex; align-items:baseline; gap:5px; }
.xr-badge-capped { font:700 10px system-ui; text-transform:uppercase; letter-spacing:.4px;
  color:var(--warn); background:var(--warnbg); border:1px solid var(--warnbd);
  border-radius:5px; padding:2px 6px; cursor:default; }

/* ── drills ───────────────────────────────────────────────────────────────── */
.xr-drills { padding:6px 0; border-top:1px solid var(--bd2); }
.xr-drill { position:relative; border-top:1px solid var(--bd2); }
.xr-drill:first-child { border-top:none; }
.xr-drill-sum { display:flex; align-items:center; gap:6px;
  padding:7px 9em 7px 14px; min-height:calc(var(--sk-control-min-height, 18px) + 14px);
  cursor:pointer; font:600 12px system-ui; color:var(--tx); list-style:none;
  user-select:none; transition:background .1s; }
.xr-drill-sum::-webkit-details-marker { display:none; }
.xr-drill details[open] .xr-drill-sum { background:color-mix(in srgb, var(--acc) 6%, transparent); }
.xr-drill-sum:hover { background:var(--hover); }
.xr-drill-sum:focus-visible { outline-offset:-2px !important; }
.xr-drill-count { font-weight:500; color:var(--dim); font-size:11.5px; }
.xr-copy-btn { position:absolute; inset-block-start:7px; inset-inline-end:14px;
  font:600 11px system-ui;
  border:1px solid var(--bd); background:var(--panel2); color:var(--dim); border-radius:5px;
  padding:2px 8px; cursor:pointer; transition:border-color .12s, color .12s; }
.xr-copy-status { position:absolute; width:1px; height:1px; overflow:hidden; clip-path:inset(50%); }
.xr-copy-btn:hover { border-color:var(--acc); color:var(--acc); }
.xr-drill-pre { margin:0; padding:8px 14px 12px; font:12.5px/1.55 var(--mono); color:var(--tx);
  white-space:pre-wrap; word-break:break-all; background:var(--bg); border-top:1px solid var(--bd2); }

/* ── totals ───────────────────────────────────────────────────────────────── */
.xr-totals { display:flex; gap:24px; flex-wrap:wrap; background:var(--panel2);
  border:1px solid var(--bd); border-radius:10px; padding:14px 18px; }
.proc-stat { display:flex; flex-direction:column; gap:2px; }
.pval { font:700 22px system-ui; color:var(--acc); letter-spacing:-.5px; }
.plbl { font:11px system-ui; color:var(--dim); }
`;
