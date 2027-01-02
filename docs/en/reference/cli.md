---
title: "CLI"
type: docs
weight: 1
description: >
  This page describes the `toolbox` command-line options.
---

## Reference

| Flag (Short) | Flag (Long)                | Description                                                                                                                                                               | Default     |
|--------------|----------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-------------|
| `-a`         | `--address`                | Address of the interface the server will listen on.                                                                                                                       | `127.0.0.1` |
|              | `--allowlist-file`         | File path listing the tools to load from `--prebuilt` configurations. Tools that are not listed are not loaded, and groups are narrowed to the listed tools. The file is reloaded on change. Requires `--prebuilt` and cannot be used with `--config`, `--configs`, or `--config-folder`. See [Filtering Tools with an Allowlist](#filtering-tools-with-an-allowlist). |             |
|              | `--disable-ext`            | Specifies MCP extension URIs disabled on this server.                                                                                                                     |             |
|              | `--disable-extension-check` | Disable client extension capability checks in older MCP protocol versions.                                                                                                | `false`     |
|              | `--disable-reload`         | Disables dynamic reloading config.                                                                                                                                        |             |
| `-h`         | `--help`                   | help for toolbox                                                                                                                                                          |             |
|              | `--http-max-request-bytes` | Maximum MCP HTTP request body size in bytes.                                                                                                                              | `10485760`  |
|              | `--ignore-unknown-tools`   | Log warnings and skip unknown/unsupported tool types instead of failing to start.                                                                                         |             |
|              | `--log-level`              | Specify the minimum level logged. Allowed: 'DEBUG', 'INFO', 'WARN', 'ERROR'.                                                                                              | `info`      |
|              | `--logging-format`         | Specify logging format to use. Allowed: 'standard' or 'JSON'.                                                                                                             | `standard`  |
|              | `--mcp-prm-file`           | Path to a manual Protected Resource Metadata (PRM) JSON file. If provided, overrides auto-generation for MCP Server-Wide Authentication.                                  |             |
|              | `--openai-apps-challenge-file` | Path to a file containing the OpenAI verification challenge token to serve at `/.well-known/openai-apps-challenge`.                                                       |             |
| `-p`         | `--port`                   | Port the server will listen on.                                                                                                                                           | `5000`      |
|              | `--tls-cert`               | Path to the PEM-encoded TLS certificate file.                                                                                                                             |             |
|              | `--tls-key`                | Path to the PEM-encoded TLS private key file.                                                                                                                             |             |
|              | `--toolbox-url`            | Specifies the absolute Toolbox URL (e.g., `https://my-toolbox.example.com`). Used as the resource field in the MCP PRM file when MCP Auth is enabled. Falls back to `TOOLBOX_URL` environment variable. |             |
|              | `--prebuilt`               | Use one or more prebuilt tool configuration by source type. Optionally specify a toolset suffix (e.g., `<source>/<toolset>`) to load only that toolset. These prebuilt configs are intended for 'build-time' use cases, where agents are helping trusted developers build things. They are not secure enough for 'run time' use cases, where the agent will be talking to potentially untrusted developers. See [Prebuilt Tools Reference](../documentation/configuration/prebuilt-configs/_index.md) for allowed values. |             |
|              | `--stdio`                  | Listens via MCP STDIO instead of acting as a remote HTTP server.                                                                                                          |             |
|              | `--telemetry-gcp`          | Enable exporting directly to Google Cloud Monitoring.                                                                                                                     |             |
|              | `--telemetry-gcp-project`  | Google Cloud project ID used for `--telemetry-gcp`; defaults to `GOOGLE_CLOUD_PROJECT` if not set.                                                                        |             |
|              | `--telemetry-otlp`         | Enable exporting using OpenTelemetry Protocol (OTLP) to the specified endpoint (e.g. 'http://127.0.0.1:4318')                                                             |             |
|              | `--telemetry-service-name` | Sets the value of the service.name resource attribute for telemetry data.                                                                                                 | `toolbox`   |
|              | `--sql-commenter`          | Prepend SQLCommenter-format comments (traceparent, server, tool.name, db.system.name, client metadata from `_meta["dev.mcp-toolbox/telemetry"]`) to executed SQL.         |             |
|              | `--config`                 | File path specifying the tool configuration. Cannot be used with --configs or --config-folder.                                                                            |             |
|              | `--configs`                | Multiple file paths specifying tool configurations. Files will be merged. Cannot be used with --config or --config-folder.                                                |             |
|              | `--config-folder`          | Directory path containing YAML tool configuration files. All .yaml and .yml files in the directory will be loaded and merged. Cannot be used with --config or --configs.  |             |
|              | `--ui`                     | Launches the Toolbox UI web server.                                                                                                                                       |             |
|              | `--allowed-origins`        | Specifies a list of origins permitted to access this server for CORs access.                                                                                              | `*`         |
|              | `--allowed-hosts`          | Specifies a list of hosts permitted to access this server to prevent DNS rebinding attacks.                                                                               | `*`         |
|              | `--user-agent-metadata`    | Appends additional metadata to the User-Agent.                                                                                                                            |             |
|              | `--poll-interval`          | Specifies the polling frequency (seconds) for configuration file updates.                                                                                                 | `0`         |
|              | `--enable-draft-specs`     | Opt-in and test upcoming draft MCP specifications.                                                                                                                        | `false`     |
| `-v`         | `--version`                | version for toolbox                                                                                                                                                       |             |

## Sub Commands

<details>
<summary><code>invoke</code></summary>

Executes a tool directly with the provided parameters. This is useful for testing tool configurations and parameters without needing a full client setup.

**Syntax:**

```bash
toolbox invoke <tool-name> [params]
```

**Arguments:**

- `tool-name`: The name of the tool to execute (as defined in your configuration).
- `params`: (Optional) A JSON string containing the parameters for the tool.

For more detailed instructions, see [Invoke Tools via CLI](../documentation/configuration/tools/invoke_tool.md).

</details>

<details>
<summary><code>migrate</code></summary>

Rewrites configuration files from the legacy nested format (top-level `sources:`, `tools:`, `toolsets:` maps) into the flat format, where each resource is its own YAML document with a `kind` field.

This subcommand also converts `toolset` primitive into `group` primitive.

**Syntax:**

```bash
toolbox migrate --config <path>
```

**Flags:**

- `--config`: (Optional) Path to a configuration file to migrate. Defaults to `tools.yaml` when no other config flag is set.
- `--configs`: (Optional) Comma-separated list of configuration files to migrate.
- `--config-folder`: (Optional) Path to a folder whose `.yaml` and `.yml` files should be migrated.
- `--dry-run`: (Optional) Print the migrated configuration to stdout instead of writing it.

`--config`, `--configs`, and `--config-folder` are mutually exclusive. Each file is rewritten in place, with the original kept alongside it with `.bak` appended (e.g., `tools.yaml.bak`); a file that needs no changes is left as is. Comments other than top-level ones are not preserved, so review the result before deleting the backup.

</details>

<details>
<summary><code>skills-generate</code></summary>

Generates a skill package from a specified toolset or group. Each tool in the collection will have a corresponding Node.js execution script in the generated skill.

**Syntax:**

```bash
toolbox skills-generate --name <name> --description <description> --toolset <toolset> --output-dir <output>
```

**Flags:**

- `--name`: (Optional) Name of the generated skill. When multiple toolsets are generated because `--toolset` is omitted, this name acts as a prefix for each skill folder (e.g., `<name>-<toolset>`). When omitted in a single-skill mode, the name defaults, in order, to: the `--group` name, then the `--toolset` name, then the single `--prebuilt` config name; any other case requires `--name`.
- `--description`: (Optional) Description of the generated skill. When a group defines its own `description`, that takes precedence and `--description` acts as a fallback.
- `--group`: (Optional) Name of the group to convert into a single skill. Uses the group's `description`, falling back to `--description`. Mutually exclusive with `--toolset`.
- `--toolset`: (Optional) Name of the toolset to convert into a skill. If not provided, one skill will be generated for every custom toolset defined. If no custom toolsets are defined, it defaults to a single skill containing all tools.
- `--output-dir`: (Optional) Directory to output generated skills (default: "skills").
- `--license-header`: (Optional) Optional license header to prepend to generated node scripts.
- `--additional-notes`: (Optional) Additional notes to add under the Usage section of the generated SKILL.md.
- `--invocation-mode`: (Optional) Invocation mode for the generated scripts: 'binary' or 'npx' (default: "npx").
- `--toolbox-version`: (Optional) Version of @toolbox-sdk/server to use for npx approach (defaults to current toolbox version).

For more detailed instructions, see [Generating Skills](../documentation/configuration/skills/generating.md).

</details>

## Examples

### Hardening Toolbox

Toolbox is designed for flexibility, but security should not be ignored—even in
local development. When exposing the server to a network or running it alongside
a web browser, use these configurations to protect your data and system.

#### Host Validation & DNS Rebinding Protection
The `--allowed-hosts` flag controls which Host headers the server accepts.
Restricting this is the primary defense against DNS Rebinding attacks.

* Flag: `--allowed-hosts`
* Local Development: Set to localhost or 127.0.0.1.
* Production: Set to your specific FQDN (e.g., toolbox.example.com).
* Example:
  ```
  ./toolbox --allowed-hosts="localhost,127.0.0.1"
  ```


{{< notice tip >}}
**The "Local" Fallacy:** Using `--allowed-hosts="*"` is unsafe even on localhost. A
malicious website can trick your browser into making requests to `127.0.0.1`,
effectively bypassing the browser's security to control your local Toolbox.
{{< /notice >}}

#### Cross-Origin Resource Sharing (CORS)
The `--allowed-origins` flag dictates which web applications (frontends) are
permitted to communicate with your Toolbox API.

* Flag: `--allowed-origins`
* Recommendation: Avoid `*` in any environment containing sensitive data. Explicitly list your trusted frontend URLs.
* Example: 
  ```
  ./toolbox --allowed-origins="https://my-mcp-ui.internal.com"
  ```

#### Transport Layer Security (TLS/HTTPS)
By default, traffic is unencrypted (HTTP). In production or shared networks, you must enable TLS to prevent Man-in-the-Middle (MitM) attacks and packet sniffing.

* Flag: `--tls-cert` and `--tls-key` (Both cert and key files are required for
  TLS activation)
* Protocol: Toolbox enforces TLS 1.2 as a minimum version to ensure modern encryption standards.
* Use Case: Use Certbot for public domains or mkcert for locally-trusted development certificates.
* Example:
  ```
  ./toolbox --tls-cert=cert.pem --tls-key=key.pem
  ```

#### Restricting Source and Tool Types
Three environment variables limit which sources and tools Toolbox will load.
They apply to every configuration, including `--prebuilt` configs. If the
configuration contains a source or tool that is not permitted, Toolbox fails to
start (or rejects a hot-reloaded configuration) and lists every violation. The
check runs before any source opens a connection.

* `TOOLBOX_ALLOWED_SOURCES`: Comma-separated allowlist of source types (e.g.,
  `bigquery,spanner`). Any source whose type is not listed is rejected. The
  `gcp-sources` preset expands to the Google Cloud source types and can be
  combined with other types.
* `TOOLBOX_DISALLOWED_TOOLS`: Comma-separated denylist of tool types (e.g.,
  `bigquery-execute-sql,postgres-execute-sql`). Any tool with a listed type is
  rejected.
* `TOOLBOX_DISABLE_CLIENT_OAUTH`: Boolean (default: `false`). When `true`, any
  source configured to authenticate with the caller's OAuth token
  (`useClientOAuth` / `use_client_oauth`, including custom token header names)
  is rejected. Accepted values are `1`, `t`, `T`, `true`, `TRUE`, `True`, `0`,
  `f`, `F`, `false`, `FALSE`, and `False`. Any other value makes Toolbox fail
  to start.
* Source and tool types are matched case-insensitively. Surrounding whitespace
  is ignored for all three variables. When a variable is unset or empty, it
  does not restrict anything.
* Example:
  ```
  TOOLBOX_ALLOWED_SOURCES="gcp-sources,sqlite" \
  TOOLBOX_DISALLOWED_TOOLS="bigquery-execute-sql" \
  ./toolbox --config tools.yaml
  ```
  If `tools.yaml` defines a `postgres` source named `my-pg` used by the tool
  `list-tables`, Toolbox fails to start with an error like:
  ```
  config contains disallowed sources or tools:
    sources not allowed by TOOLBOX_ALLOWED_SOURCES:
      - my-pg (type: postgres), used by tools: list-tables
  ```


### Transport Configuration

**Server Settings:**

- `--address`, `-a`: Server listening address (default: "127.0.0.1")
- `--port`, `-p`: Server listening port (default: 5000)

**STDIO:**

- `--stdio`: Run in MCP STDIO mode instead of HTTP server

#### Usage Examples

```bash
# Basic server with custom port configuration
./toolbox --config "tools.yaml" --port 8080

# Server with prebuilt + custom tools configurations
./toolbox --config tools.yaml --prebuilt alloydb-postgres

# Server with multiple prebuilt tools configurations
./toolbox --prebuilt alloydb-postgres,alloydb-postgres-admin
# OR
./toolbox --prebuilt alloydb-postgres --prebuilt alloydb-postgres-admin

# Server filtering a prebuilt configuration to load only a specific toolset
./toolbox --prebuilt alloydb-postgres/monitor
```

### Tool Configuration Sources

The CLI supports multiple mutually exclusive ways to specify tool configurations:

**Single File:** (default)

- `--config`: Path to a single YAML configuration file (default: `tools.yaml`)

**Multiple Files:**

- `--configs`: Comma-separated list of YAML files to merge

**Directory:**

- `--config-folder`: Directory containing YAML files to load and merge

**Prebuilt Configurations:**

- `--prebuilt`: Use one or more predefined configurations for specific database types (e.g.,
  'bigquery', 'postgres', 'spanner'), optionally appending a toolset name to filter the loaded tools (e.g., `alloydb-postgres/monitor`). These prebuilt configs are intended for 'build-time' use cases, where agents are helping trusted developers build things. They are not secure enough for 'run time' use cases, where the agent will be talking to potentially untrusted developers. See [Prebuilt Tools 
  Reference](../documentation/configuration/prebuilt-configs/_index.md) for allowed values.

{{< notice tip >}}
The CLI enforces mutual exclusivity between configuration source flags,
preventing simultaneous use of the file-based options ensuring only one of
`--config`, `--configs`, or `--config-folder` is
used at a time.
{{< /notice >}}

### Filtering Tools with an Allowlist

Use `--allowlist-file` with `--prebuilt` to load only a subset of tools from
your prebuilt configurations. `--allowlist-file` requires `--prebuilt` and
cannot be used with `--config`, `--configs`, or `--config-folder`. The file
lists tool names under a single `tools` field. The default endpoint (`/mcp`) and
named groups serve only the listed tools. Prompts, resources, and sources are
loaded as usual.

* A listed name that matches no loaded tool is skipped with a warning.
* An empty file loads no tools. Named groups are kept even when they end up
  empty, so their endpoints stay available.
* With `--prebuilt <source>/<toolset>`, only tools that are in both the toolset
  and the allowlist are loaded.
* [`TOOLBOX_DISALLOWED_TOOLS`](#restricting-source-and-tool-types) is checked
  only against the listed tools.
* Toolbox fails to start if the file is missing or invalid.
* The allowlist file is hot-reloaded on change, similar to configuration files.
  For details on hot reloading (including polling fallback, failure behavior, or
  how to disable it with `--disable-reload`), see [Hot Reload](#hot-reload).
* **Kubernetes ConfigMaps and symlink mounts:** Push-based hot reload does not
  currently detect Kubernetes ConfigMap `..data` swaps or symlink target
  updates. If the allowlist file is mounted via a ConfigMap or symlink, set
  `--poll-interval=<seconds>` (or restart Toolbox) so updates—including revoked
  tools—are reloaded.
* Example: to serve only the `list_tables` tool from the SQLite prebuilt
  config, create `allowlist.yaml`:
  ```yaml
  tools:
    - list_tables
  ```
  Then start Toolbox with it:
  ```bash
  ./toolbox --prebuilt sqlite --allowlist-file allowlist.yaml
  ```

### Hot Reload

Toolbox supports two methods for detecting configuration and allowlist changes:
**Push** (event-driven) and **Poll** (interval-based). To completely disable all
hot reloading, use the `--disable-reload` flag.

* **Push (Default):** Toolbox uses a highly efficient push system that listens
  for instant OS-level file events to reload configurations the moment you save.
* **Poll (Fallback):** Alternatively, you can use the
  `--poll-interval=<seconds>` flag to actively check for updates at a set
  cadence. Unlike the push system, polling "pulls" the file status manually,
  which is a great fallback for network drives, container volumes, or Kubernetes
  ConfigMap and symlink mounts where OS events might get dropped or not fire on
  symlink swaps. Set the interval to `0` to disable the polling system.
* **Error Handling:** If hot reloading fails (for example, due to a missing,
  unreadable, or invalid configuration or allowlist file), Toolbox logs a
  warning and keeps the previous configuration active so the server stays up
  without interruption.

### Toolbox UI

To launch Toolbox's interactive UI, use the `--ui` flag. This allows you to test
tools and toolsets with features such as authorized parameters. To learn more,
visit [Toolbox UI](../documentation/configuration/toolbox-ui/index.md).

### Disabling MCP Extensions

During the client discovery phase, Toolbox advertises the extensions below. One is Toolbox's own; the others are defined by the MCP specification.

| Extension URI | What it provides |
| :--- | :--- |
| `com.google.cloud/toolbox.v1` | Toolbox-specific features that fall outside the official MCP specification, such as secure parameters and `groups/*`. See the [Extension README](https://github.com/googleapis/mcp-toolbox/blob/main/extensions/2026-07-28/README.md) for the capabilities this extension covers. |
| `io.modelcontextprotocol/ui` | [MCP Apps](../documentation/configuration/mcp-apps/index.md) interactive UI resources |
| `io.modelcontextprotocol/skills` | [Agent Skills](../documentation/configuration/skills/serving.md) discovery through `skills/list` and `skills/get`. The catalogue is server-wide and is [not scoped by group](../documentation/configuration/groups/). |

Disabling an extension removes it from the server's advertised capabilities. To disable specific extensions on the server, pass their URIs via the `--disable-ext` flag:

```bash
# Disable the Toolbox v1 extension
./toolbox --disable-ext com.google.cloud/toolbox.v1

# Disable Agent Skills, which also stops the server answering skills/list and skills/get
./toolbox --disable-ext io.modelcontextprotocol/skills
```

Extensions are advertised only for MCP protocol version `2026-07-28`. Older versions do not support extensions.

