import { createStore, produce } from "solid-js/store";
import { batch, createContext, createSignal, useContext, type ParentComponent } from "solid-js";
import { getJSON, postJSON, ApiError } from "../api/client";
import type {
  State,
  StatusReport,
  InventoryReport,
  HealthReport,
  Diagnostic,
  Schema,
  ConfigView,
  IncidentInfo,
  PendingChanges,
  StagedBlueprint,
  SourceView,
  Graph2otelAreaStatus,
} from "../api/types";

// HealthReport is re-exported from api/types (fully typed when the Health view landed).
export type { HealthReport };

export interface Snapshot {
  state?: State;
  status?: StatusReport;
  inventory?: InventoryReport;
  health?: HealthReport;
  diagnostics?: Diagnostic[];
  schema?: Schema;
  config?: ConfigView;
  incidents?: IncidentInfo[];
  pending?: PendingChanges;
  staged?: StagedBlueprint[];
  sources?: SourceView[];
  loading: boolean;
  refreshing?: boolean;
  lastSuccessMs?: number;
  errors: Record<string, string>;
}

// Polled endpoints. `key` is the Snapshot field + errors-map key the views read; `path`
// is the /control/<path> URL fetched. They differ only for the multi-segment blueprint
// routes (e.g. key "pending" ← path "blueprints/pending"), which cannot be clean field
// names. Endpoints that 404 when unconfigured (incidents, blueprint admin) record into
// errors[key] and leave their field undefined — the per-endpoint catch handles this.
const CORE_ENDPOINTS = [
  { key: "state", path: "state" },
  { key: "status", path: "status" },
] as const;
const ENDPOINTS = [
  { key: "inventory", path: "inventory" },
  { key: "health", path: "health" },
  { key: "diagnostics", path: "diagnostics" },
  { key: "schema", path: "schema" },
  { key: "config", path: "config" },
  { key: "incidents", path: "incidents" },
  { key: "pending", path: "blueprints/pending" },
  { key: "staged", path: "blueprints/staged" },
  { key: "sources", path: "blueprints/sources" },
] as const;

const AREA_PATH = "graph2otel/areas";

function isAreaStatus(value: unknown): value is Graph2otelAreaStatus {
  if (!value || typeof value !== "object") return false;
  const row = value as Partial<Graph2otelAreaStatus>;
  return typeof row.blueprint === "string" && typeof row.area === "string" &&
    typeof row.requested_enabled === "boolean" && typeof row.effective_enabled === "boolean" &&
    typeof row.pending === "boolean" && (
      row.blocked_by === "" || row.blocked_by === "not_leader" || row.blocked_by === "blueprint_disabled" ||
      row.blocked_by === "kind_disabled" || row.blocked_by === "construct_disabled"
    );
}

function createAreaResource() {
  const [rows, setRows] = createSignal<Graph2otelAreaStatus[]>([]);
  const [locked, setLocked] = createSignal<ReadonlySet<string>>(new Set());
  const awaitingReadback = new Set<string>();
  const key = (row: Graph2otelAreaStatus) => JSON.stringify([row.blueprint, row.area]);
  const busy = (row: Graph2otelAreaStatus) => locked().has(key(row));
  let sequence = 0;
  let earliestPublishable = 0;

  async function refresh(reason?: "navigation" | "mutation") {
    const read = ++sequence;
    if (reason) earliestPublishable = read;
    if (reason === "navigation") setRows([]);
    let list: unknown;
    try {
      list = await getJSON(AREA_PATH);
    } catch {
      // An absent or failing capability endpoint has no usable rows.
    }
    if (read < earliestPublishable) return;
    earliestPublishable = read;
    batch(() => {
      setRows(Array.isArray(list) ? list.filter(isAreaStatus) : []);
      if (awaitingReadback.size) {
        const next = new Set(locked());
        for (const id of awaitingReadback) next.delete(id);
        awaitingReadback.clear();
        setLocked(next);
      }
    });
  }

  async function toggle(blueprint: string, area: string) {
    const row = rows().find((r) => r.blueprint === blueprint && r.area === area);
    if (!row || row.blocked_by === "not_leader" || busy(row)) return;
    const id = key(row);
    setLocked((ids) => new Set(ids).add(id));
    try {
      const status = await postJSON(AREA_PATH, { blueprint, area, enabled: !row.requested_enabled });
      if (!isAreaStatus(status) || key(status) !== id) throw new Error("Unexpected area response");
    } finally {
      // A POST reply can lag a GET that already saw the applied intent. Only GETs
      // publish rows. Fence older reads and keep this row locked until fresh readback,
      // even if the POST failed: a lost reply can mean that intent changed.
      awaitingReadback.add(id);
      void refresh("mutation");
    }
  }

  return { rows, busy, toggle, refresh };
}

export interface ControlStore {
  state: Snapshot;
  graph2otelAreas?: ReturnType<typeof createAreaResource>;
  refresh(): Promise<void>;
  start(): void;
  stop(): void;
}

export function createControlStore(
  opts: { intervalMs?: number; shouldPause?: () => boolean } = {},
): ControlStore {
  const interval = opts.intervalMs ?? 5000;
  const [snap, setSnap] = createStore<Snapshot>({ loading: true, errors: {} });
  const graph2otelAreas = createAreaResource();
  const lastPublished = new Map<string, number>();
  let refreshSequence = 0;
  let lastSettledCore = 0;
  let timer: ReturnType<typeof setInterval> | undefined;

  async function refresh() {
    const sequence = ++refreshSequence;
    setSnap("refreshing", true);

    async function readEndpoint({ key, path }: { key: string; path: string }) {
      let data: unknown;
      let error: string | undefined;
      try {
        data = await getJSON<unknown>(path);
      } catch (e) {
        error = e instanceof ApiError ? e.message : String(e);
      }
      // A pending read (or a result from another endpoint) must not starve this endpoint.
      const succeeded = error === undefined;
      if (sequence < (lastPublished.get(key) ?? 0)) return succeeded;
      lastPublished.set(key, sequence);
      setSnap(produce((s) => {
        if (error !== undefined) {
          s.errors[key] = error;
        } else {
          (s as unknown as Record<string, unknown>)[key] = data;
          delete s.errors[key];
        }
      }));
      return succeeded;
    }

    // Only this refresh's core reads determine its success. Optional reads can
    // settle independently, and an older core pair cannot overtake a newer one.
    const core = Promise.all(CORE_ENDPOINTS.map(readEndpoint)).then((results) => {
      if (sequence < lastSettledCore) return;
      lastSettledCore = sequence;
      batch(() => {
        if (results.every(Boolean)) setSnap("lastSuccessMs", Date.now());
        if (sequence === refreshSequence) setSnap("refreshing", false);
      });
    });
    await Promise.all([core, graph2otelAreas.refresh(), ...ENDPOINTS.map(readEndpoint)]);
    setSnap("loading", false);
  }

  function start() {
    stop();
    timer = setInterval(() => {
      if (typeof document !== "undefined" && document.hidden) return;
      if (opts.shouldPause?.()) return;
      void refresh();
    }, interval);
  }

  function stop() {
    if (timer) clearInterval(timer);
    timer = undefined;
  }

  return { state: snap, graph2otelAreas, refresh, start, stop };
}

const StoreCtx = createContext<ControlStore>();

export const StoreProvider: ParentComponent<{ store: ControlStore }> = (props) => (
  <StoreCtx.Provider value={props.store}>{props.children}</StoreCtx.Provider>
);

export function useStore(): ControlStore {
  const s = useContext(StoreCtx);
  if (!s) throw new Error("useStore outside StoreProvider");
  return s;
}
