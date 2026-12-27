import { test, expect, vi, beforeEach } from "vitest";
import { render, fireEvent } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route } from "@solidjs/router";
import { Overview } from "./Overview";
import { StoreProvider, type ControlStore, type Snapshot } from "../store/store";
import type { Diagnostic, State } from "../api/types";

beforeEach(() => { vi.restoreAllMocks(); });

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

// fakeStore stands in for the live polling store: a static Snapshot, inert lifecycle.
function fakeStore(state: Partial<Snapshot>): ControlStore {
  return {
    state: { loading: false, errors: {}, ...state } as Snapshot,
    refresh: async () => {},
    start: () => {},
    stop: () => {},
  };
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
  };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

// Overview links blueprint cards via <A> → needs a router context.
function renderOverview(store: ControlStore) {
  return render(() => (
    <StoreProvider store={store}>
      <MemoryRouter>
        <Route path="/" component={Overview} />
      </MemoryRouter>
    </StoreProvider>
  ));
}

test("renders a card per blueprint for a populated snapshot", () => {
  const store = fakeStore({
    state: defaultState(),
    inventory: {
      blueprints: [
        { blueprint: "alpha", distinct_series: 1234, metric_names: 42, label_keys: 9, constructs: [{ kind: "ec2", name: "web" }] },
        { blueprint: "bravo", distinct_series: 56, metric_names: 7, label_keys: 3, constructs: [] },
      ],
      totals: { distinct_series: 1290, constructs: 1, blueprints: 2 },
    },
    status: {
      sinks: [],
      by_blueprint: { alpha: { blueprint: "alpha", total_items: 9000, rate_per_min: 320, spark: [1, 2, 3] } },
      persist: { last_ok_ms: 1, last_error_ms: 0, last_error: "" },
      dry_run: false,
    },
    diagnostics: [],
  });
  const { getByText } = renderOverview(store);
  // Both blueprint names appear as cards.
  expect(getByText("alpha")).toBeInTheDocument();
  expect(getByText("bravo")).toBeInTheDocument();
});

const previewReason = "live delivery is disabled";
const warnings: Diagnostic[] = Array.from({ length: 10 }, (_, index) => ({
  level: "warning",
  source: "alpha",
  category: "incident",
  message: `Skipped invalid incident ${index + 1}`,
  time: "2026-01-01T00:00:00Z",
}));

function previewSnapshot({ diagnostics, stateError }: {
  diagnostics?: Diagnostic[];
  stateError?: string;
} = {}): ControlStore {
  const readiness = {
    running: true,
    http_ready: true,
    ready: false,
    live_ready: false,
    setup_required: false,
    blueprints: { loaded: 3, skipped: 0, active: 3 },
    persisted_state: { writable: !stateError, error: stateError ?? "" },
    lanes: [],
    reasons: stateError ? [`persisted control state is not writable: ${stateError}`, previewReason] : [previewReason],
    reason_codes: stateError ? ["persisted_state_not_writable", "live_delivery_disabled"] : ["live_delivery_disabled"],
  };
  return fakeStore({
    state: defaultState(),
    inventory: {
      blueprints: ["alpha", "bravo", "charlie"].map((blueprint) => ({
        blueprint, distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [],
      })),
      totals: { distinct_series: 3, constructs: 0, blueprints: 3 },
    },
    status: {
      sinks: [],
      persist: { last_ok_ms: 1, last_error_ms: 0, last_error: "" },
      dry_run: true,
      readiness,
    },
    diagnostics,
  });
}

test("Overview diagnostics collapses warnings below blueprints and supports pointer and keyboard disclosure", async () => {
  const user = userEvent.setup();
  const { getByRole, getByText } = renderOverview(previewSnapshot({ diagnostics: warnings }));
  for (const warning of warnings) expect(getByText(warning.message)).not.toBeVisible();

  const toggle = getByRole("button", { name: /Diagnostics.*0 errors.*10 warnings/i, expanded: false });
  const lastBlueprint = getByRole("link", { name: "charlie" });
  expect(lastBlueprint.compareDocumentPosition(toggle) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

  await user.click(toggle);
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  for (const warning of warnings) expect(getByText(warning.message)).toBeVisible();

  expect(toggle).toHaveFocus();
  await user.keyboard("{Enter}");
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  expect(getByText(warnings[0].message)).not.toBeVisible();
});

test("Overview diagnostics opens for load errors and calls for attention in dry-run", () => {
  const loadError = { ...warnings[0], level: "error", category: "load", message: "Blueprint could not be loaded" };
  const { getByRole, getByText } = renderOverview(previewSnapshot({ diagnostics: [loadError, warnings[0]] }));
  expect(getByText(loadError.message)).toBeVisible();
  expect(getByText("Issues require attention")).toBeVisible();
  expect(getByRole("button", { name: /Diagnostics.*1 error.*1 warning/i, expanded: true })).toBeVisible();
  expect(getByText(warnings[0].message)).toBeVisible();
});

test("Overview diagnostics distinguishes informational rows from warnings", async () => {
  const info = {
    ...warnings[0],
    level: "info",
    category: "selection",
    message: "deselected by runtime blueprint selection",
  };
  const { getAllByText, getByRole, getByText } = renderOverview(fakeStore({
    state: defaultState(),
    diagnostics: [warnings[0], info],
  }));
  expect(getByText(/^1 config warning\b/)).toBeVisible();
  const toggle = getByRole("button", { name: /Diagnostics.*0 errors.*1 warning.*1 info/i, expanded: false });

  await userEvent.click(toggle);
  expect(getByText(info.message)).toBeVisible();
  expect(getByText("INFO", { exact: true })).toBeVisible();
  expect(getAllByText("WARN", { exact: true })).toHaveLength(1);
});

test("Overview readiness shows one informational dry-run notice when delivery is the only gap", () => {
  const { getByTestId, getAllByText, queryByText } = renderOverview(previewSnapshot({ diagnostics: warnings }));
  const readiness = getByTestId("overview-readiness");
  expect(readiness).not.toHaveTextContent("Not ready");
  expect(readiness).toHaveTextContent("Dry-run preview");
  expect(getAllByText(previewReason)).toHaveLength(1);
  expect(queryByText("Minor issues detected")).not.toBeInTheDocument();
  expect(queryByText("Issues require attention")).not.toBeInTheDocument();
});

test("Overview readiness keeps a dry run with unwritable state not ready", () => {
  const { getByTestId, getAllByText, queryByText } = renderOverview(previewSnapshot({ stateError: "read-only file system" }));
  expect(getByTestId("overview-readiness")).toHaveTextContent("Not ready");
  expect(getAllByText("persisted control state is not writable: read-only file system")).toHaveLength(1);
  expect(getAllByText(previewReason)).toHaveLength(1);
  expect(queryByText("Dry-run preview")).not.toBeInTheDocument();
});

test("Overview readiness shows a live delivery failure once and keeps the deployment not ready", () => {
  const reason = 'delivery lane "promrw" is not_attempted';
  const store = fakeStore({
    state: defaultState(),
    inventory: { blueprints: [{ blueprint: "alpha", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] }], totals: { distinct_series: 1, constructs: 0, blueprints: 1 } },
    status: {
      sinks: [], by_blueprint: {}, persist: { last_ok_ms: 1, last_error_ms: 0, last_error: "" }, dry_run: false,
      readiness: {
        running: true, http_ready: true, ready: false, live_ready: false, setup_required: false,
        blueprints: { loaded: 1, skipped: 0, active: 1 },
        persisted_state: { writable: true, error: "" }, lanes: [],
        reasons: [reason],
      },
    },
    diagnostics: [],
  });
  const { getByTestId, getAllByText } = renderOverview(store);
  expect(getByTestId("overview-readiness").textContent).toContain("Not ready");
  expect(getByTestId("overview-readiness").textContent).toContain(reason);
  expect(getAllByText(reason)).toHaveLength(1);
});

test("labels an operational empty deployment as setup required", () => {
  const store = fakeStore({
    state: defaultState(),
    inventory: { blueprints: [], totals: { distinct_series: 0, constructs: 0, blueprints: 0 } },
    status: {
      sinks: [],
      by_blueprint: {},
      persist: { last_ok_ms: 1, last_error_ms: 0, last_error: "" },
      dry_run: false,
      readiness: {
        running: true,
        http_ready: true,
        ready: true,
        live_ready: false,
        setup_required: true,
        blueprints: { loaded: 0, skipped: 0, active: 0 },
        persisted_state: { writable: true, error: "" },
        lanes: [],
        reasons: ["no blueprints selected; setup required"],
      },
    },
    diagnostics: [],
  });
  const { getByTestId } = renderOverview(store);
  expect(getByTestId("overview-readiness").textContent).toContain("Setup required");
  expect(getByTestId("overview-readiness").textContent).not.toContain("Deployment readiness: Ready");
});

test("shows a distinct empty state when there are no blueprints", () => {
  const store = fakeStore({
    state: defaultState(),
    inventory: { blueprints: [], totals: { distinct_series: 0, constructs: 0, blueprints: 0 } },
    status: { sinks: [], by_blueprint: {}, persist: { last_ok_ms: 0, last_error_ms: 0, last_error: "" }, dry_run: false },
    diagnostics: [],
  });
  const { getByTestId, queryByTestId } = renderOverview(store);
  // The empty node renders; the loading node does NOT.
  getByTestId("overview-empty");
  expect(queryByTestId("overview-loading")).not.toBeInTheDocument();
});

test("shows a loading state distinct from the empty state", () => {
  const store = fakeStore({ loading: true });
  const { getByTestId, queryByTestId } = renderOverview(store);
  // The loading node renders; the empty node does NOT (loading != empty).
  expect(getByTestId("overview-loading")).toBeInTheDocument();
  expect(queryByTestId("overview-empty")).not.toBeInTheDocument();
});

test("shows a distinct error state when the inventory GET fails", () => {
  const store = fakeStore({
    loading: false,
    errors: { inventory: "boom" },
    inventory: undefined,
    state: defaultState(),
  });
  const { getByTestId, queryByTestId } = renderOverview(store);
  // The error node renders with the message; the empty node does NOT.
  const errNode = getByTestId("overview-error");
  expect(errNode).toBeInTheDocument();
  expect(errNode.textContent).toContain("boom");
  expect(queryByTestId("overview-empty")).not.toBeInTheDocument();
});

test("shows a first-run hint when the empty state is displayed", () => {
  const store = fakeStore({
    state: defaultState(),
    inventory: { blueprints: [], totals: { distinct_series: 0, constructs: 0, blueprints: 0 } },
    status: { sinks: [], by_blueprint: {}, persist: { last_ok_ms: 0, last_error_ms: 0, last_error: "" }, dry_run: false },
    diagnostics: [],
  });
  const { getByTestId } = renderOverview(store);
  expect(getByTestId("overview-firstrun-hint")).toBeInTheDocument();
  expect(getByTestId("overview-firstrun-hint").textContent).toContain("CONTROL_TOKEN");
});

test("shows the self-obs Grafana deep-link only when GC_SELF_GRAFANA_URL is set", () => {
  const base = {
    state: defaultState(),
    inventory: { blueprints: [], totals: { distinct_series: 0, constructs: 0, blueprints: 0 } },
    status: { sinks: [], by_blueprint: {}, persist: { last_ok_ms: 1, last_error_ms: 0, last_error: "" }, dry_run: false },
    diagnostics: [],
  };
  // absent → no link
  const noLink = renderOverview(fakeStore(base));
  expect(noLink.queryByTestId("overview-selfobs-link")).not.toBeInTheDocument();
  noLink.unmount();

  // present → link with the dashboard path
  const withLink = renderOverview(
    fakeStore({
      ...base,
      config: { groups: [{ title: "Self-obs", fields: [{ key: "GC_SELF_GRAFANA_URL", value: "https://staff.example/", secret: false, configured: true }] }] },
    }),
  );
  const a = withLink.getByTestId("overview-selfobs-link");
  expect(a).toHaveAttribute("href", "https://staff.example/d/synthkit-selfobs");
});

// ── bulk All on / All off (recovered from legacy ui.html bulkBlueprintBtns) ──
function bulkSnapshot(disabled: string[]): ControlStore {
  return fakeStore({
    state: defaultState({ disabled_blueprints: disabled }),
    inventory: {
      blueprints: [
        { blueprint: "alpha", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] },
        { blueprint: "bravo", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] },
      ],
      totals: { distinct_series: 2, constructs: 0, blueprints: 2 },
    },
    status: { sinks: [], by_blueprint: {}, persist: { last_ok_ms: 1, last_error_ms: 0, last_error: "" }, dry_run: false },
    diagnostics: [],
  });
}

test("All off disables every blueprint (full-list replace)", async () => {
  const f = stubFetchOK();
  const { getByTestId, getByText } = renderOverview(bulkSnapshot([]));
  // "All off" is confirm-gated (destructive): trigger then confirm.
  fireEvent.click(getByTestId("overview-bulk-off"));
  fireEvent.click(getByText("Disable all"));
  await flush();
  expect(f.bodyFor("blueprints")).toEqual({ disabled_blueprints: ["alpha", "bravo"] });
});

test("All on re-enables every blueprint (empties the disabled list)", async () => {
  const f = stubFetchOK();
  const { getByTestId } = renderOverview(bulkSnapshot(["alpha", "bravo"]));
  fireEvent.click(getByTestId("overview-bulk-on"));
  await flush();
  expect(f.bodyFor("blueprints")).toEqual({ disabled_blueprints: [] });
});

test("All on is disabled when none are disabled; All off disabled when all are", () => {
  const allOn = renderOverview(bulkSnapshot([]));
  expect(allOn.getByTestId("overview-bulk-on")).toBeDisabled();
  expect(allOn.getByTestId("overview-bulk-off")).not.toBeDisabled();
  allOn.unmount();

  const allOff = renderOverview(bulkSnapshot(["alpha", "bravo"]));
  expect(allOff.getByTestId("overview-bulk-on")).not.toBeDisabled();
  expect(allOff.getByTestId("overview-bulk-off")).toBeDisabled();
});

test("bulk buttons are absent when no blueprints are loaded", () => {
  const store = fakeStore({
    state: defaultState(),
    inventory: { blueprints: [], totals: { distinct_series: 0, constructs: 0, blueprints: 0 } },
    status: { sinks: [], by_blueprint: {}, persist: { last_ok_ms: 0, last_error_ms: 0, last_error: "" }, dry_run: false },
    diagnostics: [],
  });
  const { queryByTestId } = renderOverview(store);
  expect(queryByTestId("overview-bulk-on")).not.toBeInTheDocument();
  expect(queryByTestId("overview-bulk-off")).not.toBeInTheDocument();
});
