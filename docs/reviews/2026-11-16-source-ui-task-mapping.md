# Source UI task mapping: 9router → gobroom

Source review, 2026-11-16. Reference: local 9router `1fe586bb`, package 0.5.112;
gobroom `9e517c0`. This is a functional analysis of pages, components and action
handlers, not a screenshot audit. No implementation, provider calls or user
configuration changes are part of this review.

## Governing correction from the user

Discovery/reconciliation is manually triggered for now. Once triggered, the
daemon must automatically assign upstream catalog models to Physical identities;
it must not ask users to curate raw catalog rows or accept grouping suggestions
as a routine intermediate step. Users manage Physical models and manual role
Combos. Combo membership, order, policy and exposure never change automatically.

The kernel/domain must distinguish upstream model, account-bound source route,
Physical model and Combo even when the UI hides raw catalog administration.
Raw model IDs remain exact upstream identifiers, not display labels that are
rewritten before dispatch. Custom model entry remains an exceptional provider
action when `/models` is incomplete/unavailable; it joins the same automatic
Physical reconciliation path.

Provider/connection lifecycle must propagate to its source memberships. Disable
is inherited eligibility, not destruction of user source preferences. Delete
removes owned sources/memberships atomically. Other providers' sources survive.
Physical identities referenced by manual Combos must not cause silent Combo
rewrites or reorder; an identity with no remaining source needs an explicit
unavailable state rather than a falsely healthy listing.

## Actual source surfaces and proposed translation

The third column is the intended gobroom design, not a claim about current
implementation. Hidden controls are identified rather than counted as exposed
features. Paths below are relative to `9router/src/app/(dashboard)/dashboard/`
unless specified otherwise.

| Source page/surface | Actual 9router controls and behavior | Translation to gobroom |
|---|---|---|
| `/dashboard` | Renders `endpoint/EndpointPageClient`, not a separate operational overview. | Compact daemon status; endpoint/auth administration remains a distinct task. |
| `endpoint` | Show/copy endpoint; enforce API key; create/reveal/copy/pause/resume/delete keys; restrict model/Combo allowlists. | Endpoint & Access workspace with actual edit/revoke/permission actions; distinguish incoming client keys from upstream credentials. |
| `endpoint` remote access | Cloudflare Tunnel, Tailscale install/connect/disable, reachability, tunnel dashboard access. First load can create a default key. | Keep listener/auth/remote deployment control; do not copy vendor tunnel installers or create secrets as a side effect of simply viewing a screen. |
| `providers` list | Search, connection-status filters, auth-category groups, connection/error counts, priority ordering, connected-first variants. | One provider list; auth category belongs in setup/filtering, not separate provider domains. Counts include active accounts, Physical identities and unavailable sources. |
| `providers` batch test | Group-specific connectivity tests, stop/results, pass/fail summary. | Explicit test action on selected provider/accounts with progress and per-account results. No continuous health polling implied. |
| `providers` activation | Provider-level toggle writes individual connection states optimistically with `allSettled`; errors are not fully surfaced there. | Provider-level inherited enablement plus accurate result; do not overwrite account/source user disablement or fake atomic bulk success. |
| `providers/new` | Select provider/auth, credential/config fields, default model, active toggle; POST creates a connection. | Provider setup → connection credential step. Call records by their actual type; built-in/custom providers use the same workflow. |
| Compatible node add/edit | OpenAI/Anthropic-compatible name, prefix, base URL, key and validation modal; node settings edited separately. | Provider form and selected-connection test; preserve configured prefix for search/attribution. |
| `providers/[id]` accounts | Add/edit auth/key accounts, enable/disable, priority up/down, select/delete, tests, provider-specific login/import dialogs. | Main workspace is an account table with direct actions and task results; Enter drills into the selected account. |
| Account network controls | Per-account proxy pool; bulk assign/clear/round-robin assignment. Writes are separate requests and can partially fail. | Keep network profiles/pools and bulk account assignment as typed daemon controls with truthful partial results. Not a Physical/Combo identity concern. |
| Provider strategy/thinking | Provider routing/sticky settings, thinking-level selection; some copied IDs include a thinking suffix. | Typed defaults and request/model reasoning policy; do not encode controls into model-name strings. |
| Built-in/custom model rows | Copy ID, test, enable/disable, bulk enable/disable, aliases, add/edit/delete custom entries. Alias/custom/disabled records are distinct stores. | Catalog rows become subordinate source information inside provider/Physical tasks. Enablement overrides/test/copy remain useful; routine raw-model CRUD disappears from root navigation. |
| `CompatibleModelsSection` | “Import from /models” takes the first active account, fetches IDs, then sequentially persists unseen entries as custom models; alert on errors/empty list. | Explicit selected-account/provider Discover/Reconcile command. Fetch, validate evidence, auto-assign Physical memberships, publish a result/diff; no per-ID import approval or manual Physical creation step. |
| `PassthroughModelsSection` | OpenRouter arbitrary model-ID add/list/copy/remove; no discovery fetch in this section. | Exceptional “add upstream ID” under provider/account; automatically enters the same Physical pipeline. |
| OAuth and account import | Browser/device/manual callback/token flows and provider-specific credential import dialogs; create/update account state. | Daemon-owned setup session shown as a real task: open URL, code, callback, progress, resume/cancel and outcome. TUI exit must not own token refresh. |
| Qoder/Cline model imports | Provider-specific `/models` fetch/normalization followed by custom-entry writes. | One discovery/reconcile operation with module-owned fetching/binding; no bespoke user-facing import workflow for each provider. |
| `combos` collection | Search combo/member, multi-select/all/clear, create/edit/delete, bulk delete and strategy. | Dedicated Combos block: named manual role configurations, with explicit order and exposure markers. Never auto-fill or reorder roles on discovery. |
| Combo editor | Name validation, add/remove model, raw ID inline editing, drag/buttons reorder, active-provider/capability model picker. | Main ordered Physical/Combo member table; add opens a picker. `J/K` explicit reorder, `d` remove, staged save. Raw source-ID editing is unnecessary here. |
| Combo strategies | Fallback, round-robin, Smart router model/policy/threshold, Fusion judge; strategy settings stored separately from combo rows. | Bind policy primitives/options directly to the Combo contract. Preserve behavior where implemented; model-based router/judge is optional orchestration, not a second untyped settings object. |
| Capacity adapter | Vision/Audio pools: enable, round-robin, add/remove/reorder. PDF/video controls hidden. | Explicit capability fallback policy over Physical models, with visible conditions/losses. No silent image dropping or hidden model substitution. Not auto-grouping. |
| Combo presets | Cursor/Claude default preview/generation handlers exist, but buttons are hidden. | Do not claim these are visible 9router features. No need for IDE-specific presets in the core management path. |
| `usage` | Overview/Details; time ranges; provider/date filters; sorting/grouping; request detail. Logs render path exists but visible tabs are Overview/Details. | Keep query/filter/sort, accounting and request drilldown. Charts may become compact summaries; usefulness is not removed merely because the UI is a terminal. |
| `quota` | ProviderLimits: view/sort/paginate, manual/auto refresh, depleted/available account toggles, provider refresh/delete, reset/credit/history, optional auto-ping schedules. | Keep constraints, reset provenance, account context, history and actions. Routing uses real-call evidence by default; explicit provider quota operations are module-owned. No fabricated quota reset or mandatory auto-ping. |
| `console-log` | Translator console SSE and clear; not the general request log. | Request/service logs in the operation workspace; translation debug remains an explicit diagnostic context. |
| `translator` | Seven stages from client request through intermediate/target/provider/client response; load/edit/format/copy, translate, send, save snapshots. | Request-bound IR/adapter trace and explicit replay/test workspace. Main panel does real inspection/edit/test work; payload capture remains authorized/bounded. |
| `proxy-pools` | Create/edit/delete/test one/all; active/strict; multi-select bulk actions; import proxy lines; cloud relay deployment. | Keep network profile/pool CRUD, testing and account assignment. Do not transplant cloud relay deployment wizards into model management. |
| `profile` (Settings) | Theme/language; DB export/import; login/password; SAML/OIDC configuration/test; routing/sticky; proxy/test; observability; shutdown/logout. | System/command palette: config/backup, listeners/access, policies, logging, lifecycle. Local TUI preferences are separate from daemon state; optional hosted identity is not forced into single-user operation. |
| `/dashboard/settings/pricing` | Counts/models/provider pricing and editable rate modal; route is outside the dashboard route group and absent from sidebar. | Keep explicit rate/accounting overrides near Physical/source or accounting settings; no permanent pricing root panel required. |
| `basic-chat` | Model selection, recent sessions, clear, attachments, draft, streaming send/stop; browser localStorage history. Hidden from sidebar. | “Try this Physical/Combo” task reusing selected model/account. A complete chat client/history manager is not required to operate routing. |
| `token-saver` | RTK/Headroom/PXPIPE toggles, compression levels/prompt, install/remove extras, PXPIPE lifecycle/health/URL/timeout. | Optional typed transform configuration under System/selected scope. No permanent root panel or ad-hoc prompt replacement pipeline. Do not discard future compression hooks. |
| `pxpipe` | Separate status/health/time-window savings/history/install-log view; reached from Token Saver, not sidebar. | Module/service diagnostics if installed; not a core model-navigation section. |
| `cli-tools`, `[toolId]` | Tool detection/status, per-tool config cards, provider/key/base URL/profile writes, MITM Tools section. | Endpoint examples/copy are useful; routine editing of external harness configs is outside the core flow. |
| `mitm` | Per-IDE server/aliases/DNS/CA/sudo workflow. Not a direct sidebar entry. | Excluded by the user's stated target. Do not use it to define provider/model abstractions. |
| `skills` | Open/copy repository skill links. | Documentation/help, not daemon state or a permanent panel. |
| `media-providers/[kind]` | Provider lists, custom embedding nodes, media combos; sidebar shows embedding/image/video/TTS/STT/System One. | Optional operation/module workspaces when supported, not mandatory root blocks. Input vision on LLMs is a separate capability and stays core. |
| `media-providers/[kind]/[id]` | Connection/model/endpoint and operation parameters, actual request, copy request/output, downloads, custom node edit/delete. | Reusable operation probe/result/artifact task; retain only backed registered operations, not promises for all media vendors. |
| `media-providers/web` | Combined search/fetch providers and combos. | Optional registered operations; no separate generic LLM identity layer. |
| `media-providers/combo/[id]` | Rename, add/remove/reorder providers, round-robin, delete, test/output/download and filtered usage. | Operation-specific policy/member editor if that module is shipped; same primitive/control vocabulary. |
| Login/callback/landing | Authentication/authorization entry and routing, not ordinary dashboard pages. | Auth/session task or deployment entry; no root navigation block solely to reproduce a web route. |

## Evidence anchors

- Sidebar: `9router/src/shared/components/Sidebar.js:20`; provider list: `.../providers/page.js:97`.
- Account/strategy/model actions: `.../providers/[id]/page.js:384`, `:795`, `:909`, `:1145`.
- Compatible import handler: `.../providers/[id]/CompatibleModelsSection.js:125`.
- Combo actions/editor: `.../combos/page.js:227`, `:339`, `:877`, `:1180`.
- Endpoint keys/access: `.../endpoint/EndpointPageClient.js:618`, `:938`.
- Quota controls: `.../usage/components/ProviderLimits/index.js:366`, `:900`, `:1227`.
- Usage table: `.../usage/components/UsageTable.js:160`; trace: `.../translator/page.js:20`.
- System: `.../profile/page.js:136`; network: `.../proxy-pools/page.js:124`.
- Dashboard root and endpoint render the same EndpointPageClient. Basic Chat,
  hidden presets and direct-only routes are not inferred to be sidebar features.

## Where current gobroom differs from the requested design

1. `docs/VISION.md` still describes grouping suggestions and three equally
   managed Discovered/Physical/Combo tabs. The user correction supersedes that
   management model; changing only keybinds cannot fix it.
2. `internal/tui/app.go:95` implements those root tabs, and its default layout
   allocates 36% to six dashboard blocks. Status/transforms and raw-catalog
   concepts compete with the daily provider/Physical/role tasks.
3. `app.go:2614` and `workspace_view.go:20` have main-panel handlers/workspaces,
   but leaf/default views are detail text. Model editing permanently divides
   the right area into members/candidates, shrinking the actual ordered list.
   Reachable handlers and fixture success do not establish usable task discovery.
4. Keys are overloaded by context: grouping/fidelity, search-next/new/network,
   local refresh/upstream fetch. Focus must make the verb and target obvious.
   Main pane focus currently changes navigation semantics without a sufficiently
   strong task presentation. Merely renaming an inspector “Main” is insufficient.
5. Discovery imports catalog/evidence and reloads routes. It does not own the
   complete automatic catalog→Physical lifecycle. Manual group forms remain.
   The kernel already has separate `Route`, `ModelPhysical` and `ModelCombo`
   types (`kernel/contract.go:43`, `:200`); the missing part is lifecycle and
   automatic membership ownership, not inventing those names again.
6. `controlplane/manager.go:90` rejects provider deletion with catalog routes;
   `store.go` uses RESTRICT for Physical-source references. The desired lifecycle
   is propagation/cascade, not making users dismantle their model graph first.
7. Quota, usage, network policies and costs remain useful operational controls.
   Reducing them to read-only numbers or dropping them for “minimalism” would
   repeat the same workflow mistake.

## Task-oriented terminal layout

Root blocks should represent user-managed objects/jobs: compact daemon status,
Providers, Physical, Combos, Requests. Endpoint/access/network/transform/config
tasks belong in contextual/system views; they do not each require a permanent
screen-height block. There is no root Discovered admin tab.

The narrow left side chooses object/context. The large main area is the work
surface: provider accounts and reconcile results; Physical source table and
effective controls; ordered Combo members and policy; or request/constraint
evidence. An inspector is an optional drawer/view. Candidate selection is opened
when adding members instead of occupying half of every editor permanently.

Navigation needs one visible grammar: `h/l` choose left blocks, `j/k` move in the
focused list, Enter drills into a task, Esc returns, Space selects, `/` searches.
Within a main task, Tab explicitly changes focus, and named views use documented
context keys. Editing fields capture text. No key silently turns a local view
refresh into an upstream request, probe or config mutation.

Discover/Reconcile is a provider/account action with progress and a typed result:
new/changed/unavailable sources, automatically created/updated Physical groups,
identity conflicts and errors. It is not a picker requiring routine per-model
import and grouping approvals. Identity corrections persist as resolver
overrides and survive later discovery; unresolved identities receive a visible
Physical entry/state rather than forcing users into raw-model administration.

## Next implementation boundaries (not implemented by this review)

1. Replace the outdated management contract and define automatic membership
   ownership, stable Physical identity and explicit correction precedence.
2. Implement one daemon reconciliation/lifecycle service for catalog evidence,
   Physical membership and provider/account delete/disable effects. UI absence
   must not prevent those transitions.
3. Rebuild navigation/main task views around Providers, Physical and Combos;
   migrate existing working actions into those contexts, not another round of
   buttons placed over detail JSON.
4. Verify real task sequences: setup→manual discover→automatic Physical groups;
   disable/re-enable/delete provider→correct sources; configure role→publish;
   inspect request→understand selected source or constraint.

No active architecture contract or executable code was rewritten in this audit.
