import { createEffect, createMemo, createSignal, createUniqueId, For, Show, type JSX } from "solid-js";
import { A } from "@solidjs/router";
import { useStore } from "../store/store";
import { postJSON, ApiError } from "../api/client";
import { ConfirmButton } from "../shell/ConfirmDialog";
import { Icon, type IconName } from "../shell/Icon";
import { StatusWord } from "../shell/StatusWord";
import { ActionError } from "../shell/ActionError";
import { fmtNum } from "../utils/fmt";
import { selfObsDashboardURL } from "../utils/config";
import { Sparkline } from "../utils/Sparkline";
import type {
  BlueprintEmission,
  BlueprintInventory,
  Diagnostic,
  SinkStat,
} from "../api/types";

// Canonical per-view template (the shape Phase-2 views copy): read useStore().state,
// render with <Show>/<For>, surface distinct loading / empty states, and mutate via
// postJSON(...).then(store.refresh) with destructive actions wrapped in <ConfirmButton>.
//
// Ports internal/control/ui.html renderOverview: verdict banner, load-time diagnostics,
// and the per-blueprint emission grid (series / constructs / metrics / rate + sparkline +
// enable-disable toggle). The legacy toggle had no confirm; this one does (review fix).

const SINK_LABELS: Record<string, string> = {
  promrw: "metrics",
  loki: "logs",
  otlp: "traces",
  faro: "rum",
};

type Verdict = "green" | "amber" | "red";

export function Overview(): JSX.Element {
  const store = useStore();
  const s = () => store.state;

  const loading = () => s().loading;
  const state = () => s().state;
  const inventory = () => s().inventory;
  const status = () => s().status;
  const diagnostics = (): Diagnostic[] => s().diagnostics ?? [];
  const selfObsURL = () => selfObsDashboardURL(s().config);
  const readiness = () => status()?.readiness;
  const preview = () => {
    const rd = readiness();
    return status()?.dry_run === true && rd?.ready === false &&
      rd.reason_codes?.length === 1 && rd.reason_codes[0] === "live_delivery_disabled";
  };

  const diagnosticErrors = createMemo(() => diagnostics().filter((d) => d.level === "error").length);
  const diagnosticWarnings = createMemo(() => diagnostics().filter((d) => d.level === "warning").length);
  const diagnosticInfo = createMemo(() => diagnostics().filter((d) => d.level === "info").length);
  const hasLoadError = createMemo(() => diagnosticErrors() > 0);
  const diagnosticsId = createUniqueId();
  const [diagnosticsExpanded, setDiagnosticsExpanded] = createSignal(hasLoadError());
  createEffect(() => {
    if (hasLoadError()) setDiagnosticsExpanded(true);
  });

  const disabledSet = () => new Set(state()?.disabled_blueprints ?? []);

  // Authoritative blueprint list: the inventory report lists EVERY loaded blueprint
  // (disabled ones keep their constructs with zeroed emission — runner/inventory.go),
  // unioned defensively with disabled_blueprints, then sorted for stable order.
  const blueprintNames = (): string[] => {
    const names = new Set<string>();
    for (const b of inventory()?.blueprints ?? []) names.add(b.blueprint);
    for (const d of state()?.disabled_blueprints ?? []) names.add(d);
    return [...names].sort();
  };
  const hasBlueprints = () => blueprintNames().length > 0;

  const invByName = (): Record<string, BlueprintInventory> => {
    const m: Record<string, BlueprintInventory> = {};
    for (const b of inventory()?.blueprints ?? []) m[b.blueprint] = b;
    return m;
  };
  const emByName = (): Record<string, BlueprintEmission> => status()?.by_blueprint ?? {};

  // ── action error (mutation failures surface here, not silently swallowed) ────
  const [actionErr, setActionErr] = createSignal<string>();

  const reasons = createMemo((): string[] => {
    const out: string[] = [];
    const st = status();
    if (st) {
      for (const sk of st.sinks ?? ([] as SinkStat[])) {
        if (sk.last_error && sk.last_error_ms && sk.last_error_ms > (sk.last_success_ms || 0)) {
          out.push((SINK_LABELS[sk.sink] || sk.sink) + " sink failing: " + sk.last_error);
        }
      }
      for (const q of st.queues ?? []) {
        if (q.current_loss) {
          out.push(`${SINK_LABELS[q.sink] || q.sink} queue has current loss (${q.dropped_items} items dropped)`);
        } else if (q.dropped_items > 0) {
          out.push(`${SINK_LABELS[q.sink] || q.sink} queue recovered after ${q.dropped_items} dropped items`);
        }
      }
      if (st.persist?.last_error) out.push("persist error: " + st.persist.last_error);
    }
    const h = s().health;
    if (h) {
      let dropped = 0;
      for (const b of h.blueprints ?? []) dropped += b.dropped_ticks || 0;
      if (dropped > 0) out.push(dropped + " dropped tick" + (dropped === 1 ? "" : "s") + " across blueprints");
      let cstErrors = 0;
      for (const c of h.constructs ?? []) cstErrors += c.errors || 0;
      if (cstErrors > 0) out.push(cstErrors + " construct error" + (cstErrors === 1 ? "" : "s") + " recorded");
    }
    const dis = disabledSet();
    if (dis.size > 0) out.push([...dis].join(", ") + " blueprint" + (dis.size === 1 ? "" : "s") + " disabled");
    const errors = diagnosticErrors();
    const warnings = preview() ? 0 : diagnosticWarnings();
    const parts: string[] = [];
    if (errors) parts.push(errors + " blueprint" + (errors === 1 ? "" : "s") + " failed to load");
    if (warnings) parts.push(warnings + " config warning" + (warnings === 1 ? "" : "s"));
    if (parts.length) out.push(parts.join(", ") + " — see Diagnostics below");
    return out;
  });

  const level = (): Verdict => {
    if (hasLoadError() || (readiness()?.ready === false && !preview())) return "red";
    if (reasons().length === 0) return "green";
    return reasons().length > 2 ? "red" : "amber";
  };
  const ICONS: Record<Verdict, IconName> = { green: "check-circle", amber: "warning", red: "warning-octagon" };
  const TITLES: Record<Verdict, string> = {
    green: "All systems healthy",
    amber: "Minor issues detected",
    red: "Issues require attention",
  };

  function postDisabled(next: string[]) {
    void postJSON("blueprints", { disabled_blueprints: next })
      .then(() => { setActionErr(undefined); return store.refresh(); })
      .catch((e: unknown) => setActionErr(e instanceof ApiError ? e.message : String(e)));
  }

  // ── enable/disable one blueprint (full replace list; confirm-gated) ──────────
  function toggleBlueprint(bp: string) {
    const dis = disabledSet();
    dis.has(bp) ? dis.delete(bp) : dis.add(bp);
    postDisabled([...dis]);
  }

  // ── bulk enable/disable every loaded blueprint (full-list replace) ───────────
  // Ported from legacy ui.html setAllBlueprints/bulkBlueprintBtns. "All on" empties
  // the disabled list; "All off" disables every loaded name. Each is greyed out when
  // already in that state (legacy parity); "All off" is confirm-gated (destructive).
  const allDisabled = () => blueprintNames().length > 0 && disabledSet().size === blueprintNames().length;
  const noneDisabled = () => disabledSet().size === 0;
  function setAllBlueprints(enabled: boolean) {
    if (blueprintNames().length === 0) return;
    postDisabled(enabled ? [] : blueprintNames());
  }

  return (
    <section>
      <style>{VIEW_CSS}</style>
      <div class="pane-head">
        <h1>Overview</h1>
        <span class="sub">generator runtime at a glance</span>
      </div>

      <Show
        when={!loading()}
        fallback={
          <div class="ov-loading" data-testid="overview-loading" role="status" aria-live="polite">
            <span class="ov-spinner" aria-hidden="true" />
            Loading runtime…
          </div>
        }
      >
        {/* verdict banner */}
        <Show when={!preview() || level() !== "green"}>
          <div class={`verdict ${level()}`}>
            <Icon class="vicon" name={ICONS[level()]} />
            <div class="vbody">
              <div class="vtitle">{TITLES[level()]}</div>
              <Show when={reasons().length > 0}>
                <ul class="vreasons">
                  <For each={reasons()}>{(r) => <li>{r}</li>}</For>
                </ul>
              </Show>
            </div>
          </div>
        </Show>

        <Show when={readiness()}>
          {(rd) => (
            <section
              class="readiness-summary"
              classList={{ setup: rd().setup_required, preview: preview() }}
              data-testid="overview-readiness"
            >
              <div class="readiness-summary-title">
                {preview() ? "Dry-run preview" : (
                  <>Deployment readiness: {rd().setup_required ? "Setup required" : rd().ready ? "Ready" : "Not ready"}</>
                )}
              </div>
              <div class="readiness-summary-meta">
                {rd().blueprints.loaded} loaded · {rd().blueprints.skipped} skipped · {rd().blueprints.active} active
                {" · state "}{rd().persisted_state.writable ? "writable" : "not writable"}
              </div>
              <Show when={rd().lanes.length > 0}>
                <div class="readiness-summary-lanes"><For each={rd().lanes}>{(lane) => <span>{lane.name}: {lane.state}</span>}</For></div>
              </Show>
              <Show when={rd().reasons.length > 0}>
                <ul class="readiness-summary-reasons"><For each={rd().reasons}>{(reason) => <li>{reason}</li>}</For></ul>
              </Show>
            </section>
          )}
        </Show>

        {/* self-obs deep-link (shown only when GC_SELF_GRAFANA_URL is configured) */}
        <Show when={selfObsURL()}>
          <a
            class="selfobs-link"
            data-testid="overview-selfobs-link"
            href={selfObsURL()}
            target="_blank"
            rel="noopener"
          >
            ↗ Open generator self-obs in Grafana
          </a>
        </Show>

        {/* action error banner (mutation .catch; dismissed on next successful action) */}
        <ActionError
          message={actionErr}
          testid="overview-action-error"
          onDismiss={() => setActionErr(undefined)}
        />

        {/* per-blueprint emission grid: loading → error → empty → grid */}
        <Show
          when={hasBlueprints()}
          fallback={
            <Show
              when={!s().errors["inventory"]}
              fallback={
                <div class="ov-fetch-err" data-testid="overview-error" role="alert">
                  Failed to load inventory: {s().errors["inventory"]}
                </div>
              }
            >
              <div class="empty" data-testid="overview-empty">
                <div class="empty-title">No blueprints selected.</div>
                <div class="empty-hint" data-testid="overview-firstrun-hint">
                  No synthetic telemetry is being emitted. Set <code>BLUEPRINT_NAMES=otlp-native</code> (or another exact
                  blueprint name) and restart synthkit. Use <code>BLUEPRINT_NAMES=*</code> only when you intentionally want
                  the complete bundled catalog. Authenticate as <code>control</code> with <code>CONTROL_TOKEN</code> to manage
                  staged custom or git blueprints.
                </div>
              </div>
            </Show>
          }
        >
          <section class="sec">
            <div class="sec-label">
              Blueprints
              <span class="meta">{blueprintNames().length} loaded</span>
              <div class="bulkbtns">
                <button
                  type="button"
                  class="bulkbtn"
                  data-testid="overview-bulk-on"
                  disabled={noneDisabled()}
                  title="Enable every blueprint"
                  onClick={() => setAllBlueprints(true)}
                >
                  All on
                </button>
                <ConfirmButton
                  class="bulkbtn"
                  testid="overview-bulk-off"
                  label="All off"
                  disabled={allDisabled()}
                  confirmLabel="Disable all"
                  message={`Disable all ${blueprintNames().length} blueprints? Every instance stops ticking (counters resume from state when re-enabled).`}
                  onConfirm={() => setAllBlueprints(false)}
                />
              </div>
            </div>
            <div class="bpgrid">
              <For each={blueprintNames()}>
                {(bp) => {
                  const ib = () => invByName()[bp];
                  const em = () => emByName()[bp];
                  const isLive = () => !disabledSet().has(bp);
                  return (
                    <div class="bpc">
                      <div class="bpc-head">
                        <A href={`/bp/${encodeURIComponent(bp)}`} class="bpc-name" title={bp}>
                          {bp}
                        </A>
                        <div class="bpc-headright">
                          <Show when={isLive()}><StatusWord status="OK" /></Show>
                          <ConfirmButton
                            class={`bpc-toggle${isLive() ? "" : " off"}`}
                            label={isLive() ? "On" : "Off"}
                            confirmLabel={isLive() ? "Disable" : "Enable"}
                            message={
                              (isLive() ? "Disable" : "Enable") +
                              ` blueprint "${bp}"? ` +
                              (isLive()
                                ? "Its instances stop ticking (counters resume from state when re-enabled)."
                                : "Its instances resume ticking on the next tick.")
                            }
                            onConfirm={() => toggleBlueprint(bp)}
                          />
                        </div>
                      </div>
                      <div class="bpc-stats">
                        <div class="bpc-stat">
                          <div class="bpc-val">{fmtNum(ib()?.distinct_series ?? 0)}</div>
                          <div class="bpc-lbl">series</div>
                        </div>
                        <div class="bpc-stat">
                          <div class="bpc-val">{fmtNum((ib()?.constructs ?? []).length)}</div>
                          <div class="bpc-lbl">constructs</div>
                        </div>
                        <div class="bpc-stat">
                          <div class="bpc-val">{fmtNum(ib()?.metric_names ?? 0)}</div>
                          <div class="bpc-lbl">metrics</div>
                        </div>
                        <div class="bpc-stat">
                          <div class="bpc-val">
                            {(em()?.rate_per_min ?? 0) > 0 ? "~" + fmtNum(em()!.rate_per_min) + "/m" : "—"}
                          </div>
                          <div class="bpc-lbl">rate</div>
                        </div>
                      </div>
                      <Sparkline as="div" class="bpc-spark" values={em()?.spark} />
                    </div>
                  );
                }}
              </For>
            </div>
          </section>
        </Show>

        <Show when={diagnostics().length > 0}>
          <section class="sec ov-diagnostics">
            <button
              class="sec-label ov-diag-toggle"
              type="button"
              aria-expanded={diagnosticsExpanded()}
              aria-controls={diagnosticsId}
              onClick={() => setDiagnosticsExpanded((open) => !open)}
            >
              <span>Diagnostics</span>
              <span class="meta">
                {diagnosticErrors()} {diagnosticErrors() === 1 ? "error" : "errors"}
                {" · "}{diagnosticWarnings()} {diagnosticWarnings() === 1 ? "warning" : "warnings"}
                <Show when={diagnosticInfo() > 0}>{" · "}{diagnosticInfo()} info</Show>
              </span>
            </button>
            <div class="ov-diaglist" id={diagnosticsId} hidden={!diagnosticsExpanded()}>
              <For each={diagnostics()}>
                {(d) => (
                  <div class="ov-diag" classList={{ err: d.level === "error", warn: d.level === "warning" }}>
                    <span class="ov-diag-lvl">{d.level === "warning" ? "WARN" : d.level.toUpperCase()}</span>
                    <span class="ov-diag-src">
                      {d.source}
                      {d.category ? " · " + d.category : ""}
                    </span>
                    <span class="ov-diag-msg">{d.message}</span>
                  </div>
                )}
              </For>
            </div>
          </section>
        </Show>
      </Show>
    </section>
  );
}

const VIEW_CSS = `
.verdict {
  display:flex; align-items:center; gap:8px; padding:10px 12px;
  border-radius:var(--r-group); margin:0 0 8px;
}
.verdict.green { background:var(--okbg); color:var(--ok); }
.verdict.amber { background:var(--warnbg); color:var(--warn); }
.verdict.red { background:var(--crit); color:var(--err); }
.verdict .vicon { width:20px; height:20px; }
.verdict .vtitle { font-weight:700; font-size:var(--fs-lg); }
.verdict .vreasons { font-size:var(--fs-sm); margin:4px 0 0; padding-left:16px; }

.readiness-summary {
  display:flex; align-items:baseline; gap:4px 16px; flex-wrap:wrap;
  padding:6px 0 12px; margin-bottom:12px; border-bottom:1px solid var(--bd); font-size:var(--fs-sm);
}
.readiness-summary.setup { padding:12px; background:var(--warnbg); border-radius:var(--r-group); }
.readiness-summary.preview { padding:12px; background:var(--sk-info-bg); color:var(--sk-info); border-radius:var(--r-group); }
.readiness-summary-title { font-weight:700; }
.readiness-summary-meta { color:var(--dim); }
.readiness-summary-lanes { display:flex; flex-wrap:wrap; gap:6px 12px; margin-left:auto; }
.readiness-summary-reasons { flex-basis:100%; margin:4px 0 0; padding-left:16px; color:var(--err); }
.readiness-summary.setup .readiness-summary-reasons { color:var(--warn); }
.readiness-summary.preview .readiness-summary-reasons { color:inherit; }

.selfobs-link { display:inline-flex; align-items:center; gap:6px; font:600 12px system-ui;
  color:var(--acc); text-decoration:none; border:1px solid var(--accbd); background:var(--acc2);
  border-radius:8px; padding:6px 13px; margin:0 0 20px; transition:filter .12s; }
.selfobs-link:hover { filter:brightness(.96); text-decoration:underline; }

.sec { margin-bottom:26px; }
.sec-label { display:flex; align-items:baseline; gap:8px; font:700 11px system-ui; letter-spacing:.8px;
  text-transform:uppercase; color:var(--dim); margin:0 0 12px; }
.sec-label .meta { font-weight:500; text-transform:none; letter-spacing:0; font-size:11.5px; }
.bulkbtns { display:flex; gap:8px; margin-left:auto; }
.bulkbtn { font:600 11px system-ui; text-transform:none; letter-spacing:0; border:1px solid var(--bd);
  background:var(--panel2); color:var(--tx); border-radius:8px; padding:4px 11px; cursor:pointer;
  transition:border-color .12s; }
.bulkbtn:hover:not(:disabled) { border-color:var(--acc); }
.bulkbtn:disabled { opacity:.4; cursor:default; }

.empty { color:var(--dim); font-size:13px; padding:18px; text-align:center;
  border:1px dashed var(--bd2); border-radius:12px; background:var(--panel2); }
.empty-title { font-weight:700; margin-bottom:6px; }
.empty-hint { font-size:12px; color:var(--dim); margin-top:6px; line-height:1.55; }
.empty-hint code { font-family:var(--mono); font-size:11px; background:var(--panel2); padding:1px 4px; border-radius:4px; }

.ov-fetch-err { font-size:13px; font-weight:600; color:var(--err);
  background:var(--crit); border:1px solid var(--critbd); border-radius:12px;
  padding:14px 18px; text-align:center; }

.ov-loading { display:flex; align-items:center; gap:10px; color:var(--dim); font-size:13px;
  padding:18px; border:1px dashed var(--bd2); border-radius:12px; background:var(--panel2); }
.ov-spinner { width:14px; height:14px; border-radius:50%; border:2px solid var(--bd2);
  border-top-color:var(--acc); animation:ov-spin .7s linear infinite; flex:none; }
@keyframes ov-spin { to { transform:rotate(360deg); } }

.ov-diagnostics { container-type:inline-size; }
.ov-diag-toggle { align-items:center; flex-wrap:wrap; min-height:var(--sk-control-small-min-height);
  padding:4px 10px; border:1px solid var(--bd); border-radius:6px; background:var(--panel2); cursor:pointer; }
.ov-diag-toggle:hover { border-color:var(--acc); }
.ov-diag-toggle::before { content:""; width:0; height:0; border:4px solid transparent;
  border-left-color:currentColor; transform:translateX(2px); }
.ov-diag-toggle[aria-expanded="true"]::before { transform:translateY(2px) rotate(90deg); }
.ov-diaglist:not([hidden]) { display:flex; flex-direction:column; gap:6px; }
.ov-diag { display:flex; gap:10px; align-items:baseline; padding:8px 10px; border-radius:6px;
  background:var(--panel2); border-left:3px solid var(--bd2); }
.ov-diag.err { border-left-color:var(--err); }
.ov-diag.warn { border-left-color:var(--warn); }
.ov-diag-lvl { font:600 11px system-ui; letter-spacing:.04em; color:var(--dim); flex:none; }
.ov-diag.err .ov-diag-lvl { color:var(--err); }
.ov-diag.warn .ov-diag-lvl { color:var(--warn); }
.ov-diag-src { font:11.5px var(--mono); color:var(--dim); max-width:35%; overflow-wrap:anywhere; }
.ov-diag-msg { flex:1; min-width:0; overflow-wrap:anywhere; color:var(--tx); font-weight:500; }
@container (max-width: 560px) {
  .ov-diag { flex-wrap:wrap; gap:4px 10px; }
  .ov-diag-src { flex:1; min-width:0; max-width:none; }
  .ov-diag-msg { flex:0 0 100%; }
}

.bpgrid {
  border:1px solid var(--bd);
  border-radius:var(--r-group);
  overflow:clip;
  container-type:inline-size;
}
.bpc {
  display:grid;
  grid-template-columns:minmax(150px,1.6fr) minmax(0,4fr) 64px 122px;
  align-items:center;
  gap:12px;
  padding:3px 12px;
  min-height:var(--row);
  border-bottom:1px solid var(--bd);
}
.bpc:last-child { border-bottom:0; }
.bpc:hover { background:var(--hover); }
.bpc .bpc-head { display:contents; }
.bpc .bpc-name { grid-area:1 / 1; color:var(--acc); font-size:var(--fs-lg); font-weight:600; text-decoration:none; }
.bpc .bpc-name:hover { text-decoration:underline; }
.bpc .bpc-headright { grid-area:1 / 4; display:flex; align-items:center; justify-content:flex-end; gap:12px; }
.bpc .bpc-toggle {
  min-height:var(--sk-control-small-min-height);
  min-width:46px;
  font-size:var(--fs-sm);
  font-weight:600;
  color:var(--tx);
  background:var(--panel2);
  border:1px solid var(--bd);
}
.bpc .bpc-toggle.off { background:var(--sk-info-bg); color:var(--sk-info); }
.bpc .bpc-toggle:hover { border-color:var(--acc); }
.bpc .bpc-stats { grid-area:1 / 2; display:grid; grid-template-columns:repeat(4,minmax(0,1fr)); gap:4px 8px; }
.bpc .bpc-stat { display:flex; align-items:baseline; flex-wrap:wrap; gap:4px; }
.bpc .bpc-val { font-weight:600; }
.bpc .bpc-lbl { color:var(--dim); font-size:var(--fs-sm); }
.bpc .bpc-spark { grid-area:1 / 3; display:flex; color:var(--acc); }

@container (max-width: 890px) {
  .bpc { grid-template-columns:minmax(0,1fr) 60px auto; min-height:var(--row-narrow); padding-block:8px; gap:4px 8px; }
  .bpc .bpc-stats { grid-area:2 / 1 / auto / -1; }
  .bpc .bpc-headright { grid-column:3; gap:6px; }
  .bpc .bpc-spark { grid-column:2; }
}
@container (max-width: 560px) {
  .bpc .bpc-stats { grid-template-columns:1fr 1fr; grid-column:1 / 3; }
  .bpc .bpc-spark { grid-area:2 / 3; justify-self:end; }
}
`;
