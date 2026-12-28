import { createMemo, createSignal, For, Index, Show, type JSX } from "solid-js";
import { useStore } from "../store/store";
import { SortableHeader } from "../shell/SortableHeader";
import { createTableSort, type SortDir } from "../utils/tableSort";
import { apiURL } from "../api/client";
import type { ConfigField } from "../api/types";

// Ports internal/control/ui.html renderConfig: grouped redacted-config table with
// secret chip (● set / ○ not set), in-page filter, and sortable key/value columns.
// READ-ONLY — no mutations. States: loading → error → empty → data (grouped table).

type SortKey = "key" | "value";

function sortFields(fields: ConfigField[], key: SortKey, dir: SortDir): ConfigField[] {
  return [...fields].sort((a, b) => {
    const av = key === "key" ? a.key : (a.secret ? (a.configured ? "● set" : "○ not set") : a.value);
    const bv = key === "key" ? b.key : (b.secret ? (b.configured ? "● set" : "○ not set") : b.value);
    const cmp = av.localeCompare(bv);
    return dir === "asc" ? cmp : -cmp;
  });
}

function fieldMatchesFilter(f: ConfigField, q: string): boolean {
  if (!q) return true;
  const lq = q.toLowerCase();
  if (f.key.toLowerCase().includes(lq)) return true;
  if (!f.secret && f.value.toLowerCase().includes(lq)) return true;
  return false;
}

const destinations = [
  ["prometheus", "Prometheus", "metrics:write", "GC_PROM_RW"],
  ["loki", "Loki", "logs:write", "GC_LOKI"],
  ["otlp", "OTLP", "traces:write", "GC_OTLP_ENDPOINT"],
] as const;

function connectionHint(code: unknown, scope: string, endpoint: string): string {
  switch (code) {
    case "ready": return "Ready";
    case "http-401": return "Authentication failed. Check GC_TOKEN and the instance or stack ID.";
    case "http-403": return `Access denied. Check the ${scope} scope and stack access.`;
    case "endpoint-path": return `Check the push path in ${endpoint}.`;
    case "dns": return "Name lookup failed. Check the hostname and DNS resolver.";
    case "tls": return "TLS failed. Check the certificate and trust store.";
    case "timeout": return "Timed out. Check network latency and retry.";
    case "connection": return "Connection failed. Check outbound network access.";
    case "http-status": return "Request rejected. Check the service status and retry.";
    default: return "Unknown result. Retry the check.";
  }
}

function ConnectionCheck(): JSX.Element {
  const [busy, setBusy] = createSignal(false);
  const [message, setMessage] = createSignal("");
  const [rows, setRows] = createSignal<string[]>([]);

  async function check() {
    if (busy()) return;
    setBusy(true);
    setRows([]);
    setMessage("Checking connections…");
    try {
      const response = await fetch(apiURL("preflight"), { method: "POST", credentials: "same-origin" });
      if (response.status === 401) {
        setMessage("Set CONTROL_TOKEN and sign in as control to test connections.");
      } else if (response.status === 409) {
        setMessage("A check is already running. Try again shortly.");
      } else if (!response.ok) {
        setMessage("Check unavailable. Verify control access and retry on the active server.");
      } else {
        const result = await response.json();
        if (result.code === "not-configured") {
          setMessage("Destinations not configured. Check the mandatory URLs, IDs and GC_TOKEN, then restart.");
        } else {
          setMessage("");
          setRows(destinations.map(([key, name, scope, endpoint]) =>
            `${name} — ${connectionHint(result[key], scope, endpoint)}`));
        }
      }
    } catch {
      setMessage("Could not complete the check. Check the control connection and retry.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div class="cfg-check">
      <button type="button" disabled={busy()} onClick={check} aria-describedby="cfg-check-detail">
        Test connections
      </button>
      <span id="cfg-check-detail">Contacts Prometheus, Loki and OTLP even in dry run.</span>
      <div role="status" aria-atomic="true">
        {message()}
        <Show when={rows().length}>
          <ul><For each={rows()}>{(row) => <li>{row}</li>}</For></ul>
        </Show>
      </div>
    </div>
  );
}

export function Config(): JSX.Element {
  const store = useStore();
  const s = () => store.state;

  const [filter, setFilter] = createSignal("");
  const { sortKey, sortDir, toggleSort, columnSort } = createTableSort<SortKey>("key");

  // Visible groups with their fields filtered + sorted. Groups with zero visible fields
  // are preserved but show an "(no matching fields)" row so the heading stays discoverable.
  const visibleGroups = createMemo(() => {
    const cfg = s().config;
    if (!cfg) return [];
    const q = filter().trim();
    return (cfg.groups ?? []).map((g) => ({
      title: g.title,
      fields: sortFields(
        (g.fields ?? []).filter((f) => fieldMatchesFilter(f, q)),
        sortKey(),
        sortDir(),
      ),
    }));
  });

  return (
    <section>
      <style>{VIEW_CSS}</style>
      <div class="pane-head">
        <h1>Config</h1>
        <span class="sub">redacted runtime configuration</span>
      </div>
      <p class="pane-lead">
        All resolved configuration values. Secret fields show set/unset status only — values are
        never transmitted.
      </p>

      <div role="alert" aria-atomic="true">
        <Show when={!s().loading && s().errors["config"]}>
          {(message) => (
            <div class="cfg-fetch-err" data-testid="config-error">
              Failed to load config: {message()}
            </div>
          )}
        </Show>
      </div>
      <Show
        when={!s().loading}
        fallback={
          <div class="cfg-loading" data-testid="config-loading" role="status">
            <span class="cfg-spinner" />
            Loading config…
          </div>
        }
      >
        <Show when={!s().errors["config"]}>
          <Show
            when={s().config}
            fallback={
              <div class="empty" data-testid="config-empty">
                Config not available.
              </div>
            }
          >
            <ConnectionCheck />
            {/* filter bar */}
            <div class="cfg-filterbar">
              <input
                class="cfg-filter"
                type="text"
                aria-label="Filter config by key or value"
                placeholder="Filter by key or value…"
                value={filter()}
                onInput={(e) => setFilter(e.currentTarget.value)}
                data-testid="config-filter"
              />
              <Show when={filter()}>
                <button type="button" class="cfg-filter-clear" aria-label="Clear filter" onClick={() => setFilter("")}>
                  <span aria-hidden="true">✕</span>
                </button>
              </Show>
            </div>

            {/* Keep table headers mounted when sorting replaces the group's rows. */}
            <Index each={visibleGroups()}>
              {(group) => (
                <section class="sec">
                  <div class="sec-label">
                    {group().title}
                    <span class="meta">{group().fields.length} fields</span>
                  </div>
                  <div class="panel">
                    <Show
                      when={group().fields.length > 0}
                      fallback={
                        <div class="cfg-no-match">
                          {filter() ? "No matching fields." : "(no fields)"}
                        </div>
                      }
                    >
                      <table class="cfgtable">
                        <thead>
                          <tr>
                            <SortableHeader class="cfg-th" direction={columnSort("key")} onSort={() => toggleSort("key")}>
                              key
                            </SortableHeader>
                            <SortableHeader class="cfg-th" direction={columnSort("value")} onSort={() => toggleSort("value")}>
                              value
                            </SortableHeader>
                          </tr>
                        </thead>
                        <tbody>
                          <For each={group().fields}>
                            {(f) => (
                              <tr class="cfg-row" data-testid={`cfg-row-${f.key}`}>
                                <td class="cfg-key">{f.key}</td>
                                <td class="cfg-val">
                                  <Show
                                    when={f.secret}
                                    fallback={
                                      <Show
                                        when={f.value}
                                        fallback={<span class="empty-val">—</span>}
                                      >
                                        {f.value}
                                      </Show>
                                    }
                                  >
                                    <span
                                      class={`secret-chip ${f.configured ? "set" : "unset"}`}
                                      data-testid={`secret-chip-${f.key}`}
                                    >
                                      {f.configured ? "● set" : "○ not set"}
                                    </span>
                                  </Show>
                                </td>
                              </tr>
                            )}
                          </For>
                        </tbody>
                      </table>
                    </Show>
                  </div>
                </section>
              )}
            </Index>
          </Show>
        </Show>
      </Show>
    </section>
  );
}

const VIEW_CSS = `
.pane-lead { font-size:13px; color:var(--dim); margin:0 0 20px; line-height:1.5; }

.cfg-loading { display:flex; align-items:center; gap:10px; color:var(--dim); font-size:13px;
  padding:18px; border:1px dashed var(--bd2); border-radius:12px; background:var(--panel2); }
.cfg-spinner { width:14px; height:14px; border-radius:50%; border:2px solid var(--bd2);
  border-top-color:var(--acc); animation:cfg-spin .7s linear infinite; flex:none; }
@keyframes cfg-spin { to { transform:rotate(360deg); } }

.cfg-fetch-err { font-size:13px; font-weight:600; color:var(--err);
  background:var(--crit); border:1px solid var(--critbd); border-radius:12px;
  padding:14px 18px; text-align:center; }

.cfg-check { margin-bottom:18px; color:var(--tx); line-height:1.6; }
.cfg-check button { background:var(--panel2); color:var(--tx); border:1px solid var(--bd-input);
  font-weight:600; padding:6px 12px; margin:0 12px 6px 0; }
.cfg-check button:hover:not(:disabled) { background:var(--hover); }
.cfg-check span, .cfg-check button:disabled { color:var(--dim); }

.cfg-filterbar { display:flex; align-items:center; gap:6px; margin-bottom:18px; }
.cfg-filter { flex:1; font:13.5px var(--mono); padding:7px 10px;
  border:1px solid var(--bd-input); border-radius:8px;
  background:var(--panel2); color:var(--tx); outline:none;
  transition:border-color .12s; }
.cfg-filter:focus { border-color:var(--acc); }
.cfg-filter-clear { border:none; background:none; color:var(--dim); cursor:pointer;
  font-size:13px; padding:4px 6px; border-radius:6px; transition:color .12s; }
.cfg-filter-clear:hover { color:var(--tx); }

.sec { margin-bottom:26px; }
.sec-label { display:flex; align-items:baseline; gap:8px; font:700 11px system-ui; letter-spacing:.8px;
  text-transform:uppercase; color:var(--dim); margin:0 0 10px; }
.sec-label .meta { font-weight:500; text-transform:none; letter-spacing:0; font-size:11.5px; }

.panel { background:var(--panel2); border:1px solid var(--bd); border-radius:10px; overflow:hidden; }

.empty { color:var(--dim); font-size:13px; padding:18px; text-align:center;
  border:1px dashed var(--bd2); border-radius:12px; background:var(--panel2); }
.cfg-no-match { color:var(--dim); font-size:13px; padding:14px 16px; }

.cfgtable { width:100%; border-collapse:collapse; font-size:13px; }
.cfg-th { text-align:left; font:600 11px system-ui; letter-spacing:.5px; text-transform:uppercase;
  color:var(--dim); padding:8px 14px; background:var(--panel2);
  border-bottom:1px solid var(--bd); user-select:none; }
.cfg-row:not(:last-child) td { border-bottom:1px solid var(--bd2); }
.cfg-row:hover td { background:var(--hover); }
.cfg-key { font:13px var(--mono); color:var(--tx); padding:9px 14px; font-weight:600;
  white-space:nowrap; vertical-align:middle; }
.cfg-val { font:13px var(--mono); color:var(--dim); padding:9px 14px; word-break:break-all;
  vertical-align:middle; }

.empty-val { color:var(--dim); font-style:italic; }
.secret-chip { display:inline-flex; align-items:center; gap:4px; font:600 11.5px system-ui;
  padding:3px 8px; border-radius:20px; letter-spacing:.02em; }
.secret-chip.set   { background:var(--okbg); color:var(--ok); border:1px solid var(--okbd); }
.secret-chip.unset { background:var(--panel2); color:var(--dim); border:1px solid var(--bd); }
`;
