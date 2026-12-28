import { test, expect } from "vitest";
import { render } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { ThemeToggle } from "./ThemeToggle";

test("accessible names: Dark mode exposes its pressed state as the theme changes", async () => {
  document.documentElement.setAttribute("data-theme", "dark");
  const { getByRole } = render(() => <ThemeToggle />);
  const button = getByRole("button", { name: "Dark mode", pressed: true });
  await userEvent.click(button);
  expect(document.documentElement.getAttribute("data-theme")).toBe("light");
  expect(getByRole("button", { name: "Dark mode", pressed: false })).toBe(button);

  await userEvent.click(button);
  expect(document.documentElement.getAttribute("data-theme")).toBe("dark");
  expect(getByRole("button", { name: "Dark mode", pressed: true })).toBe(button);
});
