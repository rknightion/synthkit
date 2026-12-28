import { test, expect, vi } from "vitest";
import { render } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { ConfirmButton } from "./ConfirmDialog";

test("fires onConfirm only after confirming", async () => {
  const onConfirm = vi.fn();
  const { getByText, queryByText, getByRole } = render(() => (
    <ConfirmButton label="Disable" message="Disable blueprint X?" onConfirm={onConfirm} />
  ));
  await userEvent.click(getByText("Disable"));
  expect(getByText("Disable blueprint X?")).toBeInTheDocument();
  expect(getByRole("dialog")).toHaveAccessibleName("Disable blueprint X?");
  await userEvent.click(getByText("Confirm"));
  expect(onConfirm).toHaveBeenCalledOnce();
  expect(queryByText("Disable blueprint X?")).not.toBeInTheDocument();
});

test("Cancel does not fire onConfirm and closes", async () => {
  const onConfirm = vi.fn();
  const { getByText, queryByText } = render(() => (
    <ConfirmButton label="Disable" message="Disable blueprint X?" onConfirm={onConfirm} />
  ));
  await userEvent.click(getByText("Disable"));
  expect(getByText("Disable blueprint X?")).toBeInTheDocument();
  await userEvent.click(getByText("Cancel"));
  expect(onConfirm).not.toHaveBeenCalled();
  expect(queryByText("Disable blueprint X?")).not.toBeInTheDocument();
  expect(getByText("Disable")).toHaveFocus();
});

test("modal focus wraps confirmation controls and returns to the invoker on Escape", async () => {
  const user = userEvent.setup();
  const onConfirm = vi.fn();
  const { getByRole, queryByRole } = render(() => (
    <>
      <ConfirmButton label="Disable" message="Disable blueprint X?" onConfirm={onConfirm} />
      <button type="button">Another action</button>
    </>
  ));
  const trigger = getByRole("button", { name: "Disable" });
  await user.tab();
  expect(trigger).toHaveFocus();
  await user.keyboard("{Enter}");

  const cancel = getByRole("button", { name: "Cancel" });
  const confirm = getByRole("button", { name: "Confirm" });
  expect(cancel, "Confirmation should initially focus Cancel").toHaveFocus();
  await user.tab({ shift: true });
  expect(confirm).toHaveFocus();
  await user.tab();
  expect(cancel).toHaveFocus();
  await user.tab();
  expect(confirm).toHaveFocus();

  await user.keyboard("{Escape}");
  expect(queryByRole("dialog")).not.toBeInTheDocument();
  expect(onConfirm).not.toHaveBeenCalled();
  expect(trigger).toHaveFocus();
});
