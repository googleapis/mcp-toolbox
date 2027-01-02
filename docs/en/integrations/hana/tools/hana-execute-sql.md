---
title: "hana-execute-sql"
type: docs
weight: 1
description: >
  A "hana-execute-sql" tool executes a SQL statement against a SAP HANA database.
---

## About

A `hana-execute-sql` tool executes a SQL statement against a SAP HANA database.

`hana-execute-sql` takes one input parameter `sql` and runs the sql
statement against the `source`.

> **Note:** This tool is intended for developer assistant workflows with
> human-in-the-loop and shouldn't be used for production agents.

## Compatible Sources

{{< compatible-sources >}}

## Example

```yaml
kind: tool
name: execute_sql_tool
type: hana-execute-sql
source: my-hana-instance
description: Use this tool to execute sql statement.
```

## Reference

| **field**   | **type** | **required** | **description**                                    |
|-------------|:--------:|:------------:|----------------------------------------------------|
| type        |  string  |     true     | Must be "hana-execute-sql".                        |
| source      |  string  |     true     | Name of the source the SQL should execute on.      |
| description |  string  |     true     | Description of the tool that is passed to the LLM. |
