---
description: Check a destination stack and create the guard, mapping, evaluation and review resources for the Grot demo.
kind: guide
reader: operator
---

# Grot demo stack setup

This page covers the **Grot demo setup** actions in the control console. They
read and, when you confirm, change the destination Grafana Cloud stack. Run the
demo itself from [Grot International demo](grot-demo.md).

## Check and configure a Grot demo stack

Use **Global controls > Grot demo setup** on a single live container.
Keep the console on loopback or behind an authenticated TLS proxy that
preserves the host. Anyone with the control password can request the setup
actions available to the server. Leave the following settings out on shared
consoles where that would be inappropriate.

- Set `CONTROL_TOKEN` to a private control password. Sign in as `control`.
- Set `GC_DEMO_GRAFANA_URL` to the stack's HTTPS origin and
  `GC_DEMO_GRAFANA_TOKEN` to a Grafana service account token for that stack.
  Keep it separate from ingestion credentials. Use only the permissions
  needed for the actions below. The token stays on the server.
- Configure OTLP and Agent Observability delivery for that same tenant.
  Use normal live mode with HA off. For browser events also configure Faro
  as described in the [match desk walkthrough](grot-demo.md#grot-international-match-desk).

Choose **Check demo setup**. This reads the plugin tenant and endpoints,
guard inventory, Knowledge Graph onboarding and mapping, Cloud processor
settings and recent span and service graph series. It also looks for browser
events over 15 minutes and orchestrator generations among the first 100
agents. These checks need plugin and datasource read access. The queries
use the standard Cloud Prometheus and Loki datasource UIDs. An unavailable
read can mean insufficient access. A previous generation can remain visible
after emission stops. Use the walkthrough to check a fresh conversation.

| Action | Scope and verification |
| --- | --- |
| **Create guard** | Requires guard rule write access. Creates a postflight tool filter for `grot-guard-demo` only. Conflicting or overlapping policies block the action. |
| **Exercise guard** | Sends a fictional Read and Edit proposal to Cloud. Expect Read allowed and Edit denied. Open the rule's denied decisions for the last 24 hours in Agent Observability. No file, tool or model runs. |
| **Review redaction rule** | [Create a scoped redaction rule](#test-ticket-redaction) to mask a fictional match ticket. |
| **Test ticket redaction** | Submit one fictional lookup proposal. The probe checks the transformed arguments and never runs the tool. |
| **Apply mapping** | Requires an onboarded Knowledge Graph and recording rule write access. Creates `grot-matchdesk` for the `grot` namespace on `grot-sports`. Leave other writers idle during setup. The API has no conditional create. Check again after the graph refreshes. |
| **Prepare human review** | [Create a review queue](#prepare-human-review) for two fictional conversations. A presenter supplies the answers. |
| **Review reader feedback** | Requires two recent full-content match desk conversations. [Send one pair](#send-fictional-reader-feedback) of persistent fictional ratings. |
| **Review evaluation setup** | Check the destination and scope, then choose **Create evaluation**. Requires evaluator and rule write access. Creates only the missing parts of the match desk evaluation. |
| Cloud metrics generation | Review the stack name, current processors, additions and any collection restart. Confirm only if you intend to change the entire stack. Collection can increase usage and charges across all services. |

### Send fictional reader feedback

Leave this action off to send no feedback. With full fictional content
enabled, let the match desk serve a few requests. Choose **Check demo
setup**. Once two recent turns are available, choose **Review reader
feedback**, then **Send feedback**. This submits one thumbs up and one
thumbs down on different conversations. Both are synthetic user reactions.
They use no model, evaluator or human review queue.

The container remembers up to 32 sets of correlation IDs from successful
match desk exports. It can use turns from 15 seconds to 15 minutes old.
Switching to metadata only stops new candidates. Previously captured turns
remain eligible until they expire or the container restarts. The browser
cannot supply a target or a comment.

The Grafana account needs conversation and rating read access. The
delivery credential must allow conversation ratings. Before writing,
synthkit checks each stored orchestrator generation against the local
conversation, trace and span, confirms captured text and requires no
existing feedback. A delay in Cloud indexing can prevent confirmation.
It reads each rating back. An interrupted action can leave one or both
ratings in Cloud. Check **Conversations** before trying again. The next
action uses fresh candidates. Ratings persist after shutdown.

### Prepare human review

Enable full fictional content for the match desk. Wait until the setup
check finds two recent reader conversations from this process. Select
**Prepare human review**, check the destination and choose **Create review
queue**. The Grafana account needs Agent Observability data and conversation
read access and evaluation write access. Leave other setup writers idle.

Synthkit verifies both orchestrator generations, creates the human question
`grot_desk_review`, creates **Grot match desk review**, saves the two
conversations and adds them to the collection. It links the question to
that collection and checks for two pending reviews. Choose **Open human
review** to inspect them. Only a person should answer the question.

These resources persist. A later check recognises an existing queue,
including after a presenter has reviewed an answer. An incomplete inventory,
a conflicting name or an interrupted setup blocks creation. Check the
question, collection, saved conversations and queue in Grafana before
taking further action. Synthkit never resumes a partial setup or removes
existing items.

### Check answer length

The fictional desk allows 220 characters on a reader card. Cloud checks
every eligible user-visible chat answer from `grot-orchestrator` with the
`grot_desk_brief` regular expression. No model runs. Keep fictional content
enabled for this demo. Metadata alone cannot supply an answer to score.

Leave other writers idle during creation. The evaluator and rule are separate
writes. A partial setup can resume with a matching evaluator. A conflicting
definition, another rule referencing that evaluator, or an incomplete inventory
blocks creation. The check reads up to 500 evaluators and 500 rules.

Choose **Check demo setup** after new traffic arrives. The counts cover
up to 100 recent scores from this rule. An unavailable sample can mean
missing read access. Open the rule in Agent Observability to inspect the
answers. Both objects persist after shutdown. Disable the rule in Grafana
to stop scoring.

### Test ticket redaction

Choose **Review redaction rule** and check the destination before selecting
**Create redaction rule**. The rule `grot_redaction_demo` applies only to
`grot-redaction-demo`. It persists in Cloud. Conflicting rules or incomplete
inventories block setup.

Choose **Test ticket redaction**, then **Send ticket probe**. Cloud should
allow the fictional lookup after masking its ticket number. The console
reports **verified** only when Cloud replaces the number with `[REDACTED]`
and preserves the rest of the proposal. Open the rule in **Guards** and
check its redaction count. Allow time for metrics to arrive. The ten-minute
guard schedule continues to send only Read and Edit proposals.

### Keep guard decisions visible

For an unattended demo, check the stack, then choose **Start guard schedule**.
The first pair runs after ten minutes. Each pair checks the destination and
rule again before submitting the same fictional Read and Edit proposals.
The next interval starts after the pair completes. A busy interval is skipped.
Use **Check demo setup** to refresh the number of verified pairs. This count
excludes manual exercises.

A changed policy, timeout or unexpected decision stops the schedule. Check
the rule before restarting. **Stop guard schedule** works even if the Cloud
checks fail. It cancels an in-flight request but cannot retract a proposal
already delivered. Closing the browser leaves the schedule running. Restarting
the container turns it off. It is independent of the blueprint volume knob.

### Review Cloud settings

Prefer the [Cloud generator](https://grafana.com/docs/grafana-cloud/platform/knowledge-graph/configure/traces-metrics-generation/).
Keep local span metrics off when Cloud produces them. After confirmation,
synthkit checks the activation permission and writer flags, then updates
the existing versioned resource only if it still matches the preview.
It requires update access to that resource. With missing, mixed or unknown
writers, use the linked Grafana settings. Recheck after any failed action
before retrying. Stack changes survive container shutdown. To undo them,
review the scoped rule and mapping in Grafana and restore any processor
changes from your original settings.

The authenticated endpoints are `GET /control/demo-setup` and
`POST /control/demo-setup/{guard,exercise,redaction,exercise-redaction,start,stop,graph,evaluation,feedback,review,generator}`. Send an empty
JSON object for every action except `generator`. The generator action takes only
the `revision` string returned by the preview. Checks perform no writes.
The confirmed generator action alone can use a read-only POST to resolve
the active writer before updating. No action accepts a destination or
arbitrary rule body from the browser.
