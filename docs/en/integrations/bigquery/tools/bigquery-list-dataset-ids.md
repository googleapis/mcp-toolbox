---
title: "bigquery-list-dataset-ids"
type: docs
weight: 1
description: >
  A "bigquery-list-dataset-ids" tool returns all dataset IDs from the source.
---

## About

A `bigquery-list-dataset-ids` tool returns all dataset IDs from the source.

`bigquery-list-dataset-ids` accepts the following parameters:

- **`project`** (optional): Defines the Google Cloud project ID. If not provided,
  the tool defaults to the project from the source configuration.
- **`limit`** (optional): Maximum number of dataset IDs to return. Defaults to `0`
  (returns all dataset IDs).
- **`prefix`** (optional): Only return dataset IDs that start with this prefix
  (case-sensitive). Defaults to `""` (returns all dataset IDs).

The tool's behavior regarding the `project` parameter is influenced by the
`allowedDatasets` restriction on the `bigquery` source:

- **Without `allowedDatasets` restriction:** The tool can list datasets from any
  project specified by the `project` parameter.
- **With `allowedDatasets` restriction:** The tool directly returns the
  pre-configured list of dataset IDs from the source (filtered by `prefix` and
  bounded by `limit` if provided), and the `project` parameter is ignored.

## Compatible Sources

{{< compatible-sources >}}

## Example

```yaml
kind: tool
name: bigquery_list_dataset_ids
type: bigquery-list-dataset-ids
source: my-bigquery-source
description: Use this tool to get dataset metadata.
```

## Reference

| **field**   |                  **type**                  | **required** | **description**                                                                                  |
|-------------|:------------------------------------------:|:------------:|--------------------------------------------------------------------------------------------------|
| type        |                   string                   |     true     | Must be "bigquery-list-dataset-ids".                                                             |
| source      |                   string                   |     true     | Name of the source the SQL should execute on.                                                    |
| description |                   string                   |     true     | Description of the tool that is passed to the LLM.                                               |
