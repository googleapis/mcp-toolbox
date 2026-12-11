---
title: "Configuration"
type: docs
weight: 3
description: >
  How to configure Toolbox's tools.yaml file.
---

The primary way to configure Toolbox is through the `tools.yaml` file. If you
have multiple files, you can tell toolbox which to load with the `--config
tools.yaml` flag.

### Using Environment Variables

To avoid hardcoding certain secret fields like passwords, usernames, API keys
etc., you could use environment variables instead with the format `${ENV_NAME}`.

```yaml
user: ${USER_NAME}
password: ${PASSWORD}
```

A variable referenced as `${ENV_NAME}` is required: Toolbox fails to start if it
is unset or set to an empty value (`""`).

A default value can be specified like `${ENV_NAME:default}`. The default is used
when the variable is unset or set to an empty value (`""`). Use `${ENV_NAME:}`
to make a variable optional and allow an empty value.

```yaml
port: ${DB_PORT:3306}
role: ${DB_ROLE:}
```

### Using Google Cloud Secret Manager

You can reference global or regional secrets (for example, a source password or an authService clientId) directly in any configuration field of `tools.yaml` instead of storing plaintext credentials or exporting environment variables. For global secrets, use `__REF__("//secretmanager.googleapis.com/projects/<project>/secrets/<secret>/versions/<version>")`. For regional secrets, use `__REF__("//secretmanager.googleapis.com/projects/<project>/locations/<location>/secrets/<secret>/versions/<version>")`. On Cloud Run and GKE, only regional secrets in the same region as Toolbox are allowed (see below).

```yaml
kind: source
name: pg-default
type: postgres
host: 127.0.0.1
port: 5432
database: flights
user: app_user
password: __REF__("//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/latest")
---
kind: source
name: pg-pinned
type: postgres
host: 127.0.0.2
port: 5432
database: flights
user: app_user
password: __REF__("//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/3")
---
kind: source
name: pg-regional
type: postgres
host: 127.0.0.3
port: 5432
database: flights
user: app_user
password: __REF__("//secretmanager.googleapis.com/projects/project1/locations/us-central1/secrets/pass/versions/latest")
```

At startup, Toolbox evaluates ${ENV_NAME} placeholders first and then fetches each unique __REF__(...) secret payload using Application Default Credentials (ADC). For regional secret references, Toolbox routes requests directly to the regional endpoint (secretmanager.<location>.rep.googleapis.com). Toolbox compares the CRC32C checksum of each secret payload and substitutes the value in memory. Make sure that the runtime identity has the roles/secretmanager.secretAccessor IAM role on each referenced secret.

A __REF__(...) reference resolves to a string. Secret values are inserted as-is. You do not have to escape characters such as ", #, \, or newlines in the secret.

Toolbox fetches secrets only when it loads tools.yaml (at startup, and when a changed file is reloaded). Toolbox does not poll Secret Manager. When a secret is rotated, running instances continue to use the old value until they restart. In production, use a pinned version number (for example, versions/3) instead of latest. Then all instances use the same value, and a rotation is an intentional config change.

#### Secret region on Cloud Run and GKE

When Toolbox runs on Cloud Run or GKE, each `__REF__(...)` must reference a **regional** secret in the **same region** as the Toolbox instance. Toolbox gets its region from the metadata server at startup. On GKE, this is the region of the node's zone. If a secret is global, or is in a different region, Toolbox does not start and shows an error. Toolbox does this check before it fetches any secret.

Warning: Use __REF__(...) only in credential fields of source and authService configs. Do not use it in kind, type, description, default, prompt, or resource fields. Toolbox does not block these fields, and it sends their values to MCP clients and LLMs. A secret in one of these fields is exposed.

If you deploy the same `tools.yaml` to more than one region, set the region in an environment variable for each deployment:

```yaml
password: __REF__("//secretmanager.googleapis.com/projects/project1/locations/${SECRET_REGION}/secrets/pass/versions/3")
```

This check does not apply when Toolbox runs somewhere else (for example, locally or on a Compute Engine VM).

### Sources

The `source` kind of your `tools.yaml` defines what data source your
Toolbox should have access to. Most tools will have at least one source to
execute against.

```yaml
kind: source
name: my-pg-source
type: postgres
host: 127.0.0.1
port: 5432
database: toolbox_db
user: ${USER_NAME}
password: ${PASSWORD}
```

For more details on configuring different types of sources, see the
[Sources](./sources/_index.md).

### Tools

The `tool` kind of your `tools.yaml` defines the actions your agent can
take: what type of tool it is, which source(s) it affects, what parameters it
uses, etc.

```yaml
kind: tool
name: search-hotels-by-name
type: postgres-sql
source: my-pg-source
description: Search for hotels based on name.
parameters:
  - name: name
    type: string
    description: The name of the hotel.
statement: SELECT * FROM hotels WHERE name ILIKE '%' || $1 || '%';
```

For more details on configuring different types of tools, see the
[Tools](./tools/_index.md).

### Toolsets

The `toolset` kind of your `tools.yaml` allows you to define groups of tools
that you want to be able to load together. This can be useful for defining
different sets for different agents or different applications.

```yaml
kind: toolset
name: my_first_toolset
tools:
  - my_first_tool
  - my_second_tool
---
kind: toolset
name: my_second_toolset
tools:
  - my_second_tool
  - my_third_tool
```

### Groups

The `group` kind scopes MCP primitives such as **tools**, **prompts**, **resources**, and **resource templates**
together under one name, with a `description` used as group metadata. A toolset
is a tools-only group, so existing `kind: toolset` configs keep working
unchanged. See [Groups](./groups/_index.md) for details.

```yaml
kind: group
name: my_group
description: Tools, prompts, and resources for a specific task.
tools:
  - my_first_tool
prompts:
  - my_first_prompt
resources:
  - my_first_resource
resourceTemplates:
  - my_first_template
```

### Prompts

The `prompt` kind of your `tools.yaml` defines the templates containing
structured messages and instructions for interacting with language models.

```yaml
kind: prompt
name: code_review
description: "Asks the LLM to analyze code quality and suggest improvements."
messages:
  - content: "Please review the following code for quality, correctness, and potential improvements: \n\n{{.code}}"
arguments:
  - name: "code"
    description: "The code to review"
```

For more details on configuring different types of prompts, see the
[Prompts](./prompts/_index.md).

### Resources

The `resource` and `resourceTemplate` kinds define read-only content, files, and parameterized URI patterns that can be discovered and retrieved by MCP clients.

```yaml
kind: resource
name: database_schema_ddl
type: text
description: "Core table definitions and constraints."
mimeType: "text/x-sql"
text: |
  CREATE TABLE customers (
    id SERIAL PRIMARY KEY,
    name VARCHAR(255) NOT NULL,
    email VARCHAR(255) UNIQUE NOT NULL
  );
---
kind: resourceTemplate
name: server_logs
type: file
description: "Application runtime log files."
uriTemplate: "file:///var/log/{path}"
allowedPaths:
  - "/var/log"
```

For more details on configuring different types of resources, see
[Resources](./resources/_index.md).

### MCP Apps

Toolbox supports the [MCP Apps](./mcp-apps/) extension (`io.modelcontextprotocol/ui`), allowing standard resources (`kind: resource` or `kind: resourceTemplate`) to function as interactive web applications by setting `ui: true`. Tools can bind to these UI resources so clients render interactive visual interfaces.

For more details, see [MCP Apps](./mcp-apps/).

### Read-Only Configuration

Toolbox provides an end-to-end defense-in-depth architecture to ensure data safety and prevent unintended modifications across both custom tools and prebuilt servers.

For the comprehensive guide covering protocol-level session locks, write tool suppression, and MCP annotations across PostgreSQL, MySQL, AlloyDB, and BigQuery, see the dedicated **[Read-Only Tools Guide](./security/read-only.md)**.

#### Custom Tools and SQL Injection Protection

When creating custom tools (e.g., `postgres-sql` or `mysql-sql`), you should protect them from SQL injections by using parameterized queries. This ensures that the tools only execute the intended query structure and cannot be manipulated to perform data modification operations.

- **Always use placeholders** (like `$1`, `$2` for Postgres or `?` for MySQL) to pass parameters to your SQL statements.
- **Avoid constructing dynamic SQL** that interpolates user input directly.

**Example (Safe Parameterized Query):**

```yaml
kind: tool
name: search-hotels-by-name
type: postgres-sql
source: my-pg-source
description: Search for hotels based on name.
parameters:
  - name: name
    type: string
    description: The name of the hotel.
statement: SELECT * FROM hotels WHERE name ILIKE '%' || $1 || '%';
```

#### Source Read-Only Mode

You can configure read-only access directly at the source level (e.g., `readOnly: true` in your source definition) or via environment variables for prebuilt servers. This establishes an immutable boundary at the database protocol level, ensuring that no modification operations can be performed regardless of tool configuration.

#### Database Permissions

You can further increase safety by making sure the credentials used by Toolbox only have read-only permissions to the database. This ensures that even if a tool is misconfigured or compromised, the database will reject any data modification attempts. This is the most effective way to enforce read-only behavior.

---

## Explore Configuration Modules
