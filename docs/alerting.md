# Alerting System

NetWatcher OSS includes a configurable alerting system that monitors network telemetry and agent health, providing real-time notifications via the dashboard and external channels.

## Overview

The alerting system follows a three-tier lifecycle:

```
Alert Definition → Alert Rule → Alert Instance
```

- **Alert Definition**: Templates defining logic for specific metrics
- **Alert Rule**: User-configured thresholds applied to workspaces, agents, or probes
- **Alert Instance**: A triggered event record tracking state and severity

---

## Alert Types

### Threshold-Based Alerts

Static threshold evaluation using fixed values:

| Metric | Probe Types | Description |
|--------|-------------|-------------|
| `packet_loss` | PING, TRAFFICSIM | Loss percentage of the result |
| `latency` | PING, TRAFFICSIM | Average round-trip time in ms |
| `jitter` | PING, TRAFFICSIM | Jitter in ms (PING: standard deviation of round-trip time) |
| `mos` | TRAFFICSIM | Call quality score, 1 to 5. Use `<` (for example `mos < 3.6`). Only voice-mode results carry a score |
| `dns_query_time` | DNS | Triggered when DNS resolution time exceeds threshold |
| `path_silent` | PING, TRAFFICSIM, AGENT, MTR, DNS, HTTP, TLS | Minutes since a probe direction that was reporting last sent a result |
| `offline` | HEARTBEAT | Minutes since the agent last checked in. Agents that have never connected are ignored |

PING and TRAFFICSIM results arrive about once a minute, and one bad result is usually noise. A rule on those types fires only after three results in a row breach it, and its alert resolves after three clean results in a row. For a two-way AGENT probe each direction is counted on its own: the message says "on the return path" when the far end reported the breach, and a clean forward direction does not resolve an alert the return direction raised.

An open alert is tracked per rule and probe, so a workspace-wide rule can have one open alert for each probe that breaches it.

How many results in a row a rule needs depends on how often the result type arrives:

| Result type | In a row to fire or clear |
|-------------|---------------------------|
| PING, TRAFFICSIM, SYSINFO | 3 |
| MTR, DNS, HTTP | 2 |
| TLS, SNMP, and `route_change` | 1 |

An acknowledged alert is still open: it does not fire again while the condition holds, and it resolves by itself when the condition clears.

A rule scoped to an agent covers that agent's own probes and the return paths other agents report toward it.

### Path Stopped Reporting

A path that goes quiet produces no result to compare against a threshold, so `path_silent` is checked on a timer, once a minute, next to the agent offline check. For every direction of every enabled probe it looks up the last stored result.

- A direction counts only once it has reported, so a new probe, or a one-way probe that has no return path, does not fire.
- A direction is silent when its last result is older than the rule's threshold in minutes, and older than three of the probe's own intervals. A traceroute that runs every ten minutes is not late after ten.
- When the reporting agent has stopped checking in, or all of several paths it reports went quiet together, the rule raises one alert about the agent ("has stopped reporting on all 6 of its paths") instead of one per path. The message says whether the agent itself is still checking in.
- Otherwise each silent direction gets its own alert. For a two-way AGENT probe the two directions are separate: the message names the direction and marks the return path.
- The alert resolves when the direction reports again, or when its probe is disabled or deleted. A direction that stays silent stays open, however long.

A sensible starting rule is `path_silent > 10` workspace-wide at warning severity. Use it together with an `offline` rule: `offline` tells you an agent is gone, `path_silent` tells you a path went quiet while both ends are still up.

### Baseline-Based Alerts

Dynamic thresholds calculated from historical data using standard deviation:

| Threshold type | Probe Types | Description |
|----------------|-------------|-------------|
| `dynamic_stddev` | PING, TRAFFICSIM, HTTP | Limit = baseline average + (standard deviation × multiplier) |
| `dynamic_percentile` | PING, TRAFFICSIM, HTTP | Limit = the chosen percentile of the baseline |

**Configuration:**
- Baseline window: 7/14/30 days
- Multiplier: Configurable standard deviation multiplier per severity
- Percentile support: P50/P90/P95/P99

A baseline limit is used only once the probe has at least 30 results in the window; before that the rule's fixed threshold applies. The limit always keeps a margin from the baseline average (20% of it, and at least 1 point of loss, 2 ms of jitter or 5 ms of delay), so a very steady path does not alert on a wobble. Baselines are recomputed every 15 minutes. The alert records the limit that was applied.

### DNS Alerts

| Metric | Description |
|--------|-------------|
| `dns_query_time` | Time the resolver took to answer, in ms |
| `dns_query_failure` | The lookup errored or the resolver answered with anything but success |
| `dns_nxdomain` | The resolver said the name does not exist |

### HTTP and Certificate Alerts

| Metric | Description |
|--------|-------------|
| `http_status` | Status code the site returned (for example `>= 400`) |
| `http_ttfb` | Time to first byte, in ms |
| `http_total_ms` | Time for the whole request, in ms |
| `tls_expiry_days` | Days until the certificate a TLS probe sees expires (for example `< 14`) |

A request that gets no response at all (connection refused, timeout, DNS failure) has no status or timing to compare. It fires any HTTP rule on that probe, with the error in the message.

### Traceroute Alerts

| Metric | Description |
|--------|-------------|
| `end_hop_loss` | Loss at the destination; 100% when the trace never arrives |
| `end_hop_latency` | Average delay at the destination, in ms. Not checked when the trace never arrives |
| `worst_hop_loss` | Highest loss at any hop that answered |
| `route_change` | The trace took a different path than the one recorded for the probe |

`route_change` compares the forward direction only. Once a changed route has held for six hours without interruption it becomes the recorded route and the alert resolves, so the next change is caught too.

### System Alerts

| Metric | Description |
|--------|-------------|
| `cpu_usage` | CPU in use between two consecutive system reports, in percent |
| `memory_usage` | Memory applications cannot get back, in percent. Disk cache is not counted |

### Workspace Analysis Alerts

The background analysis runs every five minutes per workspace and checks these rules. Each finding gets its own alert, and an alert resolves when the analysis stops reporting the finding.

| Metric | Description |
|--------|-------------|
| `health_score` | Overall workspace health score, 0 to 100 (for example `< 70`) |
| `incident_count` | Number of warning and critical incidents. Informational findings are not counted |
| `latency_baseline` | A path's latency at least doubled against its 7-day average |
| `loss_baseline` | A path started losing packets after a clean 7 days |
| `ip_change` | An agent's public address changed |
| `isp_change` | An agent's provider changed |

---

## Alert Rules

Rules are configured per workspace, in the **Alert rules** section of the **Edit workspace** page.

### Rule Configuration

| Field | Description |
|-------|-------------|
| `name` | Human-readable rule name |
| `metric` | One of the metrics listed above |
| `operator` | `>`, `>=`, `<`, `<=`, `=` |
| `threshold` | Numeric threshold value |
| `severity` | `info`, `warning`, `critical` |
| `probe_id` | Optional: check one probe only. Send `0` on update to clear |
| `agent_id` | Optional: check one agent only. For probe metrics this covers the probes the agent runs and the return direction of probes other agents run toward it. Send `0` on update to clear |
| `cooldown_minutes` | Shortest time between alerts for the same path or agent (default 5, `0` for none) |
| `notify_email`, `notify_webhook` | Channels to notify besides the panel |
| `notify_resolved` | Also notify those channels when the alert clears on its own (default on) |
| `webhook_url`, `webhook_secret` | Where webhooks go, and the optional signing secret. The secret is write-only: the API returns `has_webhook_secret` instead of the value, and an empty value on update keeps the stored one |
| `use_baseline` | Use dynamic baseline thresholds instead of static |
| `baseline_multiplier` | Standard deviation multiplier for baseline (default: 2.0) |

### Compound Conditions

Alert rules can use AND/OR logic for complex conditions:

```json
{
  "name": "High Latency + Packet Loss",
  "conditions": [
    { "metric": "latency", "operator": ">", "threshold": 100 },
    "AND",
    { "metric": "packet_loss", "operator": ">", "threshold": 5 }
  ]
}
```

### Notification Channels

| Channel | Description |
|---------|-------------|
| **Panel** | Always-on dashboard alerts with navbar badge |
| **Email** | Email workspace members via configured SMTP |
| **Webhook** | HTTP POST to configured URL with HMAC signature |

Email and webhook are sent when an alert opens and, unless the rule turns
`notify_resolved` off, again when it clears on its own. The second message
says when the problem ended and how long it lasted. An alert resolved by hand
in the panel sends nothing.

### One Alert per Direction

A two-way probe between agents is checked in each direction, and each
direction has its own alert: loss on the return path opens an alert marked
"(return path)" and clears when the return path recovers, whatever the
forward direction is doing. A workspace-wide rule likewise opens one alert per
probe and direction, and the cooldown is counted separately for each.

---

### Agent Offline Detection

The agent offline alert is automatically triggered when:
- No heartbeat received within 60 seconds of expected interval
- Agent has not reported any probe data
- Agent was previously online but stopped responding

**Auto-recovery:** Alert automatically resolves when agent reconnects and resumes heartbeat.

---

## Incidents in Reports

Voice quality reports list the incidents inside their window: times a path stopped reporting, lost packets, had high jitter or ran slower than its normal. The agent, workspace voice and workspace summary PDFs carry the same section as the report pages in the panel: a sentence summing the incidents up, a timeline, and for each incident when it happened, its cause, and whether an alert was raised. The PDF prints the 12 most serious and counts the rest.

### Causes

Each incident is labelled with what the evidence points at. A label is given only when one cause explains at least half of the incident's time. Otherwise the report describes what happened and names no cause.

| Label | Evidence |
|-------|----------|
| Reporting agent offline | The agent that reports the path sent no system reports during the gap |
| Reporting agent likely offline | Several paths reported by the same agent went quiet together, and it sends no system reports to confirm it |
| Far-end agent offline | The reporting agent kept sending system reports and the agent at the other end did not |
| Agent up, path quiet | The reporting agent kept sending system reports and only this path's results stopped |
| Agent up, probes quiet | The agent kept sending system reports and none of its paths reported |
| Agent's own connection | At least two thirds of the agent's measured paths, to different destinations, degraded at the same time. Needs three or more paths |
| Far end unreachable | Every packet was lost while the path kept reporting |
| Both directions at once | Forward and return degraded together |
| One direction only | The other direction stayed clean |

An agent's system reports are its heartbeat here. They only count as evidence when the agent sends them regularly while it is up, judged over the hours in which it reported at all, so a long outage does not hide a regular reporter and a sparse reporter is never called offline for a quiet stretch.

Maintenance windows and route changes are not used as causes.

### Alerts for Incidents

Each incident is matched to the alerts raised for the same direction, or for its reporting agent, within 15 minutes of the incident's times. The report then says one of three things:

- An alert was raised, and the "Alerts that fired" table names the incident each alert belongs to.
- No alert was raised because no enabled rule watches for it. The report names the rule type that would.
- No alert was raised although a rule covers it. The threshold may be too loose, or the rule was added or enabled afterwards.

| Incident | Rules that cover it |
|----------|---------------------|
| No results | `path_silent`, `offline` |
| Packet loss | `packet_loss`, `loss_baseline`, `mos` |
| Jitter | `jitter`, `mos` |
| Slower than normal | `latency`, `latency_baseline`, `mos` |

The report data carries this as `cause`, `cause_label`, `alert_ids`, `alert_gap` (`no_rule` or `rule_did_not_fire`) and `alert_hint` on each issue, `incident_id` and `incident_title` on each alert, and `unalerted_count` in the summary.

## Webhook Notifications

When an alert opens or clears, the system sends an HTTP POST request to the configured webhook URL. The `event` field says which.

### Headers

```
Content-Type: application/json
User-Agent: NetWatcher-Alert/1.0
X-NetWatcher-Signature: sha256=<hmac_signature>
```

### Payload

```json
{
  "alert_id": 123,
  "workspace_id": 1,
  "probe_id": 45,
  "agent_id": 10,
  "probe_type": "PING",
  "probe_name": "Core Router Ping",
  "probe_target": "10.0.0.1",
  "agent_name": "Edge-Node-01",
  "panel_url": "https://panel.example.com/workspaces/1/agents/10/probes/45",
  "metric": "packet_loss",
  "value": 5.2,
  "threshold": 1.0,
  "severity": "critical",
  "message": "Packet loss: 5.2% (limit 1.0%)",
  "triggered_at": "2026-01-12T20:30:00Z",
  "event": "triggered",
  "status": "active",
  "rule_name": "Core loss"
}
```

A cleared alert sends the same body with `"event": "resolved"`,
`"status": "resolved"`, and two more fields: `resolved_at` and
`duration_seconds` (how long the alert was open). Receivers written before
`event` existed only ever saw triggered alerts; check the field before
treating a request as a new problem.

`panel_url` is absolute when the controller knows the panel's address
(`PANEL_ENDPOINT`), and a path otherwise.

### HMAC Verification

If a webhook secret is configured, verify the signature:

```go
mac := hmac.New(sha256.New, []byte(secret))
mac.Write(payloadJSON)
expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
// Compare with X-NetWatcher-Signature header
```

---

## Alert States

| State | Description |
|-------|-------------|
| `active` | Alert triggered and requires attention |
| `acknowledged` | User acknowledged, still monitoring |
| `resolved` | Condition cleared or manually resolved |

---

## Global Alerts View

Access `/workspaces/alerts` to view alerts across all workspaces:

- **Stats Cards**: Active, Acknowledged, Resolved counts
- **Status Filtering**: Tab-based navigation
- **Inline Actions**: Acknowledge or Resolve directly from list
- **Deep Links**: Click agent/probe names to navigate

---

## API Endpoints

See [API Reference](./api-reference.md#alert-endpoints) for complete endpoint documentation.

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/workspaces/alerts` | GET | List alerts across workspaces |
| `/workspaces/alerts/count` | GET | Get active alert count |
| `/alerts/{id}` | PATCH | Update alert status |
| `/workspaces/{id}/alert-rules` | GET | List workspace rules |
| `/workspaces/{id}/alert-rules` | POST | Create alert rule |
| `/workspaces/{id}/alert-rules/{ruleId}` | PATCH | Update rule |
| `/workspaces/{id}/alert-rules/{ruleId}` | DELETE | Delete rule |
