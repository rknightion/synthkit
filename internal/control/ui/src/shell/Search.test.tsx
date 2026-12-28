import { test, expect, vi } from "vitest";
import { render, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route } from "@solidjs/router";
import { createSignal, type JSX } from "solid-js";
import { StoreProvider, type ControlStore } from "../store/store";
import { ConfirmDialog } from "./ConfirmDialog";
import { Search } from "./Search";
import { TopBar } from "./TopBar";

function renderSearch(extra?: () => JSX.Element) {
  const store: ControlStore = {
    state: {
      loading: false,
      errors: {},
      inventory: {
        blueprints: ["alpha", "bravo"].map((blueprint) => ({
          blueprint, distinct_series: 0, metric_names: 0, label_keys: 0, constructs: [],
        })),
        totals: { distinct_series: 0, constructs: 0, blueprints: 2 },
      },
    },
    refresh: async () => {},
    start: () => {},
    stop: () => {},
  };
  return render(() => (
    <StoreProvider store={store}>
      <MemoryRouter root={(props) => <><TopBar /><Search />{extra?.()}{props.children}</>}>
        <Route path="/" component={() => <h1>Overview</h1>} />
        <Route path="/bp/bravo" component={() => <h1>Bravo blueprint</h1>} />
      </MemoryRouter>
    </StoreProvider>
  ));
}

test("modal focus keeps Tab in Search and returns to the Search button on Escape", async () => {
  const user = userEvent.setup();
  const page = renderSearch();
  const trigger = page.getByRole("button", { name: "Search" });
  await user.click(trigger);

  const dialog = page.getByRole("dialog", { name: "Quick search" });
  const input = within(dialog).getByRole("combobox");
  expect(input).toHaveFocus();
  await user.tab();
  expect(input, "Tab should stay on the Search input").toHaveFocus();
  await user.tab({ shift: true });
  expect(input).toHaveFocus();

  await user.keyboard("{Escape}");
  expect(dialog).not.toBeInTheDocument();
  expect(trigger).toHaveFocus();
});

test("accessible names: the Search combobox stays expanded while the empty listbox is shown", async () => {
  const user = userEvent.setup();
  const page = renderSearch();
  await user.click(page.getByRole("button", { name: "Search" }));

  const box = within(page.getByRole("dialog", { name: "Quick search" }));
  const input = box.getByRole("combobox", {
    name: "Search blueprints, kinds, constructs, config, and metrics",
    expanded: true,
  });
  await user.type(input, "unmatched query");
  expect(box.getByRole("listbox")).toBeVisible();
  expect(box.queryByRole("option")).not.toBeInTheDocument();
  expect(input).toHaveAttribute("aria-expanded", "true");
});

test("modal focus gives Escape to the confirmation when Search is also open", async () => {
  const user = userEvent.setup();
  const [confirmOpen, setConfirmOpen] = createSignal(false);
  const closeConfirm = () => setConfirmOpen(false);
  const page = renderSearch(() => (
    <ConfirmDialog open={confirmOpen()} message="Disable blueprint X?"
      onConfirm={closeConfirm} onCancel={closeConfirm} />
  ));
  await user.click(page.getByRole("button", { name: "Search" }));
  const search = page.getByRole("dialog", { name: "Quick search" });
  setConfirmOpen(true);
  const confirmation = page.getByRole("dialog", { name: "Disable blueprint X?" });
  within(confirmation).getByRole("button", { name: "Cancel" }).focus();

  await user.keyboard("{Escape}");
  expect(search, "Escape in confirmation should leave Search open").toBeInTheDocument();
  expect(confirmation).not.toBeInTheDocument();
  expect(within(search).getByRole("combobox")).toHaveFocus();
});

test("modal focus preserves Search shortcut and keyboard result navigation", async () => {
  const user = userEvent.setup();
  vi.spyOn(window, "scrollTo").mockImplementation(() => {});
  const page = renderSearch();
  const trigger = page.getByRole("button", { name: "Refresh control state" });
  trigger.focus();
  await user.keyboard("{Control>}k{/Control}");

  const dialog = page.getByRole("dialog", { name: "Quick search" });
  const input = within(dialog).getByRole("combobox");
  expect(input).toHaveFocus();
  await user.keyboard("{Escape}");
  expect(trigger).toHaveFocus();

  await user.keyboard("{Meta>}k{/Meta}");
  expect(page.getByRole("combobox")).toHaveFocus();
  await user.keyboard("{ArrowDown}{ArrowDown}{ArrowUp}");
  expect(page.getByRole("option", { name: /alpha/, selected: true })).toBeInTheDocument();
  await user.keyboard("{ArrowDown}{Enter}");
  expect(await page.findByRole("heading", { name: "Bravo blueprint" })).toBeInTheDocument();
  expect(page.queryByRole("dialog")).not.toBeInTheDocument();
});
