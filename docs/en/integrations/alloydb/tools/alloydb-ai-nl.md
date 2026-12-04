---
title: "alloydb-ai-nl"
type: docs
weight: 1
description: >
  The "alloydb-ai-nl" tool leverages
  [AlloyDB AI](https://cloud.google.com/alloydb/ai) next-generation Natural
  Language support to provide the ability to query the database directly using
  natural language.
---

## About

{{< notice note >}}
**Choosing between `alloydb-ai-nl` and QueryData (`cloud-gemini-data-analytics-query`):**
Both tools support per-user Parameterized Secure Views (`nlConfigParameters` in `alloydb-ai-nl` and `psvParameters` in QueryData). Choose `alloydb-ai-nl` when you run **AlloyDB Omni**, need SQL-native `execute_nl_query` with in-database `nl_config` management, or authenticate with non-IAM PostgreSQL users. Choose the managed [**Gemini Data Analytics QueryData tool (`cloud-gemini-data-analytics-query`)**](../../cloudgda/tools/cloud-gda-query.md) for a unified managed API across AlloyDB, Cloud SQL, Spanner, Bigtable, and Firestore with **Knowledge Catalog context sets** and zero in-database NL extension setup.
{{< /notice >}}

The `alloydb-ai-nl` tool leverages [AlloyDB AI next-generation natural
Language][alloydb-ai-nl-overview] support to allow an Agent the ability to query
the database directly using natural language. Natural language streamlines the
development of generative AI applications by transferring the complexity of
converting natural language to SQL from the application layer to the database
layer.

AlloyDB AI Natural Language delivers secure and accurate responses for
application end user natural language questions. Natural language streamlines
the development of generative AI applications by transferring the complexity
of converting natural language to SQL from the application layer to the
database layer.

## Compatible Sources

{{< compatible-sources >}}

## Requirements

{{< notice tip >}} AlloyDB AI natural language is currently in gated public
preview. For more information on availability and limitations, please see
[AlloyDB AI natural language
overview](https://cloud.google.com/alloydb/docs/ai/natural-language-overview)
{{< /notice >}}

To enable AlloyDB AI natural language for your AlloyDB cluster, please follow
the steps listed in the [Generate SQL queries that answer natural language
questions][alloydb-ai-gen-nl], including enabling the extension and configuring
context for your application.

{{< notice note >}}
As of AlloyDB AI NL v1.0.3+, the signature of `execute_nl_query` has been
updated. Run `SELECT extversion FROM pg_extension WHERE extname =
'alloydb_ai_nl';` to check which version your instance is using.
AlloyDB AI NL v1.0.3+ is required for Toolbox v0.19.0+. Starting with Toolbox
v0.19.0, users who previously used the create_configuration operation for the
natural language configuration must update it. To do so, please drop the
existing configuration and redefine it using the instructions
[here](https://docs.cloud.google.com/alloydb/docs/ai/use-natural-language-generate-sql-queries#create-config).
{{< /notice >}}

[alloydb-ai-nl-overview]:
    https://cloud.google.com/alloydb/docs/ai/natural-language-overview
[alloydb-ai-gen-nl]:
    https://cloud.google.com/alloydb/docs/ai/generate-sql-queries-natural-language

### Configuration

#### Specifying an `nl_config`

A `nl_config` is a configuration that associates an application to schema
objects, examples and other contexts that can be used. A large application can
also use different configurations for different parts of the app, as long as the
correct configuration can be specified when a question is sent from that part of
the application.

Once you've followed the steps for configuring context, you can use the
`context` field when configuring a `alloydb-ai-nl` tool. When this tool is
invoked, the SQL will be generated and executed using this context.

#### Specifying Parameters to PSV's

[Parameterized Secure Views (PSVs)][alloydb-psv] are a feature unique to AlloyDB
that allows you to require one or more named parameter values passed
to the view when querying it, somewhat like bind variables with ordinary
database queries.

You can use the `nlConfigParameters` to list the parameters required for your
`nl_config`. You **must** supply all parameters required for all PSVs in the
context. It's strongly recommended to use features like [Authenticated Parameters](../../../documentation/configuration/tools/_index.md#authenticated-parameters) or Bound Parameters to provide secure
access to queries generated using natural language, as these parameters are not
visible to the LLM.

[alloydb-psv]:
    https://cloud.google.com/alloydb/docs/parameterized-secure-views-overview

{{< notice tip >}} Make sure to enable the `parameterized_views` extension
to utilize PSV feature (`nlConfigParameters`) with this tool. You can do so by
running this command in the AlloyDB studio:

```sql
CREATE EXTENSION IF NOT EXISTS parameterized_views;
```

{{< /notice >}}

## Example

```yaml
kind: tool
name: ask_questions
type: alloydb-ai-nl
source: my-alloydb-source
description: "Ask questions to check information about flights"
nlConfig: "cymbal_air_nl_config"
nlConfigParameters:
  - name: user_email
    type: string
    description: User ID of the logged in user.
    # note: we strongly recommend using features like Authenticated or
    # Bound parameters to prevent the LLM from seeing these params and
    # specifying values it shouldn't in the tool input
    authServices:
      - name: my_google_service
        field: email
```

## Reference

| **field**          |                **type**                 | **required** | **description**                                                          |
|--------------------|:---------------------------------------:|:------------:|--------------------------------------------------------------------------|
| type               |                 string                  |     true     | Must be "alloydb-ai-nl".                                                 |
| source             |                 string                  |     true     | Name of the AlloyDB source the natural language query should execute on. |
| description        |                 string                  |     true     | Description of the tool that is passed to the LLM.                       |
| nlConfig           |                 string                  |     true     | The name of the  `nl_config` in AlloyDB                                  |
| nlConfigParameters | parameters |     true     | List of PSV parameters defined in the `nl_config`                        |
