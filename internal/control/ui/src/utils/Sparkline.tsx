import { createMemo, Show, type JSX } from "solid-js";
import { Dynamic } from "solid-js/web";

const WIDTH = 52;
const HEIGHT = 14;

export function Sparkline(props: { values?: number[]; class: string; as?: "span" | "div" }): JSX.Element {
  const trend = createMemo(() => {
    const values = (props.values ?? []).filter((x) => typeof x === "number");
    if (values.length < 2) return undefined;
    const min = Math.min(...values);
    const max = Math.max(...values);
    const span = max - min || 1;
    const step = WIDTH / (values.length - 1);
    const points = values
      .map((x, i) => {
        const px = (i * step).toFixed(1);
        const py = (HEIGHT - 1 - ((x - min) / span) * (HEIGHT - 2)).toFixed(1);
        return px + "," + py;
      })
      .join(" ");
    const latest = Math.round(values[values.length - 1]);
    return { points, title: `latest: ${latest} · min: ${Math.round(min)} · max: ${Math.round(max)}` };
  });

  return (
    <Show when={trend()}>
      {(data) => (
        <Dynamic component={props.as ?? "span"} class={props.class} title={data().title}>
          <svg
            role="img"
            aria-label={data().title}
            width={WIDTH}
            height={HEIGHT}
            viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
            fill="none"
            stroke="currentColor"
            stroke-width="1.2"
            stroke-linejoin="round"
            stroke-linecap="round"
            opacity="0.85"
          >
            <polyline points={data().points} />
          </svg>
        </Dynamic>
      )}
    </Show>
  );
}
