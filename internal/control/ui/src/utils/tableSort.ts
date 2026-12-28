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

  function columnSort(key: Key): SortDir | undefined {
    return sortKey() === key ? sortDir() : undefined;
  }

  return { sortKey, sortDir, toggleSort, columnSort };
}
