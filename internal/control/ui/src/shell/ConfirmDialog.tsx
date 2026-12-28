import { Show, createSignal, type JSX } from "solid-js";
import { createModalFocus } from "./modalFocus";

// Reusable confirmation for destructive actions. Initial focus is on Cancel.
export interface ConfirmDialogProps {
  open: boolean;
  message: string;
  confirmLabel?: string;
  cancelLabel?: string;
  onConfirm: () => void;
  onCancel: () => void;
}

export function ConfirmDialog(props: ConfirmDialogProps): JSX.Element {
  let cancelButton: HTMLButtonElement | undefined;
  const onKeyDown = createModalFocus(() => props.open, () => cancelButton, () => props.onCancel());
  return (
    <Show when={props.open}>
      <div
        class="cfm-backdrop"
        role="dialog"
        aria-modal="true"
        aria-label={props.message}
        on:keydown={onKeyDown}
        onClick={(e) => {
          if (e.target === e.currentTarget) props.onCancel();
        }}
      >
        <div class="cfm-box">
          <p class="cfm-msg">{props.message}</p>
          <div class="cfm-actions">
            <button ref={cancelButton} type="button" class="cfm-btn" onClick={() => props.onCancel()}>
              {props.cancelLabel ?? "Cancel"}
            </button>
            <button type="button" class="cfm-btn danger" onClick={() => props.onConfirm()}>
              {props.confirmLabel ?? "Confirm"}
            </button>
          </div>
        </div>
      </div>
    </Show>
  );
}

// A button that gates `onConfirm` behind the ConfirmDialog. Used by destructive
// actions across the app (e.g. the Task-7 blueprint toggle).
export interface ConfirmButtonProps {
  label: string;
  ariaLabel?: string;
  message: string;
  onConfirm: () => void;
  confirmLabel?: string;
  cancelLabel?: string;
  class?: string;
  testid?: string;   // optional data-testid passed to the trigger button (for view tests)
  disabled?: boolean;
}

export function ConfirmButton(props: ConfirmButtonProps): JSX.Element {
  const [open, setOpen] = createSignal(false);
  return (
    <>
      <button
        type="button"
        class={props.class}
        aria-label={props.ariaLabel}
        data-testid={props.testid}
        disabled={props.disabled}
        onClick={(event) => {
          if (props.disabled) return;
          event.currentTarget.focus();
          setOpen(true);
        }}
      >
        {props.ariaLabel ? <span aria-hidden="true">{props.label}</span> : props.label}
      </button>
      <ConfirmDialog
        open={open()}
        message={props.message}
        confirmLabel={props.confirmLabel}
        cancelLabel={props.cancelLabel}
        onCancel={() => setOpen(false)}
        onConfirm={() => {
          setOpen(false);
          props.onConfirm();
        }}
      />
    </>
  );
}
