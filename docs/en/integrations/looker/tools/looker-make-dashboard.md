---
title: "looker-make-dashboard"
type: docs
weight: 1
description: >
  "looker-make-dashboard" generates a Looker dashboard in the users personal folder in
  Looker
---

## About

The `looker-make-dashboard` creates a dashboard in the user's
Looker personal folder.

`looker-make-dashboard` takes three parameters:

1. the `title`
2. the `description`
3. an optional `folder` id. If not provided, the user's personal folder is used; if the user has no personal folder (e.g. a service account), pass an explicit folder ID such as `'1'` for Shared.

`looker-make-dashboard` returns `url` and `id` (`dashboard_id`); note that `dashboard_layout_id` is not returned by this tool, so call `get_dashboard` to read `dashboard_layouts[0].id` when needed for `update_dashboard_layout`.

## Compatible Sources

{{< compatible-sources >}}

## Example

```yaml
kind: tool
name: make_dashboard
type: looker-make-dashboard
source: looker-source
description: |
  This tool creates a new, empty dashboard in Looker. Dashboards are stored
  in the user's personal folder when `folder` is omitted (or in the specified
  folder ID), and the dashboard name must be unique within that folder.
  If the authenticated user has no personal folder (e.g., a service account),
  `folder` must be passed explicitly (for example `'1'` for the root Shared folder,
  discovered via `get_dashboards`).
  After creation, use `add_dashboard_filter` to add filters and
  `add_dashboard_element` to add content tiles, or `get_dashboard` to retrieve
  its `dashboard_layouts[0].id` before calling `update_dashboard_layout`.

  Required Parameters:
  - title (required): A unique title for the new dashboard.
  - description (required): A brief description of the dashboard's purpose.

  Optional Parameters:
  - folder (optional): Target folder ID (defaults to personal folder if omitted; required if personal folder does not exist, e.g. `'1'`).

  Output:
  A JSON object containing a link (`url`) to the newly created dashboard and
  its unique `id`. Note that `dashboard_layout_id` is not returned here; call
  `get_dashboard` with this `id` if you need `dashboard_layouts[0].id` for
  `update_dashboard_layout`.
```

## Reference

| **field**   | **type** | **required** | **description**                                    |
|-------------|:--------:|:------------:|----------------------------------------------------|
| type        |  string  |     true     | Must be "looker-make-dashboard"                    |
| source      |  string  |     true     | Name of the source the SQL should execute on.      |
| description |  string  |     true     | Description of the tool that is passed to the LLM. |
