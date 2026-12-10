---
title: "cloud-gemini-data-analytics-query"
type: docs
weight: 1
description: >
  Send natural language analytical questions to operational Google Cloud
  databases (AlloyDB, Cloud SQL, Spanner, Bigtable, Firestore) using the
  Gemini Data Analytics QueryData API, with optional Managed Context Sets and
  per-user Parameterized Secure Views (PSV).
aliases:
  - /resources/tools/cloud-gemini-data-analytics-query
  - /integrations/querydata/tool
---

## About

The `cloud-gemini-data-analytics-query` tool wraps the [Gemini Data Analytics QueryData API (`v1beta`)](https://cloud.google.com/gemini/data-agents/querydata/overview) to translate natural-language questions into database queries, execute them read-only against your operational database, and return structured rows, explanations, and optional natural-language summaries.

Supported operational engines:

- **AlloyDB for PostgreSQL** (`alloydb`) — supports Context Sets and Parameterized Secure Views (PSV)
- **Cloud SQL for PostgreSQL & MySQL** (`cloudSqlReference`) — supports Context Sets and PSV
- **Spanner** (`spannerReference`) — supports GoogleSQL, PostgreSQL, and **Spanner Graph** (`graphIds`), plus Context Sets
- **Bigtable** (`bigtableReference`) — supports GoogleSQL queries and Context Sets
- **Firestore (Enterprise edition)** (`firestoreReference`) — supports collection queries (`collectionIds`) and Context Sets on Firestore Enterprise edition databases (with MongoDB compatibility); Standard edition databases are not supported

{{< notice note >}}
For **BigQuery** or **Looker**, use [`bigquery-conversational-analytics`](../../bigquery/tools/bigquery-conversational-analytics.md), [`looker-conversational-analytics`](../../looker/tools/looker-conversational-analytics.md), or [`conversational-analytics-ask-data-agent`](./conversational-analytics-ask-data-agent.md).
{{< /notice >}}

## Compatible Sources

{{< compatible-sources >}}

See the [`cloud-gemini-data-analytics` source guide](../source.md) for required GCP API enablement, runtime IAM roles, and database user grants.

## Example

### AlloyDB for PostgreSQL

```yaml
kind: tool
name: query_alloydb_analytics
type: cloud-gemini-data-analytics-query
source: my-gda-source
location: us-central1
description: >-
  Answer read-only operational and analytical questions over AlloyDB sales
  and fulfillment tables in natural language.
context:
  datasourceReferences:
    alloydb:
      databaseReference:
        projectId: "${ALLOYDB_PROJECT}"
        region: "us-central1"
        clusterId: "${ALLOYDB_CLUSTER}"
        instanceId: "${ALLOYDB_INSTANCE}"
        databaseId: "${ALLOYDB_DATABASE}"
        tableIds:
          - billing.orders
          - billing.order_items
          - billing.accounts
      agentContextReference:
        contextSetId: "projects/${PROJECT_ID}/locations/us-east1/contextSets/${CONTEXT_SET_ID}"
generationOptions:
  generateQueryResult: true
  generateNaturalLanguageAnswer: false
  generateExplanation: true
  generateDisambiguationQuestion: true
maxResults: 100
```

### Cloud SQL for PostgreSQL & MySQL

```yaml
kind: tool
name: query_cloudsql_pg
type: cloud-gemini-data-analytics-query
source: my-gda-source
location: us-central1
description: "Answer read-only analytics questions over the Cloud SQL PostgreSQL database."
context:
  datasourceReferences:
    cloudSqlReference:
      databaseReference:
        projectId: "${CLOUD_SQL_PROJECT}"
        region: "us-central1"
        instanceId: "${CLOUD_SQL_INSTANCE}"
        databaseId: "${CLOUD_SQL_DATABASE}"
        engine: "POSTGRESQL" # Or "MYSQL"
        tableIds:
          - public.orders
          - public.customers
generationOptions:
  generateQueryResult: true
  generateNaturalLanguageAnswer: true
  generateExplanation: true
  generateDisambiguationQuestion: true
```

### Spanner (GoogleSQL, PostgreSQL & Spanner Graph)

```yaml
kind: tool
name: query_spanner_graph
type: cloud-gemini-data-analytics-query
source: my-gda-source
location: us-central1
description: "Answer analytical and graph questions over Spanner."
context:
  datasourceReferences:
    spannerReference:
      databaseReference:
        projectId: "${SPANNER_PROJECT}"
        instanceId: "${SPANNER_INSTANCE}"
        databaseId: "${SPANNER_DATABASE}"
        engine: "GOOGLE_SQL" # Or "POSTGRESQL"
        tableIds:
          - Account
          - AccountTransferAccount
        graphIds:
          - FinGraph # Optional: enables Spanner Graph (GQL) queries
        priority: "MEDIUM"
        requestTag: "mcp-toolbox-analytics"
generationOptions:
  generateQueryResult: true
  generateNaturalLanguageAnswer: false
  generateExplanation: true
  generateDisambiguationQuestion: true
```

### Bigtable

```yaml
kind: tool
name: query_bigtable
type: cloud-gemini-data-analytics-query
source: my-gda-source
location: us-central1
description: "Answer read-only GoogleSQL analytical questions over Bigtable."
context:
  datasourceReferences:
    bigtableReference:
      databaseReference:
        projectId: "${BIGTABLE_PROJECT}"
        instanceId: "${BIGTABLE_INSTANCE}"
        tableIds:
          - sensor_readings
generationOptions:
  generateQueryResult: true
  generateExplanation: true
  generateDisambiguationQuestion: true
```

### Firestore

Requires a **Firestore Enterprise edition** database (with MongoDB compatibility). `(default)` works only if it is an Enterprise edition database; Standard edition databases are not supported.

```yaml
kind: tool
name: query_firestore
type: cloud-gemini-data-analytics-query
source: my-gda-source
location: us-central1
description: "Answer read-only analytical questions over Firestore collections."
context:
  datasourceReferences:
    firestoreReference:
      databaseReference:
        projectId: "${FIRESTORE_PROJECT}"
        databaseId: "(default)"
        collectionIds:
          - orders
          - customers
generationOptions:
  generateQueryResult: true
  generateExplanation: true
  generateDisambiguationQuestion: true
```

## Output Format

MCP Toolbox serializes the `geminidataanalyticspb.QueryDataResponse` protobuf directly via Go's standard `encoding/json` as **`snake_case` JSON** with an integer `total_row_count`:

```json
{
  "generated_query": "SELECT COUNT(o.order_id) AS open_orders FROM billing.orders AS o WHERE o.status = 'OPEN'",
  "intent_explanation": "Counts open orders from billing.orders.",
  "query_result": {
    "columns": [
      {
        "name": "open_orders",
        "type": "INT64"
      }
    ],
    "rows": [
      {
        "values": [
          {
            "value": "84"
          }
        ]
      }
    ],
    "total_row_count": 1
  },
  "natural_language_answer": "There are 84 open orders.",
  "token_usage": {
    "input_token_count": 412,
    "output_token_count": 89
  }
}
```

Additional optional fields:

- `query_result.partial_result` *(bool)*: Set to `true` when rows are truncated by `maxResults` or by the database backend (`query_result.total_row_count` preserves the pre-truncation row count). Note that zero-value fields (`rows`, `total_row_count: 0`) are omitted by Go protobuf `omitempty` tags.
- `query_result.query_execution_error` *(string)*: Populated when SQL was generated but execution failed.
- Top-level `disambiguation_question` *([]string)*: Clarifying questions returned when `generateDisambiguationQuestion: true` and the prompt is ambiguous.
- Top-level `token_usage` *(object)*: Populated by the QueryData backend.
- Top-level `pipeline_debug_info` *(object)*: Populated only when `generationOptions.generateDebugInfo: true`.

### Built-In Tool Guidance

Toolbox appends a concise, domain-agnostic `Tool guidance:` block to your tool's `description` instructing the outer LLM to pass complete single-turn natural-language questions (never raw SQL), inspect `generated_query`, `intent_explanation`, and `query_result`, and handle `disambiguation_question`, `partial_result`, and `query_execution_error`. Avoid duplicating those mechanics in your agent's system prompt.

## Reference

### Tool Fields

| **field** | **type** | **required** | **description** |
| :--- | :---: | :---: | :--- |
| `type` | string | true | Must be `"cloud-gemini-data-analytics-query"`. |
| `source` | string | true | Name of a `cloud-gemini-data-analytics` source. |
| `description` | string | true | Description shown to the LLM. Toolbox appends built-in `Guidance`. |
| `location` | string | true | QueryData API processing location (for example, `us-central1`, `global`, or a DRZ location). |
| `context` | object | true | Protobuf `QueryDataContext` (`datasourceReferences`, optional static `parameterizedSecureViewParameters`). Unknown fields fail startup. |
| `generationOptions` | object | false | Protobuf `GenerationOptions`. See [Generation Options](#generation-options) below. |
| `psvParameters` | list of parameter | false | Dynamic per-request PSV parameters. Every entry must bind to `authServices` or `secure: true` (not both), be `required: true` with no `default`, use a scalar type (`string`, `integer`, `float`, `boolean`), and cannot use `valueFromParam` or `embeddedBy`. |
| `maxResults` | integer | false | Optional client-side cap (`>= 0`) on the number of rows returned in `query_result.rows` (sets `query_result.partial_result: true` when truncated). Default: `0` (unlimited; note that `conversational-analytics-ask-data-agent` defaults `<= 0` to `50`). |
| `authRequired` | list of string | false | List of `authService` names required to invoke this tool. Recommended alongside `psvParameters[].authServices`. |
| `scopesRequired` | list of string | false | Required OAuth 2.1 scopes when MCP Auth (`mcpEnabled: true`) is active. |
| `annotations` | object | false | MCP tool annotations. Defaults to `readOnlyHint: true`. |
| `ui` | object | false | Optional MCP Apps UI resource binding (`resource`, `visibility`). |

### Generation Options

All `generationOptions` fields default to `false` in the QueryData API. **Omitting `generationOptions` returns generated SQL only (`query_result` and `natural_language_answer` will be empty).**

| **field** | **type** | **default** | **description** |
| :--- | :---: | :---: | :--- |
| `generateQueryResult` | boolean | `false` | Execute the generated query against the database and return `query_result`. Set `true` for almost all agent workflows. |
| `generateNaturalLanguageAnswer` | boolean | `false` | Synthesize a prose `natural_language_answer` server-side. Tradeoff: set `true` when you want QueryData's own written summary (adds latency and output tokens); set `false` when an outer LLM formats answers directly from `query_result`. |
| `generateExplanation` | boolean | `false` | Return `intent_explanation` describing joins, filters, and assumptions. Recommended (`true`) for answer auditing. |
| `generateDisambiguationQuestion` | boolean | `false` | Return `disambiguation_question` when the user prompt is ambiguous. Recommended (`true`). |
| `generateDebugInfo` | boolean | `false` | Return detailed `pipeline_debug_info` traces. **Warning:** Leave `false` in production — enabling it can disclose internal execution traces, schema details, and prompt fragments to the caller/LLM and add 50 KB+ of debug payloads to context windows. |

### `datasourceReferences` & `databaseReference` Fields

Set **exactly one** datasource reference under `context.datasourceReferences`:

| **field** | **type** | **required** | **applies to** | **description** |
| :--- | :---: | :---: | :--- | :--- |
| `projectId` | string | true | All 5 operational engines | Project hosting the database resource. |
| `region` | string | true | `alloydb`, `cloudSqlReference` | Region of the AlloyDB cluster or Cloud SQL instance. Omit for Spanner, Bigtable, and Firestore. |
| `clusterId` | string | true | `alloydb` | AlloyDB cluster ID. |
| `instanceId` | string | true | `alloydb`, `cloudSqlReference`, `spannerReference`, `bigtableReference` | Instance ID. Omit for Firestore. |
| `databaseId` | string | true | `alloydb`, `cloudSqlReference`, `spannerReference`, `firestoreReference` | Database ID (for Firestore, must be an Enterprise edition database; `"(default)"` works only if it is Enterprise edition). Omit for Bigtable. |
| `engine` | string | true | `cloudSqlReference`, `spannerReference` | `POSTGRESQL` or `MYSQL` for Cloud SQL; `GOOGLE_SQL` or `POSTGRESQL` for Spanner. Omit for AlloyDB, Bigtable, and Firestore. |
| `tableIds` | list of string | false | `alloydb`, `cloudSqlReference`, `spannerReference`, `bigtableReference` | Authoritative tables to scope SQL generation (`schema.table` for non-`public` PostgreSQL/AlloyDB schemas). |
| `databaseTableReferences` | list of object | false | `alloydb`, `cloudSqlReference`, `spannerReference`, `bigtableReference`, `firestoreReference` | Table or collection references with inline protobuf `Schema` descriptions (`tableId`, `schema`). |
| `graphIds` | list of string | false | `spannerReference` | Spanner Property Graph names for GQL queries. |
| `collectionIds` | list of string | false | `firestoreReference` | Firestore collection IDs to scope queries. |
| `priority` | string | false | `spannerReference` | Spanner request priority (`LOW`, `MEDIUM`, `HIGH`). |
| `requestTag` | string | false | `spannerReference` | Spanner request tag for query monitoring. |
| `agentContextReference.contextSetId` | string | false | All 5 operational engines (sibling of `databaseReference`) | Full resource name of a Knowledge Catalog context set (`projects/{project}/locations/{location}/contextSets/{id}`). |

For complete protobuf schema documentation, see the official [Gemini Data Analytics `v1beta` REST Reference](https://cloud.google.com/gemini/data-agents/conversational-analytics-api/reference/rest/v1beta/projects.locations/queryData) and [Authored Context for Databases](https://cloud.google.com/gemini/data-agents/conversational-analytics-api/data-agent-authored-context-databases).

### Understanding Locations (3 Separate Fields)

QueryData configurations can reference up to **three independent locations**:

| Field | Where It Is Set | What It Controls | Common Values & Pitfalls |
| :--- | :--- | :--- | :--- |
| **Tool `location`** | Top-level `location` on the tool | QueryData API `parent` processing location (`projects/{projectId}/locations/{location}`) | `us-central1`, `global`, or a DRZ location matching `source.endpoint` (`us`, `eu`). Required. |
| **Database `region`** | `databaseReference.region` (`alloydb` and `cloudSqlReference` only) | Region where the AlloyDB cluster or Cloud SQL instance lives | `us-central1`, `europe-west1`, etc. **Omit** for Spanner, Bigtable, and Firestore (`protojson` rejects unknown fields). |
| **Context Set location** | Inside `agentContextReference.contextSetId` (`projects/{p}/locations/{loc}/contextSets/{id}`) | Region where the Knowledge Catalog context set is stored | `us-central1`, `us-east1`, `europe-west4`, `asia-southeast1`. Independent of your database region. Note that Cloud Console Studio defaults to `us-east1` when creating context sets. |

### Critical Schema & Scoping Rules

#### 1. Schema-Qualify `tableIds` on PostgreSQL / AlloyDB

On PostgreSQL and AlloyDB, **unqualified table names in `tableIds` default to the `public` schema**. If your tables live in custom schemas (for example, `billing.orders` or `analytics.daily_metrics`), always write `schema.table`. Otherwise QueryData returns `Requested tables returned no data`.

Scope `tableIds` to the **10–35 authoritative tables** your agent should query, and explicitly exclude backup, staging, or legacy tables (`*_bak`, `*_staging`, `*_archive`).

#### 2. `databaseTableReferences.schema` Is a Protobuf `Schema` Object (Not a PostgreSQL Schema Name)

`databaseTableReferences` is an alternative to `tableIds` for supplying inline table and column schemas. Its `schema` field is a nested protobuf `Schema` object (`description`, `fields`), **not** a PostgreSQL schema name string. Put the schema-qualified table name inside `tableId`.

{{< notice warning >}}
Setting `databaseTableReferences[].schema.fields` **replaces** (rather than enriches) automatic column discovery for that table. Any column omitted from `fields` becomes invisible to QueryData SQL generation. If you set `schema.fields`, list **every** queryable column for that table—otherwise prefer `tableIds` combined with a Knowledge Catalog context set for additive business metadata.
{{< /notice >}}

```yaml
databaseTableReferences:
  - tableId: "billing.orders"
    schema:
      description: "Authoritative customer sales orders (exclude status = 'CANCELLED' for net revenue)."
      fields:
        - name: "order_id"
          description: "Primary key for the order."
        - name: "status"
          description: "Order lifecycle status (OPEN, COMPLETED, CANCELLED)."
        - name: "net_amount"
          description: "Order total after discounts, in USD."
```

## Advanced Usage

### Parameterized Secure Views (PSV): Row-Level Access Control

[Parameterized Secure Views (PSV)](https://cloud.google.com/alloydb/docs/parameterized-secure-views-overview) enforce mandatory row-level security inside AlloyDB and Cloud SQL (PostgreSQL and MySQL) so the database principal can query **only** the secure view with mandatory filter parameters and has no access to underlying base tables.

{{< notice info >}}
PSV is supported on **AlloyDB for PostgreSQL** and **Cloud SQL (PostgreSQL and MySQL)**. Spanner, Bigtable, and Firestore do not support PSV parameters.
{{< /notice >}}

#### Dynamic Per-User PSV (Recommended for Multi-User Apps)

Declare `psvParameters` on `cloud-gemini-data-analytics-query` to inject verified per-caller identity into each request.

Toolbox enforces fail-closed security invariants at startup and runtime:

1. Every `psvParameters` entry **must** bind to `authServices` (OIDC/JWT claim) **or** set `secure: true` (MCP `2026-07-28` out-of-band `secureArguments`), and cannot set both. Plain LLM-supplied PSV parameters are rejected at startup.
2. Every entry must be `required: true` with no `default` value, scalar type only (`string`, `integer`, `float`, `boolean`), unique against static PSV keys and `"query"`, and cannot use `valueFromParam` or `embeddedBy`.
3. Server-side parameter parsing always resolves `authServices` parameters from verified JWT claims (ignoring any argument supplied by the LLM). Missing/invalid tokens or invalid auth claims fail closed (`401 Unauthorized` on REST, or tool error on `/mcp` — always pair with `authRequired` so unauthenticated calls are rejected before parameter parsing). Missing, `nil`, empty, or non-finite PSV values at invocation time fail closed before calling QueryData (`400 Bad Request` on REST, protocol error on MCP). Official MCP Toolbox SDKs also automatically strip `authServices` parameters from the LLM-facing tool signature using `_meta` auth metadata.
4. Every invocation clones `QueryDataContext` via `proto.CloneOf` so concurrent multi-tenant requests never share mutable state.
5. All `authServices` and `secure: true` parameter values are redacted as `<REDACTED>` in server `DEBUG`/`WARN` logs, and parse errors on sensitive parameters never echo raw claim or argument values.

##### Option A: OIDC / JWT Authenticated Parameters (`authServices` — Works on ALL MCP Versions)

Pair `psvParameters[].authServices` with `authRequired: [<auth_service>]` so unauthenticated calls are rejected at the protocol layer before parameter parsing:

```yaml
kind: authService
name: my_oidc_auth
type: generic
authorizationServer: "https://auth.example.com"
audience: "my-toolbox-app"
---
kind: tool
name: query_user_invoices
type: cloud-gemini-data-analytics-query
source: my-gda-source
location: us-central1
authRequired:
  - my_oidc_auth
description: >-
  Query the signed-in user's own invoices and payment history (read-only).
  Row-level security automatically restricts results to the authenticated caller.
context:
  datasourceReferences:
    alloydb:
      databaseReference:
        projectId: "${ALLOYDB_PROJECT}"
        region: "us-central1"
        clusterId: "${ALLOYDB_CLUSTER}"
        instanceId: "${ALLOYDB_INSTANCE}"
        databaseId: "${ALLOYDB_DATABASE}"
        tableIds:
          - billing.v_user_invoices
psvParameters:
  - name: app_user_id
    type: string
    description: Verified user ID from OIDC JWT claim.
    authServices:
      - name: my_oidc_auth
        field: sub
generationOptions:
  generateQueryResult: true
  generateNaturalLanguageAnswer: false
  generateExplanation: true
```

**How callers pass the JWT header:**

- With `type: generic` and `mcpEnabled: false` (default, shown above), send the **raw JWT** in the `<authService_name>_token` HTTP header with **no `Bearer ` prefix** (for example, `my_oidc_auth_token: eyJhbGciOi...`). Sending `Authorization: Bearer ...` or adding a `Bearer ` prefix to `<authService_name>_token` returns HTTP `401`.
- With `mcpEnabled: true`, send `Authorization: Bearer <jwt>` per standard MCP OAuth.

##### Option B: Out-of-Band Secure Parameters (`secure: true` — MCP `2026-07-28`)

For MCP `2026-07-28` hosts that inject trusted context via `secureArguments` using the `com.google.cloud/toolbox.v1` extension (see [Secure Parameters](../../../documentation/configuration/tools/_index.md#secure-parameters)):

```yaml
psvParameters:
  - name: app_user_id
    type: string
    description: User ID injected out-of-band by the MCP host.
    secure: true
```

{{< notice warning >}}
**Host trust boundary & `--enable-api` restriction:** Unlike `authServices` JWT claims, `secureArguments` are **host-asserted** without cryptographic verification inside Toolbox. Restrict network and authentication access to the Toolbox endpoint so only your trusted MCP host can call it (for example, via `authRequired`, MCP OAuth, Cloud Run IAM, or a private VPC). Tools with `secure: true` parameters are also incompatible with the legacy HTTP API (`--enable-api`) and are rejected at startup and on `/api/*`.
{{< /notice >}}

#### Static PSV (Single-Tenant / Local Dev Only)

For fixed parameters (such as an environment tag or single-tenant dev setup), `context.parameterizedSecureViewParameters.parameters` takes a **YAML list of `{key, value}` objects** (not a `key: value` map):

```yaml
context:
  datasourceReferences:
    alloydb:
      databaseReference:
        projectId: "${ALLOYDB_PROJECT}"
        region: "us-central1"
        clusterId: "${ALLOYDB_CLUSTER}"
        instanceId: "${ALLOYDB_INSTANCE}"
        databaseId: "${ALLOYDB_DATABASE}"
        tableIds:
          - billing.v_user_invoices
  parameterizedSecureViewParameters:
    parameters:
      - key: app_env
        value: "prod"
```

Static PSV entries can be combined with dynamic `psvParameters` as long as their keys do not collide.

### Maximizing Accuracy: Context Sets & Continuous Context Engineering

Raw schema metadata alone rarely captures company-specific KPI definitions (for example, net vs. gross revenue, fiscal calendars, soft-delete flags, or case-sensitive enum strings). Attach a **Knowledge Catalog context set** (`agentContextReference.contextSetId`) containing curated business glossary terms, join rules, enum mappings, and verified golden Q->SQL templates.

#### Authoring & Programmatic Upload (No Console-Only Bottleneck)

1. **Bootstrap & enrich locally**: Use the [Database Context Enrichment](https://github.com/GoogleCloudPlatform/db-context-enrichment) agent with a build-time `tools.yaml` (using a database connector source) to inspect `information_schema`, profile categorical values, and draft context YAML.
2. **Publish & manage Context Sets**: Follow the official [Authored Context for Databases](https://cloud.google.com/gemini/data-agents/conversational-analytics-api/data-agent-authored-context-databases) documentation to upload and manage Knowledge Catalog context sets programmatically from CLI or CI using dedicated build-time credentials, keeping authoring IAM roles off the Toolbox runtime service account. Ensure the target Context Set `location` matches `agentContextReference.contextSetId`.
3. **Run Continuous Context Engineering in CI/CD**:
   - **Trigger** on DDL migration PRs or a nightly schedule.
   - **Diff** live `information_schema` against the checked-in context set and regenerate changed table/column/enum definitions.
   - **Gate** with a golden NL2SQL + PSV isolation regression suite against staging before promoting the updated Context Set.
   - **Close the loop** by reviewing QueryData `query_execution_error`, `disambiguation_question`, and 0-row retries from production logs and promoting verified Q->SQL fixes back into the context set.

### Combining QueryData, Static SQL Tools, and `execute_sql`

With a curated Context Set, `cloud-gemini-data-analytics-query` can serve as a unified read-only interface for both recurring operational lookups (grounded by query templates and facets) and open-ended multi-criteria exploration, reducing the number of custom query tools you need to maintain. You can run QueryData on its own for read-only agents, or combine it with static parameterized tools in the same `group` when you need write operations or want direct database round trips for latency-sensitive hot paths:

| Pattern | Recommended Tool Type | Use When |
| :--- | :--- | :--- |
| **Unified read interface (recurring + ad-hoc queries)** | `cloud-gemini-data-analytics-query` + Context Set (+ `psvParameters` for RLAC) | Recurring operational questions (grounded by templates/facets) as well as open-ended aggregations, rankings, cross-table joins, and multi-criteria exploration |
| **Writes & optional hot-path fixed lookups** | Static parameterized tools (`postgres-sql`, `mysql-sql`, `spanner-sql`) | Required for any `INSERT`/`UPDATE`/`DELETE` (QueryData is read-only); optional alongside QueryData for high-QPS, sub-second, or strictly fixed-contract lookups |
| **DDL / ad-hoc admin debugging** | `*-execute-sql` (dev/admin groups only) | Developer IDE workflows and schema inspection — never expose raw `execute_sql` to untrusted end users |

#### Tool-Description & System-Prompt Playbook

- **Write clear tool descriptions**: State the exact domain tables, metrics, and read-only scope on each QueryData tool. When pairing QueryData with optional static read tools in the same `group`, state clearly which queries belong to each tool.
- **Isolate security boundaries across groups, auth enforcement, and database principals**: Never bundle multi-tenant PSV tools (`psvParameters`) in the same `group` or under the same database principal as broad operational analytics tools. Enforce `authRequired` on every end-user tool, separate end-user groups from internal ops/admin groups, and run PSV tools under a dedicated least-privilege database principal (a separate ADC service account/deployment or `useClientOAuth: true`) with `SELECT` granted **only** on the secure view and zero base-table grants.
- **Annotate static read tools when using `readOnly: true` sources**: Toolbox does not parse custom SQL statements to infer whether they mutate data, so custom `postgres-sql` tools default to `readOnlyHint: false`. When pairing a `readOnly: true` `alloydb-postgres` or `cloud-sql-postgres` source with QueryData (see the [hybrid sample](../samples/hybrid-querydata.md)), explicitly set `annotations: { readOnlyHint: true }` on each static read tool so Toolbox registers it.
- **Choose `generateNaturalLanguageAnswer` based on your latency vs. summary tradeoff**: Set `generationOptions.generateNaturalLanguageAnswer: true` when you want QueryData to return a written `natural_language_answer` (at the cost of added latency and output tokens). Set it to `false` when an outer LLM already formats answers directly from `query_result` and you want lower latency and token usage.
