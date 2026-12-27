// Runs before the first paint so a stored dark preference does not flash light.
try {
  const stored = localStorage.getItem("synthkit-control-theme");
  document.documentElement.setAttribute("data-theme", stored === "dark" ? "dark" : "light");
} catch { /* light remains the safe default */ }
