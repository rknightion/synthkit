import { test, expect } from "vitest";
import { render, fireEvent, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route } from "@solidjs/router";
import { Config } from "./Config";
import { StoreProvider, type ControlStore, type Snapshot } from "../store/store";
import type { ConfigView } from "../api/types";

// fakeStore: static snapshot, inert lifecycle.
function fakeStore(state: Partial<Snapshot>): ControlStore {
  return {
    state: { loading: false, errors: {}, ...state } as Snapshot,
    refresh: async () => {},
    start: () => {},
    stop: () => {},
  };
}

// Config has no <A> links, but wrapping in MemoryRouter keeps it consistent
// with Overview and guards against future link additions.
function renderConfig(store: ControlStore) {
  return render(() => (
    <StoreProvider store={store}>
      <MemoryRouter>
        <Route path="/" component={Config} />
      </MemoryRouter>
    </StoreProvider>
  ));
}

// A realistic ConfigView fixture: two groups, one with a secret field.
const FAKE_CONFIG: ConfigView = {
  groups: [
    {
      title: "Metrics",
      fields: [
        { key: "GC_PROM_RW", value: "https://metrics.example.com/api/prom/push", secret: false, configured: true },
        { key: "GC_TOKEN", value: "", secret: true, configured: true },
        { key: "GC_ORG_ID", value: "12345", secret: false, configured: true },
      ],
    },
    {
      title: "Tracing",
      fields: [
        { key: "GC_OTLP_ENDPOINT", value: "https://otlp.example.com", secret: false, configured: true },
        { key: "GC_UNUSED_SECRET", value: "", secret: true, configured: false },
      ],
    },
  ],
};

// ── distinct state tests ────────────────────────────────────────────────────

test("console accessibility: exposes loading as a status", () => {
  const store = fakeStore({ loading: true });
  const { getByRole, getByTestId, queryByTestId } = renderConfig(store);
  expect(getByTestId("config-loading")).toBeInTheDocument();
  expect(getByRole("status")).toContainElement(getByTestId("config-loading"));
  expect(queryByTestId("config-empty")).not.toBeInTheDocument();
  expect(queryByTestId("config-error")).not.toBeInTheDocument();
});

test("console accessibility: announces a failed config fetch", () => {
  const store = fakeStore({ loading: false, errors: { config: "connection refused" } });
  const { getByRole, getByTestId, queryByTestId } = renderConfig(store);
  const errNode = getByTestId("config-error");
  expect(getByRole("alert")).toContainElement(errNode);
  expect(errNode).toBeInTheDocument();
  expect(errNode.textContent).toContain("connection refused");
  expect(queryByTestId("config-loading")).not.toBeInTheDocument();
  expect(queryByTestId("config-empty")).not.toBeInTheDocument();
});

test("shows empty state when config is not available (null/undefined)", () => {
  const store = fakeStore({ loading: false, config: undefined });
  const { getByTestId, queryByTestId } = renderConfig(store);
  expect(getByTestId("config-empty")).toBeInTheDocument();
  expect(queryByTestId("config-loading")).not.toBeInTheDocument();
  expect(queryByTestId("config-error")).not.toBeInTheDocument();
});

// ── data state tests ─────────────────────────────────────────────────────────

test("renders grouped config keys from a config snapshot", () => {
  const store = fakeStore({ config: FAKE_CONFIG });
  const { getAllByText, getByText } = renderConfig(store);
  // Group headings (exact match to avoid collision with value URLs containing "metrics")
  expect(getAllByText("Metrics").length).toBeGreaterThan(0);
  expect(getAllByText("Tracing").length).toBeGreaterThan(0);
  // Non-secret keys and values
  expect(getByText("GC_PROM_RW")).toBeInTheDocument();
  expect(getByText("https://metrics.example.com/api/prom/push")).toBeInTheDocument();
  expect(getByText("GC_ORG_ID")).toBeInTheDocument();
  expect(getByText("12345")).toBeInTheDocument();
});

test("secret field shows '● set' chip when configured and NEVER renders the value", () => {
  const store = fakeStore({ config: FAKE_CONFIG });
  const { getByTestId } = renderConfig(store);
  const chip = getByTestId("secret-chip-GC_TOKEN");
  expect(chip.textContent).toBe("● set");
});

test("secret field shows '○ not set' chip when not configured", () => {
  const store = fakeStore({ config: FAKE_CONFIG });
  const { getByTestId } = renderConfig(store);
  const chip = getByTestId("secret-chip-GC_UNUSED_SECRET");
  expect(chip).toBeInTheDocument();
  expect(chip.textContent).toBe("○ not set");
});

test("secret field with a hypothetical non-empty value does NOT render the value string", () => {
  const configWithLeakCanary: ConfigView = {
    groups: [{
      title: "Security",
      fields: [
        // Even if value were somehow populated on the wire, we must never render it
        { key: "CANARY_SECRET", value: "super-secret-sentinel-value", secret: true, configured: true },
      ],
    }],
  };
  const store = fakeStore({ config: configWithLeakCanary });
  const { queryByText } = renderConfig(store);
  // The sentinel value must NOT appear anywhere in the rendered DOM
  expect(queryByText("super-secret-sentinel-value")).not.toBeInTheDocument();
});

// ── filter tests ─────────────────────────────────────────────────────────────

test("accessible names: filter input narrows visible rows by key substring", async () => {
  const store = fakeStore({ config: FAKE_CONFIG });
  const { getByRole, getByTestId, queryByTestId } = renderConfig(store);
  const filterInput = getByRole("textbox", { name: "Filter config by key or value" });

  // Before filtering: all rows visible
  expect(getByTestId("cfg-row-GC_PROM_RW")).toBeInTheDocument();
  expect(getByTestId("cfg-row-GC_TOKEN")).toBeInTheDocument();
  expect(getByTestId("cfg-row-GC_ORG_ID")).toBeInTheDocument();

  // Type a substring that matches only GC_PROM_RW and GC_TOKEN (both contain "GC_")
  // but also matches all. Use "PROM" to narrow to just one row.
  fireEvent.input(filterInput, { target: { value: "PROM" } });

  expect(getByTestId("cfg-row-GC_PROM_RW")).toBeInTheDocument();
  expect(queryByTestId("cfg-row-GC_TOKEN")).not.toBeInTheDocument();
  expect(queryByTestId("cfg-row-GC_ORG_ID")).not.toBeInTheDocument();

  const clear = getByRole("button", { name: "Clear filter" });
  expect(clear).toHaveAttribute("type", "button");
  await userEvent.click(clear);
  expect(filterInput).toHaveValue("");
  expect(queryByTestId("cfg-row-GC_ORG_ID")).toBeInTheDocument();
});

test("filter input narrows rows by value substring", () => {
  const store = fakeStore({ config: FAKE_CONFIG });
  const { getByTestId, queryByTestId } = renderConfig(store);
  const filterInput = getByTestId("config-filter") as HTMLInputElement;

  // Filter by value substring "12345" — matches GC_ORG_ID
  fireEvent.input(filterInput, { target: { value: "12345" } });

  expect(getByTestId("cfg-row-GC_ORG_ID")).toBeInTheDocument();
  expect(queryByTestId("cfg-row-GC_PROM_RW")).not.toBeInTheDocument();
});

test("filter hides all rows when no match", () => {
  const store = fakeStore({ config: FAKE_CONFIG });
  const { getByTestId, queryByTestId } = renderConfig(store);
  const filterInput = getByTestId("config-filter") as HTMLInputElement;

  fireEvent.input(filterInput, { target: { value: "NOMATCH_XYZ" } });

  // All rows absent
  expect(queryByTestId("cfg-row-GC_PROM_RW")).not.toBeInTheDocument();
  expect(queryByTestId("cfg-row-GC_TOKEN")).not.toBeInTheDocument();
  expect(queryByTestId("cfg-row-GC_ORG_ID")).not.toBeInTheDocument();
});

test("keyboard: sort grouped config rows without losing focus", async () => {
  const user = userEvent.setup();
  const { getAllByRole, getByTestId } = renderConfig(fakeStore({ config: FAKE_CONFIG }));
  const metrics = within(getAllByRole("table")[0]);
  const keys = () => metrics.getAllByTestId(/^cfg-row-/).map((row) => row.firstElementChild?.textContent);

  getByTestId("config-filter").focus();
  await user.tab();
  const key = metrics.getByRole("button", { name: "key" });
  expect(key).toHaveFocus();
  expect(key.closest("th")).toHaveAttribute("aria-sort", "ascending");
  expect(keys()).toEqual(["GC_ORG_ID", "GC_PROM_RW", "GC_TOKEN"]);

  await user.keyboard("{Enter}");
  expect(key).toHaveFocus();
  expect(key.closest("th")).toHaveAttribute("aria-sort", "descending");
  expect(keys()).toEqual(["GC_TOKEN", "GC_PROM_RW", "GC_ORG_ID"]);

  await user.keyboard(" ");
  expect(key.closest("th")).toHaveAttribute("aria-sort", "ascending");
  expect(keys()).toEqual(["GC_ORG_ID", "GC_PROM_RW", "GC_TOKEN"]);

  await user.tab();
  const value = metrics.getByRole("button", { name: "value" });
  expect(value).toHaveFocus();
  await user.keyboard("{Enter}");
  expect(value.closest("th")).toHaveAttribute("aria-sort", "ascending");
  expect(key.closest("th")).not.toHaveAttribute("aria-sort");
});
