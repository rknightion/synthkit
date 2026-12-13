/* SPDX-License-Identifier: Apache-2.0 */
import { expect, test } from "vitest";
import { render } from "@solidjs/testing-library";
import { StatusWord } from "./StatusWord";

test("status labels keep their words and notes, with a different symbol for each state", () => {
  const symbols = new Set<string>();
  for (const status of ["OK", "WARN", "FAIL", "LIVE", "OFF", "QUEUED"] as const) {
    const { container, unmount } = render(() => <StatusWord status={status} note="example" />);
    expect(container.textContent).toBe(`${status} example`);
    const icon = container.querySelector(".status-word .icon");
    expect(icon).toHaveAttribute("aria-hidden", "true");
    const style = icon?.getAttribute("style");
    expect(style).toContain("--icon-src");
    symbols.add(style!);
    unmount();
  }
  expect(symbols.size).toBe(6);
});
