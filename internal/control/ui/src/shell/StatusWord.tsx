/* SPDX-License-Identifier: Apache-2.0 */
import type { JSX } from "solid-js";
import { Icon, type IconName } from "./Icon";

type Status = "OK" | "WARN" | "FAIL" | "LIVE" | "MOD" | "OFF" | "IDLE" | "QUEUED" | "DONE" | "SET" | "UNSET";

const signal: Record<Status, { icon: IconName; tone: string }> = {
  OK: { icon: "check-circle", tone: "ok" },
  WARN: { icon: "warning", tone: "warn" },
  FAIL: { icon: "warning-octagon", tone: "fail" },
  LIVE: { icon: "play-circle", tone: "live" },
  MOD: { icon: "warning", tone: "warn" },
  OFF: { icon: "minus-circle", tone: "muted" },
  IDLE: { icon: "minus-circle", tone: "muted" },
  QUEUED: { icon: "clock", tone: "running" },
  DONE: { icon: "check-circle", tone: "ok" },
  SET: { icon: "check-circle", tone: "ok" },
  UNSET: { icon: "minus-circle", tone: "muted" },
};

export function StatusWord(props: { status: Status; note?: string }): JSX.Element {
  return (
    <span class={`status-word ${signal[props.status].tone}`}>
      <Icon name={signal[props.status].icon} />
      {props.status}{props.note ? ` ${props.note}` : ""}
    </span>
  );
}
