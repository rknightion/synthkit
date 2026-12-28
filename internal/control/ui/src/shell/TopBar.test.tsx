import { afterEach, test, expect, vi } from "vitest";
import { fireEvent, render, waitFor, within } from "@solidjs/testing-library";
import { MemoryRouter, Route } from "@solidjs/router";
import type { State } from "../api/types";
import { createControlStore, StoreProvider, type ControlStore } from "../store/store";
import { TopBar } from "./TopBar";

function renderTopBar(store: ControlStore) {
  return render(() => (
    <StoreProvider store={store}>
      <MemoryRouter root={(props) => <><TopBar />{props.children}</>}>
        <Route path="/" component={() => <h1>Overview</h1>} />
      </MemoryRouter>
    </StoreProvider>
  ));
}

afterEach(() => vi.useRealTimers());

test.each(["state", "status"])("control freshness: reports failed %s and recovers", async (endpoint) => {
  vi.useFakeTimers();
  let fail = false;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url) => {
    if (url === "/control/incidents") return new Response(null, { status: 404 });
    if (fail && url === `/control/${endpoint}`) return new Response("Unavailable", { status: 503 });
    return Response.json({});
  });
  const store = createControlStore();
  const { getByText } = renderTopBar(store);
  await store.refresh();
  const pollLabel = () => getByText(/^(Polled|Poll failed)/i);
  expect(pollLabel()).toHaveTextContent(/^Polled/i);

  fail = true;
  await store.refresh();
  expect(pollLabel()).toHaveTextContent("Poll failed");

  fail = false;
  await store.refresh();
  expect(pollLabel()).toHaveTextContent("Polled now");
});

test("control freshness: manual refresh restarts the age after core readback", async () => {
  vi.useFakeTimers();
  const status = Promise.withResolvers<Response>();
  let delayStatus = false;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url) =>
    delayStatus && url === "/control/status" ? status.promise : Response.json({}));
  const store = createControlStore();
  const { getByText, getByRole, unmount } = renderTopBar(store);
  const pollLabel = () => getByText(/^(Polled|Refreshing)/i);
  await store.refresh();

  await vi.advanceTimersByTimeAsync(3000);
  expect(pollLabel()).toHaveTextContent("Polled 3s ago");
  delayStatus = true;
  fireEvent.click(getByRole("button", { name: "Refresh control state" }));
  expect(pollLabel()).toHaveTextContent("Refreshing");
  status.resolve(Response.json({}));
  await vi.advanceTimersByTimeAsync(0);
  expect(pollLabel()).toHaveTextContent("Polled now");

  unmount();
  expect(vi.getTimerCount()).toBe(0);
});

test("halt faults appears after activation and waits for state readback", async () => {
  const settings: Partial<State> = {
    volume_multiplier: 2,
    disabled_blueprints: ["demo"],
    failures: { inactive: { enabled: false, intensity: 0.4, scope: "" } },
    active_scenarios: [],
    runtime_incidents: [{
      id: "scheduled", blueprint: "demo", mode: "latency_spike",
      target: "", at: "12:00", for: "15m", intensity: 0.7,
    }],
  };
  const activeState = {
    ...settings,
    failures: { ...settings.failures, live: { enabled: true, intensity: 0.8, scope: "" } },
    active_scenarios: ["demo/drill"],
  };
  let state = settings;
  let rechecking = false;
  const haltResponse = Promise.withResolvers<Response>();
  const readback = Promise.withResolvers<Response>();
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (url, init) => {
    if (url === "/control/faults/halt" && init?.method === "POST") {
      return haltResponse.promise;
    }
    if (init?.method === "POST") throw new Error(`Unexpected mutation ${url}`);
    if (url === "/control/state") return rechecking ? readback.promise : Response.json(state);
    return Response.json({});
  });
  const store = createControlStore();
  const page = renderTopBar(store);
  const haltButton = () => page.queryByRole("button", { name: "Halt faults" });
  await store.refresh();
  expect(haltButton()).not.toBeInTheDocument();

  state = activeState;
  await store.refresh();
  fireEvent.click(page.getByRole("button", { name: "Halt faults" }));
  const dialog = page.getByRole("dialog", { name: "Halt 2 live faults?" });
  expect(fetch.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false);
  fireEvent.click(within(dialog).getByRole("button", { name: "Halt faults" }));
  expect(page.getByRole("button", { name: "Halting faults…" })).toBeDisabled();

  rechecking = true;
  haltResponse.resolve(Response.json(settings));
  await page.findByText("Refreshing");
  expect(haltButton()).toBeInTheDocument();
  readback.resolve(Response.json(settings));
  await waitFor(() => expect(haltButton()).not.toBeInTheDocument());
  expect(fetch.mock.calls.filter(([, init]) => init?.method === "POST").map(([url]) => url))
    .toEqual(["/control/faults/halt"]);
});

test("halt faults reports a refused request and leaves the active action available", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url, init) => {
    if (init?.method === "POST") return new Response("State unavailable", { status: 503 });
    if (url === "/control/state") return Response.json({ active_scenarios: ["demo/drill"] });
    return Response.json({});
  });
  const store = createControlStore();
  const page = renderTopBar(store);
  await store.refresh();
  fireEvent.click(page.getByRole("button", { name: "Halt faults" }));
  const dialog = page.getByRole("dialog", { name: "Halt 1 live fault?" });
  fireEvent.click(within(dialog).getByRole("button", { name: "Halt faults" }));

  expect(await page.findByRole("alert")).toHaveTextContent("State unavailable");
  expect(page.getByRole("button", { name: "Halt faults" })).toBeEnabled();
});
