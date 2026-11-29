---
title: "pinot-execute-sql"
type: docs
weight: 1
description: >
  A "pinot-execute-sql" tool executes a SQL statement against an Apache Pinot
  cluster.
---

## About

A `pinot-execute-sql` tool executes a SQL statement against an Apache Pinot
cluster, through its broker.

`pinot-execute-sql` takes one input parameter, `sql`, and runs it against the
specified `source`. The statement may start with `SET` options, such as
`SET timeoutMs = 10000; SELECT ...`. The result is a list of rows, each a
JSON object keyed by column name.

A query that Pinot rejects, for example for a syntax error or an unknown
column, is returned as an error the agent can correct. If the broker returns a
partial result because some servers didn't respond, the tool returns an error
instead of incomplete rows.

On a source with `readOnly: true`, the tool accepts only `SELECT`, `WITH` and
`EXPLAIN` statements, and is annotated as read-only. Otherwise it can also run
`INSERT INTO ... FROM FILE`, which starts an ingestion task on the cluster.

> **Note:** This tool is intended for developer assistant workflows with
> human-in-the-loop and shouldn't be used for production agents.

## Compatible Sources

{{< compatible-sources >}}

## Parameters

| **parameter** | **type** | **required** | **description**                                   |
|---------------|:--------:|:------------:|---------------------------------------------------|
| sql           |  string  |     true     | The SQL statement to execute against the cluster. |

## Example

```yaml
kind: tool
name: execute_sql_tool
type: pinot-execute-sql
source: my-pinot-source
description: Use this tool to execute SQL statements against Apache Pinot.
```

## Reference

| **field**   | **type** | **required** | **description**                                    |
|-------------|:--------:|:------------:|----------------------------------------------------|
| type        |  string  |     true     | Must be "pinot-execute-sql".                       |
| source      |  string  |     true     | Name of the Pinot source to execute SQL against.   |
| description |  string  |     true     | Description of the tool that is passed to the LLM. |
