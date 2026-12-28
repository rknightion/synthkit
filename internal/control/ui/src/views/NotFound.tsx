import { A } from "@solidjs/router";

export function NotFound() {
  return (
    <>
      <div class="pane-head">
        <h1>Page not found</h1>
      </div>
      <A href="/" end class="not-found-link">Back to Overview</A>
    </>
  );
}
