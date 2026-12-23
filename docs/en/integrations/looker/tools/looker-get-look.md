---
title: "looker-get-look"
type: docs
weight: 1
description: >
  "looker-get-look" retrieves the metadata and full query definition of a saved Look.
---

## About

The `looker-get-look` tool retrieves the metadata and embedded query definition
of a saved Look by its ID. The output is trimmed to essential Look metadata
(`id`, `title`, `description`, `folder`, `model`, `query_id`,
`certification_metadata`, `view_count`, `created_at`, `updated_at`) and the
embedded `query` object (`id`, `slug`, `model`, `view`, `fields`, `pivots`,
`fill_fields`, `filters`, `filter_expression`, `sorts`, `limit`, `column_limit`,
`total`, `row_total`, `subtotals`, `vis_config`, `dynamic_fields`,
`query_timezone`), making it suitable for inspecting a Look's filters, custom
calculations, and query structure.

## Compatible Sources

{{< compatible-sources >}}

## Example

```yaml
kind: tool
name: get_look
type: looker-get-look
source: looker-source
description: |
  This tool retrieves the metadata and full query definition of a saved Look by its ID.
  The output is trimmed to essential Look metadata (including id, title, description, folder,
  model, query_id, certification_metadata, view_count, created_at, and updated_at) and the
  embedded query object (including fields, pivots, fill_fields, filters, filter_expression,
  sorts, limit, column_limit, total, row_total, subtotals, vis_config, dynamic_fields, and
  query_timezone).

  Parameters:
  - look_id (required): The unique identifier of the Look to retrieve,
    typically obtained from the `get_looks` tool.
```

## Reference

| **field**   | **type** | **required** | **description**                                    |
|:------------|:--------:|:------------:|----------------------------------------------------|
| type        | string   | true         | Must be "looker-get-look".                         |
| source      | string   | true         | Name of the Looker source.                         |
| description | string   | true         | Description of the tool that is passed to the LLM. |
