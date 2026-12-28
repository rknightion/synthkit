import { test, expect, vi, beforeEach, afterEach } from "vitest";
import { render, fireEvent, waitFor } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, createMemoryHistory } from "@solidjs/router";
import { Blueprint } from "./Blueprint";
import { createControlStore, StoreProvider, type ControlStore, type Snapshot } from "../store/store";
import type { Schema, State, TargetInfo } from "../api/types";

beforeEach(() => { vi.restoreAllMocks(); });
afterEach(() => { vi.unstubAllGlobals(); });

// A fully-defaulted control State (matches control.DefaultState()): all slices/maps
// non-nil, VolumeMultiplier 1.0. Tests override only the fields they exercise.
function defaultState(over: Partial<State> = {}): State {
  return {
    volume_multiplier: 1,
    disabled_blueprints: [],
    failures: {},
    active_scenarios: [],
    scaling: {},
    disabled_constructs: [],
    disabled_kinds: [],
    span_metrics_blueprints: [],
    runtime_incidents: [],
    blueprint_sources: [],
    ...over,
  };
}

// A minimal rich operator schema. Tests override the slices they exercise.
function schema(over: Partial<Schema> = {}): Schema {
  return {
    volume_multiplier: { key: "volume_multiplier", type: "float", help: "Master load multiplier.", default: 1, min: 0, max: 10 },
    blueprints: [],
    modes: [],
    targets: [],
    scenarios: [],
    constructs: [],
    kinds: [],
    ...over,
  };
}

function scalable(over: Partial<TargetInfo["scalable"] & object> = {}): TargetInfo["scalable"] {
  return { dimension: "replicas", min: 1, max: 20, default: 3, current: 3, ...over };
}

// fakeStore stands in for the live polling store: a static Snapshot, inert lifecycle.
// refresh() is a spy so tests can assert the mutation→refresh handshake.
function fakeStore(state: Partial<Snapshot>): ControlStore {
  return {
    state: { loading: false, errors: {}, ...state } as Snapshot,
    refresh: vi.fn(async () => {}),
    start: () => {},
    stop: () => {},
  };
}

// Blueprint reads its name from the /bp/:name route param → needs a router seeded at the
// blueprint path. createMemoryHistory() always starts at "/", so we set the initial entry.
function renderBlueprint(store: ControlStore, name: string, history = createMemoryHistory()) {
  history.set({ value: `/bp/${encodeURIComponent(name)}` });
  return render(() => (
    <StoreProvider store={store}>
      <MemoryRouter history={history}>
        <Route path="/bp/:name" component={Blueprint} />
      </MemoryRouter>
    </StoreProvider>
  ));
}

// Mock fetch (postJSON uses it) returning the new State so .then(refresh) fires.
function stubFetchOK() {
  const fn = vi.fn(
    async (_input: RequestInfo | URL, _init?: RequestInit) =>
      new Response(JSON.stringify({}), { status: 200 }),
  );
  vi.stubGlobal("fetch", fn);
  return {
    fn,
    bodyFor(path: string): unknown {
      const call = fn.mock.calls.find((c) => c[0] === `/control/${path}`);
      if (!call) return undefined;
      return JSON.parse(call[1]!.body as string);
    },
    pathCalled(path: string): boolean {
      return fn.mock.calls.some((c) => c[0] === `/control/${path}`);
    },
  };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

const areaPath = "/mounted/control/graph2otel/areas";
const enabledArea = {
  blueprint: "examples/alpha", area: "entra-signin", requested_enabled: true,
  effective_enabled: true, pending: false, blocked_by: "",
};
const json = (value: unknown, status = 200) => Response.json(value, { status });

function stubAreaFetch(read: () => Response | Promise<Response>, write: () => Response | Promise<Response>) {
  const prefix = document.createElement("meta");
  prefix.name = "control-api-prefix";
  prefix.content = "/mounted/control/";
  document.head.append(prefix);
  const fetchStub = vi.fn(async (url: string, init?: RequestInit) => {
    switch (url) {
      case areaPath: return init?.method === "POST" ? write() : read();
      case "/mounted/control/state": return json(defaultState());
      case "/mounted/control/schema": return json(schema({ blueprints: [enabledArea.blueprint, "examples/bravo"] }));
      default: return json({});
    }
  });
  vi.stubGlobal("fetch", fetchStub);
  return {
    prefix,
    fetchStub,
    writes: () => fetchStub.mock.calls.filter(([, init]) => init?.method === "POST"),
  };
}

test.each([
  { area: "entra-signin", label: "Entra sign-ins", aliases: ["toString"] },
  { area: "teams-calls-voice", label: "Teams calls and voice",
    aliases: ["teams-calls", "teams-call-metrics", "teams-pstn", "teams-voiceapps",
      "teams-network", "m365-health", "selfobs"] },
])("$label switch posts exact requested intent and ignores a delayed pre-write poll", async ({ area, label, aliases }) => {
  const selected = { ...enabledArea, area };
  const sibling = { ...enabledArea, area: "teams-phone" };
  const unsupported = [sibling, ...aliases.map((alias) => ({ ...selected, area: alias })),
    { ...selected, blueprint: "examples/bravo" },
    { ...selected, area: "exchange-config", blueprint: "examples/bravo" }];
  const pending = { ...selected, requested_enabled: false, pending: true };
  const resuming = { ...selected, effective_enabled: false, pending: true };
  const stale = Promise.withResolvers<Response>();
  const pause = Promise.withResolvers<Response>();
  const readback = Promise.withResolvers<Response>();
  const readbackStarted = Promise.withResolvers<void>();
  let nextRead: () => Response | Promise<Response> = () => json(unsupported);
  let nextWrite: () => Response | Promise<Response> = () => pause.promise;
  const { prefix, fetchStub, writes } = stubAreaFetch(() => nextRead(), () => nextWrite());
  try {
    const store = createControlStore();
    const { getByRole, queryAllByRole } = renderBlueprint(store, selected.blueprint);
    await store.refresh();
    const control = () => getByRole("switch", { name: label });
    const phone = () => getByRole("switch", { name: "Teams phone" });
    expect(fetchStub).toHaveBeenCalledWith(areaPath, { credentials: "same-origin" });
    expect(queryAllByRole("switch")).toEqual([phone()]);
    expect(writes()).toEqual([]);

    nextRead = () => json([selected, ...unsupported]);
    await store.refresh();
    expect(queryAllByRole("switch")).toEqual([control(), phone()]);
    expect(control()).toHaveAttribute("aria-checked", "true");
    expect(writes()).toEqual([]);

    nextRead = () => stale.promise;
    const oldPoll = store.refresh();
    fireEvent.click(control());
    expect(control()).toBeDisabled();
    expect(phone()).toBeEnabled();
    expect(control()).toHaveAttribute("aria-checked", "true");
    fireEvent.click(control());
    expect(writes()).toEqual([[areaPath, {
      method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ blueprint: selected.blueprint, area, enabled: false }),
    }]]);

    nextRead = () => {
      readbackStarted.resolve();
      return readback.promise;
    };
    pause.resolve(json(pending));
    await readbackStarted.promise;
    expect(control()).toHaveAccessibleDescription(/Requested: on.*Checking request/);
    // This older poll cannot publish a different effective state or unlock the row.
    stale.resolve(json([{ ...selected, effective_enabled: false, blocked_by: "blueprint_disabled" }, sibling]));
    await oldPoll;
    expect(control()).toHaveAttribute("aria-checked", "true");
    expect(control()).toHaveAccessibleDescription(/Requested: on.*Checking request/);
    expect(control()).toBeDisabled();
    expect(phone()).toHaveAttribute("aria-checked", "true");

    // The next press reverses requested off, even though effective was still on.
    readback.resolve(json([pending, sibling]));
    await waitFor(() => expect(control()).toBeEnabled());
    expect(control()).toHaveAccessibleDescription(/Requested: off.*Pending/);
    expect(control()).toHaveAttribute("aria-checked", "true");
    nextWrite = () => json(resuming);
    nextRead = () => json([resuming, sibling]);
    fireEvent.click(control());
    expect(JSON.parse(String(writes()[1]?.[1]?.body))).toEqual({
      blueprint: selected.blueprint, area, enabled: true,
    });
    await waitFor(() => expect(control()).toHaveAttribute("aria-checked", "false"));
    nextRead = () => json([selected, sibling]);
    await store.refresh();
    expect(control()).toHaveAttribute("aria-checked", "true");
    expect(control()).not.toHaveAccessibleDescription(/Pending/);

    nextRead = () => json([{ ...selected, effective_enabled: false, blocked_by: "not_leader" }, sibling]);
    await store.refresh();
    expect(control()).toBeDisabled();
    expect(control()).toHaveAccessibleDescription(/Effective: off.*Requested: on.*Standby/);
    fireEvent.click(control());
    expect(writes()).toHaveLength(2);

    // A rejected capability response cannot announce a switch, even with a valid-looking body.
    nextRead = () => json([selected, sibling], 401);
    await store.refresh();
    expect(queryAllByRole("switch")).toEqual([]);
    expect(writes()).toHaveLength(2);
  } finally {
    prefix.remove();
  }
});

test("area switch keeps a newer effective-off read when the POST reply is delayed", async () => {
  const pending = { ...enabledArea, requested_enabled: false, pending: true };
  const off = { ...pending, effective_enabled: false, pending: false };
  const pause = Promise.withResolvers<Response>();
  const appliedPoll = Promise.withResolvers<Response>();
  const readback = Promise.withResolvers<Response>();
  const readbackStarted = Promise.withResolvers<void>();
  let nextRead: () => Response | Promise<Response> = () => json([enabledArea]);
  const { prefix } = stubAreaFetch(() => nextRead(), () => pause.promise);
  try {
    const store = createControlStore();
    const { getByRole } = renderBlueprint(store, enabledArea.blueprint);
    await store.refresh();
    const signin = () => getByRole("switch", { name: "Entra sign-ins" });
    expect(signin()).toHaveAttribute("aria-checked", "true");
    fireEvent.click(signin());

    nextRead = () => appliedPoll.promise;
    const poll = store.refresh();
    appliedPoll.resolve(json([off]));
    await poll;
    expect(signin()).toHaveAttribute("aria-checked", "false");
    expect(signin()).toBeDisabled();

    nextRead = () => {
      readbackStarted.resolve();
      return readback.promise;
    };
    pause.resolve(json(pending));
    await readbackStarted.promise;
    expect(signin()).toHaveAttribute("aria-checked", "false");
    expect(signin()).not.toHaveAccessibleDescription(/Pending/);
    expect(signin()).toBeDisabled();

    readback.resolve(json([off]));
    await waitFor(() => expect(signin()).toBeEnabled());
    expect(signin()).toHaveAttribute("aria-checked", "false");
    expect(signin()).toHaveAccessibleDescription(/Effective: off.*Requested: off/);
  } finally {
    prefix.remove();
  }
});

test("area switch distinguishes parent pause, standby and failed requests", async () => {
  const parent = { ...enabledArea, effective_enabled: false, blocked_by: "blueprint_disabled" };
  const standby = { ...parent, blocked_by: "not_leader" };
  let nextRead = () => json([parent]);
  const denied = Promise.withResolvers<Response>();
  const { prefix, writes } = stubAreaFetch(() => nextRead(), () => denied.promise);
  try {
    const store = createControlStore();
    const { getByRole, queryAllByRole } = renderBlueprint(store, enabledArea.blueprint);
    await store.refresh();
    const signin = () => getByRole("switch", { name: "Entra sign-ins" });
    expect(signin()).toHaveAccessibleDescription(/Effective: off.*Requested: on.*blueprint disabled/i);
    expect(signin()).toBeEnabled();

    fireEvent.click(signin());
    expect(JSON.parse(String(writes()[0]?.[1]?.body))).toEqual({
      blueprint: enabledArea.blueprint, area: "entra-signin", enabled: false,
    });
    nextRead = () => json([standby]);
    denied.resolve(json({ error: "not_leader" }, 503));
    await waitFor(() => expect(getByRole("alert")).toHaveTextContent(/not_leader.*Check the current requested state/));
    await waitFor(() => expect(signin()).toHaveAccessibleDescription(/Requested: on.*standby.*read-only/i));
    expect(signin()).toHaveAttribute("aria-checked", "false");
    expect(signin()).toBeDisabled();
    fireEvent.click(signin());
    expect(writes()).toHaveLength(1);
    await userEvent.click(getByRole("button", { name: "Dismiss" }));

    nextRead = () => json({}, 404);
    await store.refresh();
    expect(queryAllByRole("switch")).toEqual([]);
    expect(getByRole("button", { name: "Enabled" })).toBeInTheDocument();
    expect(writes()).toHaveLength(1);
    nextRead = () => json([parent]);
    await store.refresh();
    expect(signin()).toBeEnabled();
  } finally {
    prefix.remove();
  }
});

test("area switches wait for fresh capabilities when navigating to another blueprint", async () => {
  const bravo = { ...enabledArea, blueprint: "examples/bravo", area: "m365-teams" };
  const navigation = Promise.withResolvers<Response>();
  let nextRead: () => Response | Promise<Response> = () => json([enabledArea, bravo]);
  const { prefix, writes } = stubAreaFetch(() => nextRead(), () => json({}));
  try {
    const store = createControlStore();
    const history = createMemoryHistory();
    const { getByRole, queryAllByRole } = renderBlueprint(store, enabledArea.blueprint, history);
    await store.refresh();
    expect(getByRole("switch", { name: "Entra sign-ins" })).toBeEnabled();

    nextRead = () => navigation.promise;
    history.set({ value: `/bp/${encodeURIComponent(bravo.blueprint)}` });
    await waitFor(() => expect(getByRole("heading", { name: bravo.blueprint })).toBeInTheDocument());
    expect(queryAllByRole("switch")).toEqual([]);
    // The new visibility follows the replacement list, not the previous capability cache.
    navigation.resolve(json([{ ...bravo, area: "exchange-config" }]));
    await waitFor(() => expect(getByRole("switch", { name: "Exchange configuration" })).toBeEnabled());
    expect(queryAllByRole("switch")).toHaveLength(1);
    expect(writes()).toEqual([]);
  } finally {
    prefix.remove();
  }
});

// ── data: renders the named blueprint's summary ──────────────────────────────
test("renders the named blueprint's inventory + health summary", () => {
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    inventory: {
      blueprints: [
        { blueprint: "alpha", distinct_series: 1234, metric_names: 42, label_keys: 9, constructs: [{ kind: "ec2", name: "web" }, { kind: "rds", name: "db" }] },
        { blueprint: "bravo", distinct_series: 56, metric_names: 7, label_keys: 3, constructs: [] },
      ],
      totals: { distinct_series: 1290, constructs: 2, blueprints: 2 },
    },
    health: {
      constructs: [],
      blueprints: [{ blueprint: "alpha", cycles: 88, dropped_ticks: 0, last_cycle_ms: 12.3, cycle_spark: [] }],
      process: { goroutines: 0, heap_bytes: 0, gc_count: 0 },
    },
    schema: schema({ blueprints: ["alpha", "bravo"] }),
  });
  const { getByText, getByTestId } = renderBlueprint(store, "alpha");
  // header shows the blueprint name and the summary panel renders.
  expect(getByText("alpha")).toBeInTheDocument();
  const sum = getByTestId("bp-summary");
  expect(sum.textContent).toContain("series");
  expect(sum.textContent).toContain("cycles");
});

// ── unknown blueprint: distinct "not found" node ─────────────────────────────
test("renders a distinct 'unknown blueprint' node when the name isn't loaded", () => {
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    inventory: { blueprints: [{ blueprint: "alpha", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] }], totals: { distinct_series: 1, constructs: 0, blueprints: 1 } },
    schema: schema({ blueprints: ["alpha"] }),
  });
  const { getByTestId, queryByTestId } = renderBlueprint(store, "ghost");
  expect(getByTestId("bp-unknown")).toBeInTheDocument();
  expect(queryByTestId("bp-summary")).not.toBeInTheDocument();
});

// ── loading state ────────────────────────────────────────────────────────────
test("shows a loading state distinct from data", () => {
  const { getByTestId, queryByTestId } = renderBlueprint(fakeStore({ loading: true }), "alpha");
  expect(getByTestId("bp-loading")).toBeInTheDocument();
  expect(queryByTestId("bp-error")).not.toBeInTheDocument();
});

// ── error state ──────────────────────────────────────────────────────────────
test("shows a distinct error state when the state GET fails", () => {
  const store = fakeStore({ loading: false, errors: { state: "boom" } });
  const { getByTestId } = renderBlueprint(store, "alpha");
  const err = getByTestId("bp-error");
  expect(err).toBeInTheDocument();
  expect(err.textContent).toContain("boom");
});

// ── scaling: posts {bp/target: clamped count} to scaling ─────────────────────
test("a scaling change posts {blueprint/target: clamped count} to scaling", async () => {
  const f = stubFetchOK();
  const tgt: TargetInfo = { blueprint: "alpha", name: "web", axis: "scale", scalable: scalable({ min: 1, max: 8, default: 3, current: 3 }) };
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    inventory: { blueprints: [{ blueprint: "alpha", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] }], totals: { distinct_series: 1, constructs: 0, blueprints: 1 } },
    schema: schema({ blueprints: ["alpha"], targets: [tgt] }),
  });
  const { getByTestId } = renderBlueprint(store, "alpha");
  const row = getByTestId("bp-scale-alpha/web");
  const range = row.querySelector("input[type=range]") as HTMLInputElement;
  expect(range).toHaveAccessibleName(/web/);
  // above max → clamp to 8; key is the qualified blueprint/name id.
  fireEvent.change(range, { target: { value: "50" } });
  await flush();
  expect(f.bodyFor("scaling")).toEqual({ "alpha/web": 8 });
  expect(store.refresh).toHaveBeenCalled();
});

// ── construct toggle: posts updated disabled_constructs ──────────────────────
test("console contrast: a construct toggle exposes state and posts the updated disabled_constructs", async () => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState({ disabled_constructs: ["alpha/rds:db"] }),
    inventory: { blueprints: [{ blueprint: "alpha", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] }], totals: { distinct_series: 1, constructs: 0, blueprints: 1 } },
    schema: schema({
      blueprints: ["alpha"],
      constructs: [
        { blueprint: "alpha", kind: "ec2", name: "web", enabled: true },
        { blueprint: "alpha", kind: "rds", name: "db", enabled: false },
      ],
    }),
  });
  const { getByTestId } = renderBlueprint(store, "alpha");
  expect(getByTestId("bp-construct-alpha/ec2:web")).toHaveAttribute("aria-pressed", "true");
  expect(getByTestId("bp-construct-alpha/rds:db")).toHaveAttribute("aria-pressed", "false");
  // ec2:web currently enabled → toggling disables it; rds:db already disabled stays.
  await userEvent.click(getByTestId("bp-construct-alpha/ec2:web"));
  await flush();
  const body = f.bodyFor("constructs") as { disabled_constructs: string[] };
  expect(new Set(body.disabled_constructs)).toEqual(new Set(["alpha/rds:db", "alpha/ec2:web"]));
});

// ── blueprint enable/disable toggle posts an item mutation ───────────────────
test("disabling this blueprint via ConfirmButton posts one blueprint mutation", async () => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    inventory: { blueprints: [{ blueprint: "alpha", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] }], totals: { distinct_series: 1, constructs: 0, blueprints: 1 } },
    schema: schema({ blueprints: ["alpha", "bravo"] }),
  });
  const { getByText } = renderBlueprint(store, "alpha");
  await userEvent.click(getByText("Enabled"));   // ConfirmButton label → opens confirm
  await userEvent.click(getByText("Disable"));   // confirm label
  await flush();
  expect(f.bodyFor("blueprints/disable")).toEqual({ blueprint: "alpha" });
  expect(f.pathCalled("blueprints")).toBe(false);
});

// ── disabled blueprint shows a warning banner ────────────────────────────────
test("a disabled blueprint shows the warning banner", () => {
  const store = fakeStore({
    loading: false,
    state: defaultState({ disabled_blueprints: ["alpha"] }),
    inventory: { blueprints: [{ blueprint: "alpha", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] }], totals: { distinct_series: 1, constructs: 0, blueprints: 1 } },
    schema: schema({ blueprints: ["alpha"] }),
  });
  const { getByTestId } = renderBlueprint(store, "alpha");
  expect(getByTestId("bp-disabled-banner")).toBeInTheDocument();
});

// ── YAML <details>: lazy text fetch on open, renders returned text ───────────
test("opening the YAML <details> fetches the source text and renders it", async () => {
  const fn = vi.fn(async (input: RequestInfo | URL) => {
    if (String(input).startsWith("/control/blueprint?")) {
      return new Response("kind: blueprint\nname: alpha\n", { status: 200, headers: { "Content-Type": "text/plain" } });
    }
    return new Response("{}", { status: 200 });
  });
  vi.stubGlobal("fetch", fn);
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    inventory: { blueprints: [{ blueprint: "alpha", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] }], totals: { distinct_series: 1, constructs: 0, blueprints: 1 } },
    schema: schema({ blueprints: ["alpha"] }),
  });
  const { getByTestId } = renderBlueprint(store, "alpha");
  const details = getByTestId("bp-yaml") as HTMLDetailsElement;
  // jsdom doesn't auto-fire toggle on open=true assignment; set + dispatch.
  details.open = true;
  fireEvent(details, new Event("toggle"));
  await flush();
  // the source endpoint was fetched with the blueprint query…
  expect(fn.mock.calls.some((c) => String(c[0]) === "/control/blueprint?blueprint=alpha")).toBe(true);
  // …and the returned text rendered into the <pre>.
  expect(getByTestId("bp-yaml-pre").textContent).toContain("name: alpha");
});

test("control freshness: open YAML follows the blueprint route and drops a late response", async () => {
  const bravo = Promise.withResolvers<Response>();
  const fetchSource = vi.spyOn(globalThis, "fetch").mockImplementation(async (url) => {
    if (url === "/control/blueprint?blueprint=bravo") return bravo.promise;
    const blueprint = url === "/control/blueprint?blueprint=alpha" ? "alpha" : "charlie";
    return new Response(`name: ${blueprint}\n`);
  });
  const store = fakeStore({ state: defaultState(), schema: schema({ blueprints: ["alpha", "bravo", "charlie"] }) });
  const history = createMemoryHistory();
  const { getByTestId, getByRole } = renderBlueprint(store, "alpha", history);
  const details = getByTestId("bp-yaml") as HTMLDetailsElement;
  details.open = true;
  fireEvent(details, new Event("toggle"));
  const source = () => getByTestId("bp-yaml-pre");
  await waitFor(() => expect(source()).toHaveTextContent("name: alpha"));

  history.set({ value: "/bp/bravo" });
  await waitFor(() => expect(getByRole("heading", { name: "bravo" })).toBeInTheDocument());
  expect(source()).not.toHaveTextContent("name: alpha");
  expect(fetchSource).toHaveBeenCalledWith("/control/blueprint?blueprint=bravo", { credentials: "same-origin" });

  history.set({ value: "/bp/charlie" });
  await waitFor(() => expect(source()).toHaveTextContent("name: charlie"));
  bravo.resolve(new Response("name: bravo\n"));
  await flush();
  expect(source()).toHaveTextContent("name: charlie");
});

test("control freshness: reopening YAML retries a failed fetch", async () => {
  const fetchSource = vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(new Response("Unavailable", { status: 503 }))
    .mockResolvedValueOnce(new Response("name: alpha\n"));
  const store = fakeStore({ state: defaultState(), schema: schema({ blueprints: ["alpha"] }) });
  const { getByTestId } = renderBlueprint(store, "alpha");
  const details = getByTestId("bp-yaml") as HTMLDetailsElement;
  const open = (value: boolean) => {
    details.open = value;
    fireEvent(details, new Event("toggle"));
  };
  const source = () => getByTestId("bp-yaml-pre");
  open(true);
  await waitFor(() => expect(source()).toHaveTextContent("Failed to load source: Unavailable"));

  open(false);
  open(true);
  await flush();
  expect(source()).toHaveTextContent("name: alpha");
  expect(fetchSource).toHaveBeenCalledTimes(2);
});
