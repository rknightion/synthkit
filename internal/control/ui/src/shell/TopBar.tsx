/* SPDX-License-Identifier: Apache-2.0 */
import { Show, createEffect, createSignal, onCleanup, onMount, type JSX } from "solid-js";
import { useLocation } from "@solidjs/router";
import { postJSON, ApiError } from "../api/client";
import { useStore } from "../store/store";
import type { State } from "../api/types";
import { ConfirmButton } from "./ConfirmDialog";
import { Icon } from "./Icon";
import { ThemeToggle } from "./ThemeToggle";
import { managedReason } from "../utils/managedFeatures";

function activeFaultCount(state: State | undefined): number {
  return (state?.active_scenarios?.length ?? 0) +
    Object.values(state?.failures ?? {}).filter((f) => f?.enabled).length;
}

function deviationCount(state: State | undefined): number {
  if (!state) return 0;
  return activeFaultCount(state) + Object.keys(state.scaling ?? {}).length +
    (state.disabled_blueprints?.length ?? 0) + (state.disabled_kinds?.length ?? 0) +
    (state.disabled_constructs?.length ?? 0) + (state.span_metrics_blueprints?.length ?? 0) +
    (state.volume_multiplier !== 1 ? 1 : 0);
}

function routeTitle(path: string): string {
  const blueprint = /^\/bp\/([^/]+)$/.exec(path)?.[1];
  if (blueprint) {
    try { return decodeURIComponent(blueprint); } catch { return blueprint; }
  }
  return ({ "/": "Overview", "/config": "Config", "/health": "Health", "/xray": "X-ray", "/global": "Global controls", "/incidents": "Incidents", "/schema": "Blueprint schema", "/blueprints": "Custom blueprints" } as Record<string, string>)[path] ?? "Page not found";
}

export function TopBar(props: { base?: string }): JSX.Element {
  const store = useStore();
  const location = useLocation();
  const [resetErr, setResetErr] = createSignal<string>();
  const [haltErr, setHaltErr] = createSignal<string>();
  const [halting, setHalting] = createSignal(false);
  const [now, setNow] = createSignal(Date.now());
  onMount(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    onCleanup(() => clearInterval(timer));
  });
  const pollLabel = () => {
    const { errors, refreshing, lastSuccessMs } = store.state;
    if (errors.state !== undefined || errors.status !== undefined) return "Poll failed";
    if (refreshing) return "Refreshing";
    if (lastSuccessMs === undefined) return "Not yet polled";
    const seconds = Math.floor((now() - lastSuccessMs) / 1000);
    if (seconds < 1) return "Polled now";
    if (seconds < 60) return `Polled ${seconds}s ago`;
    return `Polled ${Math.floor(seconds / 60)}m ago`;
  };
  const pagePath = () => location.pathname.slice(props.base?.length ?? 0) || "/";
  const title = () => routeTitle(pagePath().replace(/\/+$/, "") || "/");
  createEffect(() => { document.title = `${title()} · synthkit`; });
  const resetMsg = () => {
    const count = deviationCount(store.state.state);
    return count ? `Reset ALL ${count} active deviation${count === 1 ? "" : "s"} back to defaults?` : "Everything is already at defaults. Reset anyway?";
  };
  const reset = () => void postJSON("reset", null).then(() => store.refresh()).catch((e: unknown) => setResetErr(e instanceof ApiError ? e.message : String(e)));
  const faultCount = () => activeFaultCount(store.state.state);
  const halt = async () => {
    setHaltErr(undefined);
    setHalting(true);
    try {
      await postJSON("faults/halt", null);
      void store.refresh();
    } catch (e) {
      setHaltErr(e instanceof ApiError ? e.message : String(e));
    } finally {
      setHalting(false);
    }
  };
  return <header class="topbar">
    <span class="crumb">control / {pagePath() === "/" ? "overview" : pagePath().slice(1)}</span>
    <div class={`topbar-title${pagePath().startsWith("/bp/") ? " mono" : ""}`}>{title()}</div>
    <div class="top-actions">
      <span class="polled">{pollLabel()}</span>
      <button class="icon-btn" type="button" aria-label="Refresh control state" onClick={() => void store.refresh()}><Icon name="arrows-clockwise" /></button>
      <ThemeToggle />
      <Show when={faultCount() > 0}>
        <ConfirmButton
          disabled={halting()}
          class="destructive"
          label={halting() ? "Halting faults…" : "Halt faults"}
          confirmLabel="Halt faults"
          message={`Halt ${faultCount()} live fault${faultCount() === 1 ? "" : "s"}?`}
          onConfirm={halt}
        />
      </Show>
      <ConfirmButton disabled={!!managedReason("reset")} class="destructive" testid="rail-reset" label="Reset all" confirmLabel="Reset all" message={resetMsg()} onConfirm={reset} />
      <button class="primary-action" type="button" onClick={() => window.dispatchEvent(new Event("synthkit:open-search"))}><Icon name="magnifying-glass" /> Search</button>
    </div>
    {managedReason("reset") && <span role="note">{managedReason("reset")}</span>}
    {resetErr() && <span class="topbar-error" data-testid="rail-reset-err" role="alert">Reset failed: {resetErr()}</span>}
    {haltErr() && <span class="topbar-error" role="alert">Halt request failed: {haltErr()}</span>}
  </header>;
}
