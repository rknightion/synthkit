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

// Snapshot fields double as error keys. Only blueprint admin paths need a prefix.
const CORE = ["state", "status"] as const;
const SHARED = ["inventory", "schema"] as const;
const STATIC = ["config", "diagnostics"] as const;
const ADMIN = ["pending", "staged", "sources"] as const;
const OPTIONAL = [...SHARED, ...STATIC, ...ADMIN, "health", "incidents"] as const;
type OptionalKey = typeof OPTIONAL[number];

function activeKeys(route: string): readonly OptionalKey[] {
  switch (route) {
    case "/": return ["inventory", "health"];
    case "/xray": return ["inventory"];
    case "/health": return ["health"];
    case "/global": return ["schema"];
    case "/incidents": return ["schema", "incidents"];
    case "/blueprints": return ADMIN;
    default: return isBlueprint(route) ? ["inventory", "schema", "health"] : [];
  }
}

const isBlueprint = (route: string) => /^\/bp\/[^/]+$/.test(route);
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
  let inFlight = 0;
  let sequence = 0;
  let earliestPublishable = 0;

  async function refresh(reason?: "navigation" | "mutation" | "timer") {
    if (reason === "timer" && inFlight) return;
    inFlight++;
    const read = ++sequence;
    if (reason === "navigation" || reason === "mutation") earliestPublishable = read;
    if (reason === "navigation") setRows([]);
    let list: unknown;
    try {
      list = await getJSON(AREA_PATH);
    } catch {
      // An absent or failing capability endpoint has no usable rows.
    } finally {
      inFlight--;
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
) {
  const interval = opts.intervalMs ?? 5000;
  const [snap, setSnap] = createStore<Snapshot>({ loading: true, errors: {} });
  const graph2otelAreas = createAreaResource();
  const lastPublished = new Map<string, number>();
  // Explicit reads can overlap. Keep counting until even the oldest one settles.
  const inFlight = new Map<string, number>();
  let route: string | undefined;
  let refreshSequence = 0;
  let latestCore = 0;
  let lastSettledCore = 0;
  let timer: ReturnType<typeof setInterval> | undefined;

  async function read(keys: Iterable<OptionalKey>, reason: "explicit" | "entry" | "timer") {
    const sequence = ++refreshSequence;
    const available = (key: string) => reason !== "timer" || !inFlight.get(key);
    const pair = CORE.filter(available);
    const fullCore = pair.length === CORE.length;
    if (fullCore) {
      latestCore = sequence;
      setSnap("refreshing", true);
    }

    async function readEndpoint(key: typeof CORE[number] | OptionalKey) {
      const path = ADMIN.some((name) => name === key) ? "blueprints/" + key : key;
      inFlight.set(key, (inFlight.get(key) ?? 0) + 1);
      let data: unknown;
      let error: string | undefined;
      try {
        data = await getJSON<unknown>(path);
      } catch (e) {
        error = e instanceof ApiError ? e.message : String(e);
      } finally {
        inFlight.set(key, inFlight.get(key)! - 1);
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
    const core = Promise.all(pair.map(readEndpoint)).then((results) => {
      if (!fullCore || sequence < lastSettledCore) return;
      lastSettledCore = sequence;
      batch(() => {
        if (results.every(Boolean)) setSnap("lastSuccessMs", Date.now());
        if (sequence === latestCore) setSnap("refreshing", false);
      });
    });
    const optional = [...new Set(keys)].filter(available).map(readEndpoint);
    let areas: Promise<void> | undefined;
    if (reason === "explicit") {
      areas = graph2otelAreas.refresh();
    } else if (isBlueprint(route ?? "")) {
      // Blueprint owns navigation after initial loading, including name changes.
      if (reason === "timer") areas = graph2otelAreas.refresh("timer");
      else if (snap.loading) areas = graph2otelAreas.refresh("navigation");
    }
    await Promise.all([core, areas, ...optional]);
    if (reason !== "timer") setSnap("loading", false);
  }

  function enter(path: string) {
    const boot = route === undefined;
    route = path.toLowerCase();
    const keys = activeKeys(route);
    return read(boot ? [...STATIC, ...SHARED, ...keys] : keys, "entry");
  }

  function refresh() {
    return read(OPTIONAL, "explicit");
  }

  function start() {
    stop();
    let nextShared = Date.now() + 30_000;
    timer = setInterval(() => {
      if (typeof document !== "undefined" && document.hidden) return;
      if (opts.shouldPause?.()) return;
      const keys = activeKeys(route ?? "");
      const now = Date.now();
      const sharedDue = now >= nextShared;
      if (sharedDue) nextShared = now + 30_000;
      void read(sharedDue ? [...keys, ...SHARED] : keys, "timer");
    }, interval);
  }

  function stop() {
    if (timer) clearInterval(timer);
    timer = undefined;
  }

  return { state: snap, graph2otelAreas, refresh, enter, start, stop };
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
