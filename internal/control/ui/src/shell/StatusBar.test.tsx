import { test, expect, vi } from "vitest";
import { render } from "@solidjs/testing-library";
import { createControlStore, StoreProvider } from "../store/store";
import { StatusBar } from "./StatusBar";

test("control freshness: token status follows the redacted presence field", async () => {
  const config = (configured?: boolean) => Response.json({
    groups: [
      { title: "Other", fields: [{ key: "OTHER_TOKEN", secret: true, configured: true, value: "" }] },
      { title: "Control", fields: configured === undefined ? [] : [
        { key: "CONTROL_TOKEN", secret: true, configured, value: "" },
      ] },
    ],
  });
  let configReply = () => config(false);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url) => {
    if (url === "/control/config") return configReply();
    if (url === "/control/status") return Response.json({ sinks: [] });
    return Response.json({});
  });
  const store = createControlStore();
  const { getByRole } = render(() => <StoreProvider store={store}><StatusBar /></StoreProvider>);

  expect(getByRole("status")).toHaveTextContent("control token: unknown");
  await store.refresh();
  expect(getByRole("status")).toHaveTextContent("control token: not set");

  configReply = () => config(true);
  await store.refresh();
  expect(getByRole("status")).toHaveTextContent("control token: configured");

  configReply = () => new Response("Unavailable", { status: 503 });
  await store.refresh();
  expect(getByRole("status")).toHaveTextContent("control token: unknown");

  configReply = () => config();
  await store.refresh();
  expect(getByRole("status")).toHaveTextContent("control token: unknown");
});
