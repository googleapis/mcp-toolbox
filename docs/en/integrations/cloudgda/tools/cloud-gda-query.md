---
title: "cloud-gemini-data-analytics-query"
type: docs
weight: 1
description: >
  A tool to convert natural language queries into SQL statements using the Gemini Data Analytics QueryData API.
---

## About

The `cloud-gemini-data-analytics-query` tool allows you to send natural language questions to the Gemini Data Analytics API and receive structured responses containing SQL queries, natural language answers, and explanations. For details on defining data agent context for database data sources, see the official [documentation](https://docs.cloud.google.com/gemini/docs/conversational-analytics-api/data-agent-authored-context-databases).

> [!NOTE]
> Only `alloydb`, `spannerReference`, and `cloudSqlReference` are supported as [datasource references](https://cloud.google.com/gemini/docs/conversational-analytics-api/reference/rest/v1beta/projects.locations.dataAgents#DatasourceReferences).


## Compatible Sources

{{< compatible-sources >}}

## Example

```yaml
kind: tool
name: my-gda-query-tool
type: cloud-gemini-data-analytics-query
source: my-gda-source
description: "Use this tool to send natural language queries to the Gemini Data Analytics API and receive SQL, natural language answers, and explanations."
location: ${your_database_location}
context:
  datasourceReferences:
    cloudSqlReference:
      databaseReference:
        projectId: "${your_project_id}"
        region: "${your_database_instance_region}"
        instanceId: "${your_database_instance_id}"
        databaseId: "${your_database_name}"
        engine: "POSTGRESQL"
      agentContextReference:
        contextSetId: "${your_context_set_id}" # E.g. projects/${project_id}/locations/${context_set_location}/contextSets/${context_set_id}
generationOptions:
  generateQueryResult: true
  generateNaturalLanguageAnswer: true
  generateExplanation: true
  generateDisambiguationQuestion: true
```

### Usage Flow

When using this tool, a `query` parameter containing a natural language query is provided to the tool (typically by an agent). The tool then interacts with the Gemini Data Analytics API using the context defined in your configuration.

The structure of the response depends on the `generationOptions` configured in your tool definition (e.g., enabling `generateQueryResult` will include the SQL query results).

See [Data Analytics API REST documentation](https://cloud.google.com/gemini/docs/conversational-analytics-api/reference/rest/v1alpha/projects.locations/queryData) for details.

**Example Input Query:**

```text
How many accounts who have region in Prague are eligible for loans? A3 contains the data of region.
```

**Example API Response:**

```json
{
  "generatedQuery": "SELECT COUNT(T1.account_id) FROM account AS T1 INNER JOIN loan AS T2 ON T1.account_id = T2.account_id INNER JOIN district AS T3 ON T1.district_id = T3.district_id WHERE T3.A3 = 'Prague'",
  "intentExplanation": "I found a template that matches the user's question. The template asks about the number of accounts who have region in a given city and are eligible for loans. The question asks about the number of accounts who have region in Prague and are eligible for loans. The template's parameterized SQL is 'SELECT COUNT(T1.account_id) FROM account AS T1 INNER JOIN loan AS T2 ON T1.account_id = T2.account_id INNER JOIN district AS T3 ON T1.district_id = T3.district_id WHERE T3.A3 = ?'. I will replace the named parameter '?' with 'Prague'.",
  "naturalLanguageAnswer": "There are 84 accounts from the Prague region that are eligible for loans.",
  "queryResult": {
    "columns": [
      {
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
    "totalRowCount": "1"
  }
}
```

## Reference

| **field**         | **type** | **required** | **description**                                                                                                                                                                                                                                              |
| ----------------- | :------: | :----------: | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| type              |  string  |     true     | Must be "cloud-gemini-data-analytics-query".                                                                                                                                                                                                                 |
| source            |  string  |     true     | The name of the `cloud-gemini-data-analytics` source to use.                                                                                                                                                                                                 |
| description       |  string  |     true     | A description of the tool's purpose.                                                                                                                                                                                                                         |
| location          |  string  |     true     | The Google Cloud location of the target database resource (e.g., "us-central1"). This is used to construct the parent resource name in the API call.                                                                                                         |
| context           |  object  |     true     | The database to query, and optional query context. See [Context](#context) below.                                                                                                                                                                            |
| generationOptions |  object  |    false     | Options for generating the response. See [GenerationOptions](https://github.com/googleapis/googleapis/blob/b32495a713a68dd0dff90cf0b24021debfca048a/google/cloud/geminidataanalytics/v1beta/data_chat_service.proto#L135) for details.                       |
| maxResults        | integer  |    false     | Maximum number of rows returned in `query_result.rows`. Omit or set to `0` for unlimited rows (unlike `conversational-analytics-ask-data-agent`, which defaults to `50` when omitted, this tool defaults to unlimited for backwards compatibility). When truncated, `query_result.partial_result` is set to `true` and `query_result.total_row_count` preserves the pre-truncation row count when known. Must be `>= 0`. |
| psvParameters     | [parameters](../../../documentation/configuration/tools/_index.md#specifying-parameters) | false | Dynamic Parameterized Secure View (PSV) parameters bound out-of-band via `authServices` or `secure: true`. See [Parameterized Secure Views](#parameterized-secure-views-psv). |

### Context

`context` is passed to the Gemini Data Analytics API unchanged, as a
[QueryDataContext](https://github.com/googleapis/googleapis/blob/b32495a713a68dd0dff90cf0b24021debfca048a/google/cloud/geminidataanalytics/v1beta/data_chat_service.proto#L156).
Field names are lowerCamelCase, and unrecognized fields are rejected when
Toolbox loads the configuration.

| **field**                                    |    **type**    | **required** | **description**                                                                                                                                      |
| -------------------------------------------- | :------------: | :----------: | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| datasourceReferences                         |     object     |     true     | The database to query. Set exactly one datasource kind. See [Datasource references](#datasource-references) below.                                   |
| parameterizedSecureViewParameters.parameters | list of object |    false     | Static parameter entries (`key` and `value` strings) to inject into a parameterized secure view. See [Parameterized Secure Views](#parameterized-secure-views-psv). |

#### Datasource references

Set exactly one of `alloydb`, `spannerReference`, or `cloudSqlReference` under
`datasourceReferences`. The API also defines `bq`, `studio`, and `looker`, but
this tool does not support them.

All three supported kinds take the same two fields:

| **field**                          | **type** | **required** | **description**                                                                                                                                                            |
| ---------------------------------- | :------: | :----------: | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| databaseReference                  |  object  |     true     | Identifies the database. Fields vary by kind. See [databaseReference fields](#databasereference-fields) below.                                                             |
| agentContextReference.contextSetId |  string  |    false     | Resource name of an authored context set to apply to the query, in the form `projects/{project}/locations/{location}/contextSets/{context_set}`. Improves query accuracy. |

#### databaseReference fields

One table covers all three kinds; the **applies to** column shows where each
field is accepted. Supplying a field to a kind that does not accept it is a
configuration error.

| **field**               |    **type**    | **required** | **applies to**                          | **description**                                                                                                                    |
| ----------------------- | :------------: | :----------: | --------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| projectId               |     string     |     true     | all                                     | The project the instance belongs to.                                                                                               |
| region                  |     string     |     true     | `cloudSqlReference`, `alloydb`          | The region of the instance, for example `us-central1`. Spanner does not take a region.                                             |
| clusterId               |     string     |     true     | `alloydb`                               | The AlloyDB cluster id.                                                                                                            |
| instanceId              |     string     |     true     | all                                     | The instance id.                                                                                                                   |
| databaseId              |     string     |     true     | all                                     | The database id.                                                                                                                   |
| engine                  |     string     |     true     | `cloudSqlReference`, `spannerReference` | `POSTGRESQL` or `MYSQL` for `cloudSqlReference`; `GOOGLE_SQL` or `POSTGRESQL` for `spannerReference`. AlloyDB has no engine field.  |
| tableIds                | list of string |    false     | all                                     | Restricts the query to these tables. All tables in the database are used if unset.                                                 |
| databaseTableReferences | list of object |    false     | all                                     | Restricts the query to these tables, with optional schema. Each entry takes `tableId` (required) and `schema`. Richer alternative to `tableIds`. |
| priority                |     string     |    false     | `spannerReference`                      | Spanner request priority: `LOW`, `MEDIUM`, or `HIGH`. Unsupported values are ignored.                                              |
| requestTag              |     string     |    false     | `spannerReference`                      | Tag attached to all Spanner queries, for identifying and monitoring traffic from this tool.                                        |

## Advanced Usage

### Parameterized Secure Views (PSV)

Parameterized Secure Views (PSV) provide a robust mechanism for Row-Level Access Control (RLAC). A PSV is a view defined on a base table that requires mandatory parameters at query time, users cannot read from the view without supplying the defined parameters, and direct access to the underlying base tables is revoked.

This is useful in agentic applications where each end-user should only see their own data, without the application having broad access to the base tables.

**How it works:**

1. The database administrator creates a parameterized secure view  and grants the API caller access **only** to that view, not the base table.
2. At query time, the caller supplies `parameterizedSecureViewParameters` in the tool `context`. These key/value pairs are injected into the view's filter, ensuring the query returns only the rows matching the provided parameters.
3. The base tables are invisible to the caller; any attempt to query them directly will fail with a permissions error.

**CloudSQL PostgreSQL example:**

```yaml
kind: tool
name: my-gda-psv-pg-tool
type: cloud-gemini-data-analytics-query
source: my-gda-source
description: "Query user-specific data via a parameterized secure view on CloudSQL Postgres."
location: ${your_database_location}
context:
  datasourceReferences:
    cloudSqlReference:
      databaseReference:
        projectId: "${your_project_id}"
        region: "${your_database_instance_region}"
        instanceId: "${your_database_instance_id}"
        databaseId: "${your_database_name}"
        engine: "POSTGRESQL"
      agentContextReference:
        contextSetId: "${your_context_set_id}" # E.g. projects/${project_id}/locations/${context_set_location}/contextSets/${context_set_id}
  parameterizedSecureViewParameters:
    parameters:
      # Each entry specifies the parameter key defined in your secure view and
      # its string value (e.g., the end-user's ID).
      - key: app_end_userid
        value: "303"
generationOptions:
  generateQueryResult: true
  generateNaturalLanguageAnswer: true
  generateExplanation: true
```

#### Dynamic PSV parameters (`psvParameters`)

Use `psvParameters` to bind per-user or per-tenant PSV values dynamically at
invocation time instead of hardcoding them in `context`. Dynamic values are
merged with any static `context.parameterizedSecureViewParameters.parameters`
entries on each request.

Toolbox validates `psvParameters` fail-closed at startup:

- **Out-of-band binding required:** Each entry must specify either
  `authServices` (verified identity claims extracted from an auth service) or
  `secure: true` (application-supplied secure parameter). Plain LLM-supplied
  parameters, `default` values, `required: false`, `embeddedBy`,
  `valueFromParam`, and key collisions with static
  `parameterizedSecureViewParameters` are rejected.
- **Scalar types only:** Only `string`, `integer`, `float`, and `boolean` are
  supported (`array` and `map` are rejected). Non-string scalar values are
  formatted as strings when sent to the API.
- **Client requirement for `secure: true`:** Using `secure: true` requires MCP
  protocol version `2026-07-28` or newer with the
  `com.google.cloud/toolbox.v1` extension (supported by the Toolbox SDKs).
  Generic MCP clients that do not negotiate this extension will not see tools
  with `secure: true` parameters in `tools/list` and cannot call them. Use
  `authServices` when targeting standard MCP clients. See
  [Secure Parameters](../../../documentation/configuration/tools/_index.md#secure-parameters)
  for details.

**Dynamic PSV example (`authServices`):**

```yaml
kind: tool
name: query-user-invoices
type: cloud-gemini-data-analytics-query
source: my-gda-source
description: "Query user-specific invoices via a parameterized secure view."
location: ${your_database_location}
context:
  datasourceReferences:
    alloydb:
      databaseReference:
        projectId: "${your_project_id}"
        region: "${your_database_instance_region}"
        clusterId: "${your_cluster_id}"
        instanceId: "${your_database_instance_id}"
        databaseId: "${your_database_name}"
        tableIds:
          - billing.v_user_invoices
  parameterizedSecureViewParameters:
    parameters:
      - key: app_env
        value: "prod"
psvParameters:
  - name: app_user_id
    type: string
    description: "Verified user ID bound from OIDC claims."
    authServices:
      - name: my-oidc-auth
        field: sub
```

To bind a dynamic PSV parameter from your host application instead of an auth
service (when using a Toolbox SDK or MCP `2026-07-28` client that negotiates
`com.google.cloud/toolbox.v1`), replace `authServices` with `secure: true`:

```yaml
psvParameters:
  - name: app_tenant_id
    type: integer
    description: "Tenant ID supplied out-of-band by the host application."
    secure: true
```
