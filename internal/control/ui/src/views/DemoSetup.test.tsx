import { afterEach, expect, test, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@solidjs/testing-library";
import { Global } from "./Global";
import { StoreProvider, type ControlStore } from "../store/store";

afterEach(() => vi.unstubAllGlobals());

const report = {
  enabled: true,
  agent: "Enabled and matched to the configured tenant and endpoints",
  destination: "https://grafana.example.com",
  guard: { state: "missing" },
  mapping: "missing",
  knowledge_graph: "Knowledge Graph available",
  span_metrics: "Span series found",
  service_graph: "Service edges found",
  frontend: "Browser sessions found",
  conversations: "Conversation records found",
};

function showGlobal(local = false) {
  const fetch = vi.fn<typeof globalThis.fetch>();
  vi.stubGlobal("fetch", fetch);
  const store: ControlStore = {
    state: { loading: false, errors: {}, state: { span_metrics_blueprints: local ? ["grot-matchdesk"] : [] } } as ControlStore["state"],
    refresh: vi.fn(), start: vi.fn(), stop: vi.fn(),
  };
  render(() => <StoreProvider store={store}><Global /></StoreProvider>);
  return fetch;
}

const button = (name: string) => screen.getByRole("button", { name });
const click = (name: string) => fireEvent.click(button(name));

test("Global checks on request and submits only fixed empty actions with the control credentials", async () => {
  const fetch = showGlobal(true);
  const ready = { ...report, guard: { state: "ready" } };
  const verified = { ...report, guard: { state: "verified", read: "allow", edit: "deny" } };
  fetch.mockResolvedValueOnce(Response.json(report))
    .mockResolvedValueOnce(Response.json(ready))
    .mockResolvedValueOnce(Response.json(verified))
    .mockResolvedValueOnce(Response.json({ ...ready, mapping: "ready" }));
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", { name: "Create guard" })).toBeNull();
  click("Check demo setup");
  await screen.findByText(report.destination);
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(fetch).toHaveBeenCalledWith("/control/demo-setup", { credentials: "same-origin" });
  for (const text of [report.agent, report.knowledge_graph, report.span_metrics, report.service_graph, report.frontend, report.conversations]) {
    expect(screen.getByText(text)).toBeInTheDocument();
  }
  expect(screen.getByText(/Local span metrics are on/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Exercise guard" })).toBeNull();
  click("Create guard");
  await screen.findByRole("button", { name: "Exercise guard" });
  expect(screen.queryByRole("button", { name: "Create guard" })).toBeNull();
  click("Exercise guard");
  await screen.findByText("Read: allow");
  expect(screen.getByText("Edit: deny")).toBeInTheDocument();
  click("Apply mapping");
  await waitFor(() => expect(screen.queryByRole("button", { name: "Apply mapping" })).toBeNull());
  expect(fetch).toHaveBeenCalledTimes(4);
  for (const [index, path] of ["guard", "exercise", "graph"].entries()) {
    expect(fetch).toHaveBeenNthCalledWith(index + 2, "/control/demo-setup/" + path, {
      method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: "{}",
    });
  }
});

test.each(["conflict", "unavailable"])("a %s cannot be overwritten", async (state) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, guard: { state }, mapping: state }));
  click("Check demo setup");
  await screen.findByText(report.destination);
  expect(screen.getByText(/Local span metrics are off/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /Create guard|Exercise guard|Apply mapping/ })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(1);
});

const redact = (state: string) => ({
  ...report,
  redaction: { state, rule_id: "grot_redaction_demo", agent_name: "grot-redaction-demo" },
});

test("ticket redaction needs a separate confirmation for creation and each probe", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json(redact("missing")))
    .mockResolvedValueOnce(Response.json(redact("ready")))
    .mockResolvedValueOnce(Response.json(redact("verified")));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Review redaction rule" });
  expect(screen.queryByRole("button", { name: "Test ticket redaction" })).toBeNull();
  click("Review redaction rule");
  const dialog = screen.getByRole("dialog");
  for (const text of [report.destination, "grot-redaction-demo", /persist/i]) expect(dialog).toHaveTextContent(text);
  click("Cancel");
  expect(fetch).toHaveBeenCalledTimes(1);
  click("Review redaction rule");
  click("Create redaction rule");
  await screen.findByRole("button", { name: "Test ticket redaction" });
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(screen.getByRole("link", { name: "Open redaction guard" }))
    .toHaveAttribute("href", report.destination + "/a/grafana-agento11y-app/evaluation/guards/grot_redaction_demo");
  expect(screen.queryByText(/Cloud masked only/i)).toBeNull();
  click("Test ticket redaction");
  expect(screen.getByRole("dialog")).toHaveTextContent(/one fictional ticket/i);
  click("Cancel");
  expect(fetch).toHaveBeenCalledTimes(2);
  click("Test ticket redaction");
  click("Send ticket probe");
  await screen.findByText(/Cloud masked only the ticket number/i);
  expect(fetch).toHaveBeenCalledTimes(3);
  for (const [i, action] of ["redaction", "exercise-redaction"].entries()) {
    expect(fetch).toHaveBeenNthCalledWith(i + 2, "/control/demo-setup/" + action, {
      method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: "{}",
    });
  }
});

test.each(["conflict", "unavailable"])("ticket redaction in %s leaves the separate tool filter available", async (state) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json(redact(state)));
  click("Check demo setup");
  await screen.findByRole("heading", { name: "Ticket redaction " + state });
  expect(button("Create guard")).toBeEnabled();
  expect(screen.queryByRole("button", { name: /Review redaction rule|Test ticket redaction/ })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(1);
});

test.each([
  { ...redact("verified").redaction, agent_name: "other" },
  { ...redact("verified").redaction, rule_id: "other" },
  { ...redact("verified").redaction, transformed_input: "private" },
  redact("ready").redaction,
])("an unverified ticket probe clears controls and never echoes returned content", async (redaction) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json(redact("ready")))
    .mockResolvedValueOnce(Response.json({ ...report, redaction }));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Test ticket redaction" });
  click("Test ticket redaction");
  click("Send ticket probe");
  expect(await screen.findByRole("alert")).toHaveTextContent(/check demo setup again/i);
  expect(screen.queryByText(/Cloud masked only|private/i)).toBeNull();
  expect(screen.queryByRole("button", { name: "Test ticket redaction" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(2);
});

test("disabled setup explains server configuration without offering a write", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, enabled: false }));
  click("Check demo setup");
  await screen.findByText(/Demo setup is disabled/);
  for (const key of ["GC_DEMO_GRAFANA_URL", "GC_DEMO_GRAFANA_TOKEN", "CONTROL_TOKEN"]) {
    expect(screen.getByText(key)).toBeInTheDocument();
  }
  expect(screen.queryByRole("button", { name: /Create guard|Exercise guard|Apply mapping/ })).toBeNull();
});

test("a failed action disables further writes until a fresh check and never echoes error bodies", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json(report))
    .mockResolvedValueOnce(new Response("sensitive response", { status: 403 }))
    .mockRejectedValueOnce(new Error("sensitive response"))
    .mockResolvedValueOnce(Response.json(report));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Create guard" });
  click("Create guard");
  expect(button("Check demo setup")).toBeDisabled();
  expect(button("Apply mapping")).toBeDisabled();
  click("Apply mapping");
  await screen.findByRole("alert");
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole("button", { name: /Create guard|Apply mapping/ })).toBeNull();
  expect(screen.queryByText(/sensitive response/)).toBeNull();
  click("Check demo setup");
  await screen.findByText(/Could not check demo setup/);
  expect(screen.queryByText(/sensitive response/)).toBeNull();
  click("Check demo setup");
  await screen.findByRole("button", { name: "Create guard" });
  expect(screen.queryByRole("alert")).toBeNull();
});

test("a guard conflict leaves an independent missing mapping available", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, guard: { state: "conflict" } }));
  click("Check demo setup");
  await screen.findByText(/Review overlapping rules/);
  expect(button("Apply mapping")).toBeEnabled();
  expect(screen.queryByRole("button", { name: /Create guard|Exercise guard/ })).toBeNull();
});

test("incomplete and unexpected reports do not expose actions or backend errors", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ enabled: true, guard: { state: "missing" } }))
    .mockResolvedValueOnce(Response.json({ ...report, guard: { state: "sensitive response" } }));
  for (let i = 0; i < 2; i++) {
    click("Check demo setup");
    await screen.findByRole("alert");
    expect(screen.queryByText(/sensitive response/)).toBeNull();
    expect(screen.queryByRole("button", { name: /Create guard|Exercise guard|Apply mapping/ })).toBeNull();
  }
});

test("previews stack-wide generation separately from observed metrics and opens trusted settings", async () => {
  const fetch = showGlobal();
  const generator = {state: "missing", current: ["span-metrics"], add: ["service-graphs-request"], enable_collection: true};
  fetch.mockResolvedValueOnce(Response.json({ ...report, generator }));
  click("Check demo setup");
  await screen.findByText("span-metrics");
  expect(screen.getByText("service-graphs-request")).toBeInTheDocument();
  expect(screen.getByText(/Resume collection/)).toBeInTheDocument();
  expect(screen.getByText("grot-guard-demo")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Open Traces metrics generation" }))
    .toHaveAttribute("href", report.destination + "/a/grafana-asserts-app/configuration/tempo-metrics");
  expect(fetch).toHaveBeenCalledTimes(1);
});

test("missing Cloud configuration has no implied activation or unsafe settings link", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, destination: "javascript:void(0)", generator: { state: "unavailable" } }));
  click("Check demo setup");
  await screen.findByRole("alert");
  expect(screen.queryByRole("link", { name: "Open Traces metrics generation" })).toBeNull();
  expect(screen.queryByRole("button", { name: /Create guard|Apply mapping/ })).toBeNull();
});

test("Cloud processor changes require a second explicit confirmation tied to the preview", async () => {
  const fetch = showGlobal(true);
  const generator = { state: "missing", current: ["host-info"], add: ["span-metrics", "service-graphs-request"], enable_collection: true, revision: "a".repeat(64) };
  fetch.mockResolvedValueOnce(Response.json({ ...report, generator }))
    .mockResolvedValueOnce(Response.json({ ...report, generator: { state: "ready", current: ["host-info", ...generator.add] } }));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Review Cloud changes" });
  click("Review Cloud changes");
  const dialog = screen.getByRole("dialog");
  for (const text of ["whole stack", report.destination, "span-metrics", "service-graphs-request", "Resume collection", "cost"]) {
    expect(dialog).toHaveTextContent(text);
  }
  click("Cancel");
  expect(fetch).toHaveBeenCalledTimes(1);
  click("Review Cloud changes");
  click("Enable Cloud metrics");
  await screen.findByText("host-info, span-metrics, service-graphs-request");
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(fetch).toHaveBeenLastCalledWith("/control/demo-setup/generator", {
    method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({revision: generator.revision}),
  });
  expect(screen.queryByRole("button", { name: "Review Cloud changes" })).toBeNull();
  expect(screen.getByText(/Local span metrics are on/)).toBeInTheDocument();
});

const scheduled = (state: "off" | "running" | "stopped", pairs: number, guard: string) =>
  Response.json({ ...report, guard: { state: guard }, schedule: { state, pairs } });

test.each(["ready", "verified"])("schedules a delayed pair for a %s guard until a local stop", async (state) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(scheduled("off", 0, state))
    .mockResolvedValueOnce(scheduled("running", 0, state))
    .mockResolvedValueOnce(scheduled("running", 2, "conflict"))
    .mockResolvedValueOnce(scheduled("off", 2, "unavailable"));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Start guard schedule" });
  expect(screen.getByText(/first pair after 10 minutes/i)).toHaveTextContent(/every 10 minutes/i);
  expect(screen.getByText(/this run only/i)).toHaveTextContent(/uncertain/i);
  click("Start guard schedule");
  await screen.findByRole("button", { name: "Stop guard schedule" });
  expect(screen.getByText(/Verified pairs: 0/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Start guard schedule" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(2);
  click("Check demo setup");
  await screen.findByText(/Verified pairs: 2/);
  expect(screen.getByText(/Review overlapping rules/)).toBeInTheDocument();
  click("Stop guard schedule");
  await screen.findByText(/Schedule off. Check demo setup again/);
  expect(fetch).toHaveBeenCalledTimes(4);
  for (const [index, action] of [[2, "start"], [4, "stop"]] as const) {
    expect(fetch).toHaveBeenNthCalledWith(index, "/control/demo-setup/" + action, {
      method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: "{}",
    });
  }
});

test("Stop works immediately on a fresh page and after uncertain starts, stops and failed checks", async () => {
  const fetch = showGlobal();
  fetch.mockRejectedValueOnce(new Error("private transport detail"))
    .mockResolvedValueOnce(scheduled("off", 0, "ready"))
    .mockRejectedValueOnce(new Error("private transport detail"))
    .mockRejectedValueOnce(new Error("private transport detail"))
    .mockResolvedValueOnce(scheduled("off", 0, "unavailable"));
  expect(fetch).not.toHaveBeenCalled();
  click("Stop guard schedule");
  await screen.findByText(/Could not confirm the schedule stopped/);
  click("Check demo setup");
  await screen.findByRole("button", { name: "Start guard schedule" });
  click("Start guard schedule");
  await screen.findByText(/Could not confirm the schedule started/);
  expect(button("Stop guard schedule")).toBeEnabled();
  click("Check demo setup");
  await screen.findByText(/Could not check demo setup/);
  expect(screen.queryByText(/private transport detail/)).toBeNull();
  expect(screen.queryByRole("button", { name: "Start guard schedule" })).toBeNull();
  click("Stop guard schedule");
  await screen.findByText(/Schedule off. Check demo setup again/);
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([
    "/control/demo-setup/stop", "/control/demo-setup", "/control/demo-setup/start",
    "/control/demo-setup", "/control/demo-setup/stop",
  ]);
});

test.each(["missing", "conflict", "unavailable"])("an automatically stopped schedule cannot restart with a %s guard", async (state) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(scheduled("stopped", 3, state));
  click("Check demo setup");
  await screen.findByText(/Verified pairs: 3/);
  expect(screen.getByText(/Schedule stopped/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Start guard schedule" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(1);
});

test("a delayed Cloud check cannot undo a local stop in the panel", async () => {
  const fetch = showGlobal();
  const check = Promise.withResolvers<Response>();
  fetch.mockReturnValueOnce(check.promise)
    .mockResolvedValueOnce(scheduled("off", 1, "unavailable"));
  click("Check demo setup");
  expect(button("Stop guard schedule")).toBeEnabled();
  click("Stop guard schedule");
  await screen.findByText(/Schedule off. Check demo setup again/);
  const stale = scheduled("running", 1, "ready");
  check.resolve(stale);
  await waitFor(() => expect(stale.bodyUsed).toBe(true));
  expect(screen.getByText(/Schedule off. Check demo setup again/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Stop guard schedule" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(2);
});

test("a running schedule can stop while a manual exercise awaits Cloud", async () => {
  const fetch = showGlobal();
  const exercise = Promise.withResolvers<Response>();
  fetch.mockResolvedValueOnce(scheduled("running", 2, "ready"))
    .mockReturnValueOnce(exercise.promise)
    .mockResolvedValueOnce(scheduled("off", 2, "unavailable"));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Exercise guard" });
  click("Exercise guard");
  expect(button("Stop guard schedule")).toBeEnabled();
  click("Stop guard schedule");
  await screen.findByText(/Schedule off. Check demo setup again/);
  const stale = scheduled("running", 2, "verified");
  exercise.resolve(stale);
  await waitFor(() => expect(stale.bodyUsed).toBe(true));
  expect(screen.getByText(/Schedule off. Check demo setup again/)).toBeInTheDocument();
});

test.each(["missing", "partial"])("creates the scoped evaluator only after confirmation when %s", async (state) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, evaluation: { state } }))
    .mockResolvedValueOnce(Response.json({ ...report, evaluation: { state: "ready", passed: 0, failed: 0, sampled: true } }));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Review evaluation setup" });
  click("Review evaluation setup");
  const dialog = screen.getByRole("dialog");
  expect(dialog).toHaveTextContent("grot-orchestrator");
  expect(dialog).toHaveTextContent(/future/i);
  expect(dialog).toHaveTextContent(/persist/i);
  expect(dialog).toHaveTextContent(/full fictional content/i);
  expect(dialog).toHaveTextContent(/220/);
  click("Cancel");
  expect(fetch).toHaveBeenCalledTimes(1);
  click("Review evaluation setup");
  click("Create evaluation");
  await screen.findByText(/Passing: 0/);
  expect(screen.getByText(/Failing: 0/)).toBeInTheDocument();
  expect(fetch).toHaveBeenLastCalledWith("/control/demo-setup/evaluation", {
    method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: "{}",
  });
  expect(screen.queryByRole("button", { name: "Review evaluation setup" })).toBeNull();
});

test.each(["ready", "conflict", "unavailable"])("does not offer evaluation creation for %s", async (state) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, evaluation: { state } }));
  click("Check demo setup");
  await screen.findByText(report.destination);
  expect(screen.queryByRole("button", { name: "Review evaluation setup" })).toBeNull();
  expect(screen.getByText(/Evaluation results unavailable/)).toBeInTheDocument();
  if (state === "conflict") expect(screen.getByText(/existing evaluation.*unchanged/i)).toBeInTheDocument();
});

test.each([
  { state: "bogus" }, { state: "ready", passed: -1 }, { state: "ready", failed: 1.5 },
  { state: "ready", sampled: "yes" }, { state: "ready", sampled: true, passed: 1 },
])("rejects malformed evaluation status", async (evaluation) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, evaluation }));
  click("Check demo setup");
  await screen.findByRole("alert");
  expect(screen.queryByRole("button", { name: "Review evaluation setup" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Create guard" })).toBeNull();
});

test("shows sampled evaluation counts as a recent sample", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, evaluation: { state: "ready", passed: 12, failed: 3, sampled: true } }));
  click("Check demo setup");
  await screen.findByText(/Passing: 12/);
  expect(screen.getByText(/Failing: 3/)).toBeInTheDocument();
  expect(screen.getByText(/100 most recent/i)).toBeInTheDocument();
});

test.each([undefined, { available: 0, verified: false }, { available: 1, verified: false }])(
  "does not offer feedback without two eligible conversations",
  async (feedback) => {
    const fetch = showGlobal();
    fetch.mockResolvedValueOnce(Response.json({ ...report, feedback }));
    expect(fetch).not.toHaveBeenCalled();
    click("Check demo setup");
    await screen.findByText(report.destination);
    expect(screen.queryByRole("button", { name: "Review reader feedback" })).toBeNull();
    expect(fetch).toHaveBeenCalledTimes(1);
  },
);

test("sends one fictional feedback pair only after confirmation", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, feedback: { available: 2, verified: false } }))
    .mockResolvedValueOnce(Response.json({ ...report, feedback: { available: 2, verified: true } }));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Review reader feedback" });
  click("Review reader feedback");
  const dialog = screen.getByRole("dialog");
  expect(dialog).toHaveTextContent(/thumbs up and thumbs down/i);
  expect(dialog).toHaveTextContent(/separate.*recent/i);
  expect(dialog).toHaveTextContent(/persist/i);
  click("Cancel");
  expect(fetch).toHaveBeenCalledTimes(1);
  click("Review reader feedback");
  click("Send feedback");
  await screen.findByText(/Both ratings were verified for this action/i);
  expect(fetch).toHaveBeenLastCalledWith("/control/demo-setup/feedback", {
    method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: "{}",
  });
});

test("an uncertain feedback action prompts a recheck and hides further actions", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, feedback: { available: 2, verified: false } }))
    .mockRejectedValueOnce(new Error("private transport detail"));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Review reader feedback" });
  click("Review reader feedback");
  click("Send feedback");
  await screen.findByText(/one rating may have landed/i);
  expect(screen.getByRole("alert")).toHaveTextContent(/check demo setup again/i);
  expect(screen.queryByText(/private transport detail/)).toBeNull();
  expect(screen.queryByRole("button", { name: "Review reader feedback" })).toBeNull();
});

test.each([
  null, { available: -1, verified: false }, { available: 3, verified: false },
  { available: 1.5, verified: false }, { available: 2 }, { available: 2, verified: "yes" },
])("rejects invalid feedback status", async (feedback) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, feedback }));
  click("Check demo setup");
  await screen.findByRole("alert");
  expect(screen.queryByRole("button", { name: "Review reader feedback" })).toBeNull();
});

test("does not claim success if feedback was not verified", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...report, feedback: { available: 2, verified: false } }))
    .mockResolvedValueOnce(Response.json({ ...report, feedback: { available: 2, verified: false } }));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Review reader feedback" });
  click("Review reader feedback");
  click("Send feedback");
  await screen.findByText(/one rating may have landed/i);
  expect(screen.queryByText(/Both ratings were verified/i)).toBeNull();
});

const reviewSetup = { ...report, review: "missing", feedback: { available: 2, verified: false } };

test("human review requires explicit confirmation before saving the two turns", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json(reviewSetup))
    .mockResolvedValueOnce(Response.json({ ...reviewSetup, review: "ready" }));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Prepare human review" });
  click("Prepare human review");
  const dialog = screen.getByRole("dialog");
  for (const text of [report.destination, "Grot match desk review", /two recent/i, /one question/i, /persist/i, /no reviews/i]) {
    expect(dialog).toHaveTextContent(text);
  }
  click("Cancel");
  expect(fetch).toHaveBeenCalledTimes(1);
  click("Prepare human review");
  click("Create review queue");
  expect(button("Check demo setup")).toBeDisabled();
  const link = await screen.findByRole("link", { name: "Open human review" });
  expect(link).toHaveAttribute("href", report.destination + "/a/grafana-agento11y-app/evaluation/review-queues");
  expect(screen.queryByRole("button", { name: "Prepare human review" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(fetch).toHaveBeenLastCalledWith("/control/demo-setup/review", {
    method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: "{}",
  });
});

test.each([
  { review: "conflict", message: /inspect the existing/i },
  { review: "unavailable", message: /review permissions/i },
  { review: "ready", message: /open human review/i },
  { review: "missing", feedback: { available: 1, verified: false }, message: /wait for two/i },
  { review: "missing", feedback: undefined, message: /wait for two/i },
])("explains the review state and withholds unavailable writes", async ({ message, ...partial }) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...reviewSetup, ...partial }));
  click("Check demo setup");
  await screen.findByText(message);
  expect(screen.queryByRole("button", { name: "Prepare human review" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(1);
});

test("a malformed review status never enables setup", async () => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json({ ...reviewSetup, review: "private response" }));
  click("Check demo setup");
  await screen.findByRole("alert");
  expect(screen.queryByText(/private response/)).toBeNull();
  expect(screen.queryByRole("button", { name: "Create guard" })).toBeNull();
});

test.each(["missing", undefined])("an unverified review action clears stale controls until a fresh check", async (review) => {
  const fetch = showGlobal();
  fetch.mockResolvedValueOnce(Response.json(reviewSetup))
    .mockResolvedValueOnce(Response.json({ ...reviewSetup, review }));
  click("Check demo setup");
  await screen.findByRole("button", { name: "Prepare human review" });
  click("Prepare human review");
  click("Create review queue");
  expect(await screen.findByRole("alert")).toHaveTextContent(/check demo setup again/i);
  expect(screen.queryByRole("link", { name: "Open human review" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Prepare human review" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(2);
});
