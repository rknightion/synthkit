import { test, expect } from "vitest";
import { render } from "@solidjs/testing-library";
import { MemoryRouter, Route, createMemoryHistory } from "@solidjs/router";
import { Blueprint } from "./Blueprint";
import { StoreProvider, type ControlStore, type Snapshot } from "../store/store";

test("metadata links are clickable only for web, mail and relative addresses", () => {
  const links = {
    web: "https://docs.example/a",
    relative: "./signals/k8s.md",
    mail: "mailto:team@example.com",
    script: "  JavaScript:void(0)",
    inline: "data:text/html,hi",
  };
  const schema = {
    blueprints: ["demo"], modes: [], targets: [], scenarios: [], constructs: [], kinds: [],
    blueprint_meta: [{ name: "demo", links, environments: [{ name: "prod", links: { env: "vbscript:x" } }] }],
  };
  const store = {
    state: { loading: false, errors: {}, schema } as unknown as Snapshot,
    refresh: async () => {}, start: () => {}, stop: () => {},
  } as ControlStore;
  const history = createMemoryHistory();
  history.set({ value: "/bp/demo" });
  const view = render(() => (
    <StoreProvider store={store}>
      <MemoryRouter history={history}>
        <Route path="/bp/:name" component={Blueprint} />
      </MemoryRouter>
    </StoreProvider>
  ));
  const hrefs = [...view.container.querySelectorAll(".bpmeta a")].map((a) => a.getAttribute("href"));
  expect(hrefs).toEqual([links.web, links.relative, links.mail]);
  // Other values stay readable as text.
  expect(view.container.textContent).toContain("data:text/html,hi");
  expect(view.container.textContent).toContain("vbscript:x");
});
