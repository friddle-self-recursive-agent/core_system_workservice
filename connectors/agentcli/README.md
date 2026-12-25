# OpenCode and Pi ConnectOps

`connectops-agent-opencode` and `connectops-agent-pi` provide one-turn Workflow Agent sessions. Use the `opencode-prompt` or `pi-prompt` operation for tool-free prompts. The corresponding `-exec` operations enable workspace tools in a fresh writable container workspace.

Build `./cmd/connectops-agent` for the configured execution host and build `connectors/agentcli/Dockerfile` on that host. Both declarations use the same binary and image. Set `spec.config.binary` to the binary path and `spec.config.chrootImage` to the installed image reference. Set `spec.remote.provider` if execution is on a machine Provider. Register each ConnectorOps and its matching ConnectorScheme.

A Workflow Agent selects a Provider through `spec.defaultProvider`. Assign the Provider's `spec.connector` to its ConnectorOps and its `spec.auth.secret.source` to a secret reference. The supplied declarations use `bearer`. With this scheme, the Provider needs a raw API key, a trusted OpenAI-compatible HTTPS `spec.config.baseUrl`, and a model ID in `spec.config.defaultModel` or on the Workflow node. For native CLI credentials, change `spec.config.agentAuthScheme` on the ConnectorOps and `spec.auth.scheme` on its Provider to `opencode-auth-file` or `pi-auth-file` as appropriate and reference that CLI's JSON authorization file.

The Codex declaration starts with `codex-auth-file` and a CLI login file. To use API keys instead, set `agentAuthScheme` on `connectops-agent-codex` and `auth.scheme` on its Providers to `bearer`. The session then writes a model provider entry for the account's `baseUrl` with `wire_api = "responses"` and hands the key over through the child process environment. No login file is created, so that key never reaches the OpenAI login origin. Rebuild the image after this change: it ships `codex_settings.mjs` next to the session script.

Each invocation has a separate, ephemeral home and workspace. Execute operations accept the existing `gitCredentials` and `kubeconfig` Provider credential files. Include `kubectl` in your worker image if the workflow needs it. Repository checkout and persistence of workspace files require separate workflow steps.

### Codex usage receipts

The JSON result for a completed turn may carry `usage.input_tokens`, `usage.cached_input_tokens` and `usage.output_tokens`. Cached tokens are part of the input count. Missing usage means unknown.

For a legacy CLI which archives Codex rollouts under the worker account, install `codex_usage.py` as an executable next to a symlink named `codex_usage.py.connector` pointing at the original CLI. Set the connector binary to the adapter path. Non-execution operations go directly to the original connector. The adapter checks the new session ID, session start time and matching cumulative totals before adding usage. It does not bill past sessions on resume. Revert by selecting the original binary.
