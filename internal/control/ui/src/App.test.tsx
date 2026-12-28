import { afterEach, beforeEach, test, expect, vi } from "vitest";
import { render, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import App from "./App";

const liveSnapshot = {
  state: { volume_multiplier: 1, active_scenarios: [], failures: {}, scaling: {}, disabled_blueprints: [], disabled_constructs: [], disabled_kinds: [], span_metrics_blueprints: [] },
  status: { sinks: [], queues: [], by_blueprint: {}, persist: { last_ok_ms: 0, last_error_ms: 0, last_error: "" }, dry_run: false },
  inventory: { blueprints: [{ blueprint: "alpha", distinct_series: 1, metric_names: 1, label_keys: 1, constructs: [] }], totals: { distinct_series: 1, constructs: 0, blueprints: 1 } },
  health: { process: { goroutines: 1, heap_bytes: 1, gc_count: 0 }, blueprints: [], constructs: [] },
  diagnostics: [],
  schema: { modes: [], targets: [], scenarios: [], constructs: [], kinds: [], volume_multiplier: { key: "volume_multiplier", type: "number", help: "", default: 1 } },
  config: { groups: [] },
  incidents: [],
  pending: { added: [], removed: [], changed: [], restart: false },
  staged: [],
  sources: [],
} as const;

beforeEach(() => {
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), window.location.origin).pathname;
    const key = path.split("/").at(-1)!;
    const data = key === "pending" ? liveSnapshot.pending
      : key === "staged" ? liveSnapshot.staged
      : key === "sources" ? liveSnapshot.sources
      : liveSnapshot[key as keyof typeof liveSnapshot] ?? {};
    return new Response(JSON.stringify(data), { status: 200, headers: { "Content-Type": "application/json" } });
  }));
});

afterEach(() => {
  vi.unstubAllGlobals();
  document.title = "";
  document.querySelector("base")?.remove();
  document.querySelector('meta[name="control-api-prefix"]')?.remove();
  window.history.replaceState({}, "", "/");
});

// The shell renders and the "/" Overview route mounts. App owns its own Router
// (base derived from server-injected <base>, absent in dev), the StoreProvider,
// and the lifecycle in onMount — this proves the frame composes end-to-end.
test("renders the shell and mounts the Overview route at /", () => {
  const { getByRole } = render(() => <App />);
  // Rail brand is present (shell rendered).
  expect(getByRole("complementary")).toBeInTheDocument(); // <aside class="rail">
  // Overview view mounted at "/" (the view heading, not the nav link).
  expect(getByRole("heading", { name: "Overview", level: 1 })).toBeInTheDocument();
});

test("prefixed deep links render and DOM navigation/assets/API stay under prefix", async () => {
  const base = document.createElement("base");
  base.href = "/x/y/control/ui/";
  document.head.append(base);
  const meta = document.createElement("meta");
  meta.name = "control-api-prefix";
  meta.content = "/x/y/control/";
  document.head.append(meta);
  window.history.replaceState({}, "", "/x/y/control/ui/config");
  const page = render(() => <App />);
  expect(await page.findByRole("heading", { name: "Config", level: 1 })).toBeInTheDocument();
  expect(page.getByText("control / config")).toBeInTheDocument();
  const overview = page.getByRole("link", { name: /Overview/ });
  // Solid Router canonicalizes the root link without the trailing slash;
  // the server's tested redirect canonicalizes full-page navigation.
  expect(overview.getAttribute("href")).toBe("/x/y/control/ui");
  expect(vi.mocked(fetch).mock.calls.every(([url]) => String(url).startsWith("/x/y/control/"))).toBe(true);
  const script = document.createElement("script");
  script.src = "./assets/app.js";
  expect(new URL(script.src).pathname).toBe("/x/y/control/ui/assets/app.js");
  page.unmount();
});

test.each([
  { mount: "root", prefix: "" },
  { mount: "prefixed base", prefix: "/x/y/control/ui" },
])("offers a route back to Overview for an unknown route at the $mount", ({ prefix }) => {
  if (prefix) {
    const base = document.createElement("base");
    base.href = `${prefix}/`;
    document.head.append(base);
  }
  window.history.replaceState({}, "", `${prefix}/does-not-exist/nested`);

  const page = render(() => <App />);
  const pane = within(page.getByRole("main"));
  expect(pane.getByRole("heading", { name: "Page not found", level: 1 })).toBeInTheDocument();
  expect(pane.getByRole("link", { name: "Back to Overview" })).toHaveAttribute("href", prefix || "/");
});

test.each([
  ["/", /Overview/],
  ["/config", /Config/],
  ["/health", /Health/],
  ["/xray", /X-ray/],
  ["/global", /Global controls/],
  ["/bp/alpha", /alpha/],
  ["/incidents", /Incidents/],
  ["/schema", /Blueprint schema/],
  ["/blueprints", /Custom blueprints/],
])("console accessibility: titles the direct %s route", async (path, heading) => {
  window.history.pushState({}, "", path);
  const page = render(() => <App />);
  expect(await page.findByRole("heading", { name: heading, level: 1 })).toBeInTheDocument();
  expect(document.title).toMatch(heading);
  expect(fetch).toHaveBeenCalled();
  page.unmount();
});

test("console accessibility: skip navigation on a prefixed deep link", async () => {
  const user = userEvent.setup();
  const base = document.createElement("base");
  base.href = "/x/y/control/ui/";
  document.head.append(base);
  const path = "/x/y/control/ui/config?source=fixture";
  window.history.replaceState({}, "", path);
  const page = render(() => <App />);
  const main = page.getByRole("main");
  await within(main).findByRole("textbox", { name: /filter/i });

  await user.tab();
  const skip = page.getByRole("link", { name: "Skip to main content" });
  expect(skip).toHaveFocus();
  expect(main).toHaveAttribute("id", "main-content");
  const target = new URL((skip as HTMLAnchorElement).href);
  expect(target.pathname + target.search + target.hash).toBe(path + "#main-content");
  await user.keyboard("{Enter}");
  expect(main).toHaveFocus();
  expect(location.pathname + location.search).toBe(path);

  await user.tab();
  expect(within(main).getByRole("button", { name: "Test connections" })).toHaveFocus();
  await user.tab();
  expect(within(main).getByRole("textbox", { name: /filter/i })).toHaveFocus();
});

test("console accessibility: updates the document title on shell navigation", async () => {
  const user = userEvent.setup();
  const page = render(() => <App />);
  const nav = within(page.getByRole("navigation"));
  await user.click(nav.getByRole("link", { name: "Health" }));
  expect(document.title).toMatch(/Health/);

  await user.click(await nav.findByRole("link", { name: "alpha" }));
  expect(document.title).toMatch(/alpha/);
});

test("console accessibility: preserves the footer landmark and its live status", () => {
  const page = render(() => <App />);
  const footer = page.getByRole("contentinfo");
  expect(within(footer).getByRole("status")).toHaveTextContent(/control token/);
});

test.each([
  { path: "/global", sections: ["Master volume", /^Blueprints/, /^Span-metrics emission/, /^Construct kinds/] },
  { path: "/bp/alpha", sections: ["Live service scaling", /^Constructs/, /^Blueprint/] },
])("console accessibility: exposes section headings on $path", async ({ path, sections }) => {
  window.history.replaceState({}, "", path);
  const page = render(() => <App />);
  const main = within(page.getByRole("main"));
  for (const name of sections) {
    expect(await main.findByRole("heading", { name, level: 2 })).toBeInTheDocument();
  }
  const headings = main.getAllByRole("heading");
  expect(headings[0].tagName).toBe("H1");
  for (const [i, heading] of headings.entries()) {
    if (i > 0) expect(Number(heading.tagName[1])).toBeLessThanOrEqual(Number(headings[i - 1].tagName[1]) + 1);
  }
});

function takeReads() {
  const reads = vi.mocked(fetch).mock.calls.map(([url]) => String(url).replace(/^\/control\//, ""));
  vi.mocked(fetch).mockClear();
  return reads.sort();
}

test.each([
  { route: "/", active: ["health", "inventory"] },
  { route: "/config", active: [] },
  { route: "/health", active: ["health"] },
  { route: "/xray", active: ["inventory"] },
  { route: "/global", active: ["schema"] },
  { route: "/bp/alpha", active: ["graph2otel/areas", "health", "inventory", "schema"] },
  { route: "/incidents", active: ["incidents", "schema"] },
  { route: "/schema", active: [] },
  { route: "/blueprints", active: ["blueprints/pending", "blueprints/staged", "blueprints/sources"] },
  { route: "/missing", active: [] },
])("console polling on a prefixed $route deep link", async ({ route, active }) => {
  vi.useFakeTimers();
  const base = document.createElement("base");
  base.href = "/example/ui/";
  document.head.append(base);
  window.history.replaceState({}, "", "/example/ui" + route);
  const page = render(() => <App />);
  try {
    const core = ["state", "status"];
    const shared = ["inventory", "schema"];
    const boot = new Set([...core, ...shared, "config", "diagnostics", ...active]);
    if (route === "/schema") boot.add("blueprint-schema");
    await vi.advanceTimersByTimeAsync(0);
    expect(takeReads()).toEqual([...boot].sort());
    expect(within(page.getByRole("navigation")).getByRole("link", { name: "alpha" })).toBeVisible();

    for (let tick = 1; tick <= 6; tick++) {
      await vi.advanceTimersByTimeAsync(5000);
      const due = new Set([...core, ...active, ...(tick === 6 ? shared : [])]);
      expect(takeReads()).toEqual([...due].sort());
    }
    page.getByRole("button", { name: "Refresh control state" }).click();
    await vi.advanceTimersByTimeAsync(0);
    expect(takeReads()).toEqual([
      ...core, ...shared, "config", "diagnostics", "health", "incidents", "graph2otel/areas",
      "blueprints/pending", "blueprints/staged", "blueprints/sources",
    ].sort());
  } finally {
    page.unmount();
    vi.useRealTimers();
  }
});

test("console polling refreshes the destination immediately on navigation", async () => {
  const user = userEvent.setup();
  window.history.replaceState({}, "", "/config");
  const page = render(() => <App />);
  const nav = within(page.getByRole("navigation"));
  await nav.findByRole("link", { name: "alpha" });
  takeReads();
  await user.click(nav.getByRole("link", { name: "Incidents" }));
  expect(takeReads()).toEqual(["incidents", "schema", "state", "status"]);
  await user.click(nav.getByRole("link", { name: "alpha" }));
  expect(takeReads()).toEqual(["graph2otel/areas", "health", "inventory", "schema", "state", "status"]);
});
