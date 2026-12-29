# UI/UX Improvements & Design Suggestions

> Last reviewed: December 2026 (against `master` @ `dc2ee97`)
>
> This is a backlog of design and UX suggestions for the panel (`panel/`). It comes from reading
> the code, not from a live walkthrough or user research, so treat each item as a hypothesis worth
> checking in the running app before committing to it. For code-structure cleanup (dead files,
> composables, backend), see [Simplifications](./simplifications.md). For product features, see the
> [Roadmap](./ROADMAP.md).

## Progress

First foundations pass (December 2026):

- ✅ **Feedback:** `useToast()` + `<ToastHost>` and `confirmDialog()` + `<ConfirmDialog>` are mounted
  in `App.vue`. Every `alert()`/`confirm()` is gone. The workspace page now shows a load error
  with Retry, and warns when its 30-second status poll keeps failing (§2).
- ✅ **Linkable state:** `useQueryState()` backs the workspace view, search and sort
  (`?view=`, `?q=`, `?sort=`) and the agent tab (`?tab=`) (§3).
- ✅ **Tabs:** `<TabBar>` follows the WAI-ARIA tabs pattern (roles, arrow keys/Home/End,
  roving tabindex) and is used on the agent page (§7).
- ✅ **Workspace page:**
  - The search/sort bar shows only on the grid it filters.
  - "No agents found" no longer appears under the other views.
  - The "Location" sort works (it was a no-op).
  - Viewers no longer see a "Create agent" button they can't use.
  - "AI Status" is renamed to "Health Summary".
- ✅ **Navigation and dead code:**
  - Removed the duplicate "Home" nav item.
  - Added `aria-label` to the icon-only header buttons.
  - Deleted `HomeView`, `NavSidebar`, `Widget` and `ResponsiveTable`.
- ✅ **Correctness:**
  - The panel's MOS formula now uses the G.107 `7e-6` coefficient, matching the controller
    and agent.
  - `hasMinimumRole` now fails closed on an unknown required role.
- ✅ **Tests:** 10 → 202 unit tests (status, MOS, probe grouping, permissions, agent status,
  and the new composables and components).

Second pass (quick wins + e2e):

- ✅ **Errors surface:**
  - Alert acknowledge/resolve failures now show a toast.
  - Failed probe data fetches (internal and shared probe pages) raise one "Partial data" warning
    instead of leaving charts silently empty.
  - Alert-rule and share-link errors are readable.
- ✅ **`<StateBlock>`** for loading/empty/error, used on the workspace and reports pages. Empty
  states explain what agents and reports are (§5).
- ✅ **Stat cards are filters:** Online/Stale/Offline toggle `?status=`; "Clear filters" resets
  search and status.
- ✅ **Visual fixes:**
  - A global dark-mode wildcard (`[class*="stat-"]`) painted a slate box behind every stat label
    and value. Text pieces are now exempt.
  - The probe page's stat values no longer truncate.
  - A leftover `.bi::before { content: "" }` in `Probe.vue` had hidden every icon on the probe
    page since January, including its reload buttons.
- ✅ **Console:** the 90 `console.log` calls are now `console.debug` (hidden by default), and Vue
  warnings use `console.warn`.
- ✅ **E2E:** Playwright suite in `panel/e2e/` (20 tests; see its README). It caught, and we fixed:
  - The confirm dialog opened *behind* the share modal (z-index 1080 vs 9999). It now stacks
    above every modal.
  - 41 icon-only buttons had no accessible name. They now have `aria-label`.
  - The user menu always said "Administrator". It now shows "Site admin" or the user's email.

Third pass (explaining the data, December 2026):

- ✅ **One vocabulary for "is this OK?":** `src/utils/metricGuide.ts` holds the plain-language
  label, caption and explanation for each metric, the rating thresholds (the same ones as the
  connectivity matrix legend), and `summarisePath()` / `summariseTargets()`, which turn numbers
  into a one-sentence verdict.
- ✅ **Shared pieces:** `<VerdictBanner>` (status, headline, reasons), `<MetricTile>` (label, value,
  caption, hint, tone) and `<InfoHint>` (hover, focus or tap) in `components/ui/`.
- ✅ **Probe pages (internal and shared):**
  - A verdict sits above the charts, e.g. "1.1.1.1 is reachable and responding normally", with
    the average, 95th percentile, loss and estimated call quality behind it.
  - The subtitle says what is measured ("Ping and traceroute from Office, every 60 s") instead of
    "information about this target".
  - Latency tiles have captions and hints, and only values outside the healthy range are coloured.
    The emoji icons and the two extra colour scales are gone (hex budget 348 → 297).
  - The latency chart legend was drawn off-canvas and never visible. It now shows, with plain
    series names.
  - Each section says what it shows and what to use it for.
  - The route map sizes itself to the route. A 2-hop path no longer leaves a 700 px empty box.
- ✅ **Agent page:** a "what this agent sees" banner with one chip per target (status, latency,
  link to the probe page). An offline agent says so, and says its figures are stale. The health
  score has a hint explaining how it is calculated. The doubled gap under the tabs is fixed.
- ✅ **Workspace page:** each of the seven views has a one-line description of what it answers.
  Agent cards no longer repeat "Just now" and the location twice, and a never-connected agent
  reads "Not set up" with what to do next.

- ✅ **DNS, HTTP and TLS results:** the same verdict banner sits above the tiles
  (`summarizeService()` in `utils/serviceResults.ts`). The latest check decides the headline;
  earlier failures are counted in the detail, and under 95% success a service that works now is
  called degraded. NXDOMAIN and a certificate close to expiry are explained, not just flagged.

- ✅ **Target health on agent cards:** each reporting agent's card says how its targets are doing
  ("All 3 targets healthy", "1 of 3 targets needs attention: 8.8.8.8"). It comes from the
  connectivity-matrix endpoint, so it is one request per workspace every 30 seconds, only while
  the grid is showing (`utils/agentHealth.ts`).

- ✅ **Tiles on the simulated-traffic and call-quality charts:** the same captioned tiles as the
  ping chart. Traffic: average delay, 95th percentile, packet loss (over all packets sent), jitter,
  out of order, duplicates. Call quality: latest, average, lowest, and the share of the period at
  4.0 or more. The verdict above now uses the agent's measured MOS when there is one, so it matches
  the tiles. The unused stat-card styles in both components are gone (hex budget 297 → 236).

Still open: the token migration (§1), time-range control (§6), view consolidation (§4),
shared/internal page unification (§10), probe form (§8) and the `mtr-analysis-prototype/`
folder (keep or delete?).

---

## Where the panel stands

The panel has grown a lot of capable visualisation (connectivity matrix, D3 network map, WebGL
globe, health mesh, route analysis, voice-quality reports) faster than its shared UI foundation.
The result is strong individual screens that don't quite feel like one product.

| Signal | Measurement | Why it matters |
|---|---|---|
| Design tokens (`--nw-*`) adopted | 6 components, ~310 uses | `src/styles/tokens.css` is the right foundation, but most screens bypass it |
| Hard-coded hex colours | ~2,070 across 70 files (`Agent.vue` alone: 288); now 348, guarded by a test | Dark mode and brand changes have to be patched screen by screen |
| Colour systems in play | 3: Bootstrap `--bs-*`, `custom.css` (611 dark-mode overrides), `--nw-*` | e.g. "success" is `#198754` in Bootstrap but `#10b981` as `--nw-status-healthy` |
| Very large views | `Agent.vue` 3.1k lines, `ProbesEdit.vue` 2.8k, `SharedProbe.vue` 2.6k, `Probe.vue` 2.5k, `NewProbe.vue` 2.0k | Hard to keep spacing, states and behaviour consistent |
| Native `alert()` / `confirm()` | 9 call sites (now 0) | Unstyled, blocks the page, ignores theme, inconsistent with the rest of the UI |
| Toast / notification system | None (now added) | Successes are silent; failures are `alert()`, `console.log`, or swallowed |
| Silent `catch {}` blocks in views | ~16 | Users see stale or empty data with no explanation |
| `aria-*` attributes | 43 across 13 files; tabs have no `role="tab"` | Custom tabs, toggles and icon buttons are hard to use with a keyboard or screen reader |
| View state in the URL | IP Lookup, Route Analysis and probe time range | Workspace view and agent tab were lost on refresh (now fixed) |

What's already good and worth building on:

- **`src/styles/tokens.css` + `src/utils/status.ts`.** One status vocabulary (healthy / degraded /
  critical / blocked / unknown) with matching icons, so status isn't conveyed by colour alone. The
  matrix, history strip and globe already use it. This should become the standard everywhere.
- **Theme service.** Follows the system preference and lets the user override it.
- **One icon set.** Bootstrap Icons throughout; Font Awesome is gone.
- **Loading work.** Recent commits added skeletons, loading overlays and incremental range fetching
  on the probe pages.
- **`prefers-reduced-motion`** is respected in 9 components, including the heavier visualisations.

---

## Priorities at a glance

| # | Suggestion | Impact | Effort |
|---|---|---|---|
| 1 | Finish the token migration; retire hex literals and the parallel colour systems | High | Large (incremental) |
| 2 | Add a toast + confirm-dialog system; remove `alert()`/`confirm()` and silent catches | High | Small |
| 3 | Put view state in the URL (workspace view, agent tab, probe range) | High | Small |
| 4 | Consolidate the workspace's 7 view modes | High | Medium |
| 5 | Standard page states: loading, empty, error, stale | High | Medium |
| 6 | A consistent time-range control with presets, live mode and a time zone label | Medium | Medium |
| 7 | Accessibility pass: tabs, icon buttons, focus, contrast | Medium | Medium |
| 8 | Probe creation and editing flow | Medium | Large |
| 9 | Navigation and information architecture tidy-up | Medium | Small |
| 10 | Share one probe page between internal and shared views | Medium | Large |

---

## 1. Finish the design-token migration

**Today:** `tokens.css` defines surfaces, text, borders, accent and status colours for light and
dark mode. But most components hard-code hex values, and dark mode is held up by ~611
`[data-theme="dark"]` overrides in `public/assets/custom.css` plus 74 in `agent-shared.css`.
Bootstrap's own variables (`--bs-success`, `--bs-danger`, …) disagree with the `--nw-status-*`
palette, so a "healthy" badge in one card and a "healthy" cell in the matrix can be different
greens.

**Suggestions:**

- **Map Bootstrap onto the tokens**, not the other way round: set `--bs-success`, `--bs-warning`,
  `--bs-danger`, `--bs-primary`, `--bs-body-bg`, `--bs-border-color` etc. from `--nw-*` in
  `tokens.css`. That one change brings every Bootstrap component into line with the status palette.
- **Add the missing token tiers** that the hex literals are standing in for: a spacing scale
  (`--nw-space-1…6`), a type scale (`--nw-text-xs…xl`), chart series colours (`--nw-series-1…8`)
  and focus-ring tokens.
- **Migrate worst-first**: `Agent.vue`, `Web.vue`, `Speedtests.vue`, `AlertRulesConfig.vue`,
  `ProbesEdit.vue`, `PingGraph.vue`, `TrafficSimGraph.vue`. Each migrated file should let the
  matching block of `custom.css` dark overrides be deleted.
- **ApexCharts colours** should come from `statusColor()` / series tokens at render time and
  re-render on theme change (`themeService` already has listeners).
- **Add a lint guard**: a CI check (stylelint `color-no-hex`, or a grep) that fails when the hex
  count goes up in `src/`. That stops new hex values while the migration is in progress.

**Done when:** switching theme needs no per-component overrides, and `custom.css` is reduced to
Bootstrap customisation.

**Progress (Dec 2026):**

- Done:
  - The dark token surfaces now match the dark cards and forms in `custom.css` (one dark palette).
  - Bootstrap's body, text and border variables read the tokens.
  - `custom.css` and `agent-shared.css` dark rules use tokens instead of hex.
  - New tokens: series colours, chart grid and axis, info, `--nw-accent-solid` with
    `--nw-on-accent`, `--nw-accent-fg`, focus ring and backdrop. `src/utils/tokens.ts`
    (`cssVar`, `seriesColors`, `chartChrome`) lets charts and D3 read them.
  - 38 components migrated, including all of the worst-first list. About 400 redundant dark
    overrides were deleted.
  - `src/styles/colorBudget.spec.ts` fails if the hex count in `src/` rises. Lower its budget as
    files are migrated.
  - `npm run screenshots:themes` captures the main pages in both themes for before/after review.
- Bugs fixed along the way:
  - Scoped `:global([data-theme="dark"]) .x` rules compiled to `[data-theme="dark"]` and styled
    `<html>` instead of `.x`.
  - The Speedtests dark styles targeted a theme attribute the app never sets.
  - Web and DNS latency colours were hidden in dark mode.
  - IP lookup stayed white in dark mode.
  - Network map labels were hard to read.
- Still to do:
  - Remaining hex in admin views, voice reports, the globe and other smaller components.
  - Multi-step scales (MOS, latency and MTR grades) still use their own hex; they need scale tokens.
  - Most of the ~600 non-colour dark overrides in `custom.css` are still there.
  - Bootstrap's `--bs-success`/`--bs-danger` (`*-rgb`) are not yet mapped, because `.bg-*` with
    white text and `.text-*` on dark need different shades.
  - Spacing and type scales.

**Found by the full page sweep (Dec 2026):** these came out of `npm run screenshots:themes`, which
captures all 57 pages in both themes.

- Fixed: the admin route guard built its `/auth/me` URL from `VITE_CONTROLLER_ENDPOINT`, which the
  build never defines. The request went to the panel instead of the controller, so every admin page
  bounced site admins to the login screen. It now uses `controllerEndpoint()` like every other API call.
- The HTTP and DNS probe detail pages (`/probes/:id` for those types) render only the header, with no
  data and no empty state. Either render these types or redirect to the agent's Web/DNS tab.
- When a never-connected agent's bootstrap PIN has expired, its page just says "Agent Not Initialized".
  It doesn't say the PIN expired or offer to generate a new one.
- Voice reports keep a white "paper" sheet in dark mode. That may be intended because they're
  print-like, but it's the brightest thing in the dark theme. Decide on purpose.

---

## 2. Feedback: toasts, confirm dialogs, no silent failures

**Today:**

- `alert()` on failures: `Probe.vue:1213` (`onError` alerts the raw response object),
  `Reports.vue`, `EditReport.vue`, `Agent.vue:698`.
- `confirm()` for destructive actions: `AlertRulesConfig.vue:173`, `ShareAgentModal.vue:92`,
  `Reports.vue:120`. Meanwhile other deletes (agent, probe, workspace, member) use full
  confirmation *pages* (`DeleteWorkspace`, `RemoveMember`, `probeDelete` route…). That is three
  patterns for the same intent.
- `Workspace.vue` swallows load failures (`catch (e) { console.log(...) }`) and its 30-second
  poll fails silently, so a lost connection looks identical to "nothing changed".
- Successful saves give no confirmation.

**Suggestions:**

- Add a small `useToast()` composable plus a `<ToastHost>` mounted in the shell
  (success / info / warning / error, auto-dismiss, `aria-live="polite"`, stacked bottom-right).
- Add one `<ConfirmDialog>` (`useConfirm()` returning a promise) with a clear destructive style,
  and the object's name in the body. Use it everywhere for deletes. Reserve full confirmation
  pages for actions with side effects users must read about (agent deactivation, workspace
  deletion).
- Route API errors through a helper that turns server errors into readable messages. Never show
  `[object Object]`.
- For background polling, show a subtle "Connection lost, retrying…" banner after N consecutive
  failures, and a "Last updated 12s ago" indicator on live pages.

---

## 3. Make view state linkable

NetWatcher is a troubleshooting tool, and the most common action is "look at this and send it to
a colleague". Today most context is lost on refresh:

| State | Where | Today |
|---|---|---|
| Workspace view (grid / map / globe / matrix / …) | `Workspace.vue` `state.currentView` | In memory only |
| Workspace search and sort | `Workspace.vue` | In memory only |
| Agent tab (overview / probes / system / dns / web) | `Agent.vue:110` `activeTab` | In memory only |
| Probe time range | `Probe.vue` | Already synced both ways (`?from=&to=`, `router.push`) |
| Matrix filters | `ConnectivityMatrix.vue` | `localStorage` (per-browser) |

**Suggestion:** add a small `useQueryState(key, default)` composable that syncs a ref with
`route.query` using `router.replace`, and use it for all of the above. Keep `localStorage` only as
the *default* for personal preferences (e.g. "I like the matrix view"). Add a "Copy link" button
next to the time-range picker on probe pages.

---

## 4. Consolidate the workspace view modes

**Today** `Workspace.vue` offers seven peer buttons: Agents Grid, Network Map, Globe, Connectivity
Matrix, AI Status, Health Mesh, Route Analysis. Problems:

- Seven equal-weight buttons wrap awkwardly on laptops and give no hint which view to start with.
- The search/sort bar only affects the grid, but it stays visible above every view.
- Several views answer the same question ("which paths are unhealthy?") in different visual
  languages: Matrix, Health Mesh, AI Status and Network Map all colour links by health.
- "AI Status" doesn't describe what the user will see.

**Suggestions:**

- Group into three intents:
  - **Agents**: the grid (default for new or small workspaces)
  - **Health**: the matrix as the primary view, with mesh and globe as alternate layouts
    (a segmented control inside the view)
  - **Paths**: route analysis plus the network map
- Show the filter bar per view, and make search filter agents in *every* view (dim
  non-matching nodes in the map and globe, filter matrix rows).
- Rename "AI Status" to describe the output (e.g. "Health summary").
- Pick a smart default: the matrix when there are 3+ agents with agent-to-agent probes, otherwise
  the grid. Remember the user's last choice (see §3).
- Consider whether Health Mesh and the chord diagram earn their place once the matrix has
  filters; fewer, better views are easier to learn and maintain.

**Done so far:**

- ✅ **Views ordered by the question they answer:** Agents and Health summary, then Connectivity
  matrix, Route analysis and Health mesh, then Network map and Globe, with a rule between the
  three groups. View ids and URLs are unchanged.
- ✅ **Route analysis redrawn as path lanes:** one sentence saying what was found, then every
  route as a row of hops grouped by destination or by agent, worst first. Hops are coloured by
  the delay or loss they add, silent routers leave a gap, networks are labelled along the path,
  and pointing at a hop highlights it on every path that uses it. Route changes and shared
  networks are short lists below, shown only when there is something in them.
- ✅ **Health summary rebuilt around one score:** the score and its reason, the agents spread
  across the grades, issues folded so one fault is one row, and agents ranked worst first.
- ✅ **Health mesh says which end is at fault:** the ring is kept, with one band per path, hover
  and click on agents, and a tooltip showing both directions. Beside it each agent lists the
  paths it tests and the paths that test it, and below every pair shows both directions in one
  row. A failing path counts against the end the evidence points to, and a faulty agent's pairs
  fold into one row.

---

## 5. Standard page states

There are 27 different `Loading...` text literals, ~129 spinner usages, skeletons in only 7
files, and the workspace title literally reads "Loading..." while fetching. Empty and error states
are built ad hoc per screen.

**Suggestions:**

- Add a `<StateBlock>` (or `<AsyncView>`) component with four slots or props:
  `loading` (skeleton shaped like the content), `empty` (icon, one sentence, primary action),
  `error` (message + retry), and `stale` (content shown, with a "data may be out of date" note).
- **Empty states should teach.** A new workspace with no agents should explain the
  agent → probe → data flow and offer "Create agent". An agent with no probes should offer probe
  templates ("Ping Google DNS", "MTR to your gateway"). A probe with no data yet should say when
  the first result is expected, based on the interval.
- Keep headings stable during load (use a skeleton bar instead of "Loading...") so the layout
  doesn't jump.
- Agent pages: distinguish *never connected* (`UninitializedState.vue`, good) from *was online,
  now offline* (show last-seen time and the last known data, not an empty dashboard).

---

## 6. Time-range control

Time is the central axis of every probe page, but the controls vary: `Probe.vue` uses
`VueDatePicker` with a 3-hour default, the trafficsim graph has its own range buttons (see the
comment at `Probe.vue:789`, which notes PING/MTR don't have them), and timestamps are formatted
with a mix of `toLocaleString`, `toLocaleDateString` and `toLocaleTimeString` (43 call sites, one
`Intl.DateTimeFormat`).

**Suggestions:**

- One `<TimeRangePicker>` used by every time-series page: presets (15m, 1h, 3h, 12h, 24h, 7d,
  30d), custom absolute range, and a **Live** toggle that follows "now".
- Apply the range to *all* graphs on the page, not just one. Synchronise crosshair and hover
  across stacked charts (ping latency, loss, MOS) so a spike can be traced vertically.
- **Done:** drag across any chart to zoom; that sets the page range for every chart. A plain
  scroll over a chart scrolls the page. Ctrl/⌘ + scroll zooms around the pointer and Shift + scroll
  moves the range. The range bar under the title steps back through earlier ranges, moves earlier
  or later, zooms in or out, and says what one point stands for ("Each point is a 5-minute
  average").
- **Done:** a new range is loaded at the bucket size it needs (`utils/timeRange.ts`, about 500
  points per range). Zooming in fetches finer buckets and zooming out coarser ones; the series on
  screen stay until the new ones arrive. When the bucket size is unchanged only the edges are
  fetched, at that same size.
- Show the time zone next to the picker and offer local/UTC in Profile settings. Centralise
  formatting in `src/time.ts` (which already exists and has tests).
- Show relative times ("3 min ago") for freshness indicators, with an absolute timestamp in the
  tooltip.

---

## 7. Accessibility

**Today:** custom tab bars (`Agent.vue:1087`) are plain buttons without `role="tablist"`/`"tab"`
or arrow-key handling. Icon-only buttons in `NavHeader.vue` rely on `title=` alone. Only 3
`tabindex` uses and 7 keyboard handlers exist, so the SVG/canvas visualisations (matrix cells,
map nodes, globe) are mouse-only. Status pills often use light text on mid-tone fills.

**Suggestions:**

- A shared `<Tabs>` component with correct ARIA roles and arrow-key navigation. Use it for agent
  tabs, workspace views and probe direction tabs.
- `aria-label` on every icon-only button. Pair `title` tooltips with visible labels at larger
  breakpoints.
- Make visualisations keyboard-reachable: matrix cells focusable with arrow-key movement and
  Enter to open the detail popup; a "View as table" alternative for map, mesh and globe.
- A visible focus ring from a token (`--nw-accent-ring` already exists) on all interactive
  elements.
- Check contrast of status `*-fg` on `*-soft` pairs in both themes (aim for WCAG AA 4.5:1 for
  text). Add the check to the token file's review process.
- Modals: trap focus, return focus on close, close on Escape. Audit the Bootstrap-style modals (8 files) and the
  custom ones (`MtrDetailModal`, `ShareAgentModal`, `VoiceReportModal`, `ProbeHealthPopup`).

---

## 8. Probe creation and editing

`NewProbe.vue` (2.0k lines) and `ProbesEdit.vue` (2.8k lines) carry most of the configuration
complexity: type selection, target configuration (host / agent / bidirectional), interface
binding, intervals and type-specific settings.

**Suggestions:**

- Reuse one `<ProbeForm>` for create and edit so they can't drift apart.
- Structure creation as three short steps: **What** (type, with a one-line description and
  "best for" hint), **Where** (targets: hosts, agents, or both, with bidirectional explained
  inline), **How** (interval, interface, thresholds; collapsed "Advanced" by default).
- Offer **presets** for common setups (internet baseline: ping + MTR to 1.1.1.1/8.8.8.8; VoIP
  path between two agents; web check with TLS expiry).
- Validate inline as the user types (hostname/IP format, interval bounds, interface exists on the
  agent) instead of on submit.
- After creation, land on the new probe with a "waiting for first result" state rather than back
  on the list.
- Make **bulk** actions first-class in the probes tab: enable/disable, change interval, delete
  multiple.

---

## 9. Navigation and information architecture

- **Duplicate entries.** `/` redirects to `/workspaces`, but the mobile nav lists both "Home"
  and "Workspaces" (`NavHeader.vue:75–76`). Drop "Home" or give it a real cross-workspace
  overview.
- **Alerts are global** (`/workspaces/alerts`) while everything else is per-workspace. Add a
  workspace-scoped alerts view (or a filter that defaults to the current workspace), and show an
  alert count on agent cards and in the workspace header.
- **Workspace switcher.** Moving between workspaces means going back to the list. A switcher in
  the header (with recent workspaces) would save a step for multi-site operators.
- **Command palette (⌘K).** Jump to any agent, probe or workspace by name, and run common actions
  ("new probe on…", "IP lookup…"). This fits the tool's power-user audience well.
- **Breadcrumbs.** `Title.vue` takes a hand-written `history` array per page, and the agent page
  uses its own `AgentHeader` instead. Generate breadcrumbs (workspace → agent → probe) from
  route meta so every deep page gets the same trail.
- **Unused UI components** worth removing so they aren't picked up by mistake: `HomeView.vue`,
  `NavSidebar.vue`, `Widget.vue`, `ResponsiveTable.vue`, and the `mtr-analysis-prototype/`
  folder (only referenced by its own demo). Fold any good ideas from the prototype
  (findings list, recommendations panel) into `MtrSummary` / `RoutePathAnalysis` first.

---

## 10. One probe page for internal and shared views

`views/probes/Probe.vue` (2.5k lines) and `views/SharedProbe.vue` (2.6k lines) render the same
graphs from the same components, but each has its own data-loading, bucketing and layout code.
The same applies to `Agent.vue` / `SharedAgent.vue` and `DNS.vue` / `SharedDNS.vue`. Every UX
improvement on one has to be repeated on the other, and they visibly drift.

**Suggestion:** extract a `useProbePageData(source)` composable where `source` is either the
authenticated API or a share token, and render both routes through one `<ProbePage>` with a
`readonly` / `shared` prop that hides editing controls. Shared pages should also get a light
public header (workspace name, "shared view", expiry) so recipients know what they're looking at.

---

## Smaller polish items

- **Agent cards:** show a tiny 24-hour health sparkline (the `HistoryStrip` component already
  exists) and the worst-performing probe, not just online/offline.
- **Stat cards** on the workspace page should be filters: clicking "Offline 3" filters the grid to
  offline agents.
- **Number formatting:** use consistent units and precision (e.g. latency `12.3 ms`, loss `0.4 %`,
  throughput `940 Mbps`) through shared formatters with tabular numerals in tables.
- **Fonts:** JetBrains Mono is loaded from Google Fonts and is the only webfont. Self-host it
  (for air-gapped installs, which the roadmap calls out) and decide whether body text should be a
  sans-serif, with mono kept for IPs, hostnames and numbers.
- **Bootstrap JS and Icons from CDN** (`index.html`): bundle them via npm (both are already
  dependencies) so the panel works offline and is pinned to one version.
- **Report downloads:** show progress and a toast when the PDF is ready instead of `alert()`
  on failure.
- **Mobile:** prioritise the read-only on-call flows (alerts list → probe graph). Large
  visualisations (globe, map, matrix) can fall back to a ranked list of problem links on narrow
  screens.
- **Remove debug output:** ~90 `console.log` calls in 14 files, including on user interactions
  (`Workspace.vue` logs node selections from the network map).

---

## Suggested sequencing

1. **Foundations (small, unblock everything):** toast + confirm (§2), `useQueryState` (§3),
   Bootstrap→token mapping and the hex-count CI guard (§1), `<StateBlock>` (§5), `<Tabs>` (§7).
2. **High-traffic screens:** apply the foundations to the workspace page (§4) and probe page
   (§6), then the agent page.
3. **Flows:** probe creation (§8), navigation (§9).
4. **Structural:** unify shared and internal pages (§10), continuing the token migration file by
   file throughout.

Each step should ship as its own PR with before/after screenshots in light and dark mode.
