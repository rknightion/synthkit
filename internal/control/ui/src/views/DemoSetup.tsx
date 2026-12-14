import { createSignal, Show, type JSX } from "solid-js";
import { getJSON, postJSON } from "../api/client";
import { ConfirmButton } from "../shell/ConfirmDialog";

type Action = "check" | "guard" | "exercise" | "redaction" | "exercise-redaction" | "graph" | "generator" | "start" | "stop" | "evaluation" | "feedback" | "review";
type SetupState = "missing" | "ready" | "conflict" | "unavailable";

interface GeneratorStatus {
  state: "missing" | "ready" | "unavailable";
  current?: string[];
  add?: string[];
  enable_collection?: boolean;
  revision?: string;
}

interface DemoReport {
  enabled: boolean;
  destination?: string;
  agent: string;
  guard: { state: SetupState | "verified"; read?: string; edit?: string };
  redaction?: { state: SetupState | "verified"; rule_id: string; agent_name: string };
  knowledge_graph: string;
  mapping: SetupState;
  span_metrics: string;
  service_graph: string;
  frontend: string;
  conversations: string;
  generator?: GeneratorStatus;
  schedule?: { state: "off" | "running" | "stopped"; pairs: number };
  evaluation?: { state: SetupState | "partial"; passed?: number; failed?: number; sampled?: boolean };
  feedback?: { available: number; verified: boolean };
  review?: SetupState;
}

function validReport(data: DemoReport): boolean {
  if (typeof data?.enabled !== "boolean") return false;
  if (!data.enabled) return true;
  if (data.destination) {
    const target = new URL(data.destination);
    if (target.protocol !== "https:" || target.origin !== data.destination) return false;
  }
  if (data.schedule && (!["off", "running", "stopped"].includes(data.schedule.state) ||
    !Number.isSafeInteger(data.schedule.pairs) || data.schedule.pairs < 0)) return false;
  if (data.redaction !== undefined) {
    const rule = data.redaction;
    if (!rule || !["missing", "ready", "verified", "conflict", "unavailable"].includes(rule.state) ||
      Object.keys(rule).some(key => !["state", "rule_id", "agent_name"].includes(key))) return false;
    const unchecked = rule.state === "unavailable" && rule.rule_id === "" && rule.agent_name === "";
    if (!unchecked && (rule.rule_id !== "grot_redaction_demo" || rule.agent_name !== "grot-redaction-demo")) return false;
  }
  if (data.evaluation !== undefined) {
    const evaluation = data.evaluation;
    if (!evaluation || !["missing", "partial", "ready", "conflict", "unavailable"].includes(evaluation.state) ||
      (evaluation.sampled !== undefined && typeof evaluation.sampled !== "boolean") ||
      [evaluation.passed, evaluation.failed].some(n => n !== undefined && (!Number.isSafeInteger(n) || n < 0)) ||
      (evaluation.sampled === true && (evaluation.passed === undefined || evaluation.failed === undefined))) return false;
  }
  if (data.feedback !== undefined && (!data.feedback ||
    !Number.isInteger(data.feedback.available) || data.feedback.available < 0 || data.feedback.available > 2 ||
    typeof data.feedback.verified !== "boolean")) return false;
  const states = ["missing", "ready", "conflict", "unavailable"];
  if (data.review !== undefined && !states.includes(data.review)) return false;
  return [data.agent, data.knowledge_graph, data.span_metrics, data.service_graph, data.frontend, data.conversations]
    .every(value => typeof value === "string") && states.includes(data.mapping) &&
    [...states, "verified"].includes(data.guard?.state);
}

const failed: Record<Action, string> = {
  check: "Could not check demo setup. Check the server configuration and permissions.",
  guard: "Could not confirm guard creation. Check demo setup again before retrying.",
  redaction: "Could not confirm the redaction rule. Check demo setup again before retrying.",
  "exercise-redaction": "Could not verify ticket redaction. Check demo setup again before retrying.",
  exercise: "Could not confirm the guard decisions. Check demo setup again before retrying.",
  start: "Could not confirm the schedule started. Check demo setup or stop the schedule.",
  stop: "Could not confirm the schedule stopped. Try stopping it again.",
  graph: "Could not confirm the mapping. Check demo setup again before retrying.",
  generator: "Could not confirm the Cloud configuration. Check demo setup again or review Traces metrics generation in Grafana.",
  evaluation: "Could not confirm evaluation setup. Check demo setup again before retrying.",
  feedback: "Could not verify the feedback pair. One rating may have landed. Check demo setup again before retrying.",
  review: "Could not verify the review queue. Cloud may have saved part of the setup. Check demo setup again and inspect the collection in Grafana.",
};

function GeneratorPreview(props: { status?: GeneratorStatus; destination?: string; busy: boolean; onApply: () => void }) {
  const configured = () => props.status?.state === "ready" || props.status?.state === "missing";
  const changes = () => {
    const add = props.status?.add?.join(", ");
    return (add ? "Add " + add + ". " : "") + (props.status?.enable_collection ? "Resume collection for all configured processors. " : "");
  };
  return (
    <section class="demo-generator">
      <h3>Cloud metrics generation</h3>
      <Show when={configured()} fallback={<p>Check the processor settings in Grafana Cloud.</p>}>
        <p>Configured processors <code>{props.status?.current?.join(", ") || "None"}</code></p>
        <Show when={props.status?.add?.length}>
          <p>Missing processors <code>{props.status?.add?.join(", ")}</code></p>
        </Show>
        <Show when={props.status?.enable_collection}>
          <p>Resume collection to enable metrics for all configured processors.</p>
        </Show>
      </Show>
      <p>These settings affect the whole stack. Enabling generation can increase usage and cost.</p>
      <Show when={props.destination && props.status?.state === "missing" && props.status.revision && changes()}>
        <p>Confirmation checks the active Grafana configuration API first. Stacks with multiple writers require manual setup.</p>
        <ConfirmButton
          class="bulkbtn"
          label="Review Cloud changes"
          confirmLabel="Enable Cloud metrics"
          message={"This affects the whole stack at " + props.destination + ". " + changes() +
            "I understand that generating metrics for all traces can increase usage and cost."}
          disabled={props.busy}
          onConfirm={props.onApply}
        />
      </Show>
      <Show when={props.destination}>
        {(origin) => <a target="_blank" rel="noopener noreferrer"
          href={origin() + "/a/grafana-asserts-app/configuration/tempo-metrics"}>Open Traces metrics generation</a>}
      </Show>
    </section>
  );
}

export function DemoSetup(props: { localSpanMetrics: boolean }): JSX.Element {
  const [report, setReport] = createSignal<DemoReport>();
  const [pending, setPending] = createSignal<{ action: Action }>();
  const [error, setError] = createSignal<string>();
  const busy = () => pending() !== undefined;
  const stopping = () => pending()?.action === "stop";

  // The server owns the destination, scope and payload. Refresh only on request.
  async function run(action: Action) {
    if (action === "stop" ? stopping() : busy()) return;
    const revision = report()?.generator?.revision;
    if (action === "generator" && !revision) return;
    const request = { action };
    setPending(request);
    setError(undefined);
    try {
      const next = action === "check"
        ? await getJSON<DemoReport>("demo-setup")
        : await postJSON<DemoReport>("demo-setup/" + action, action === "generator" ? { revision } : {});
      // A local stop can overtake a slow Cloud request. Ignore that older response.
      if (pending() !== request) return;
      if (!validReport(next) || (action === "start" && next.schedule?.state !== "running") ||
        (action === "redaction" && (!next.enabled || next.redaction?.state !== "ready")) ||
        ((action === "exercise-redaction") !== (next.enabled && next.redaction?.state === "verified")) ||
        (action === "stop" && next.schedule?.state !== "off") ||
        (action === "feedback" && next.feedback?.verified !== true) ||
        (action === "review" && (!next.enabled || next.review !== "ready"))) {
        throw new Error();
      }
      setReport(next);
    } catch {
      if (pending() !== request) return;
      // A failed request can have reached Cloud. Discard stale actions until a new check.
      setReport(undefined);
      setError(failed[action]);
    } finally {
      if (pending() === request) setPending(undefined);
    }
  }

  return (
    <section class="sec demo-setup" aria-label="Grot demo setup">
      <style>{CSS}</style>
      <div class="sec-label">Grot demo setup<span class="meta">Grafana Cloud</span></div>
      <div class="panel">
        <div class="demo-head">
          <div>
            <h3>Check the demo stack</h3>
            <p>Read the guard, Knowledge Graph and telemetry status. Changes require a separate action.</p>
          </div>
          <div class="chips">
            <button type="button" class="bulkbtn" disabled={busy()} onClick={() => run("check")}>Check demo setup</button>
            <Show when={!report() || report()?.schedule?.state === "running"}>
              <button type="button" class="bulkbtn" disabled={stopping()} onClick={() => run("stop")}>Stop guard schedule</button>
            </Show>
          </div>
        </div>
        <details open={report()?.enabled === false}>
          <summary>Server configuration</summary>
          <p>
            Set <code>GC_DEMO_GRAFANA_URL</code> to the stack’s HTTPS origin and
            {" "}<code>GC_DEMO_GRAFANA_TOKEN</code> to its service account token.
            Protect the console with <code>CONTROL_TOKEN</code>. Use live delivery with OTLP and Agent
            Observability credentials for that same stack.
          </p>
        </details>
        <Show when={busy()}>
          <p role="status">{stopping() ? "Stopping the schedule…" :
            pending()?.action === "check" ? "Checking the stack…" : "Waiting for Grafana Cloud…"}</p>
        </Show>
        <Show when={error()}>{(message) => <p role="alert">{message()}</p>}</Show>
        <Show when={report()} keyed>
          {(data) => (
            <Show when={data.enabled} fallback={<p role="status">Demo setup is disabled on this server.</p>}>
              <Show when={data.destination}>
                <p class="demo-target">Target stack <code>{data.destination}</code></p>
              </Show>
              <div class="demo-grid" aria-live="polite">
                <section>
                  <h3>Agent guard <span class="demo-state">{data.guard.state}</span></h3>
                  <p>The rule blocks Edit for <code>grot-guard-demo</code> only. Exercising it sends two fictional proposals to Cloud. No tools or models run.</p>
                  <Show when={data.guard.state === "missing"}>
                    <button type="button" class="bulkbtn" disabled={busy()} onClick={() => run("guard")}>Create guard</button>
                  </Show>
                  <Show when={data.guard.state === "ready"}>
                    <button type="button" class="bulkbtn" disabled={busy()} onClick={() => run("exercise")}>Exercise guard</button>
                  </Show>
                  <Show when={data.guard.state === "conflict"}>
                    <p class="demo-conflict">Review overlapping rules in Grafana. Existing rules stay unchanged.</p>
                  </Show>
                  <Show when={data.guard.read}><p>Read: {data.guard.read}</p></Show>
                  <Show when={data.guard.edit}><p>Edit: {data.guard.edit}</p></Show>
                  <Show when={data.schedule}>
                    {(schedule) => (
                      <div class="demo-schedule">
                        <p role="status">
                          Schedule {schedule().state}.{" "}
                          <Show when={schedule().state === "off" && data.guard.state === "unavailable"}>
                            Check demo setup again to refresh Cloud status.{" "}
                          </Show>
                          Verified pairs: {schedule().pairs}
                        </p>
                        <p>Send the first pair after 10 minutes, then one Read and Edit pair every 10 minutes.
                          The schedule lasts for this run only and stops if the policy changes or a response is uncertain.</p>
                        <p>Use Check demo setup to refresh the count.</p>
                        <Show when={schedule().state !== "running" && (data.guard.state === "ready" || data.guard.state === "verified")}>
                          <button type="button" class="bulkbtn" disabled={busy()} onClick={() => run("start")}>Start guard schedule</button>
                        </Show>
                      </div>
                    )}
                  </Show>
                </section>
                <Show when={data.redaction}>
                  {(rule) => (
                    <section>
                      <h3>Ticket redaction <span class="demo-state">{rule().state}</span></h3>
                      <p>Cloud masks fictional ticket numbers for <code>grot-redaction-demo</code> only.
                        The guard schedule never sends ticket probes.</p>
                      <Show when={rule().state === "missing" && data.destination}>
                        <ConfirmButton class="bulkbtn" label="Review redaction rule" confirmLabel="Create redaction rule"
                          message={"Create a rule on " + data.destination +
                            " to mask ticket numbers for grot-redaction-demo only. The rule persists after this container stops."}
                          disabled={busy()} onConfirm={() => run("redaction")} />
                      </Show>
                      <Show when={rule().state === "verified"}>
                        <p role="status">Cloud masked only the ticket number in this probe.</p>
                      </Show>
                      <Show when={(rule().state === "ready" || rule().state === "verified") && data.destination}>
                        <ConfirmButton class="bulkbtn" label="Test ticket redaction" confirmLabel="Send ticket probe"
                          message={"Send one fictional ticket lookup proposal to " + data.destination +
                            " for grot-redaction-demo. No tool or model runs. The console shows only the verification result."}
                          disabled={busy()} onConfirm={() => run("exercise-redaction")} />
                        <p><a target="_blank" rel="noopener noreferrer"
                          href={data.destination + "/a/grafana-agento11y-app/evaluation/guards/grot_redaction_demo"}>Open redaction guard</a></p>
                      </Show>
                      <Show when={rule().state === "conflict"}>
                        <p class="demo-conflict">Check overlapping or changed rules in Grafana. Existing rules stay unchanged.</p>
                      </Show>
                      <Show when={rule().state === "unavailable"}>
                        <p>Check the stack connection and guard permissions, then check demo setup again.</p>
                      </Show>
                    </section>
                  )}
                </Show>
                <section>
                  <h3>Knowledge Graph <span class="demo-state">{data.mapping}</span></h3>
                  <p>{data.knowledge_graph}</p>
                  <p>The mapping covers the Grot match desk only. Connections depend on incoming telemetry.</p>
                  <Show when={data.mapping === "missing"}>
                    <button type="button" class="bulkbtn" disabled={busy()} onClick={() => run("graph")}>Apply mapping</button>
                  </Show>
                  <Show when={data.mapping === "conflict"}>
                    <p class="demo-conflict">Review the mapping in Grafana. The existing mapping stays unchanged.</p>
                  </Show>
                </section>
                <Show when={data.evaluation}>
                  {(evaluation) => (
                    <section>
                      <h3>Answer evaluation <span class="demo-state">{evaluation().state}</span></h3>
                      <p>The fixed regex checks whether captured reader answers fit within 220 characters.
                        It applies to future <code>grot-orchestrator</code> answers and requires full fictional content.
                        No model is used for this evaluation. The evaluator and rule persist after the container stops.</p>
                      <Show when={evaluation().sampled === true} fallback={<p>Evaluation results unavailable.</p>}>
                        <p>Passing: {evaluation().passed} · Failing: {evaluation().failed}</p>
                        <p>Counts cover up to the 100 most recent results.</p>
                      </Show>
                      <Show when={evaluation().state === "missing" || evaluation().state === "partial"}>
                        <ConfirmButton class="bulkbtn" label="Review evaluation setup" confirmLabel="Create evaluation"
                          message="Create the missing evaluator and rule for grot-orchestrator. They persist after this container stops and apply to future captured answers. Full fictional content is required. The deterministic regex checks answers against a 220-character limit and uses no model."
                          disabled={busy()} onConfirm={() => run("evaluation")} />
                      </Show>
                      <Show when={evaluation().state === "conflict"}>
                        <p class="demo-conflict">Review the existing evaluation in Grafana. The existing evaluation stays unchanged.</p>
                      </Show>
                    </section>
                  )}
                </Show>
                <Show when={data.feedback}>
                  {(feedback) => (
                    <section>
                      <h3>Reader feedback</h3>
                      <p>Send one fictional thumbs up and thumbs down on separate recent match desk turns
                        from this run. Both ratings persist. No inference or human review is involved.</p>
                      <p>Full fictional content is needed for new candidates. Turning capture off stops
                        new candidates, but previously captured turns can still be eligible.</p>
                      <p>{feedback().available} of 2 eligible conversations available.</p>
                      <Show when={feedback().verified}>
                        <p>Both ratings were verified for this action.</p>
                      </Show>
                      <Show when={feedback().available === 2}>
                        <ConfirmButton class="bulkbtn" label="Review reader feedback" confirmLabel="Send feedback"
                          message="Send one fictional thumbs up and thumbs down on separate recent match desk turns from this run. Both ratings persist. No inference or human review is involved."
                          disabled={busy()} onConfirm={() => run("feedback")} />
                      </Show>
                    </section>
                  )}
                </Show>
                <Show when={data.review}>
                  <section>
                    <h3>Human review <span class="demo-state">{data.review}</span></h3>
                    <Show when={data.review === "missing"}>
                      <p>Save two recent match desk conversations from this run. A person can then answer
                        one question for each conversation in Grafana.</p>
                      <Show when={data.feedback?.available === 2 && data.destination}
                        fallback={<p>Enable full fictional content, wait for two eligible conversations and check demo setup again.</p>}>
                        <ConfirmButton class="bulkbtn" label="Prepare human review" confirmLabel="Create review queue"
                          message={"Create Grot match desk review on " + data.destination +
                            ". The collection, two recent fictional conversations and one question persist in Cloud. Synthkit submits no reviews and runs no model."}
                          disabled={busy()} onConfirm={() => run("review")} />
                      </Show>
                    </Show>
                    <Show when={data.review === "ready"}>
                      <p>Choose <strong>Grot match desk review</strong> in Grafana to read both conversations and answer the question.</p>
                      <Show when={data.destination}>
                        {(origin) => <a target="_blank" rel="noopener noreferrer"
                          href={origin() + "/a/grafana-agento11y-app/evaluation/review-queues"}>Open human review</a>}
                      </Show>
                    </Show>
                    <Show when={data.review === "conflict"}>
                      <p class="demo-conflict">Inspect the existing Grot collection and question in Grafana.
                        Synthkit leaves partial or conflicting setups unchanged.</p>
                    </Show>
                    <Show when={data.review === "unavailable"}>
                      <p>Check Agent Observability access and human review permissions, then check demo setup again.</p>
                    </Show>
                  </section>
                </Show>
              </div>
              <dl>
                <dt>Agent Observability</dt><dd>{data.agent}</dd>
                <dt>Span metrics</dt><dd>{data.span_metrics}</dd>
                <dt>Service graph</dt><dd>{data.service_graph}</dd>
                <dt>Frontend</dt><dd>{data.frontend}</dd>
                <dt>Conversations</dt><dd>{data.conversations}</dd>
              </dl>
              <GeneratorPreview status={data.generator} destination={data.destination} busy={busy()} onApply={() => run("generator")} />
              <p>
                Local span metrics are {props.localSpanMetrics ? "on" : "off"} for <code>grot-matchdesk</code>.
                The switch above controls Synthkit only. Leave it off if the Cloud metrics-generator already
                produces these series to avoid double counting.
              </p>
            </Show>
          )}
        </Show>
      </div>
    </section>
  );
}

const CSS = `
.demo-setup .demo-head { display:flex; flex-wrap:wrap; align-items:center; justify-content:space-between; gap:12px; }
.demo-setup .panel { font-size:12.5px; line-height:1.5; color:var(--dim); overflow-wrap:anywhere; }
.demo-setup p { margin:0; }
.demo-setup details, .demo-setup [role], .demo-setup .demo-target { margin-top:12px; }
.demo-setup summary { cursor:pointer; color:var(--tx); width:fit-content; }
.demo-setup details p { margin-top:6px; }
.demo-setup code { color:var(--tx); font:12px var(--mono); }
.demo-setup [role=alert] { color:var(--err); }
.demo-setup .demo-grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(255px,100%),1fr)); gap:18px;
  margin-top:12px; padding:14px 0; border-block:1px solid var(--bd); }
.demo-setup .demo-grid section { min-width:0; }
.demo-setup .demo-grid a { color:var(--acc); text-decoration:underline; }
.demo-setup .demo-grid button + p { margin-top:8px; }
.demo-setup .demo-grid button, .demo-setup .demo-grid p + p { margin-top:8px; }
.demo-setup .demo-schedule [role=status] { font-weight:600; color:var(--tx); }
.demo-setup .demo-state { font:12px var(--mono); color:var(--dim); margin-left:6px; }
.demo-setup .demo-conflict { color:var(--warn); }
.demo-setup .demo-generator { border-top:1px solid var(--bd); padding-top:12px; margin-bottom:8px; }
.demo-setup a { color:var(--acc); text-decoration:underline; }
.demo-setup .demo-generator .bulkbtn { margin:8px 12px 0 0; }
.demo-setup dl { display:grid; grid-template-columns:auto 1fr; gap:6px 16px; }
.demo-setup dt { font-weight:600; color:var(--tx); }
.demo-setup dd { margin:0; }
`;
