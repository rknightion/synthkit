import { test, expect, vi } from "vitest";
import { render, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route } from "@solidjs/router";
import { Xray } from "./Xray";
import { StoreProvider, type ControlStore, type Snapshot } from "../store/store";
import type { InventoryReport } from "../api/types";

function fakeStore(state: Partial<Snapshot>): ControlStore {
  return {
    state: { loading: false, errors: {}, ...state } as Snapshot,
    refresh: async () => {},
    start: () => {},
    stop: () => {},
  };
}

function renderXray(store: ControlStore) {
  return render(() => (
    <StoreProvider store={store}>
      <MemoryRouter>
        <Route path="/" component={Xray} />
      </MemoryRouter>
    </StoreProvider>
  ));
}

// Realistic inventory snapshot used across tests.
const FAKE_INVENTORY: InventoryReport = {
  totals: {
    distinct_series: 1500,
    constructs: 4,
    blueprints: 2,
  },
  blueprints: [
    {
      blueprint: "acme",
      distinct_series: 1200,
      metric_names: 18,
      label_keys: 6,
      constructs: [
        {
          kind: "ec2",
          name: "web",
          identity: { scope: "blueprint", labels: { blueprint: "acme" } },
          distinct_series: 800,
          capped: false,
          metric_names: ["aws_ec2_cpu_utilization", "aws_ec2_network_in"],
          metric_label_keys: ["instance_id", "region"],
          log_sources: ["syslog"],
          log_label_keys: ["level"],
          span_services: ["web-service"],
          span_names: ["GET /api"],
          span_attr_keys: ["http.method", "http.status_code"],
        },
        {
          kind: "rds",
          name: "db",
          distinct_series: 400,
          capped: true,
          metric_names: ["aws_rds_cpu_utilization"],
          metric_label_keys: ["db_instance_id"],
          log_sources: [],
          span_services: [],
          span_attr_keys: [],
        },
      ],
    },
    {
      blueprint: "beta",
      distinct_series: 300,
      metric_names: 5,
      label_keys: 3,
      constructs: [
        {
          kind: "k8s_cluster",
          name: "prod",
          identity: { scope: "substrate", labels: { cluster: "acme-prod" } },
          distinct_series: 300,
          capped: false,
          metric_names: ["kube_pod_status_phase"],
          metric_label_keys: ["cluster", "namespace"],
        },
      ],
    },
  ],
};

// ── distinct state tests ─────────────────────────────────────────────────────

test("console accessibility: exposes loading as a status", () => {
  const store = fakeStore({ loading: true });
  const { getByRole, getByTestId, queryByTestId } = renderXray(store);
  expect(getByTestId("xray-loading")).toBeInTheDocument();
  expect(getByRole("status")).toContainElement(getByTestId("xray-loading"));
  expect(queryByTestId("xray-empty")).not.toBeInTheDocument();
  expect(queryByTestId("xray-error")).not.toBeInTheDocument();
});

test("console accessibility: announces a failed inventory fetch", () => {
  const store = fakeStore({ loading: false, errors: { inventory: "connection refused" } });
  const { getByRole, getByTestId, queryByTestId } = renderXray(store);
  const errNode = getByTestId("xray-error");
  expect(getByRole("alert")).toContainElement(errNode);
  expect(errNode).toBeInTheDocument();
  expect(errNode.textContent).toContain("connection refused");
  expect(queryByTestId("xray-loading")).not.toBeInTheDocument();
  expect(queryByTestId("xray-empty")).not.toBeInTheDocument();
});

test("shows empty state when no inventory data yet", () => {
  const store = fakeStore({
    inventory: { blueprints: [], totals: { distinct_series: 0, constructs: 0, blueprints: 0 } },
  });
  const { getByTestId, queryByTestId } = renderXray(store);
  const emptyNode = getByTestId("xray-empty");
  expect(emptyNode).toBeInTheDocument();
  expect(emptyNode.textContent).toContain("No inventory data yet");
  expect(queryByTestId("xray-loading")).not.toBeInTheDocument();
  expect(queryByTestId("xray-error")).not.toBeInTheDocument();
});

// ── data state tests ─────────────────────────────────────────────────────────

test("renders a construct card from the inventory snapshot", () => {
  const store = fakeStore({ inventory: FAKE_INVENTORY });
  const { getByTestId } = renderXray(store);
  const card = getByTestId("cst-card-ec2-web");
  expect(card).toBeInTheDocument();
  expect(card.textContent).toContain("ec2");
  expect(card.textContent).toContain("web");
  expect(card.textContent).toContain("800");
});

test("renders declared query identity without inventing a blueprint selector for substrate output", () => {
  const store = fakeStore({ inventory: FAKE_INVENTORY });
  const { getByTestId } = renderXray(store);
  expect(getByTestId("identity-ec2-web").textContent).toContain("blueprint=acme");
  expect(getByTestId("identity-k8s_cluster-prod").textContent).toContain("cluster=acme-prod");
  expect(getByTestId("identity-scope-k8s_cluster-prod").textContent).toBe("substrate");
});

test("renders the metric-names drill for a construct card", () => {
  const store = fakeStore({ inventory: FAKE_INVENTORY });
  const { getByTestId } = renderXray(store);
  const card = getByTestId("cst-card-ec2-web");
  // The metric names drill for ec2/web should be inside the card
  expect(card.textContent).toContain("metric names");
  expect(card.textContent).toContain("aws_ec2_cpu_utilization");
  expect(card.textContent).toContain("aws_ec2_network_in");
});

test("keyboard: copy is a separate tab stop from the inventory disclosure", async () => {
  const user = userEvent.setup();
  const { container, getByTestId } = renderXray(fakeStore({ inventory: FAKE_INVENTORY }));
  expect(container.querySelector("summary button")).toBeNull();

  const drill = getByTestId("drill-acme:ec2:web:metric-names");
  const summary = drill.querySelector("summary");
  const copy = within(getByTestId("cst-card-ec2-web")).getByRole("button", { name: "Copy all metric names" });

  const search = within(container).getByRole("searchbox", { name: "Filter constructs" });
  await user.tab();
  expect(search).toHaveFocus();
  await user.type(search, "aws_ec2_network_in");

  for (const name of ["Capped only", "Sort by", "Clear filters", /acme.*2 constructs/]) {
    await user.tab();
    expect(document.activeElement).toHaveAccessibleName(name);
  }
  await user.tab();
  expect(summary).toHaveFocus();
  await user.tab();
  expect(copy).toHaveFocus();

  await user.keyboard(" ");
  expect(await navigator.clipboard.readText()).toBe("aws_ec2_cpu_utilization\naws_ec2_network_in");
  expect(drill).not.toHaveAttribute("open");
});

test("capped badge appears ONLY when the construct is capped", () => {
  const store = fakeStore({ inventory: FAKE_INVENTORY });
  const { getByTestId, queryByTestId } = renderXray(store);

  // rds/db has capped: true → badge present
  const cappedBadge = getByTestId("capped-badge-rds-db");
  expect(cappedBadge).toBeInTheDocument();

  // ec2/web has capped: false → badge absent
  expect(queryByTestId("capped-badge-ec2-web")).not.toBeInTheDocument();
});

test("totals panel reflects the fixture InventoryTotals", () => {
  const store = fakeStore({ inventory: FAKE_INVENTORY });
  const { getByTestId } = renderXray(store);
  const totals = getByTestId("xray-totals");
  expect(totals).toBeInTheDocument();
  // distinct_series: 1500; constructs: 4; blueprints: 2
  expect(totals.textContent).toContain("1.5k");  // 1500 → fmtNum → "1.5k"
  expect(totals.textContent).toContain("4");
  expect(totals.textContent).toContain("2");
});

test("blueprint section is rendered per blueprint", () => {
  const store = fakeStore({ inventory: FAKE_INVENTORY });
  const { getByTestId } = renderXray(store);
  expect(getByTestId("bp-section-acme")).toBeInTheDocument();
  expect(getByTestId("bp-section-beta")).toBeInTheDocument();
});

test("totals panel is absent when no blueprints loaded", () => {
  const store = fakeStore({
    inventory: { blueprints: [], totals: { distinct_series: 0, constructs: 0, blueprints: 0 } },
  });
  const { queryByTestId } = renderXray(store);
  expect(queryByTestId("xray-totals")).not.toBeInTheDocument();
});

test("puts fleet totals above the first blueprint section", () => {
  const { getByTestId } = renderXray(fakeStore({ inventory: FAKE_INVENTORY }));
  const position = getByTestId("xray-totals").compareDocumentPosition(getByTestId("bp-section-acme"));
  expect(
    Boolean(position & Node.DOCUMENT_POSITION_FOLLOWING),
    "Fleet totals should precede the first blueprint section",
  ).toBe(true);
});

test.each([
  [" BETA ", "k8s_cluster-prod"],
  ["RDS", "rds-db"],
  ["web", "ec2-web"],
  ["cluster=acme-prod", "k8s_cluster-prod"],
  ["aws_ec2_network_in", "ec2-web"],
  ["db_instance_id", "rds-db"],
  ["syslog", "ec2-web"],
  ["level", "ec2-web"],
  ["web-service", "ec2-web"],
  ["GET /api", "ec2-web"],
  ["http.status_code", "ec2-web"],
])(
  "finds a construct by %s",
  async (query, construct) => {
    const user = userEvent.setup();
    const { getByRole, getAllByTestId, getByText } = renderXray(fakeStore({ inventory: FAKE_INVENTORY }));

    await user.type(getByRole("searchbox", { name: "Filter constructs" }), query);

    expect(getAllByTestId(/^cst-card-/).map((card) => card.dataset.testid)).toEqual([
      `cst-card-${construct}`,
    ]);
    expect(getAllByTestId(/^bp-section-/)).toHaveLength(1);
    expect(getByText("1 matching construct")).toBeVisible();
  },
);

test("combines text and capped-only filters without changing fleet totals", async () => {
  const user = userEvent.setup();
  const { getByRole, getByTestId, queryByTestId, getByText } = renderXray(
    fakeStore({ inventory: FAKE_INVENTORY }),
  );
  const search = getByRole("searchbox", { name: "Filter constructs" });
  const capped = getByRole("checkbox", { name: "Capped only" });

  await user.type(search, "cpu_utilization");
  expect(getByText("2 matching constructs")).toBeVisible();
  expect(getByTestId("cst-card-ec2-web")).toBeVisible();
  expect(getByTestId("cst-card-rds-db")).toBeVisible();
  expect(queryByTestId("bp-section-beta")).not.toBeInTheDocument();

  await user.click(capped);
  expect(getByText("1 matching construct")).toBeVisible();
  expect(queryByTestId("cst-card-ec2-web")).not.toBeInTheDocument();
  expect(getByTestId("cst-card-rds-db")).toBeVisible();
  expect(getByTestId("xray-totals")).toHaveTextContent("1.5k");

  await user.click(getByRole("button", { name: "Clear filters" }));
  expect(search).toHaveValue("");
  expect(capped).not.toBeChecked();
  expect(getByTestId("bp-section-beta")).toBeVisible();
  expect(getByTestId("cst-card-ec2-web")).toBeVisible();
});

test("sorts each blueprint by name, series, or kind, keeping partial inventory", async () => {
  const user = userEvent.setup();
  const acme = FAKE_INVENTORY.blueprints[0];
  const inventory = {
    ...FAKE_INVENTORY,
    blueprints: [
      { ...acme, constructs: [...acme.constructs, { kind: "cache", name: "queue" }] },
      FAKE_INVENTORY.blueprints[1],
    ],
  };
  const { getByRole, getByTestId } = renderXray(fakeStore({ inventory }));
  const section = getByTestId("bp-section-acme");
  const sort = getByRole("combobox", { name: "Sort by" });
  const cardOrder = () => within(section).getAllByTestId(/^cst-card-/).map((card) => card.dataset.testid);
  const db = "cst-card-rds-db";
  const queue = "cst-card-cache-queue";
  const web = "cst-card-ec2-web";

  expect(cardOrder()).toEqual([db, queue, web]);

  await user.selectOptions(sort, "Series (highest first)");
  expect(cardOrder()).toEqual([web, db, queue]);
  expect(getByTestId(queue)).toHaveTextContent("0 series");
  expect(within(getByTestId(queue)).queryByRole("button")).not.toBeInTheDocument();

  await user.selectOptions(sort, "Kind");
  expect(cardOrder()).toEqual([queue, web, db]);

  await user.click(getByRole("button", { name: "Clear filters" }));
  expect(cardOrder()).toEqual([db, queue, web]);
});

test("offers a reset when filters match no constructs", async () => {
  const user = userEvent.setup();
  const { getByRole, getByTestId, queryByTestId, getByText } = renderXray(
    fakeStore({ inventory: FAKE_INVENTORY }),
  );
  const search = getByRole("searchbox", { name: "Filter constructs" });

  await user.type(search, "no such signal");

  expect(getByText("0 matching constructs")).toBeVisible();
  expect(getByText("No constructs match these filters.")).toBeVisible();
  expect(queryByTestId("xray-empty")).not.toBeInTheDocument();
  expect(queryByTestId("bp-section-acme")).not.toBeInTheDocument();
  expect(getByTestId("xray-totals")).toBeVisible();

  await user.click(getByRole("button", { name: "Reset filters" }));

  expect(search).toHaveValue("");
  expect(search).toHaveFocus();
  expect(getByTestId("bp-section-acme")).toBeVisible();
  expect(getByTestId("bp-section-beta")).toBeVisible();
});

test("collapses a blueprint with the keyboard while preserving filters and header totals", async () => {
  const user = userEvent.setup();
  const { getByRole, getByTestId, queryByTestId, getByText } = renderXray(
    fakeStore({ inventory: FAKE_INVENTORY }),
  );
  const search = getByRole("searchbox", { name: "Filter constructs" });
  await user.type(search, "cpu_utilization");

  const header = getByRole("button", { name: /acme.*1.2k series.*2 constructs.*18 metrics/ });
  expect(header).toHaveAttribute("aria-expanded", "true");
  header.focus();
  await user.keyboard("{Enter}");

  expect(header).toHaveAttribute("aria-expanded", "false");
  expect(header).toHaveFocus();
  expect(queryByTestId("cst-card-ec2-web")).not.toBeInTheDocument();
  expect(getByText("2 matching constructs")).toBeVisible();
  expect(search).toHaveValue("cpu_utilization");

  await user.clear(search);
  await user.type(search, "kube_pod");
  expect(queryByTestId("bp-section-acme")).not.toBeInTheDocument();
  expect(getByTestId("cst-card-k8s_cluster-prod")).toBeVisible();
  await user.clear(search);
  await user.type(search, "cpu_utilization");

  const restored = getByRole("button", { name: /acme.*2 constructs/ });
  expect(restored).toHaveAttribute("aria-expanded", "false");
  restored.focus();
  await user.keyboard(" ");
  expect(restored).toHaveAttribute("aria-expanded", "true");
  expect(getByTestId("cst-card-ec2-web")).toBeVisible();
  expect(queryByTestId("bp-section-beta")).not.toBeInTheDocument();
});

test("reports copy success on the activated button and then clears it", async ({ onTestFinished }) => {
  userEvent.setup(); // Install the clipboard stub before faking the feedback timer.
  const { getByTestId } = renderXray(fakeStore({ inventory: FAKE_INVENTORY }));
  const card = within(getByTestId("cst-card-ec2-web"));
  const copy = card.getByRole("button", { name: "Copy all metric names" });
  const otherCopy = card.getByRole("button", { name: "Copy all metric label keys" });

  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  onTestFinished(() => { vi.useRealTimers(); });
  copy.click();

  expect(await navigator.clipboard.readText()).toBe("aws_ec2_cpu_utilization\naws_ec2_network_in");
  expect(copy).toHaveTextContent("Copied");
  expect(otherCopy).toHaveTextContent(/^Copy$/);
  expect(getByTestId("drill-acme:ec2:web:metric-names")).not.toHaveAttribute("open");

  await vi.runOnlyPendingTimersAsync();

  expect(copy).toHaveTextContent(/^Copy$/);
});

test("reports copy failure when the clipboard rejects the write", async () => {
  const user = userEvent.setup();
  const writeText = vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("blocked"));
  try {
    const { getByTestId } = renderXray(fakeStore({ inventory: FAKE_INVENTORY }));
    const copy = within(getByTestId("cst-card-ec2-web")).getByRole("button", { name: "Copy all metric names" });

    await user.click(copy);

    expect(copy).toHaveTextContent("Copy failed");
  } finally {
    writeText.mockRestore();
  }
});

test("reports copy failure when the clipboard API is unavailable", async () => {
  const user = userEvent.setup();
  const clipboard = vi.spyOn(navigator, "clipboard", "get").mockReturnValue(undefined as unknown as Clipboard);
  try {
    const { getByTestId } = renderXray(fakeStore({ inventory: FAKE_INVENTORY }));
    const copy = within(getByTestId("cst-card-ec2-web")).getByRole("button", { name: "Copy all metric names" });

    await user.click(copy);

    expect(copy).toHaveTextContent("Copy failed");
  } finally {
    clipboard.mockRestore();
  }
});
