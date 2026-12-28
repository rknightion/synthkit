import { createEffect, createMemo, createSignal, For, on, Show, type JSX } from "solid-js";
import { useStore } from "../store/store";
import { postJSON, ApiError } from "../api/client";
import { ConfirmButton } from "../shell/ConfirmDialog";
import { Icon } from "../shell/Icon";
import { ActionError } from "../shell/ActionError";
import { DemoSetup } from "./DemoSetup";
import type { Descriptor, Schema, State, TargetInfo } from "../api/types";

// Ports internal/control/ui.html renderGlobal: master volume (range + numeric + preset
// chips, clamped to schema bounds), per-blueprint enable/disable (chips + bulk all-on /
// confirm-gated all-off), per-blueprint span-metrics opt-in, construct-kind enable/disable,
// and the unscoped-scalable-targets count steppers. Every mutation follows the canonical
// postJSON(...).then(refresh).catch(setActionErr) pattern with an action-error banner;
// the destructive bulk-disable-all is wrapped in <ConfirmButton>.
//
// Schema is null-guarded throughout: Snapshot.schema is the rich Schema in the operator UI,
// but the /control/schema route can serve a bare Descriptor[] when no schema source is wired.
// Reads degrade gracefully (s().schema?.volume_multiplier, etc.) rather than crashing.

const fmtMult = (n: number): string => (Number.isInteger(n) ? n + "×" : n.toFixed(1) + "×");

function clamp(v: number, min: number, max: number): number {
  if (Number.isNaN(v)) return min;
  return Math.min(max, Math.max(min, v));
}

// A scalable target's wire key is the qualified "blueprint/name" id (server-stamped owner).
const targetId = (t: TargetInfo): string => t.blueprint + "/" + t.name;

export function Global(): JSX.Element {
  const store = useStore();
  const s = () => store.state;

  // The rich Schema only when the operator schema is wired; otherwise undefined (bare
  // Descriptor[] arrives as an array, which has no .blueprints/.kinds — treat as absent).
  const schema = (): Schema | undefined => {
    const sc = s().schema as Schema | undefined;
    return sc && !Array.isArray(sc) ? sc : undefined;
  };
  const state = (): State | undefined => s().state;

  // ── derived (null-guarded) selectors, mirroring legacy renderGlobal helpers ──
  const blueprints = (): string[] => schema()?.blueprints ?? [];
  const kinds = (): string[] => schema()?.kinds ?? [];
  const disabledSet = () => new Set(state()?.disabled_blueprints ?? []);
  const spanMetricsSet = () => new Set(state()?.span_metrics_blueprints ?? []);
  const disabledKindSet = () => new Set(state()?.disabled_kinds ?? []);
  const scalableTargets = (): TargetInfo[] => (schema()?.targets ?? []).filter((t) => t.scalable);
  const unscopedScalable = (): TargetInfo[] => scalableTargets().filter((t) => !t.blueprint);
  // effective live count for a scalable target: explicit override wins, else schema's current.
  const liveCount = (t: TargetInfo): number => {
    const id = targetId(t);
    const sc = state()?.scaling;
    return sc && id in sc ? sc[id] : (t.scalable?.current ?? 0);
  };

  const volDesc = (): Descriptor | undefined => schema()?.volume_multiplier;
  const volume = (): number => state()?.volume_multiplier ?? 1;
  const metadataOnly = () => state()?.chat_metadata_only === true;

  // ── action error (mutation failures surface here, not silently swallowed) ────
  const [actionErr, setActionErr] = createSignal<string>();
  const runMutation = (p: Promise<unknown>) =>
    p
      .then(() => { setActionErr(undefined); return store.refresh(); })
      .catch((e: unknown) => setActionErr(e instanceof ApiError ? e.message : String(e)));

  // Local volume slider/input state (commit-on-change; mirrors legacy range↔num sync).
  const [volDraft, setVolDraft] = createSignal<{ value: number }>();
  const volShown = (): number => volDraft()?.value ?? volume();
  createEffect(on(volume, () => { setVolDraft(undefined); }, { defer: true }));

  // ── mutations ─────────────────────────────────────────────────────────────
  function commitVolume(v: number) {
    const d = volDesc();
    const cv = d ? clamp(v, d.min, d.max) : v;
    const draft = { value: cv };
    setVolDraft(draft);
    void runMutation(postJSON("load", { volume_multiplier: cv })).finally(() => {
      // An older completion must leave a newer drag or edit in place.
      setVolDraft((current) => current === draft ? undefined : current);
    });
  }
  function toggleBlueprint(bp: string) {
    const disabled = !disabledSet().has(bp);
    runMutation(postJSON(`blueprints/${disabled ? "disable" : "enable"}`, { blueprint: bp }));
  }
  function setAllBlueprints(enabled: boolean) {
    if (!blueprints().length) return;
    runMutation(postJSON("blueprints", { disabled_blueprints: enabled ? [] : [...blueprints()] }));
  }
  function toggleSpanMetrics(bp: string) {
    const sm = spanMetricsSet();
    sm.has(bp) ? sm.delete(bp) : sm.add(bp);
    runMutation(postJSON("spanmetrics", { span_metrics_blueprints: [...sm] }));
  }
  function toggleKind(k: string) {
    const dis = disabledKindSet();
    dis.has(k) ? dis.delete(k) : dis.add(k);
    runMutation(postJSON("kinds", { disabled_kinds: [...dis] }));
  }
  function commitScaling(t: TargetInfo, count: number) {
    const sc = t.scalable;
    const cv = sc ? clamp(Math.round(count), sc.min, sc.max) : Math.round(count);
    runMutation(postJSON("scaling", { [targetId(t)]: cv }));
  }

  // Preset chips: legacy [0,1,2,5,10] filtered to the descriptor's bounds.
  const presets = createMemo((): number[] => {
    const d = volDesc();
    if (!d) return [];
    return [0, 1, 2, 5, 10].filter((x) => x >= d.min && x <= d.max);
  });

  const loading = () => s().loading;
  // Fatal error only when state itself failed (schema errors degrade via null-guards).
  const errKey = (): string | undefined => s().errors["state"];

  return (
    <section>
      <style>{VIEW_CSS}</style>
      <div class="pane-head">
        <h1>Global controls</h1>
        <span class="sub">apply across every blueprint</span>
      </div>
      <p class="pane-lead">
        Master load, blueprint enablement, span-metrics opt-in, and construct-kind toggles. Per-blueprint
        incident scenarios and scaling live under each blueprint in the sidebar.
      </p>

      <Show
        when={!loading()}
        fallback={
          <div class="g-loading" data-testid="global-loading" role="status">
            <span class="g-spinner" />
            Loading controls…
          </div>
        }
      >
        <Show
          when={!errKey()}
          fallback={
            <div class="g-fetch-err" data-testid="global-error" role="alert">
              Failed to load controls: {errKey()}
            </div>
          }
        >
          {/* action error banner (mutation .catch; cleared on next successful action) */}
          <ActionError
            message={actionErr}
            testid="global-action-error"
            onDismiss={() => setActionErr(undefined)}
          />

          {/* ── master volume ────────────────────────────────────────────── */}
          <Show when={volDesc()}>
            {(d) => (
              <section class="sec">
                <h2 class="sec-label">Master volume</h2>
                <div class="panel">
                  <h3 id="volume-label">Volume multiplier</h3>
                  <p class="gh">{d().help}</p>
                  <div class="vrow">
                    <span class="vbig" data-testid="global-vol-shown">{fmtMult(volShown())}</span>
                    <input
                      class="vrange"
                      aria-labelledby="volume-label"
                      type="range"
                      min={d().min}
                      max={d().max}
                      step="0.1"
                      value={volShown()}
                      data-testid="global-vol-range"
                      onInput={(e) => setVolDraft({ value: Number(e.currentTarget.value) })}
                      onChange={(e) => commitVolume(Number(e.currentTarget.value))}
                    />
                    <input
                      class="vnum"
                      aria-labelledby="volume-label"
                      type="number"
                      min={d().min}
                      max={d().max}
                      step="0.1"
                      value={volShown()}
                      data-testid="global-vol-num"
                      onChange={(e) => commitVolume(Number(e.currentTarget.value))}
                    />
                  </div>
                  <div class="chips">
                    <For each={presets()}>
                      {(p) => (
                        <button
                          type="button"
                          class={volume() === p ? "chip cur" : "chip"}
                          aria-pressed={volume() === p}
                          data-testid={`global-vol-preset-${p}`}
                          onClick={() => commitVolume(p)}
                        >
                          <Icon name={volume() === p ? "check-circle" : "minus-circle"} />
                          {p === 1 ? "1× (default)" : p + "×"}
                        </button>
                      )}
                    </For>
                  </div>
                </div>
              </section>
            )}
          </Show>

          <Show when={state()?.chat_metadata_only !== undefined}>
            <section class="sec">
              <h2 class="sec-label">Agent Observability</h2>
              <div class="panel">
                <h3>Recorded app chats</h3>
                <p class="gh">
                  Hide questions and replies from new app traces. Usage and timing stay visible.
                  Turn this off to use each blueprint’s capture setting. Coding agents use their own settings.
                </p>
                <div class="chips">
                  <button
                    class={metadataOnly() ? "chip cur" : "chip"}
                    aria-pressed={metadataOnly()}
                    onClick={() => runMutation(postJSON("chat-capture", { metadata_only: !metadataOnly() }))}
                  >
                    Metadata only
                  </button>
                  <span role="status">{metadataOnly() ? "Messages hidden" : "Using blueprint settings"}</span>
                </div>
                <For each={schema()?.recorded_chats}>
                  {(chat) => (
                    <p class="gh">
                      {chat.blueprint} / {chat.workload} · {chat.capture_mode === "full" ? "Full capture" : "Metadata only"}
                    </p>
                  )}
                </For>
              </div>
            </section>
          </Show>

          {/* ── blueprints enable/disable ────────────────────────────────── */}
          <section class="sec">
            <h2 class="sec-label">
              Blueprints<span class="meta">{blueprints().length} loaded</span>
            </h2>
            <div class="panel">
              <h3>Enabled blueprints</h3>
              <p class="gh">
                Disabled blueprints stop emitting synthetic telemetry. Toggle to enable/disable live.
              </p>
              <Show when={blueprints().length > 0}>
                <div class="bulkbtns">
                  <button
                    class="bulkbtn"
                    disabled={disabledSet().size === 0}
                    title="Enable every blueprint"
                    data-testid="global-bp-all-on"
                    onClick={() => setAllBlueprints(true)}
                  >
                    All on
                  </button>
                  <ConfirmButton
                    class="bulkbtn"
                    label="All off"
                    confirmLabel="Disable all"
                    message="Disable EVERY blueprint? This turns synthetic telemetry off across the whole generator."
                    onConfirm={() => setAllBlueprints(false)}
                  />
                </div>
              </Show>
              <Show
                when={blueprints().length > 0}
                fallback={<div class="empty" data-testid="global-bp-empty">No blueprints loaded.</div>}
              >
                <div class="bpchips">
                  <For each={blueprints()}>
                    {(bp) => {
                      const off = () => disabledSet().has(bp);
                      return (
                        <button
                          type="button"
                          class={off() ? "bpchip off" : "bpchip"}
                          aria-pressed={!off()}
                          data-testid={`global-bp-${bp}`}
                          onClick={() => toggleBlueprint(bp)}
                        >
                          <Icon name={off() ? "minus-circle" : "check-circle"} />
                          {bp}
                        </button>
                      );
                    }}
                  </For>
                </div>
              </Show>
            </div>
          </section>

          {/* ── per-blueprint span-metrics opt-in ────────────────────────── */}
          <section class="sec">
            <h2 class="sec-label">
              Span-metrics emission<span class="meta">{blueprints().length} blueprints</span>
            </h2>
            <div class="panel">
              <h3>Synthkit span-metrics opt-in</h3>
              <p class="gh">
                Opt each blueprint IN to emit synthkit's own backend spanmetrics + service-graph series
                (traces_spanmetrics_* / traces_service_graph_*). Default OFF — Grafana Cloud
                metrics-generator / beyla produce the same families from the trace stream; enable here
                only when those are absent.
              </p>
              <Show
                when={blueprints().length > 0}
                fallback={<div class="empty" data-testid="global-sm-empty">No blueprints loaded.</div>}
              >
                <div class="bpchips">
                  <For each={blueprints()}>
                    {(bp) => {
                      const on = () => spanMetricsSet().has(bp);
                      return (
                        <button
                          type="button"
                          class={on() ? "bpchip" : "bpchip off"}
                          aria-pressed={on()}
                          title={
                            on()
                              ? "Synthkit emitting span-metrics for " + bp
                              : "Deferring span-metrics to metrics-generator/beyla for " + bp
                          }
                          data-testid={`global-sm-${bp}`}
                          onClick={() => toggleSpanMetrics(bp)}
                        >
                          <Icon name={on() ? "check-circle" : "minus-circle"} />
                          {bp}
                        </button>
                      );
                    }}
                  </For>
                </div>
              </Show>
            </div>
          </section>

          <DemoSetup localSpanMetrics={spanMetricsSet().has("grot-matchdesk")} />

          {/* ── construct kinds enable/disable (global) ──────────────────── */}
          <section class="sec">
            <h2 class="sec-label">
              Construct kinds<span class="meta">{kinds().length} kinds</span>
            </h2>
            <div class="panel">
              <h3>Enabled construct kinds</h3>
              <p class="gh">
                Disable a construct kind to stop it emitting across EVERY blueprint. Per-instance toggles
                live under each blueprint.
              </p>
              <Show
                when={kinds().length > 0}
                fallback={<div class="empty" data-testid="global-kinds-empty">No construct kinds loaded.</div>}
              >
                <div class="bpchips">
                  <For each={kinds()}>
                    {(k) => {
                      const off = () => disabledKindSet().has(k);
                      return (
                        <button
                          type="button"
                          class={off() ? "bpchip off" : "bpchip"}
                          aria-pressed={!off()}
                          data-testid={`global-kind-${k}`}
                          onClick={() => toggleKind(k)}
                        >
                          <Icon name={off() ? "minus-circle" : "check-circle"} />
                          {k}
                        </button>
                      );
                    }}
                  </For>
                </div>
              </Show>
            </div>
          </section>

          {/* ── unscoped scalable targets (fallback bucket) ──────────────── */}
          <Show when={unscopedScalable().length > 0}>
            <section class="sec">
              <h2 class="sec-label">
                Scaling — unscoped<span class="meta">targets not matched to a blueprint by name</span>
              </h2>
              <div class="panel">
                <h3>Scalable targets</h3>
                <p class="gh">These scalable targets did not match any blueprint name prefix.</p>
                <For each={unscopedScalable()}>
                  {(t) => {
                    const sc = t.scalable!;
                    const cur = () => liveCount(t);
                    return (
                      <div class="scl" data-testid={`global-scale-${targetId(t)}`}>
                        <span class="nm">
                          <b>{t.name}</b>
                          <small>{sc.dimension} · def {sc.default} · {sc.min}–{sc.max}</small>
                        </span>
                        <input
                          class="vrange"
                          aria-label={`${t.name} ${sc.dimension}`}
                          type="range"
                          min={sc.min}
                          max={sc.max}
                          step="1"
                          value={cur()}
                          onChange={(e) => commitScaling(t, Number(e.currentTarget.value))}
                        />
                        <span class={cur() !== sc.default ? "ct chg" : "ct"}>{cur()}</span>
                      </div>
                    );
                  }}
                </For>
              </div>
            </section>
          </Show>
        </Show>
      </Show>
    </section>
  );
}

const VIEW_CSS = `
.pane-lead { font-size:13px; color:var(--dim); margin:0 0 20px; line-height:1.5; }

.g-loading { display:flex; align-items:center; gap:10px; color:var(--dim); font-size:13px;
  padding:18px; border:1px dashed var(--bd2); border-radius:12px; background:var(--panel2); }
.g-spinner { width:14px; height:14px; border-radius:50%; border:2px solid var(--bd2);
  border-top-color:var(--acc); animation:g-spin .7s linear infinite; flex:none; }
@keyframes g-spin { to { transform:rotate(360deg); } }

.g-fetch-err { font-size:13px; font-weight:600; color:var(--err);
  background:var(--crit); border:1px solid var(--critbd); border-radius:12px;
  padding:14px 18px; text-align:center; }

.sec { margin-bottom:26px; }
.sec-label { display:flex; align-items:baseline; gap:8px; font:700 11px system-ui; letter-spacing:.8px;
  text-transform:uppercase; color:var(--dim); margin:0 0 10px; }
.sec-label .meta { font-weight:500; text-transform:none; letter-spacing:0; font-size:11.5px; }

.panel { background:var(--panel2); border:1px solid var(--bd); border-radius:12px; padding:16px 18px; }
.panel h3 { font:700 14px system-ui; color:var(--tx); margin:0 0 6px; }
.panel .gh { font-size:12.5px; color:var(--dim); margin:0 0 14px; line-height:1.5; }

.empty { color:var(--dim); font-size:13px; padding:14px; text-align:center;
  border:1px dashed var(--bd2); border-radius:10px; background:var(--panel); }

.vrow { display:flex; flex-wrap:wrap; align-items:center; gap:14px; margin-bottom:14px; }
.vbig { font:800 22px system-ui; color:var(--acc); letter-spacing:-.5px; min-width:64px; }
.vrange { flex:1 1 120px; min-width:0; accent-color:var(--acc); cursor:pointer; }
.vnum { width:80px; font:13.5px var(--mono); padding:6px 9px; border:1px solid var(--bd-input);
  border-radius:8px; background:var(--panel); color:var(--tx); outline:none; }
.vnum:focus { border-color:var(--acc); }

.chips { display:flex; flex-wrap:wrap; gap:8px; }
.chip { font:600 12px system-ui; padding:5px 12px; border:1px solid var(--bd); border-radius:20px;
  background:var(--panel); color:var(--dim); cursor:pointer; transition:all .12s; }
.chip .icon { margin-inline-end:5px; }
.chip:hover { border-color:var(--acc); color:var(--tx); }
.chip.cur { border-color:var(--okbd); background:var(--okbg); color:var(--ok); }

.bulkbtns { display:flex; gap:8px; margin-bottom:14px; }
.bulkbtn { font:600 12px system-ui; padding:5px 12px; border:1px solid var(--bd); border-radius:8px;
  background:var(--panel); color:var(--tx); cursor:pointer; transition:all .12s; }
.bulkbtn:hover:not(:disabled) { border-color:var(--acc); }
.bulkbtn:disabled { opacity:.45; cursor:default; }

.bpchips { display:flex; flex-wrap:wrap; gap:8px; }
.bpchip { display:inline-flex; align-items:center; gap:7px; font:600 12.5px system-ui;
  padding:6px 12px; border:1px solid var(--okbd); border-radius:8px; background:var(--okbg);
  color:var(--ok); cursor:pointer; transition:all .12s; }
.bpchip:hover { filter:brightness(1.06); }
.bpchip.off { border-color:var(--bd); background:var(--panel); color:var(--dim); }

.scl { display:flex; flex-wrap:wrap; align-items:center; gap:14px; padding:8px 0; }
.scl:not(:last-child) { border-bottom:1px solid var(--bd2); }
.scl .nm { display:flex; flex-direction:column; min-width:min(180px,100%); max-width:100%; }
.scl .nm b { font:600 13px system-ui; color:var(--tx); }
.scl .nm small { font:11.5px var(--mono); color:var(--dim); }
.scl .ct { font:700 16px system-ui; color:var(--tx); min-width:36px; text-align:right; }
.scl .ct.chg { color:var(--acc); }
`;
