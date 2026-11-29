---
title: "pinot-list-tables"
type: docs
weight: 2
description: >
  A "pinot-list-tables" tool lists the tables in an Apache Pinot database,
  with their columns.
---

## About

A `pinot-list-tables` tool lists the tables in the source's Pinot database,
read from the controller. The source must set `controllerUrl`.

The tool takes the following input parameters:

- `table_names` (optional): a comma-separated list of tables to describe. By
  default, every table in the database is listed.
- `output_format` (optional): `simple` returns only each table's name and
  database. `detailed`, the default, also returns its columns and primary key.

## Compatible Sources

{{< compatible-sources >}}

## Parameters

| **parameter** | **type** | **required** | **description**                                                        |
|---------------|:--------:|:------------:|------------------------------------------------------------------------|
| table_names   |  string  |    false     | Comma-separated list of tables to describe. Default: all tables.       |
| output_format |  string  |    false     | `simple` for table names only, or `detailed`. Default: `detailed`.     |

## Example

```yaml
kind: tool
name: list_tables
type: pinot-list-tables
source: my-pinot-source
description: Use this tool to list the tables in Apache Pinot and their columns.
```

## Output Format

With `output_format: detailed`, each table looks like this:

```json
{
  "name": "baseballStats",
  "database": "default",
  "columns": [
    {"name": "playerName", "dataType": "STRING", "fieldType": "DIMENSION", "singleValue": true},
    {"name": "homeRuns", "dataType": "INT", "fieldType": "METRIC", "singleValue": true}
  ],
  "primaryKeyColumns": ["playerName"]
}
```

`fieldType` is the column's Pinot field type: `DIMENSION`, `METRIC`,
`DATE_TIME`, `TIME` or `COMPLEX`. `singleValue` is false for multi-value
columns. `primaryKeyColumns` appears only for tables with a primary key, such
as upsert tables.

## Reference

| **field**   | **type** | **required** | **description**                                    |
|-------------|:--------:|:------------:|----------------------------------------------------|
| type        |  string  |     true     | Must be "pinot-list-tables".                       |
| source      |  string  |     true     | Name of the Pinot source to list tables from.      |
| description |  string  |     true     | Description of the tool that is passed to the LLM. |
