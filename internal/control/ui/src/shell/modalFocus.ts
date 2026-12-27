import { createEffect, onCleanup, type JSX } from "solid-js";

const tabStopSelector = "a[href], button, input:not([type=hidden]), select, textarea, [tabindex]";

// Bind the returned handler on the dialog so Escape belongs to the focused modal.
export function createModalFocus(
  open: () => boolean,
  initialFocus: () => HTMLElement | undefined,
  dismiss: () => void,
): JSX.EventHandler<HTMLElement, KeyboardEvent> {
  createEffect(() => {
    if (!open()) return;
    const invoker = document.activeElement;
    onCleanup(() => {
      if (invoker instanceof HTMLElement && invoker.isConnected && !invoker.matches(":disabled")) {
        invoker.focus();
      }
    });
    initialFocus()?.focus();
  });

  return (event) => {
    if (event.defaultPrevented) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      dismiss();
      return;
    }
    if (event.key !== "Tab") return;

    const tabStops = Array.from(event.currentTarget.querySelectorAll<HTMLElement>(tabStopSelector))
      .filter((control) => control.tabIndex >= 0 && !control.matches(":disabled") &&
        control.checkVisibility?.({ visibilityProperty: true }) !== false);
    const current = tabStops.findIndex((control) => control === document.activeElement);
    const next = current + (event.shiftKey ? -1 : 1);
    event.preventDefault();
    (next < 0 ? tabStops.at(-1) : tabStops[next] ?? tabStops[0])?.focus();
  };
}
