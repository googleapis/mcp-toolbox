---
title: "looker-render-visualization"
type: docs
weight: 1
description: >
  "looker-render-visualization" executes a query using the Looker
  semantic model and returns an interactive UI visualization response adhering to the MCP Apps specification.
---

## About

The `looker-render-visualization` tool executes a query using the Looker
semantic model and returns an interactive visualization interface adhering to the
Model Context Protocol (MCP) Apps specification.

`looker-render-visualization` takes twelve parameters:

1. an optional `query_id` (Looker query ID or slug string)
2. the `model` (optional if `query_id` is provided)
3. the `explore` (optional if `query_id` is provided)
4. the `fields` list (optional if `query_id` is provided)
5. an optional set of `filters`
6. an optional `filter_expression`
7. an optional `dynamic_fields`
8. an optional set of `pivots`
9. an optional set of `sorts`
10. an optional `limit`
11. an optional `tz`
12. an optional `vis_config`

## Compatible Sources

{{< compatible-sources >}}

## Example

```yaml
kind: tool
name: render_visualization
type: looker-render-visualization
source: looker-source
description: |
  This tool executes a query against a LookML model or fetches a saved query by ID/slug and returns an interactive UI visualization response adhering to the MCP Apps specification.

  Parameters:
  - query_id (optional): Looker query ID (numeric ID string or slug string) to fetch and render a saved query visualization directly. If provided, model, explore, and fields are not required.
  - model (optional): The name of the LookML model (required if query_id is not provided).
  - explore (optional): The name of the explore (required if query_id is not provided).
  - fields (optional): A list of field names (dimensions, measures, filters, or parameters) to include in the query. For charts comparing a metric across categories or time, include both grouping dimension(s) and measure(s) in a single call.
  - pivots (optional): A list of fields to pivot the results by. Any pivot field omitted from fields is automatically appended to fields.
  - filters (optional): A map of filter expressions, e.g., `{"view_name.field_name": "value"}`.
  - filter_expression (optional): A Looker expression filter string (custom filter).
  - dynamic_fields (optional): An optional array of dynamic fields (table calculations, custom measures, custom dimensions).
  - sorts (optional): A list of fields to sort by (e.g. `["users.created_date desc"]`).
  - limit (optional): Maximum number of rows to return (default: 500 for inline queries; preserves the saved query's limit when query_id is provided unless overridden).
  - tz (optional): Timezone for the query.
  - vis_config (optional): Optional JSON string specifying the visualization configuration (e.g. chart type, legend, colors). Use `"type": "looker_column"` for vertical column charts and `"type": "looker_bar"` for horizontal bar charts.
```

## Reference

| **field**   | **type** | **required** | **description**                                    |
|-------------|:--------:|:------------:|----------------------------------------------------|
| type        |  string  |     true     | Must be "looker-render-visualization"               |
| source      |  string  |     true     | Name of the source the query should execute on.    |
| description |  string  |     true     | Description of the tool that is passed to the LLM. |
| ui          |  object  |    false     | Optional MCP App UI configuration (e.g. resource, visibility). |

### UI Asset and Public Origin Precedence

Because `render_visualization` serves an interactive MCP Apps UI inside a
sandboxed host iframe, Toolbox resolves browser-facing public HTTPS origins for
Content Security Policy (CSP) allowlisting and asset URL rewriting in the
following precedence order:

1. `LOOKER_UI_URL` (optional environment variable): Takes highest precedence.
   Set this when the browser-facing Looker UI origin differs from the API URL
   (for example, when Toolbox connects to Looker over an internal or loopback
   API address behind a reverse proxy).
2. The Looker source's `base_url` (`apiSettings.BaseUrl`): Used when it declares
   a public HTTPS origin. If the source does not declare a `base_url` at all,
   Toolbox falls back to the `LOOKER_BASE_URL` environment variable.
3. `window.__LOOKER_BASE_URL__` from the Looker HTML shell: Used as a fallback
   only when neither `LOOKER_UI_URL` nor the configured base URL provides a
   public HTTPS origin.

Loopback and non-HTTPS URLs are excluded from public HTTPS origin discovery.
For authenticated Google Maps API key lookups (`/public/mcp/ui/map_api_key`),
`LOOKER_UI_URL` is only queried when it shares the same hostname (or both are
loopback hosts) as the configured Looker API `base_url` and does not downgrade
an HTTPS API `base_url` to plain HTTP on a non-loopback host; otherwise Toolbox
queries the configured Looker API `base_url` directly so bearer tokens are never
sent to a different host or downgraded over plaintext HTTP.
