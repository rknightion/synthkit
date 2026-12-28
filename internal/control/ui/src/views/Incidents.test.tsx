import { test, expect, vi, beforeEach } from "vitest";
import { createSignal } from "solid-js";
import { render, fireEvent, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { Incidents } from "./Incidents";
import { StoreProvider, type ControlStore, type Snapshot } from "../store/store";
import type { IncidentInfo, ModeInfo, Schema, State, TargetInfo } from "../api/types";

beforeEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

// A fully-defaulted control State (matches control.DefaultState()). Tests override the
// few fields they exercise.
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
    volume_multiplier: { key: "volume_multiplier", type: "float", help: "", default: 1, min: 0, max: 10 },
    blueprints: [],
    modes: [],
    targets: [],
    scenarios: [],
    constructs: [],
    kinds: [],
    ...over,
  };
}

const mode = (name: string, axis = "app", help = ""): ModeInfo => ({ name, axis, help });
const target = (over: Partial<TargetInfo>): TargetInfo => ({
  blueprint: "",
  name: "t",
  axis: "app",
  scalable: null,
  ...over,
});
const incident = (over: Partial<IncidentInfo>): IncidentInfo => ({
  source: "declared",
  id: "",
  blueprint: "alpha",
  mode: "latency",
  target: "",
  at: "",
  for: "",
  schedule_spec: "latency@12:00/30m",
  intensity: 0.5,
  active_now: false,
  ...over,
});

// fakeStore stands in for the live polling store: a static Snapshot, inert lifecycle.
function fakeStore(state: Partial<Snapshot>): ControlStore {
  return {
    state: { loading: false, errors: {}, ...state } as Snapshot,
    refresh: vi.fn(async () => {}),
    start: () => {},
    stop: () => {},
  };
}

function renderIncidents(store: ControlStore) {
  return render(() => (
    <StoreProvider store={store}>
      <Incidents />
    </StoreProvider>
  ));
}

// Mock fetch (postJSON/delJSON use it) returning 200; returns helpers to read the
// posted JSON body and to check a path/method was called.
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
    methodFor(path: string): string | undefined {
      const call = fn.mock.calls.find((c) => c[0] === `/control/${path}`);
      return call?.[1]?.method as string | undefined;
    },
  };
}

// flush microtasks so the postJSON/delJSON promise chain (.then→refresh) settles.
const flush = () => new Promise((r) => setTimeout(r, 0));

// ── distinct states ──────────────────────────────────────────────────────────
test("shows a loading state distinct from data", () => {
  const { getByTestId, queryByTestId } = renderIncidents(fakeStore({ loading: true }));
  expect(getByTestId("incidents-loading")).toBeInTheDocument();
  expect(queryByTestId("incidents-error")).not.toBeInTheDocument();
});

test("shows a distinct fatal error state when the schema GET fails", () => {
  const store = fakeStore({ loading: false, errors: { schema: "boom" } });
  const { getByTestId } = renderIncidents(store);
  const err = getByTestId("incidents-error");
  expect(err).toBeInTheDocument();
  expect(err.textContent).toContain("boom");
});

test("an incidents 404 renders the graceful unavailable node, NOT the fatal error", async () => {
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    schema: schema({ blueprints: ["alpha"], modes: [mode("latency")] }),
    errors: { incidents: "incidents unavailable: no incident source configured" },
  });
  const { getByText, queryByTestId, getByTestId } = renderIncidents(store);
  // switch to the scheduled tab where incidents live
  await userEvent.click(getByText("Scheduled"));
  expect(getByTestId("incidents-unavailable")).toBeInTheDocument();
  expect(queryByTestId("incidents-error")).not.toBeInTheDocument();
});

// ── tabs: persist to localStorage + render the other panel ───────────────────
test("tab switch persists the choice to localStorage and renders the other panel", async () => {
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    schema: schema({ blueprints: ["alpha"], modes: [mode("latency")] }),
    incidents: [],
  });
  const { getByText, getByTestId, queryByTestId } = renderIncidents(store);

  // defaults to on-demand
  expect(getByTestId("incidents-panel-ondemand")).toBeInTheDocument();
  expect(queryByTestId("incidents-panel-scheduled")).not.toBeInTheDocument();

  await userEvent.click(getByText("Scheduled"));
  expect(getByTestId("incidents-panel-scheduled")).toBeInTheDocument();
  expect(queryByTestId("incidents-panel-ondemand")).not.toBeInTheDocument();
  expect(localStorage.getItem("synthkit-incidents-tab")).toBe("scheduled");
});

test("console accessibility: the persisted tab choice is the initial tab on mount", () => {
  localStorage.setItem("synthkit-incidents-tab", "scheduled");
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    schema: schema({ blueprints: ["alpha"], modes: [mode("latency")] }),
    incidents: [],
  });
  const { getByTestId, getByRole } = renderIncidents(store);
  expect(getByTestId("incidents-panel-scheduled")).toBeInTheDocument();
  expect(getByRole("tab", { name: "Scheduled", selected: true })).toHaveAttribute("tabindex", "0");
});

test("console accessibility: keyboard incident tabs keep focus, selection and panels aligned", async () => {
  const user = userEvent.setup();
  const page = renderIncidents(fakeStore({
    state: defaultState(),
    schema: schema({ blueprints: ["alpha"], modes: [mode("latency")] }),
    incidents: [],
  }));
  const tablist = within(page.getByRole("tablist", { name: /incident/i }));
  const onDemand = tablist.getByRole("tab", { name: "On-demand" });
  const scheduled = tablist.getByRole("tab", { name: "Scheduled" });

  await user.tab();
  expect(onDemand).toHaveFocus();
  expect(onDemand).toHaveAttribute("aria-selected", "true");
  expect(page.getByRole("tabpanel", { name: "On-demand" })).toBeInTheDocument();

  for (const [key, selected, other] of [
    ["ArrowLeft", scheduled, onDemand],
    ["ArrowRight", onDemand, scheduled],
    ["End", scheduled, onDemand],
    ["Home", onDemand, scheduled],
    ["ArrowRight", scheduled, onDemand],
    ["ArrowLeft", onDemand, scheduled],
  ] as const) {
    await user.keyboard(`{${key}}`);
    expect(selected).toHaveFocus();
    expect(selected).toHaveAttribute("tabindex", "0");
    expect(other).toHaveAttribute("tabindex", "-1");
    expect(other).toHaveAttribute("aria-selected", "false");
    const panel = page.getByRole("tabpanel", { name: selected.textContent!.trim() });
    expect(panel).toHaveAttribute("aria-labelledby", selected.id);
    expect(selected).toHaveAttribute("aria-controls", panel.id);
    expect(page.queryByRole("tabpanel", { name: other.textContent!.trim() })).not.toBeInTheDocument();
  }

  await user.tab();
  expect(page.getByRole("tabpanel", { name: "On-demand" })).toHaveFocus();
  await user.tab({ shift: true });
  expect(onDemand).toHaveFocus();
});

test("accessible names: simultaneously mounted failure forms label their own controls", () => {
  const { getAllByRole } = renderIncidents(fakeStore({
    state: defaultState(),
    schema: schema({ blueprints: ["alpha", "bravo"], modes: [mode("latency")] }),
  }));

  const modes = getAllByRole("combobox", { name: "Failure mode" });
  const scopes = getAllByRole("combobox", { name: "Target / scope" });
  const intensities = getAllByRole("slider", { name: "Intensity" });
  expect(modes).toHaveLength(3);
  expect(scopes).toHaveLength(3);
  expect(intensities).toHaveLength(3);
  const ids = [...modes, ...scopes, ...intensities].map((control) => control.id);
  expect(ids).not.toContain("");
  expect(new Set(ids).size).toBe(ids.length);
});

// ── on-demand: inject is ConfirmButton-gated and posts the right failures body ─
test("global inject is ConfirmButton-gated; confirming posts failures {[mode]:{enabled,intensity,scope}}", async () => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    schema: schema({
      blueprints: ["alpha"],
      modes: [mode("latency", "app")],
      targets: [target({ blueprint: "alpha", name: "checkout", axis: "app" })],
    }),
  });
  const { getByTestId, getByText } = renderIncidents(store);

  // set intensity to a known value, scope to a known target
  fireEvent.input(getByTestId("incidents-global-intensity"), { target: { value: "0.75" } });
  fireEvent.change(getByTestId("incidents-global-scope"), { target: { value: "checkout" } });

  // open confirm, then CANCEL — nothing posted.
  await userEvent.click(getByTestId("incidents-global-inject"));
  await userEvent.click(getByText("Cancel"));
  await flush();
  expect(f.pathCalled("failures")).toBe(false);

  // open again, CONFIRM — posts the merge body for this mode.
  await userEvent.click(getByTestId("incidents-global-inject"));
  await userEvent.click(getByText("Inject failure"));
  await flush();
  expect(f.bodyFor("failures")).toEqual({
    latency: { enabled: true, intensity: 0.75, scope: "checkout" },
  });
  expect(store.refresh).toHaveBeenCalled();
});

// ── on-demand: disabling an active failure posts the disable body ─────────────
test("disabling an active failure posts failures {[mode]:{enabled:false,...}}", async () => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState({ failures: { latency: { enabled: true, intensity: 0.4, scope: "" } } }),
    schema: schema({ blueprints: ["alpha"], modes: [mode("latency")] }),
  });
  const { getByTestId } = renderIncidents(store);
  await userEvent.click(getByTestId("incidents-fdisable-latency"));
  await flush();
  expect(f.bodyFor("failures")).toEqual({
    latency: { enabled: false, intensity: 0.4, scope: "" },
  });
});

test("partitions failure scopes and preserves them through toggles", async () => {
  const user = userEvent.setup();
  const f = stubFetchOK();
  const disabledBlueprints = ["beta"];
  const otherFailures: State["failures"] = {
    unscoped: { enabled: true, intensity: 0.4, scope: "" },
    unmatched: { enabled: true, intensity: 0.6, scope: "external:worker" },
    scoped: { enabled: true, intensity: 0.7, scope: "worker" },
    disabledTarget: { enabled: true, intensity: 0.8, scope: "archived" },
  };
  const store = fakeStore({
    state: defaultState({ disabled_blueprints: disabledBlueprints, failures: otherFailures }),
    schema: schema({
      blueprints: ["alpha", "beta"],
      modes: [mode("latency")],
      targets: [
        target({ blueprint: "beta", name: "worker" }),
        target({ blueprint: "alpha", name: "worker" }),
        target({ blueprint: "beta", name: "archived" }),
      ],
    }),
  });
  const [snapshot, setSnapshot] = createSignal(store.state);
  const { getByRole, getAllByRole, getByTestId, getByText } = renderIncidents({
    ...store,
    get state() { return snapshot(); },
    refresh: async () => {
      const patch = f.bodyFor("failures") as State["failures"];
      setSnapshot((current) => ({
        ...current,
        state: defaultState({
          ...current.state,
          failures: { ...current.state?.failures, ...patch },
        }),
      }));
    },
  });

  expect(getByTestId("incidents-global-scope")).toHaveValue("app:*");
  await user.click(getByTestId("incidents-global-inject"));
  await user.click(getByRole("button", { name: "Inject failure" }));
  await flush();
  const wildcard = { enabled: true, intensity: 0.5, scope: "app:*" };
  expect(f.bodyFor("failures")).toEqual({ latency: wildcard });
  expect(getByTestId("incidents-fdisable-latency")).toBeInTheDocument();

  const global = within(getByText("Global failure injection").closest("section")!);
  const alpha = within(getByText("alpha").closest("section")!);
  await user.click(getByText("Show 1 disabled blueprint"));
  const beta = within(getByText("beta").closest("section")!);
  expect(global.getByText(/^latency · app:\*/)).toBeInTheDocument();
  expect(global.getByText(/^unscoped · \(all\)/)).toBeInTheDocument();
  expect(global.getByText(/^unmatched · external:worker/)).toBeInTheDocument();
  expect(alpha.getByText(/^scoped · worker/)).toBeInTheDocument();
  expect(beta.getByText(/^disabledTarget · archived/)).toBeInTheDocument();
  expect(getAllByRole("button", { name: "disable" })).toHaveLength(Object.keys(otherFailures).length + 1);

  for (const [name, setting] of Object.entries({
    latency: wildcard,
    unscoped: otherFailures.unscoped,
    unmatched: otherFailures.unmatched,
  })) {
    const toggle = global.getByTestId("incidents-fdisable-" + name);
    f.fn.mockClear();
    await user.click(toggle);
    await flush();
    expect(f.bodyFor("failures")).toEqual({ [name]: { ...setting, enabled: false } });
    expect(toggle).toHaveTextContent("re-enable");
    f.fn.mockClear();
    await user.click(toggle);
    await flush();
    expect(f.bodyFor("failures")).toEqual({ [name]: setting });
    expect(toggle).toHaveTextContent("disable");
  }

  f.fn.mockClear();
  await user.click(alpha.getByRole("button", { name: "disable" }));
  await flush();
  expect(f.bodyFor("failures")).toEqual({ scoped: { ...otherFailures.scoped, enabled: false } });
});

test.each([
  { form: "global", scope: "" },
  { form: "bp-alpha", scope: "worker" },
])("keyboard: toggle an active failure from the $form form", async ({ form, scope }) => {
  const user = userEvent.setup();
  const f = stubFetchOK();
  const store = fakeStore({
    state: defaultState({ failures: { latency: { enabled: true, intensity: 0.4, scope } } }),
    schema: schema({
      blueprints: ["alpha"],
      modes: [mode("latency")],
      targets: [target({ blueprint: "alpha", name: "worker" })],
    }),
  });
  const [snapshot, setSnapshot] = createSignal(store.state);
  const { getByTestId, getByRole, findByRole } = renderIncidents({
    ...store,
    get state() { return snapshot(); },
    refresh: async () => {
      const failures = f.bodyFor("failures") as State["failures"];
      setSnapshot({ ...snapshot(), state: defaultState({ failures }) });
    },
  });

  getByTestId(`incidents-${form}-inject`).focus();
  await user.tab();
  const action = getByRole("button", { name: /^disable$/ });
  expect(action).toHaveFocus();

  await user.keyboard("{Enter}");
  expect(f.bodyFor("failures")).toEqual({ latency: { enabled: false, intensity: 0.4, scope } });
  expect(await findByRole("button", { name: /^re-enable$/ })).toHaveFocus();

  f.fn.mockClear();
  await user.keyboard(" ");
  expect(f.bodyFor("failures")).toEqual({ latency: { enabled: true, intensity: 0.4, scope } });
});

// ── on-demand: a scenario toggle posts an item mutation ──────────────────────
test("a scenario toggle activates one scenario without posting the full list", async () => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState({ active_scenarios: [] }),
    schema: schema({
      blueprints: ["alpha"],
      modes: [mode("latency")],
      scenarios: [
        { blueprint: "alpha", name: "outage", title: "Outage", summary: "", effects: [], active: false },
      ],
    }),
  });
  const { getByTestId } = renderIncidents(store);
  await userEvent.click(getByTestId("incidents-scn-alpha/outage"));
  await flush();
  expect(f.bodyFor("scenarios/activate")).toEqual({ scenario: "alpha/outage" });
  expect(f.pathCalled("scenarios")).toBe(false);
});

test("an active scenario toggle deactivates only that scenario", async () => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState({ active_scenarios: ["alpha/outage", "alpha/latency"] }),
    schema: schema({
      blueprints: ["alpha"],
      modes: [mode("latency")],
      scenarios: [
        { blueprint: "alpha", name: "outage", title: "Outage", summary: "", effects: [], active: true },
      ],
    }),
  });
  const { getByTestId } = renderIncidents(store);
  await userEvent.click(getByTestId("incidents-scn-alpha/outage"));
  await flush();
  expect(f.bodyFor("scenarios/deactivate")).toEqual({ scenario: "alpha/outage" });
  expect(f.pathCalled("scenarios")).toBe(false);
});

test("renders declared daily and dated schedules with slash-separated targets", async () => {
  const port = "port:backend-a/leaf-a/swp1";
  const gpu = "gpu:hgx-node-0000/3";
  const store = fakeStore({
    incidents: [
      incident({
        mode: "gpu_backend_congestion",
        target: port,
        schedule_spec: "gpu_backend_congestion@06:00/36m@" + port,
      }),
      incident({
        mode: "gpu_xid_burst",
        target: gpu,
        schedule_spec: "gpu_xid_burst@2026-06-22T14:00:00Z/20m#0.7@" + gpu,
      }),
    ],
  });
  const { getByText } = renderIncidents(store);
  await userEvent.click(getByText("Scheduled"));

  const band = getByText("gpu_backend_congestion");
  expect(parseFloat(band.style.left)).toBe(25);
  expect(parseFloat(band.style.width)).toBe(2.5);
  expect(getByText(`gpu_xid_burst · ${gpu} · 2026-06-22T14:00:00Z for 20m`)).toBeInTheDocument();
});

// ── scheduled: incident delete is ConfirmButton-gated and calls delJSON ───────
test.each([
  { type: "recurring", schedule: "latency@12:00/30m" },
  { type: "dated", schedule: "latency@2028-01-01T12:00/30m" },
])("accessible names: a $type runtime incident delete confirms before DELETE", async ({ schedule }) => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    schema: schema({ blueprints: ["alpha"], modes: [mode("latency")] }),
    incidents: [
      incident({ source: "runtime", id: "rt-abc", schedule_spec: schedule }),
    ],
  });
  const { getByText, getByRole } = renderIncidents(store);
  await userEvent.click(getByText("Scheduled"));
  const remove = getByRole("button", { name: "Delete runtime incident latency on alpha" });

  // open confirm, CANCEL — nothing deleted.
  await userEvent.click(remove);
  await userEvent.click(getByText("Cancel"));
  await flush();
  expect(f.pathCalled("incidents/rt-abc")).toBe(false);

  // open again, CONFIRM — DELETE fires.
  await userEvent.click(remove);
  await userEvent.click(getByText("Delete"));
  await flush();
  expect(f.pathCalled("incidents/rt-abc")).toBe(true);
  expect(f.methodFor("incidents/rt-abc")).toBe("DELETE");
  expect(store.refresh).toHaveBeenCalled();
});

test("accessible names: the schedule group labels its options and every schedule field", async () => {
  const user = userEvent.setup();
  const page = renderIncidents(fakeStore({
    state: defaultState(),
    schema: schema({ blueprints: ["alpha"], modes: [mode("latency")] }),
    incidents: [],
  }));
  await user.click(page.getByRole("button", { name: "Scheduled" }));

  for (const name of ["Blueprint", "Failure mode", "Target"]) {
    expect(page.getByRole("combobox", { name })).toBeInTheDocument();
  }
  expect(page.getByRole("textbox", { name: "Duration" })).toBeInTheDocument();
  expect(page.getByRole("slider", { name: "Intensity" })).toBeInTheDocument();

  const schedule = within(page.getByRole("group", { name: "Schedule" }));
  expect(schedule.getByRole("radio", { name: "Daily HH:MM", checked: true })).toBeInTheDocument();
  expect(schedule.getByRole("radio", { name: "Absolute date/time" })).toBeInTheDocument();
  expect(schedule.getByLabelText("Daily time")).toHaveValue("12:00");
  expect(schedule.getByLabelText("Absolute date and time")).toHaveValue("");
  expect(schedule.getByRole("textbox", { name: "Repeat interval" })).toHaveValue("30m");
  await user.click(schedule.getByText("Interval (every…)"));
  expect(schedule.getByRole("radio", { name: "Interval (every…)", checked: true })).toBeInTheDocument();
});

// ── scheduled: schedule form validates at + for before posting ────────────────
test("console accessibility: the schedule form announces an empty duration without posting", async () => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    schema: schema({ blueprints: ["alpha"], modes: [mode("latency")] }),
    incidents: [],
  });
  const { getByText, getByRole, getByTestId } = renderIncidents(store);
  await userEvent.click(getByText("Scheduled"));
  const panel = within(getByRole("tabpanel", { name: "Scheduled" }));
  const alert = panel.getByRole("alert");

  // clear the duration field so `for` is empty → validation must block the POST.
  fireEvent.change(getByTestId("incidents-sched-for"), { target: { value: "" } });
  const submit = getByTestId("incidents-sched-submit");
  await userEvent.click(submit);
  await flush();
  expect(f.pathCalled("incidents")).toBe(false);
  expect(panel.getByRole("alert")).toBe(alert);
  expect(alert).toHaveTextContent("required");
  expect(submit).toHaveFocus();
});

test("the schedule form posts {blueprint,mode,target,at,for,intensity} when at+for present", async () => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    schema: schema({
      blueprints: ["alpha"],
      modes: [mode("latency", "app")],
      targets: [target({ blueprint: "alpha", name: "checkout", axis: "app" })],
    }),
    incidents: [],
  });
  const { getByText, getByTestId } = renderIncidents(store);
  await userEvent.click(getByText("Scheduled"));

  fireEvent.change(getByTestId("incidents-sched-at"), { target: { value: "08:30" } });
  fireEvent.change(getByTestId("incidents-sched-for"), { target: { value: "45m" } });
  fireEvent.input(getByTestId("incidents-sched-intensity"), { target: { value: "0.6" } });
  await userEvent.click(getByTestId("incidents-sched-submit"));
  await flush();
  expect(f.bodyFor("incidents")).toEqual({
    blueprint: "alpha",
    mode: "latency",
    target: "",
    at: "08:30",
    for: "45m",
    intensity: 0.6,
  });
  expect(store.refresh).toHaveBeenCalled();
});

// ── scheduled: schedule form clears on successful submit ─────────────────────
test("the schedule form clears its fields after a successful submit", async () => {
  const f = stubFetchOK();
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    schema: schema({
      blueprints: ["alpha"],
      modes: [mode("latency", "app")],
    }),
    incidents: [],
  });
  const { getByText, getByTestId } = renderIncidents(store);
  await userEvent.click(getByText("Scheduled"));

  // Set a non-default duration value
  fireEvent.change(getByTestId("incidents-sched-for"), { target: { value: "2h" } });

  // Submit
  await userEvent.click(getByTestId("incidents-sched-submit"));
  await flush();

  // After success the duration field should be back to the default "30m"
  expect((getByTestId("incidents-sched-for") as HTMLInputElement).value).toBe("30m");
});

// ── scheduled: schedule form does NOT clear its fields on a failed submit ─────
test("the schedule form does NOT clear its fields after a failed submit", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response("bad request", { status: 400 })));
  const store = fakeStore({
    loading: false,
    state: defaultState(),
    schema: schema({
      blueprints: ["alpha"],
      modes: [mode("latency", "app")],
    }),
    incidents: [],
  });
  const { getByText, getByTestId, findByTestId } = renderIncidents(store);
  await userEvent.click(getByText("Scheduled"));

  // Set a non-default duration value
  fireEvent.change(getByTestId("incidents-sched-for"), { target: { value: "2h" } });

  // Submit — the POST fails with a 400
  await userEvent.click(getByTestId("incidents-sched-submit"));
  await flush();

  // Fields must NOT be reset — duration should still be "2h"
  expect((getByTestId("incidents-sched-for") as HTMLInputElement).value).toBe("2h");
  // AND the action-error banner must be visible
  const banner = await findByTestId("incidents-action-error");
  expect(banner).toBeInTheDocument();
});

// ── action error surfaces on mutation failure ────────────────────────────────
test("a mutation failure surfaces the action-error banner", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response("nope", { status: 400 })));
  const store = fakeStore({
    loading: false,
    state: defaultState({ failures: { latency: { enabled: true, intensity: 0.4, scope: "" } } }),
    schema: schema({ blueprints: ["alpha"], modes: [mode("latency")] }),
  });
  const { getByTestId, findByTestId } = renderIncidents(store);
  await userEvent.click(getByTestId("incidents-fdisable-latency"));
  const banner = await findByTestId("incidents-action-error");
  expect(banner.textContent).toContain("nope");
});
