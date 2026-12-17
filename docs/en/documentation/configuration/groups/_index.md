---
title: "Groups"
type: docs
weight: 6
description: >
  Groups let you scope MCP primitives such as tools, prompts, resources, and resource templates together under a single name, with a description used as group metadata.
---

A Group is a single named collection that scopes MCP primitives together — including [**tools**](../tools/_index.md), [**prompts**](../prompts/_index.md), [**resources**](../resources/_index.md), and [**resource templates**](../resources/template/_index.md). Where a [Toolset](../toolsets/_index.md) groups only tools, a group bundles these primitives under one name and one MCP endpoint, and carries a `description` that describes the collection.

Connecting to a group's endpoint (`/mcp/{name}`) scopes the corresponding MCP list methods (such as `tools/list`, `prompts/list`, `resources/list`, `resources/templates/list`, and `resources/read`) to that group. Groups are also introspectable over MCP through methods which are available on the `com.google.cloud/toolbox.v1` [extension](https://github.com/googleapis/mcp-toolbox/tree/main/extensions).

{{< notice note >}}
**Agent Skills are not scoped by group.** The `io.modelcontextprotocol/skills` extension defines one server-wide catalogue. `skills/list` and `skills/get` describe every skill on the server. The endpoint of the request does not change the result. The two methods return metadata only: each skill's `SKILL.md` frontmatter, and the URI, digest, and size of each file in the skill. The two methods do not return file content. `resources/list` and `resources/read` return the file content, and the group scopes both of these methods.

Treat a skill's frontmatter as visible to every client of the server. Do not use groups to separate one set of skills from another. The server can show a skill in the catalogue to a group client, and refuse the files of that skill in the same group. To hide the catalogue, disable the extension with `--disable-ext io.modelcontextprotocol/skills`. This also stops `skills/list` and `skills/get` on every endpoint. See [Disabling MCP Extensions](../../../reference/cli.md#disabling-mcp-extensions).
{{< /notice >}}

## Defining Groups

Declare a group as a `kind: group` document in your configuration file. A group has the following fields:

| Field               | Required | Description                                                                                    |
| ------------------- | -------- | -----------------------------------------------------------------------------------------------|
| `name`              | Yes\*    | Unique name for the group. Used as the endpoint path (`/mcp/{name}`).                          |
| `description`       | No       | Human-readable description of the group, surfaced via `groups/list`.                           |
| `tools`             | No       | List of tool names to include in the group.                                                    |
| `prompts`           | No       | List of prompt names to include in the group.                                                  |
| `resources`         | No       | List of resource names to include in the group.                                                |
| `resourceTemplates` | No       | List of resource template names to include in the group.                                       |
| `ttlMs`             | No       | Time-to-live in milliseconds for cached group list responses. ([MCP TTL Spec](https://modelcontextprotocol.io/specification/2026-07-28/server/utilities/caching#time-to-live-ttl-field )). Defaults to `300000` (5 minutes).|
| `cacheScope`        | No       | Cache visibility for group list responses (either `public` or `private`). ([MCP Cache Scope Spec](https://modelcontextprotocol.io/specification/2026-07-28/server/utilities/caching#cache-scope-field)). Defaults to `public`.|

\* `name` is required for every named group. The single [default group](#the-default-group) omits it.

```yaml
kind: group
name: data_analyst
description: Tools, prompts, and resources for exploratory data analysis.
tools:
  - list_tables
  - execute_sql
prompts:
  - summarize_results
resources:
  - database_schema
resourceTemplates:
  - query_logs
---
kind: group
name: admin
description: Administrative operations.
tools:
  - create_user
  - list_users
resources:
  - admin_guide
ttlMs: 3600000
cacheScope: private
```

## The default group

A single **default (nameless) group** always exists and contains **all** configured primitives (every tool, prompt, resource, and resource template). Connecting to the default MCP endpoint (`/mcp`) returns everything.

When Toolbox runs with `--prebuilt` and [`--allowlist-file`](../../../reference/cli.md#filtering-tools-with-an-allowlist), only the allowlisted tools are loaded, so the default group contains only those tools, and every named group keeps only the allowlisted ones.

You may declare a `kind: group` document with no `name` to set a `description` for the default group. Because the default group always contains everything, it **cannot** declare `tools`, `prompts`, `resources`, `resourceTemplates`, or any other primitive list:

```yaml
kind: group
description: All tools, prompts, and resources available on this server.
```

## Validation rules

At startup, Toolbox validates groups:

- **Unique names.** A named group must have a unique name that satisfies the standard name rules (alphanumeric characters, underscores, and hyphens).
- **One default group.** Declaring more than one nameless group is an error.
- **Default group restrictions.** The default group may set only a `description`; declaring `tools`, `prompts`, `resources`, `resourceTemplates`, or any other primitive list on it is an error.
- **No duplicate names across toolsets and groups.** A `kind: toolset` is parsed as a group, so defining the same name as both a `kind: toolset` and a `kind: group` is a duplicate-name error.
- **Valid parameters.** If specified, `ttlMs` must be non-negative (>=0), and `cacheScope` must be either `public` or `private`.
- **No UI resources in groups.** UI resources and UI resource templates (`ui: true`) are strictly global and cannot be included in `resources` or `resourceTemplates` of any group. Attempting to add a UI resource to a group fails startup validation. (See [MCP Apps](../mcp-apps/) for details on linking tools to UI resources.)

## Relationship to toolsets

Groups are a superset of toolsets: a toolset is equivalent to a tools-only group. Existing `kind: toolset` configurations still load — Toolbox parses every toolset as a group — but that parity is not exact, so review the differences below before assuming a toolset behaves as it did:

- A toolset has no `description` of its own, so one written on a `kind: toolset` is dropped rather than promoted, and Toolbox logs a warning. To give a collection a description, declare it as a `kind: group`.
- Unrecognized fields on a toolset are rejected at startup instead of being silently ignored.
- Declaring the same name as both a `kind: toolset` and a `kind: group` is a duplicate-name error; previously the group silently took precedence.

We recommend migrating to a `kind: group` even for tools-only collections, so the configuration matches what Toolbox actually loads and can grow to scope prompts, resources, and resource templates alongside tools. See [Toolsets](../toolsets/_index.md) for more.

To convert existing toolsets to groups automatically, run the `migrate` command. It rewrites both nested `toolsets:` blocks and already-flat `kind: toolset` documents to `kind: group`:

```bash
toolbox migrate --config tools.yaml
```

Use `--dry-run` to preview the changes without writing them.
