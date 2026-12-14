"""Generate the portable Grot pilot dashboard for Grafana Cloud."""

import json
from pathlib import Path

PROM = {"type": "prometheus", "uid": "grafanacloud-prom"}
LOKI = {"type": "loki", "uid": "grafanacloud-logs"}
PILOT = 'k8s_cluster_name="grot-pilot",gen_ai_operation_name="generateText"'
NAMES = "agy|grok-build|cursor|cursor-full|cursor-no-tool-content|copilot|opencode|opencode:build|pi|mistral-vibe|hermes|kiro|claude-code|codex"
TOKENS = "claude_code_token_usage_tokens_total"
panels = []


def chart(title, query, legend, unit="short", *, logs=False, note=""):
    index = len(panels)
    source = LOKI if logs else PROM
    panels.append(
        {
            "id": index + 1,
            "title": title,
            "description": note,
            "type": "timeseries",
            "datasource": source,
            "gridPos": {"x": index % 2 * 12, "y": index // 2 * 9, "w": 12, "h": 9},
            "fieldConfig": {"defaults": {"unit": unit, "min": 0}, "overrides": []},
            "targets": [
                {
                    "datasource": source,
                    "refId": "A",
                    "expr": query,
                    "legendFormat": legend,
                    "range": True,
                }
            ],
        }
    )


chart(
    "Backend spend over 15 minutes",
    f'sum by (gen_ai_agent_name) (increase(agento11y_generation_cost_usd_total{{gen_ai_agent_name=~"{NAMES}"}}[15m]))',
    "{{gen_ai_agent_name}}",
    "currencyUSD",
    note="Use a dedicated demo stack. Spend includes all producers with matching agent names. Unpriced generations can be absent.",
)
chart(
    "Model calls over 15 minutes",
    f"sum by (agento11y_tag_team) (increase(gen_ai_client_operation_duration_seconds_count{{{PILOT}}}[15m]))",
    "{{agento11y_tag_team}}",
)
chart(
    "Claude Code tokens over 15 minutes",
    f"sum by (type) (increase({TOKENS}[15m]))",
    "{{type}}",
    note="Native client counters include all Claude Code sessions on this stack.",
)
chart(
    "Claude Code input served from cache",
    f'sum(increase({TOKENS}{{type="cacheRead"}}[15m])) / sum(increase({TOKENS}{{type=~"input|cacheRead|cacheCreation"}}[15m]))',
    "Cache hits",
    "percentunit",
)
chart(
    "Claude Code tool results over 15 minutes",
    'sum by (tool_name) (count_over_time({service_name="claude-code"} |= "claude_code.tool_result" [15m]))',
    "{{tool_name}}",
    logs=True,
    note="User-configured MCP calls appear as mcp_tool by default.",
)
chart(
    "Codex tool calls over 15 minutes",
    "sum by (tool) (increase(codex_tool_call_total[15m]))",
    "{{tool}}",
)
chart(
    "Provider errors over 15 minutes",
    f'sum by (gen_ai_agent_name) (increase(gen_ai_client_operation_duration_seconds_count{{{PILOT},error_type!=""}}[15m]))',
    "{{gen_ai_agent_name}}",
    note="Activate Terminal provider errors. A quiet pilot has no error series.",
)
chart(
    "Output tokens over 15 minutes",
    f'sum by (agento11y_tag_repo) (increase(gen_ai_client_token_usage_sum{{{PILOT},gen_ai_token_type="output"}}[15m]))',
    "{{agento11y_tag_repo}}",
)

chart(
    "Output tokens by branch over 15 minutes",
    f'sum by (agento11y_tag_git_branch) (increase(gen_ai_client_token_usage_sum{{{PILOT},gen_ai_token_type="output",agento11y_tag_git_branch!=""}}[15m]))',
    "{{agento11y_tag_git_branch}}",
)
chart(
    "Skill loads over 15 minutes",
    'sum by (gen_ai_agent_name, gen_ai_skill_name) (increase(gen_ai_client_operation_duration_seconds_count{k8s_cluster_name="grot-pilot",gen_ai_operation_name="execute_tool",gen_ai_skill_name!="",agento11y_tool_execution_kind="load_skill"}[15m]))',
    "{{gen_ai_agent_name}} / {{gen_ai_skill_name}}",
    note="A tool-using session loads the review skill once. Allow two samples before reading the increase.",
)

dashboard = {
    "uid": "grot-coding",
    "title": "Grot International | Coding pilot",
    "schemaVersion": 39,
    "tags": ["synthkit", "coding"],
    "timezone": "browser",
    "time": {"from": "now-1h", "to": "now"},
    "refresh": "1m",
    "panels": panels,
}
Path(__file__).with_name("grot-coding.json").write_text(json.dumps(dashboard, indent=2) + "\n")
