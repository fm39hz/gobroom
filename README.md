# GoBroom

**Many providers. One handle.**

[![ci](https://github.com/fm39hz/gobroom/actions/workflows/ci.yml/badge.svg)](https://github.com/fm39hz/gobroom/actions/workflows/ci.yml)

GoBroom is a local gateway for LLM providers. It keeps your provider accounts in
one daemon, groups the same model from different providers under one name, and
falls back between them when a route fails. Your tools talk to a single endpoint
that speaks the OpenAI and Anthropic protocols.

```mermaid
flowchart LR
    openai[OpenAI clients] --> daemon
    anthropic[Anthropic clients] --> daemon
    agents[Coding agents] --> daemon
    daemon(["gobroomd · 127.0.0.1:2712"])
    daemon --> a[OpenRouter]
    daemon --> b[OpenAI]
    daemon --> c[Anthropic]
    daemon --> d[Other providers]
```

> **Status:** early development. There is no tagged release yet, and commands,
> configuration and the database schema may still change. See
> [product status](docs/PRODUCT_STATUS.md) for what works today.

## Contents

- [Features](#features)
- [Install](#install)
- [Quick start](#quick-start)
- [Connect a client](#connect-a-client)
- [Concepts](#concepts)
- [Configuration](#configuration)
- [Security](#security)
- [Documentation](#documentation)
- [Development](#development)
- [Contributing](#contributing)
- [Acknowledgements](#acknowledgements)
- [License](#license)

## Features

- **One endpoint, several protocols.** OpenAI Chat Completions, OpenAI Responses
  and Anthropic Messages, translated to whatever the provider speaks.
- **Several accounts per provider.** Each has its own credential, priority,
  model list, limits and network profile.
- **Models by identity.** Routes to the same model are grouped automatically, and
  provider prefixes stay out of the names your tools use.
- **Cost in view.** Models are listed by ability or by what they cost on your
  accounts; ones you cannot use are left out.
- **Role models.** Build `junior` or `tech-lead` from an ordered list of models
  and choose how to move through it: fallback, rotation or weights.
- **Routing from evidence.** Tools, modalities, context size and reasoning are
  checked before a request is sent. Health and limits are learned from real
  requests; synthetic probes are opt-in.
- **Explicit translation.** A conversion that would lose meaning is refused
  unless you allow it, and a stream never changes model halfway.
- **TUI and CLI.** Both control the same daemon, and neither has to stay open.
- **Self-contained.** Two Go binaries and a SQLite file.

Built-in definitions cover OpenAI, Codex, Anthropic, Google Gemini, OpenRouter,
DeepSeek, GLM, Mistral, Groq, Cerebras, Fireworks, Together, SiliconFlow, NVIDIA
NIM, Perplexity, Vercel AI Gateway, OpenCode and TokenRouter. Other services with
an OpenAI-compatible or Anthropic-compatible API use a generic definition. Run
`gobroom providers catalog` for the full list.

## Install

GoBroom needs Go 1.27 or newer and a Unix-like system. It is developed on Linux.

```sh
go install github.com/fm39hz/gobroom/cmd/...@master
```

This installs the daemon `gobroomd` and the client `gobroom` into `$GOBIN`, or
`$(go env GOPATH)/bin` when `GOBIN` is unset.

To run the daemon as a systemd user service, install from a clone instead. The
service file expects the binaries in `~/go/bin`.

```sh
git clone https://github.com/fm39hz/gobroom.git
cd gobroom
make install-all
```

## Quick start

Start the daemon, unless the systemd service already runs it:

```sh
gobroomd
```

In another terminal, run `gobroom` to open the TUI and press `?` for its keys.
The CLI can do the same setup. This example uses OpenRouter:

1. Add a provider. The output contains its `id`.

   ```sh
   gobroom providers create --name OpenRouter --prefix openrouter \
     --definition-id openrouter \
     --base-url https://openrouter.ai/api/v1
   ```

2. Add an account to it. The output contains the connection `id`.

   ```sh
   gobroom connections create --node-id NODE_ID --name main \
     --secret "$OPENROUTER_API_KEY"
   ```

3. Import its models and see what they are called.

   ```sh
   gobroom connections refresh-models --node-id NODE_ID --connection-id CONNECTION_ID
   gobroom physical-models list
   ```

4. Build a role model from those names. `--discoverable` shows it to clients.

   ```sh
   gobroom combo-models upsert --name junior --discoverable \
     --member '{"kind":"physical","id":"FIRST_MODEL"}' \
     --member '{"kind":"physical","id":"SECOND_MODEL"}'
   ```

5. Send a request.

   ```sh
   curl http://127.0.0.1:2712/v1/chat/completions \
     -H 'Content-Type: application/json' \
     -d '{"model": "junior", "messages": [{"role": "user", "content": "Hello"}]}'
   ```

## Connect a client

| Client speaks | Base URL | Endpoint |
| --- | --- | --- |
| OpenAI Chat Completions | `http://127.0.0.1:2712/v1` | `/v1/chat/completions` |
| OpenAI Responses | `http://127.0.0.1:2712/v1` | `/v1/responses` |
| Anthropic Messages | `http://127.0.0.1:2712` | `/v1/messages` |

`GET /v1/models` lists the models you exposed. No API key is needed by default.
If a client insists on one, enter any value.

When a request fails or takes an unexpected route, ask why:

```sh
gobroom route-explain --model junior
gobroom usage
gobroom logs
```

## Concepts

```mermaid
flowchart LR
    subgraph routes [Discovered routes]
        r1["openrouter/z-ai/glm-5.3"]
        r2["orca/z-ai/glm-5.3"]
        r3["orca/qwen/qwen3.8-max"]
    end
    subgraph physical [Physical models]
        p1["glm-5.3"]
        p2["qwen3.8-max"]
    end
    r1 --> p1
    r2 --> p1
    r3 --> p2
    p1 -->|first| combo(["Combo: junior"])
    p2 -->|then| combo
    combo --> client[Your tools]
```

| Term | Meaning |
| --- | --- |
| Provider | How to reach an upstream service: address, protocol, sign-in method |
| Connection | One account or credential of a provider |
| Discovered route | A model ID exactly as one provider publishes it |
| Physical model | One model, with every route that leads to it |
| Combo | An ordered list of Physical models or other Combos, with a strategy |

Clients can request Physical models and Combos, but only the ones you expose.

## Configuration

Everyday configuration lives in the daemon and is changed through the TUI or the
CLI. Flags cover the process itself; `gobroomd -h` lists them all.

| Flag | Default | Purpose |
| --- | --- | --- |
| `-addr` | `127.0.0.1:2712` | Address clients connect to |
| `-http-token` | none | Bearer token required from clients |
| `-db` | `~/.config/gobroom/gobroom.db` | Database |
| `-ipc` | `$XDG_RUNTIME_DIR/gobroom.sock` | Socket used by the TUI and CLI |
| `-http-control` | off | Management API over HTTP, on `127.0.0.1:2713` |
| `-config-bundle` | none | Configuration file applied on every start |

`gobroom config-export` writes the configuration without any secrets.
`config-diff` and `config-apply` review and apply it on another machine.

## Security

- The gateway listens on loopback only. Set `-http-token` and put a TLS proxy in
  front before making it reachable from another machine.
- Provider secrets are stored unencrypted in the SQLite database. Protect that
  file and its backups.
- Usage records hold token counts and outcomes, not prompts or answers.

## Documentation

| Topic | Document |
| --- | --- |
| Running and troubleshooting the daemon | [Operations](docs/OPERATIONS.md) |
| Working in the TUI | [TUI](docs/TUI_UX.md) |
| How models are identified and routed | [Physical models](docs/PHYSICAL_MODELS.md) |
| Fallback, limits and health | [Core policies](docs/CORE_POLICIES.md) |
| Defining a provider | [Providers](docs/PROVIDERS.md) |
| Supported behavior and known gaps | [Compatibility](docs/COMPATIBILITY_MATRIX.md) |
| Code structure | [Architecture](docs/ARCHITECTURE.md) |
| Plans | [Roadmap](docs/IMPLEMENTATION_PLAN.md) |

The [documentation index](docs/README.md) lists the rest.

## Development

```sh
make build-all   # build both binaries into the working directory
make test        # unit and integration tests
make race        # tests with the race detector
make fmt vet     # format and check
make help        # every target
```

Providers and policies can also live outside this repository, as Go modules
built on `pkg/provider`. See the
[example module](examples/external-provider-module/README.md).

## Contributing

Report bugs and propose changes in
[GitHub issues](https://github.com/fm39hz/gobroom/issues). For a larger change,
open an issue before writing code. Before sending a pull request:

- run `make fmt vet test`;
- add a test for the behavior you change, and update the document describing it;
- write commit subjects like the existing ones, such as `fix(health): …`;
- remove secrets and private data from any log you attach.

## Acknowledgements

GoBroom took its first ideas about provider routing and model management from
[9router](https://github.com/decolua/9router).

## License

GoBroom is released under the [MIT License](LICENSE).
