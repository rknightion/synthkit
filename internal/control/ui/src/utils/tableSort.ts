import { createSignal } from "solid-js";

export type SortDir = "asc" | "desc";

export function createTableSort<Key extends string>(initialKey: Key) {
  const [sortKey, setSortKey] = createSignal<Key>(initialKey);
  const [sortDir, setSortDir] = createSignal<SortDir>("asc");

  function toggleSort(key: Key) {
    if (sortKey() === key) {
      setSortDir((dir) => (dir === "asc" ? "desc" : "asc"));
    } else {
      setSortKey(() => key);
      setSortDir("asc");
    }
  }

  function sortIcon(key: Key) {
    if (sortKey() !== key) return " ↕";
    return sortDir() === "asc" ? " ↑" : " ↓";
  }

  return { sortKey, sortDir, toggleSort, sortIcon };
}
