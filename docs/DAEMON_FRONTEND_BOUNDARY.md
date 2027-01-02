# Daemon and frontend boundary

Status: enforced architectural boundary; see [roadmap](IMPLEMENTATION_PLAN.md)
for completeness of individual frontend workflows.

```text
gobroomd
  ├── owns SQLite, routing snapshots, provider execution and runtime workers
  ├── exposes local control IPC
  ├── optionally exposes HTTP control
  └── exposes the configured HTTP provider data plane

gobroom (bundled CLI/TUI) / future frontend
  ├── sends typed control requests to the daemon
  ├── renders returned state
  └── never owns routing state or accesses SQLite directly
```

The daemon must serve requests when no CLI or TUI is installed or running.
Frontends can be replaced independently; their control contract is IPC (and,
when explicitly enabled, the HTTP control API), not direct Go imports into
kernel/store packages.

The current CLI already exposes management operations over IPC. The current
Bubble Tea program is a basic control UI, not the final keyboard-first
management experience. UX completion is tracked under M2 in the roadmap.

Dependency direction:

```text
daemon -> runtime/control dependencies
gobroom CLI mode -> IPC client + Cobra
gobroom TUI mode -> IPC client + Bubble Tea
```

No UI package may be imported by `internal/*` or `cmd/gobroomd`. Shared request
and response payloads should live in a UI-independent control contract as that
surface matures.

## Control protocol

`POST /ipc/v1` on the Unix socket carries one JSON envelope each way. The path
is the protocol version.

```text
request   {id, method, params}
response  {id, ok: true,  result}
          {id, ok: false, code, error}
```

`GET /ipc/v1/events` on the same socket streams one JSON object per line:

```text
{"topics": ["usage", "logs"]}
```

An event names what changed and carries no data; the client reads it again with
the matching method. The first event names every topic, so a client that
subscribes before its first read misses nothing. Changes within half a second
are merged, and a slow reader never delays the daemon. The topic `setup` means a
sign-in or its activation moved on; read it with `auth.setup.get`. `control.Events` is the
Go client. The stream is not served on the HTTP port.

- **Contract**: `internal/control` owns the envelope, every method with its
  parameter and result types, the error codes and the client. Frontends import
  it and never the daemon, kernel or store; `TestFrontendsDependOnTheContractOnly`
  enforces that. Wire types are aliases to the package that owns the record, so
  each has one definition.
- **Methods** are `resource.action` in snake_case, declared once in
  `internal/control/methods.go` with their types. `internal/daemon/ipc_methods.go`
  binds each to a handler `func(ctx, input) (result, error)`, and the compiler
  checks both sides. Renamed methods stay callable through `control.Aliases`.
- **Parameters** match without regard to case. Unknown or repeated names are
  refused. The error names the parameter, never its value.
- **Results** use camelCase keys with `Id`/`Url` spelling. A reflection test,
  `TestControlResultsUseCamelCaseKeys`, holds every declared type to it.
- **Errors** always carry a `code`; `error` is for people and may change.
  `control.CodeOf` is the only mapping from domain errors to codes.
  `control.Call` returns failures as `*control.Error`.

To add a method: declare it in `methods.go`, implement
`(*Daemon).control<Name>`, and add the `serve` line.

| Code | Meaning |
| --- | --- |
| `invalid_request` | the envelope cannot be read |
| `unknown_method` | no such method |
| `invalid_params` | a parameter is missing, malformed or unknown |
| `not_found` | the named record does not exist |
| `denied` | host policy forbids the call |
| `conflict` | current state or revision forbids the change |
| `unavailable` | the runtime part needed is not running |
| `cancelled` | the caller left or the deadline passed |
| `too_large` | a message exceeded its size limit |
| `failed` | anything else; read `error` |

The optional HTTP control listener uses the same methods. `/api/providers`,
`/api/connections` and `/api/custom-models` only translate verbs to methods
(`internal/daemon/http_resources.go`), so a change runs the same checks and side
effects on either transport. Failures are `{error, code}` with the matching HTTP
status.
