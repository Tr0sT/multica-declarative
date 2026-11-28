# multica-declarative

**Manage Multica agents, skills, squads, projects, autopilots, and optional TeamBridge bots as code.**

`multica-declarative` is a standalone Go CLI that reads version-controlled YAML and
[Agent Skills](https://agentskills.io/) directories, compares them with one or more Multica workspaces,
and reconciles the difference through the `multica` CLI.

Every resource is read and changed through CLI commands. Core resources work with
the official CLI; the optional TeamBridge extension uses `multica teambridge` in
[Tr0sT's Multica fork](https://github.com/Tr0sT/multica). It is enabled only by an
explicit export flag or declarations in `teambridge/`. The reconciler makes no
direct API or database calls. Agent and squad avatars
are intentionally excluded from export, plan and apply. Git stores desired state
and history; Multica remains responsible for runtime behavior.

> Status: early MVP. The declaration format is `v1alpha1` and may change.
>
> Compatibility baseline: **the official Multica CLI release pinned in**
> [`integration/multica.lock.json`](integration/multica.lock.json).
> Existing declarations remain valid. Full skill bodies use the official CLI.
> Core resources need no custom CLI build. TeamBridge requires the fork's CLI
> with `teambridge` commands. Legacy `avatarUrl`/`avatarFile`
> fields are accepted but ignored, without reading files or changing live avatars.
> See [avatar policy and migration](docs/emoji-avatars.md) and
> [managed resource boundaries](docs/managed-resources.md).


## Architecture

Git holds `multica.yaml` and the `agents/`, `skills/`, `squads/`, `projects/`,
`autopilots/` and optional `teambridge/` directories. Export reads the selected
workspace through the CLI; plan compares it with those files; apply invokes CLI
commands for the required changes. Validation runs locally without a server.

The selected Multica CLI owns authentication and network access. The official
binary supports core resources, and the fork's binary adds the TeamBridge
commands. Both use `--output json` as the reconciler's interface.

## Current support

- strict workspace and resource YAML validation;
- multi-workspace export into `<slug>/` directly under the export root, with explicit ID bindings and per-workspace plan/apply;
- recursive agent, skill, squad, project, and autopilot discovery, allowing arbitrary grouping directories;
- standard Agent Skills directories with `SKILL.md` and supporting text files;
- agents with instructions, runtime and runtime config, model, reasoning level, concurrency,
  custom arguments, invocation permissions, skill assignments, custom env files, MCP config files,
  archived/unbound state, service tier, and observe-only conversation starters/system identity;
- squads with leader, instructions, agent/human members, and roles;
- projects with descriptions, leads, dates, resources, and autopilots with prompts, project/agent references, schedules/webhooks, and subscribers;
- read-only export into round-trippable declarations;
- reviewable `plan` output;
- convergent `apply` through the selected Multica CLI.

Optional [TeamBridge support](docs/teambridge.md) adds bot-to-agent bindings, server
and bot identity, access modes and allowlists, conversation context, refusal text
and image files. Existing declarations and ordinary exports invoke no integration
commands and remain compatible with upstream Multica.

Existing resources are currently matched by exact name. Renaming remains unsafe until stable external
keys and a state file are added.

## Requirements

- an authenticated **official Multica CLI** matching `integration/multica.lock.json` and a compatible server;
- for optional TeamBridge management, the [fork's CLI with `teambridge` commands](docs/teambridge.md#cli-requirements)
  and a fork server with the integration enabled;
- Go 1.25+ only when building the reconciler from source.

Verify the Multica profile first:

```bash
multica skill list --output json
multica agent list --output json
multica runtime list --output json
multica squad list --output json
```

## Install

```bash
git clone git@github.com:Tr0sT/multica-declarative.git
cd multica-declarative
go build -o ./bin/multica-declarative ./cmd/multica-declarative
```

Or:

```bash
go install github.com/Tr0sT/multica-declarative/cmd/multica-declarative@latest
```

Avatars are not exported or imported. See [migration notes](docs/emoji-avatars.md) for old snapshots.

## Bootstrap an existing workspace

```bash
multica-declarative export --output-dir ./my-workspace
cd my-workspace
multica-declarative validate
multica-declarative plan
```

The exporter is read-only with respect to Multica. It writes agents, skills, squads, runtime
selectors, projects, autopilots, and (by default) agent secrets. Custom environment values are stored as `custom-env.json`; MCP
configuration is stored as `mcp.json`. Both files live beside `agent.yaml`, are referenced from it,
and belong only in a private, access-controlled snapshot. **Never publish a full snapshot in public Git.** Export fails rather
than writing an MCP configuration that Multica returned in redacted form.

For a snapshot that omits secret-bearing agent settings, use
`multica-declarative export --without-secrets --output-dir ./my-workspace`.
It records `secrets: omit` in the manifest so a later ordinary `plan`/`apply` leaves
those settings untouched. See [Export and import without secrets](docs/secrets.md).

Refreshing is explicit:

```bash
multica-declarative export --output-dir ./my-workspace --force
```

During a refresh, existing skills, agents, and squads are matched by declaration name. Their
relative directories are preserved, including grouping directories such as `agents/main/`,
`agents/vds/`, or `skills/shared/`. A resource not already present in the export tree is created
directly under its collection directory using a generated slug.

`--force` replaces only generated `multica.yaml`, `agents/`, `skills/`, `squads/`, `projects/`, and `autopilots/` paths.
With `--with-teambridge`, it also replaces generated `teambridge/` content.
Unrelated files and `.git/` are preserved.

### Include TeamBridge from the fork

Use the fork's CLI on `PATH`, or select it with `--multica-bin`:

```bash
/path/to/fork/multica teambridge list --output json
multica-declarative export --multica-bin /path/to/fork/multica \
  --with-teambridge --output-dir ./my-workspace
multica-declarative plan --multica-bin /path/to/fork/multica --config ./my-workspace/multica.yaml
multica-declarative apply --multica-bin /path/to/fork/multica --config ./my-workspace/multica.yaml
```

The same export flag works with `--all-workspaces` and `--without-secrets`.
The exported `teambridge/<agent>/bot.yaml` declarations opt subsequent plan/apply
into the integration automatically. Reply images are copied as real files and
uploaded with new attachment IDs when necessary. A forced refresh of a snapshot
containing `teambridge/` requires the flag again.

A full export automatically includes real bot access tokens in private
`teambridge/<agent>/credentials/bot-token` files, referenced by `accessTokenFile`.
Both the selected fork CLI and server must support the separate administrative
token contract; owner/admin human credentials are required. Full import restores
managed tokens for existing bots without reinstalling them, and uses saved tokens
for creation or explicit reactivation. Repeated apply is a no-op.

`--without-secrets` / `secrets: omit` skips local and server token reads and writes.
Existing tokens remain unchanged while non-secret settings can still reconcile.
Legacy declarations without either token reference also leave tokens unmanaged.
**Full snapshots contain live secrets and must not be published in public Git.**
This exports supported declarative configuration, not all deployment data or
internal secrets. See [the complete field mapping, authentication and restore
boundaries](docs/teambridge.md).

## Multiple workspaces

```bash
multica-declarative export --all-workspaces --output-dir ./multica-config
multica-declarative validate --config ./multica-config/multica.yaml
multica-declarative plan --config ./multica-config/multica.yaml
multica-declarative apply --config ./multica-config/multica.yaml
```

A root manifest binds `<slug>/multica.yaml` to explicit workspace IDs. Workspace
directories sit directly beside the root `multica.yaml`, without an extra wrapper;
inside each directory, the ordinary `agents/`, `skills/`, `squads/`, `projects/`,
and `autopilots/` layout is unchanged. All selected workspaces are inspected before any are applied. Same-named
resources in different workspaces remain independent. Empty workspaces are
exported too. No `workspace switch` is performed.

Use `--profile <name>` to select a Multica installation/profile and
`--without-secrets` to omit secret-bearing settings across the set. A selected
child manifest retains the parent workspace binding and secret policy. Plain
`export` and existing single-workspace declarations keep their previous behavior.
Workspace creation, membership, and runtime provisioning are not managed.
See [multi-workspace usage and migration](docs/workspaces.md) and
[the example workspace set](examples/workspace-set).

## Commands

```bash
multica-declarative export --output-dir ./snapshot
multica-declarative validate --config ./snapshot/multica.yaml
multica-declarative plan --config ./snapshot/multica.yaml
multica-declarative apply --config ./snapshot/multica.yaml
```

Flags may appear before or after the command. Use `--multica-bin` to select another Multica binary.
Use `--without-secrets` with `export` to omit custom env, per-agent MCP configuration,
`runtimeConfig`, `customArgs`, and opted-in TeamBridge bot tokens. Use it with `validate`, `plan`, or `apply` to leave
those fields unmanaged even in a full snapshot, without opening its secret JSON files.
A manifest with `secrets: omit` enforces the same policy without repeating the flag.

### `export`

Reads actual state and creates a complete local snapshot before installing it. Export refuses unsafe
file paths, duplicate identities, unsupported team-scoped invocation permissions, and other lossy
conversions. Legacy skill bodies receive valid Agent Skills frontmatter with a warning.

### `validate`

Loads all local declarations and checks references without contacting Multica.

### `plan`

Reads actual state and reports create/update/no-change operations without mutating Multica.

### `apply`

Creates and updates declared resources. Undeclared top-level resources are never removed. Supporting
files inside a declared skill and squad members are fully reconciled.

## Workspace manifest

```yaml
apiVersion: multica-declarative/v1alpha1

runtimes:
  desktop:
    customName: Main PC
    provider: codex
```

Skills, agents, and squads are discovered recursively under their respective top-level directories;
they are not listed in the manifest. A directory containing `SKILL.md`, `agent.yaml`, or
`squad.yaml` is the corresponding resource root. Parent directories may group resources by runtime
or any other convention. Discovery stops at a resource root, so its supporting subdirectories are
not scanned as separate resources.

A runtime selector may use `id`, `name`, `customName`, `provider`, or a combination. It must resolve
to exactly one runtime.

## Skills

```text
skills/game-engines/unity-development/
├── SKILL.md
├── references/
└── scripts/
```

`SKILL.md` must begin with Agent Skills frontmatter:

```markdown
---
name: unity-development
description: Unity implementation and validation conventions.
---

# Unity development
```

Additional skill files must be non-empty UTF-8 text because the current Multica skill file surface is
text-oriented.

## Projects and autopilots

See [docs/projects-autopilots.md](docs/projects-autopilots.md) for YAML examples,
import/export behavior, safe activation, child identity and webhook/CLI limitations.
Projects and autopilots use the same `export`, `validate`, `plan`, and `apply` commands.
Old declarations that omit these collections leave existing server resources untouched.

## Agents and squads

See [docs/managed-resources.md](docs/managed-resources.md) for complete examples, secret-file rules,
and a field-by-field compatibility table. That table documents the managed schema established
against 0.4.42; subsequent compatibility updates preserve its observe-only fields rather than
silently expanding what an existing declaration can mutate.

Important compatibility boundary:

- fields exposed by official CLI create/update commands and implemented by the reconciler are fully reconciled;
- observable server fields without implemented CLI mutation support are exported and compared, but `apply`
  rejects a requested change instead of bypassing the CLI.

## Safety model

- `export` and `plan` never mutate Multica;
- export validates a complete staging snapshot before replacing generated files;
- non-empty export targets require `--force`;
- undeclared agents, skills, squads, projects, and autopilots are untouched;
- top-level pruning is not implemented;
- secret values are exported to private agent JSON and TeamBridge token files with local mode `0600` and are never printed in plans;
- custom env and MCP values are passed to Multica by file, not embedded in process arguments;
- unsupported or lossy operations fail explicitly;
- workspace-set apply checks known capability failures before the first write, but is not transactional.
- TeamBridge is opt-in; an unavailable extension fails preflight before writes;
- TeamBridge credentials are restored only when managed; omitted credentials and
  undeclared bots are preserved; new grants with exported account IDs are verified
  before applying them.

## Development

```bash
gofmt -w .
go vet ./...
go test ./...
go build -o ./bin/multica-declarative ./cmd/multica-declarative
```

Or:

```bash
make check
make build
```

Integration tests execute the **real official CLI** against a synthetic local HTTP server:

```bash
MULTICA_BIN=/absolute/path/to/multica make integration
```

The binary must match `integration/multica.lock.json`; missing binaries fail the
explicit integration target rather than silently skipping tests. Tests isolate
all authentication and task environment values and never contact a live workspace.
They cover full-content skill reads, byte-preserving export, create/update/no-op
reconciliation, explicit service-tier clearing, legacy omission, unbound edits and
rebinding, and fail-closed behavior for incomplete responses. CI downloads the
pinned CLI, verifies its SHA-256, and runs these tests with the race detector.

A separate integration job builds the fork revision pinned in
`integration/multica-teambridge.lock.json` and runs the core round-trip regressions
as well as TeamBridge export, image transfer and reconciliation through the real
fork CLI. This also verifies complete environment exports with the newer CLI's
default value masking, while the official release job guards older CLI support. See
[TeamBridge verification](docs/teambridge.md#verification).

The backend is a Go interface. Reconciliation and export are unit-tested without a real workspace;
separate tests verify generated Multica CLI arguments and round-trip YAML behavior.

## Planned work

1. stable resource keys and a Terraform-like state file;
2. incremental/selective export;
3. machine-readable plans and drift/conflict detection;
4. JSON Schema and editor completion;
5. ownership-aware `--prune`;
6. release binaries and explicit CI apply workflows (a Nix flake is already included).

## Principles

- Desired state belongs in Git.
- Avatars are intentionally unmanaged.
- The CLI is the compatibility boundary for all resources. Core resources work
  with the official CLI; optional TeamBridge support uses the fork's documented
  `teambridge` commands.
- Apply must converge.
- Destructive and lossy behavior must be explicit.
- Secret material may be kept only in private, access-controlled snapshots; never publish it in public Git. Plans, logs, shell history,
  and command arguments must not print its values.
