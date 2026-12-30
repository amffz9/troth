# Troth architecture and test review

Reviewed on Windows through `333d4bd`. This is a source and runtime review of the connections between subsystems. I followed startup, ownership, normal requests, disconnects, recovery, shutdown and the tests that cover them. I did not audit every engine-specific SQL statement or run live database workloads. Two additional tests ran through temporary Go overlays, leaving the application's tracked code and test suites unchanged.

## Where the core lives

**One running desktop process owns the real core.** The Go packages are separated well enough that another host could construct the core. Today the lifetime of the desktop process determines the lifetime of the connections, query sessions, editor service and assistant service. A second normal launch activates the first instance. Demo mode uses its own instance name and a fake core.

```mermaid
flowchart LR
  VS[VS Code] -->|LSP over stdio| A[Editor helper]
  JB[JetBrains] -->|LSP over stdio| B[Editor helper]
  AI[MCP client] -->|stdio| C[troth mcp]
  subgraph Desktop process
    UI[Desktop webview] -->|Invoke and Events| Bridge[Shell bridge]
    Bridge -->|api.Core| Core[Go core]
    Bridge -->|approval management| LSP[Editor server]
    Bridge -->|approval management| Hub[MCP hub]
    LSP -->|EditorCatalog| Core
    LSP -->|Open or preview request| Bridge
    Hub -->|Held structure| Core
    Core --> Query[Query engine]
    Query -->|Host callbacks| Core
    Core --> Drivers[Engine adapters]
  end
  A -->|local IPC| LSP
  B -->|local IPC| LSP
  C -->|local IPC| Hub
  Drivers --> DB[(Databases)]
```

The arrows show calls and notifications, not Go import cycles. I checked package dependencies with `go list`. The command package assembles the implementation. Neither the shell nor the editor server imports the concrete core. The helper command imports the editor link and platform packages. The editor server has no direct adapter dependency.

| Boundary | What crosses it | Evidence |
| --- | --- | --- |
| Startup and shutdown | The command chooses real or demo, starts the editor and MCP services against that instance, attaches the bridge and runs the window. Deferred cleanup releases bridge subscriptions, MCP, editor service, then core. | `cmd/troth/main.go` 33–117, `core.go` 25–38, `editor.go` 29–67, `mcp.go` 53–78 |
| Desktop | Webview invokes typed Go services through a method dispatcher. A separate long poll carries numbered events. The production window does not need the development HTTP server. | `internal/shell/window.go` 16–29, `bridge.go` 453–560, `frontend/src/contact.ts` 39–82 |
| Database work | Core owns profiles and catalog state. The query engine obtains sessions and held metadata via a host interface. Closing the core cancels reads, ends query sessions and waits for workers before finishing shutdown. | `internal/core/queries.go` 29–105, `core.go` 109–143, `internal/query/engine.go` 167–182, 394–429 |
| IDE online | Bundled `troth-editor` or `troth editor` relays LSP through a local pipe or socket. The desktop service checks folder approval and the reviewed rule fingerprint, resolves the target and reads held catalogs. | `internal/editor/link/program.go` 24–42, `serve.go` 41–77, `internal/editor/lsp/resolve.go` 92–165 and 243–264, `internal/core/editor.go` 16–59 |
| IDE offline | The helper retains document text, workspace folders, rules and settings. It can color SQL and complete keywords without Desktop. Database-specific names require the desktop service. On reconnect it replays state. | `internal/editor/link/proxy.go` 217–310, 349–430, 520–602 |
| IDE to desktop | Open and preview requests travel back through the editor server and the shell event buffer. A preview opens an editable query. The preview handler does not run SQL. | `internal/editor/lsp/custom.go` 411–413, `server.go` 651–662, `internal/shell/services.go` 36–74, `frontend/src/editorActions.ts` 181–214 |
| Assistant | A separate hub owns permissions and sessions. It constructs a scope from held structure and approvals, then rechecks touched entries before returning the result. An editor approval does not give an assistant access. | `internal/mcp/hub.go` 71–108, 486–535, `scope.go` 40 onward, `internal/core/mcp.go` 19–114 |

## Findings in repair order

### High — a write failure can leave the editor offline until the helper restarts

**Reproduced.** In `internal/editor/link/proxy.go` 149–199 the retry timer is consumed on successful connection. The read-error branch schedules another attempt. At 208–214 a failed write calls `lost()` without scheduling one. At 497–517 the connection and server mailbox are cleared. The loop then has neither a server signal nor an armed retry timer. Local coloring can continue while the editor never reconnects.

I supplied a connection whose read waits and whose first write fails. With a 10 ms retry period, there was still exactly one dial after 400 ms in three runs. The normal reconnect test passed alongside it. This forces the ordering that matters without relying on a real pipe breaking at exactly the right instant.

**Fix** — Make the event loop own the transition to disconnected and arm one retry on every loss unless shutting down. Also handle the ignored errors replaying options, rules and open documents at 562–576. Publish “running” only after replay succeeds. Test read-first, write-first, partial replay, and shutdown during retry. Require the next completion to use the latest unsaved document and rule set.

### High — the desktop can report a preview as shown and lose it

**Reproduced at the bridge boundary.** `internal/editor/lsp/server.go` 651–662 counts registered callbacks. `custom.go` 411–413 uses that result for `Shown`. The callback in `internal/shell/services.go` 42–50 records an event and requests activation. The UI starts with `Number.MAX_SAFE_INTEGER` and uses it again after a poll failure. When this cursor exceeds the bridge sequence, `internal/shell/bridge.go` 530–544 returns a reset with the current sequence and no entries. `frontend/src/contact.ts` 39–59 resumes at that sequence. Refetching held views cannot reconstruct an instruction to open a particular SQL preview.

I queued a preview through the subscribed editor callback before the first poll. The real initial cursor returned reset at sequence 1. Neither that response nor the next poll contained the preview. The existing test uses cursor 0 and passes. The 1,024-entry buffer also makes delayed consumers vulnerable to eviction. The test establishes a delivery gap, not how frequently a human encounters it.

**Fix** — Separate repeatable state invalidations from one-time commands. Keep a small, bounded in-memory queue with request IDs, expiry and acknowledgement after the UI accepts each command. Surface queue rejection or expiry. Never persist preview SQL just to implement retry. Distinguish queued from displayed. Test first poll, interrupted polling, duplicate delivery, a lost acknowledgement and overflow.

### High for development and support — demo startup changes normal editor launch discovery

**Observed on this machine.** `cmd/troth/main.go` 60–80 separates instance names but calls `RecordProgram` with the shared settings directory. `internal/editor/link/start.go` 17–18 and 38–67 record one executable path and prefer it over installed locations when the helper has no executable of its own. After the earlier walkthrough, the shared file pointed at the QA executable that always adds `--demo`. An ordinary helper looks for the normal instance while this binary starts the demo instance. An ordinary release executable run with a demo flag does not itself force demo mode on its next launch, but can still replace the preferred installation path.

**Fix** — Skip normal discovery writes for demo and test hosts, or keep a distinct demo location. Launch automation with isolated settings and log folders. Seed a normal path, run demo, then ask a normal helper which executable it would start. Assert both the selected path and the instance name.

### Medium — ordinary query activity triggers IDE refresh work

**Static trace.** Query progress calls `changed` as often as every 200 ms in `internal/query/receive.go` 68–75. `internal/core/queries.go` 26 queues an event with a query ID. The editor server subscribes to every event as a catalog change in `internal/editor/lsp/server.go` 97–115. Sessions throttle notifications at 150 ms in `session.go` 136–162. The proxy can then request workspace semantic token and diagnostic refreshes at `internal/editor/link/proxy.go` 443–493. MCP also subscribes to every event and can emit catalog notifications when approvals exist. The desktop already distinguishes query events at `frontend/src/heldViews.ts` 318–325.

**Fix** — Route by event kind before fan-out. Exclude progress-only events, preserving actual metadata, identity, permission and connection changes. Verify with a counter on two editor sessions and a long query. Measure before optimizing further. I did not benchmark editor CPU or latency.

### Medium — catalog validation repeats broad work under the core lock

**Static trace.** `internal/core/editor.go` 16–59 obtains generation metadata, then calls `Target` and `Held` separately. Both visit the profile's databases under the core mutex in `internal/core/queries.go` 29–105. `internal/editor/lsp/resolve.go` 253–264 obtains the catalog again simply to compare generations. The second check is valuable. Its cost scales with the whole profile even if only one database is approved.

**Fix** — Benchmark a one-database editor target on profiles with 1, 100 and 1,000 databases. Add a generation-only read and capture just the permitted catalog references in one short critical section if measurements warrant it. Preserve the final validation.

### Medium — the proxy can accumulate work while its relay loop is blocked

`internal/editor/link/proxy.go` 67–113 explicitly uses unbounded mailboxes. Dial, replay and synchronous writes run in the same processing loop at 149–214 and 520–602. A slow peer can leave incoming document changes queued behind a blocked operation. This is a resource risk identified by inspection. I did not reproduce memory exhaustion.

**Fix** — Track queued bytes and oldest message age. Bound stalled writes and define a recovery path that preserves document versions. Do not silently discard incremental edits. Test a slow reader, cancellation and a reconnect with a known final document.

## Should the core be a service?

Keep the package boundaries. Fix reconnect and delivery first. If the product requirement is that database-aware editor features keep working after the window closes, the current process lifetime does not meet it.

1. Extract startup, ownership and cleanup from the command into a host that can run without constructing a window. Retain one owner for sessions, grants, credentials and catalog generations. Make required capabilities explicit at construction. The current optional assertions in `cmd/troth/editor.go` 29–34 and `mcp.go` 53–58 can silently omit a service.
2. If closing the window should keep the process running, start with a per-user background mode and an explicit Quit action. Specify transaction handling, idle disconnect, approval prompts, and what a preview does while no UI is attached.
3. Split into a separate per-user service only if the desktop must restart or upgrade independently. At that point define version negotiation, cancellation, command acknowledgement, single-owner handoff and upgrade behavior. Keep IDE and MCP capabilities narrower than the desktop API. Do not give every consumer the complete execution interface.

The editor helper already has a useful independent role. Turning each helper into a database owner would duplicate connections, background catalog work and permission decisions.

## Test audit

The Windows Go short run across `./internal/...` and `./cmd/...` recorded 790 passing top-level tests and 82 skipped top-level tests. Including nested subtests gives 1,062 passes and 198 skips. These are two ways to count the same run. All 29 packages with tests passed outside the sandbox. The first restricted run failed to reach the Windows pipe. I verified that the platform-pipe test actually ran and passed on the unrestricted run. The same environment difference occurred during a separate helper handshake.

The frontend suite ran 276 tests in 67 suites, with no failures or skips. I also compared a fresh Vite build with the embedded distribution and found no differences. I inspected the extension test sources in this pass. The extension suite totals in the previous QA notes are historical.

| Claim | What the evidence actually establishes | Next assertion |
| --- | --- | --- |
| The editor recovers | `internal/editor/link/link_test.go` 257–380 covers offline startup, incremental edits, availability changes and normal initialization. A separate platform-pipe test at 383–421 checks a completion against stub catalogs. | Force a write failure before read EOF and assert a second dial and correct completion after replay. Replace 50/100 ms sleeps with a handshake signal. Treat an unexpected missing binding request as a failure on a supported test root. |
| Preview reaches the UI | `internal/shell/recorder_editors_test.go` 99–120 verifies a bridge subscriber, activation and polling from zero. `frontend/tests/editors.test.mjs` 334–336 injects an event into a non-reset batch. Both miss the initial reset. | Inject before startup and during loss of contact. Assert exactly one preview tab with the expected database and SQL and zero executions. |
| Filtering covers the result | `frontend/tests/query.test.mjs` 175–189 checks the label, denominator and count equality before and after Ctrl+End. This is a useful regression for the manual failure. Equal counts can still contain incorrect row IDs. | Place known matching rows on the first, middle and final pages. Check exact IDs, ordering, copied rows and a no-match case. |
| Rerunning uses the intended SQL | The test at 191–206 checks the warning, button text and opening the earlier SQL in a tab. The following test exercises a larger run. The edited-state test does not compare the exact two executed statements. | Capture both bridge calls after editing. Compare SQL, database, selection, parameters and row limit. Confirm the first action cannot run newly typed text by surprise. |
| A team rule is only written after consent | `editors/vscode/test/integration/suite.ts` 345–376 inspects an actual diff, checks that the file is absent before acceptance, and accepts a notification. The workflow selects by position and fixed delays. | Wait for the intended action by identity, cancel explicitly, then check disk and dirty buffers. Repeat with a concurrent edit. |
| The extensions work against current code | VS Code builds local Go code and seeds a grant in `test/integration/runTest.ts` 55–93. JetBrains `RealServerTest.kt` 152–190 attempts the working tree, can fall back to a Git archive of HEAD, and can skip if a demo is running. The previous local XML recorded a working-tree build. | Require a working-tree build in CI. Distinguish missing tools from a real compile failure. Report the revision and require the protocol test to run. Exercise a fresh packaged plugin and a clean runIde sandbox separately. |
| A passing browser suite proves the shipped UI | `frontend/tests/cdp.mjs` 38–47 builds a Go demo server. `internal/shell/demoserver/main.go` 31–44 serves a fake core and `frontend/embed.go` 10 embeds dist. The npm test script does not rebuild the UI first. | Build and compare tracked artifacts before browser tests. Keep a native window smoke test and a real-core SQLite scenario as distinct release checks. |
| All engines work | Live SQL Server, MySQL/MariaDB, PostgreSQL and joined adapter tests were skipped with TROTH_LIVE unset. Short mode also omitted native window and cross-build checks. Some other skips are helper processes or explicit placeholders. | Require a separate disposable-database job per engine and publish skips by reason. Run native close and startup tests on Windows. Avoid reporting short-mode numbers as live coverage. |

### Reproduce the two failures

Since fixed. The probes became `TestProxyConnectsAgainAfterAFailedWrite` (`internal/editor/link`) and `TestAnEditorsRequestWaitsForTheWindow` (`internal/shell`); the overlay described below is in commit `1a80689`.

From the repository root, run the command below. The overlay adds two test files only for this invocation. Both `TestArchitecture` cases should fail on the reviewed revision while the two existing controls pass. A nonzero exit is expected until the gaps are addressed.

```powershell
go test -overlay design/review-probes/overlay.json -count=1 -v -run 'TestArchitecture|TestProxyNeedsNoRestart|TestEditorEventsReachTheWindow' ./internal/editor/link ./internal/shell
```

The first probe forces the initial outgoing write to fail with the read side still waiting. The second uses the actual first-poll cursor at the Go bridge. They isolate mechanisms, without claiming to be a full IDE-to-native-window test. When fixing each issue, move its regression into the owning package and extend it through successful recovery.

## Shared Windows builds

`build-local.ps1 -Dev` builds the normal executable in `dist/dev`. The default command produces a private, demo-only binary in a unique `dist/agents` subfolder. The per-build overlay sets the instance name and settings directories for both the window and its subcommands. I verified separate launcher records and a running editor handshake followed by a clean proxy shutdown. These checks did not exercise the MCP handshake. The isolation applies to these builds only. A normal executable invoked manually with `--demo` can still change the shared launcher record.

### Optional ACE setup

The Windows sandbox blocked writes to ACE's per-user index. I ran `ace stats` outside it and used the configured ACE MCP server for source navigation. For direct CLI use, the following optional entry in `%USERPROFILE%\.codex\config.toml` would allow that cache. Merge it with any existing writable roots. I can apply it with approval. No sandbox settings were changed.

```toml
[sandbox_workspace_write]
writable_roots = ['<your user folder>\AppData\Local\ace']
```
