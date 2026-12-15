---
title: "looker-get-models"
type: docs
weight: 1
description: >
  A "looker-get-models" tool returns all the models in the source.
---

## About

A `looker-get-models` tool returns all the models in the source.

`looker-get-models` accepts one optional boolean parameter, `show_selfservice_models`,
which defaults to `false`. When set to `true`, Looker self-service models (such as
models created from CSV/Excel uploads, Google Sheets, database tables, or Visual
Modeling) are included in the results.

## Compatible Sources

{{< compatible-sources >}}

## Parameters

| **parameter**           | **type** | **required** | **default** | **description**                                                                                                                                      |
|:------------------------|:--------:|:------------:|:-----------:|------------------------------------------------------------------------------------------------------------------------------------------------------|
| show_selfservice_models | boolean  |    false     |    false    | Whether to include Looker self-service models (such as models created from CSV/Excel uploads, Google Sheets, database tables, or Visual Modeling).   |

## Example

```yaml
kind: tool
name: get_models
type: looker-get-models
source: looker-source
description: |
  This tool retrieves a list of available LookML models in the Looker instance.
  LookML models define the data structure and relationships that users can query.
  The output includes details like the model's `name` and `label`, which are
  essential for subsequent calls to tools like `get_explores` or `query`.

  Parameters:
  - show_selfservice_models (optional): A boolean indicating whether to include Looker self-service models (such as models created from CSV/Excel uploads, Google Sheets, database tables, or Visual Modeling). Defaults to `false`.
```

## Reference

| **field**   | **type** | **required** | **description**                                    |
|-------------|:--------:|:------------:|----------------------------------------------------|
| type        |  string  |     true     | Must be "looker-get-models".                       |
| source      |  string  |     true     | Name of the source the SQL should execute on.      |
| description |  string  |     true     | Description of the tool that is passed to the LLM. |
