import { test, expect, vi, beforeEach, afterEach } from "vitest";
import { createControlStore } from "./store";
import * as client from "../api/client";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

test("refresh populates state and clears loading", async () => {
  vi.spyOn(client, "getJSON").mockResolvedValue({ volume_multiplier: 3 } as never);
  const s = createControlStore({ intervalMs: 5000 });
  await s.refresh();
  expect(s.state.state?.volume_multiplier).toBe(3);
  expect(s.state.loading).toBe(false);
});

test("a failing endpoint records an error, others still load", async () => {
  vi.spyOn(client, "getJSON").mockImplementation(async (p: string) => {
    if (p === "state") throw new client.ApiError(500, "boom");
    return {} as never;
  });
  const s = createControlStore();
  await s.refresh();
  expect(s.state.errors["state"]).toBe("boom");
  expect(s.state.loading).toBe(false); // refresh resolved despite the failed endpoint
});

test("refresh populates a multi-segment endpoint under its short key", async () => {
  vi.spyOn(client, "getJSON").mockImplementation(async (p: string) => {
    if (p === "config") return { groups: [{ title: "Sinks", fields: [] }] } as never;
    return {} as never;
  });
  const s = createControlStore();
  await s.refresh();
  // config endpoint stored under s().config
  expect(s.state.config?.groups[0].title).toBe("Sinks");
});

test("an unconfigured endpoint (404 incidents) records errors[key] without throwing", async () => {
  vi.spyOn(client, "getJSON").mockImplementation(async (p: string) => {
    if (p === "incidents") throw new client.ApiError(404, "incidents unavailable");
    return {} as never;
  });
  const s = createControlStore();
  await expect(s.refresh()).resolves.toBeUndefined(); // poll does not throw
  expect(s.state.errors["incidents"]).toBe("incidents unavailable");
  expect(s.state.loading).toBe(false);
});

test.each([
  { older: 1, newer: 2, volume: 2, error: undefined },
  { older: "old error", newer: 2, volume: 2, error: undefined },
  { older: 1, newer: "new error", volume: undefined, error: "new error" },
])("keeps refresh result $newer when $older finishes last", async ({ older, newer, volume, error }) => {
  const reply = (result: number | string) => typeof result === "number"
    ? Response.json({ volume_multiplier: result })
    : new Response(result, { status: 500 });
  const delayed = Promise.withResolvers<Response>();
  let stateReply = delayed.promise;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url) =>
    url === "/control/state" ? stateReply : Response.json({}));

  const s = createControlStore();
  const first = s.refresh();
  stateReply = Promise.resolve(reply(newer));
  await s.refresh();
  const snapshot = () => ({ volume: s.state.state?.volume_multiplier, error: s.state.errors.state });
  expect(snapshot()).toEqual({ volume, error });

  delayed.resolve(reply(older));
  await first;
  expect(snapshot()).toEqual({ volume, error });
});

test("publishes a slow read while a newer read of the same endpoint is pending", async () => {
  const earlier = Promise.withResolvers<Response>();
  const later = Promise.withResolvers<Response>();
  let stateReply = earlier.promise;
  let title = "Initial";
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url) =>
    url === "/control/state" ? stateReply : Response.json({ groups: [{ title, fields: [] }] }));

  const s = createControlStore();
  const first = s.refresh();
  stateReply = later.promise;
  title = "Updated";
  const second = s.refresh();
  await vi.waitFor(() => expect(s.state.config?.groups[0].title).toBe("Updated"));

  earlier.resolve(Response.json({ volume_multiplier: 1 }));
  await first;
  expect(s.state.state?.volume_multiplier).toBe(1);
  later.resolve(Response.json({ volume_multiplier: 2 }));
  await second;
  expect(s.state.state?.volume_multiplier).toBe(2);
});

test("polling skips a tick when shouldPause is true", async () => {
  const spy = vi.spyOn(client, "getJSON").mockResolvedValue({} as never);
  let paused = true;
  const s = createControlStore({ intervalMs: 1000, shouldPause: () => paused });
  s.start();
  await vi.advanceTimersByTimeAsync(1000);
  const whilePaused = spy.mock.calls.length;
  expect(spy.mock.calls.length).toBe(0); // paused tick was skipped, not just "fewer"
  paused = false;
  await vi.advanceTimersByTimeAsync(1000);
  expect(spy.mock.calls.length).toBeGreaterThan(whilePaused);
  s.stop();
});

test("control freshness: retains the last successful core read after a failed refresh", async () => {
  let failStatus = false;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url) => {
    if (url === "/control/incidents") return new Response(null, { status: 404 });
    if (failStatus && url === "/control/status") return new Response("Unavailable", { status: 503 });
    return Response.json({});
  });
  const store = createControlStore();
  vi.setSystemTime(1000);
  await store.refresh();
  expect(store.state).toMatchObject({ lastSuccessMs: 1000 });

  failStatus = true;
  vi.setSystemTime(2000);
  await store.refresh();
  expect(store.state).toMatchObject({ lastSuccessMs: 1000, errors: { status: "Unavailable" } });
});

test("control freshness: ignores a late success from before a newer failed core read", async () => {
  const delayed = Promise.withResolvers<Response>();
  let stateReply: () => Response | Promise<Response> = () => Response.json({ volume_multiplier: 1 });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url) =>
    url === "/control/state" ? stateReply() : Response.json({}));
  const store = createControlStore();
  vi.setSystemTime(1000);
  await store.refresh();

  stateReply = () => delayed.promise;
  const earlier = store.refresh();
  vi.setSystemTime(2000);
  stateReply = () => new Response("Unavailable", { status: 503 });
  await store.refresh();
  vi.setSystemTime(3000);
  delayed.resolve(Response.json({ volume_multiplier: 5 }));
  await earlier;
  expect(store.state).toMatchObject({
    lastSuccessMs: 1000,
    state: { volume_multiplier: 1 },
    errors: { state: "Unavailable" },
  });
});

test("console polling skips only outstanding keys and always issues explicit readback", async () => {
  const slow = Promise.withResolvers<Response>();
  let pending = true;
  const fetchSpy = vi.spyOn(globalThis, "fetch").mockImplementation(async (url) =>
    url === "/control/state" && pending ? slow.promise : Response.json({ volume_multiplier: 2 }));
  const count = (path: string) => fetchSpy.mock.calls.filter(([url]) => url === "/control/" + path).length;
  const store = createControlStore();
  store.start();
  try {
    const first = store.refresh();
    await vi.advanceTimersByTimeAsync(5000);
    expect(count("state")).toBe(1);
    expect(count("status")).toBe(2);
    expect(store.state.lastSuccessMs).toBeUndefined();
    expect(store.state.refreshing).toBe(true);

    pending = false;
    await store.refresh();
    expect(count("state")).toBe(2);
    expect(count("config")).toBe(2);
    const success = store.state.lastSuccessMs;
    expect(success).toBe(Date.now());
    await vi.advanceTimersByTimeAsync(5000);
    expect(count("state")).toBe(2);
    expect(count("status")).toBe(4);
    expect(store.state.lastSuccessMs).toBe(success);
    slow.resolve(Response.json({ volume_multiplier: 1 }));
    await first;
    expect(store.state.state?.volume_multiplier).toBe(2);
    await vi.advanceTimersByTimeAsync(5000);
    expect(count("state")).toBe(3);
    expect(store.state.lastSuccessMs).toBe(Date.now());
  } finally {
    store.stop();
  }
});
