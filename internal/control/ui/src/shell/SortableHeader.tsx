import type { JSX } from "solid-js";
import type { SortDir } from "../utils/tableSort";
import "./SortableHeader.css";

const directions = {
  asc: { ariaSort: "ascending", icon: "↑" },
  desc: { ariaSort: "descending", icon: "↓" },
  unsorted: { ariaSort: undefined, icon: "↕" },
} as const;

export function SortableHeader(props: {
  class: string;
  direction: SortDir | undefined;
  onSort: () => void;
  testid?: string;
  children: string;
}): JSX.Element {
  const direction = () => directions[props.direction ?? "unsorted"];

  return (
    <th class={`${props.class} sortable`} scope="col" aria-sort={direction().ariaSort}>
      <button type="button" class="sort-button" onClick={props.onSort} data-testid={props.testid}>
        {props.children} <span aria-hidden="true">{direction().icon}</span>
      </button>
    </th>
  );
}
