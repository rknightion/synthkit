import { afterEach, test, expect, vi } from "vitest";
import { fireEvent, render } from "@solidjs/testing-library";
import { MemoryRouter, Route } from "@solidjs/router";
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
