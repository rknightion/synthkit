# Synthkit design tokens

The embedded console imports this private package from its theme stylesheet. Other local frontends
can import `@synthkit/design-tokens/tokens.css` without a framework. This package exports CSS values
only. The console owns its components, layout and font files.

The colours, type scale, spacing, corners and row heights follow Orbit v3. Use `--sk-*` for colours,
font families and component sizes, `--fs-*` for text sizes, `--sp-*` for spacing and `--r-*` for
corners. Use `--row` for a standard row, `--row-narrow` for a narrow layout and `--track-label`
for label spacing. Keep the existing property names when refreshing the values.

Set `data-theme="light"` or `data-theme="dark"` on the root element to select a theme. Without a
theme the tokens follow the operating system. The console starts in light mode and remembers the
operator's selection.

Consumers provide Space Grotesk locally. The console bundles the Latin, extended Latin and
Vietnamese subsets. The build includes the font licence and the Phosphor licence with the assets.
