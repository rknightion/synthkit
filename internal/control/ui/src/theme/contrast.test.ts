import { expect, test } from "vitest";

// Read the shared palette and view rules directly. jsdom does not render these colours.
declare const process: { getBuiltinModule(id: "node:fs"): { readFileSync(path: string, encoding: "utf8"): string } };
const here = (import.meta as unknown as { dirname: string }).dirname;
const read = (path: string) => process.getBuiltinModule("node:fs").readFileSync(`${here}/${path}`, "utf8");
const orbit = read("../../design-tokens/tokens.css");
const consoleCSS = read("tokens.css");
const status = read("../shell/Status.tsx");
const incidents = read("../views/Incidents.tsx");
const blueprint = read("../views/Blueprint.tsx");
const config = read("../views/Config.tsx");
const global = read("../views/Global.tsx");
const health = read("../views/Health.tsx");

function rule(css: string, selector: string): string {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return css.match(new RegExp(`(?:^|[},\\s])${escaped}\\s*\\{([^}]*)\\}`))?.[1] ?? "";
}

function value(body: string, property: string): string {
  return body.match(new RegExp(`(?:^|;)\\s*${property}:\\s*([^;]+)`))?.[1].trim() ?? "";
}

// WCAG 2.2 relative luminance for sRGB. Compare the unrounded ratio to the threshold.
function luminance(hex: string): number {
  expect(hex).toMatch(/^#(?:[\da-f]{3}|[\da-f]{6})$/i);
  const digits = hex.slice(1);
  const channels = digits.length === 3 ? [...digits].map((d) => d + d) : digits.match(/../g)!;
  const [r, g, b] = channels.map((pair) => {
    const srgb = parseInt(pair, 16) / 255;
    return srgb <= 0.04045 ? srgb / 12.92 : ((srgb + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

test.each([
  ["light", ':root[data-theme="light"]'],
  ["system dark", ":root:not([data-theme])"],
  ["explicit dark", ':root[data-theme="dark"]'],
])("console contrast: %s text and input boundaries", (_theme, override) => {
  const palette = [rule(consoleCSS, override), rule(orbit, override), rule(consoleCSS, ":root"), rule(orbit, ":root")];
  function resolve(colour: string): string {
    const token = colour.match(/^var\((--[\w-]+)\)$/)?.[1];
    if (!token) return colour;
    const declaration = palette.map((body) => value(body, token)).find(Boolean);
    expect(declaration, `definition of ${token}`).toBeDefined();
    return resolve(declaration!);
  }

  function check(label: string, foreground: string, background: string, minimum: number) {
    const a = luminance(resolve(foreground));
    const b = luminance(resolve(background));
    const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    expect.soft(ratio, `${label} contrast`).toBeGreaterThanOrEqual(minimum);
  }

  for (const [label, body, surrounding] of [
    ["dry-run badge", rule(status, ".status-panel .ph .badge"), ""],
    ["active scenario action", rule(incidents, ".pc.on .pc-btn"), ""],
    ["declared timeline band", rule(incidents, ".inc-band.declared"), ""],
    ["runtime timeline band", rule(consoleCSS, ".pane .inc-band.runtime") || rule(incidents, ".inc-band.runtime"), ""],
    ["empty config value", rule(config, ".empty-val"), "var(--panel2)"],
    ["empty config value on hover", rule(config, ".empty-val"), "var(--hover)"],
  ]) {
    check(label, value(body, "color"), surrounding || value(body, "background"), 4.5);
  }

  for (const [label, body, surrounding] of [
    ["volume input", rule(global, ".vnum"), "var(--panel2)"],
    ["config filter", rule(config, ".cfg-filter"), "var(--bg)"],
    ["health filter", rule(health, ".h-filter"), "var(--bg)"],
    ["incident schedule input", rule(incidents, ".sched-input"), "var(--panel2)"],
    ["failure slider boundary", rule(incidents, ".fail .iwrap"), "var(--panel2)"],
  ]) {
    const border = value(body, "border").split(/\s+/).at(-1)!;
    check(label, border, surrounding, 3);
    check(`${label} fill`, border, value(body, "background"), 3);
  }
});

test("console contrast: keeps the timeline and disabled panels at full opacity", () => {
  for (const [css, selector] of [[incidents, ".inc-band"], [incidents, ".panel.dimmed"], [blueprint, ".bp-dimmed"]]) {
    expect.soft(Number(value(rule(css, selector), "opacity") || 1), selector).toBe(1);
  }
});
