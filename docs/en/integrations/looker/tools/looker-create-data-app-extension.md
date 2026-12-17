---
title: "looker-create-data-app-extension"
type: docs
weight: 1
description: >
  "looker-create-data-app-extension" creates a Data App Extension
  in Looker with server-enforced dashboard-tile mount points and sandboxed entitlements.
---

## About

The `looker-create-data-app-extension` tool creates a Data App
Extension entity in Looker via `POST /api/4.0/data_app_extension` using the Looker SDK
transport. Looker enforces dashboard-tile-only mount points and a fixed
sandboxed core API entitlement profile on the created extension.

NOTE: This tool creates the Extension entity in Looker's database, but does NOT automatically create a dashboard or dashboard tile.

LIFECYCLE / ORDER OF OPERATIONS:
1. Create the extension entity FIRST using this tool (`create_data_app_extension`), which validates the code and returns `extension_id` (`"db::<uuid>"`).
2. Create or identify the target dashboard using `make_dashboard` (leave `folder` empty for personal folder, or pass an explicit folder ID like `'1'` for Shared when using a service account) or `get_dashboards`.
3. Obtain `dashboard_layout_id` (from `make_dashboard` if returned, or by fetching the dashboard with `get_dashboard` to read `dashboard_layouts[0].id`).
4. Mount the extension onto the dashboard as a tile by calling `add_dashboard_element` with `type: "extension"`, `extension_id: "db::<uuid>"`, and `title_hidden: true` (omit `model`/`explore`/`fields`).
5. Configure full-bleed container appearance using `update_dashboard` (`show_dashboard_header: false`, `page_side_margins: 0`, `tile_space_between: 0`, `tile_shadow: false`).
6. Switch active layout to full bleed using `update_dashboard_layout` with the `dashboard_layout_id` from step 3 and `type: "extension"`, `active: true`.
IMPORTANT: Execute write steps 2–6 strictly sequentially one tool call at a time and wait for each response before issuing the next (never call `update_dashboard` and `update_dashboard_layout` concurrently in the same turn).

It returns the created extension metadata, including `id` and `extension_id`
(`"db::<id>"`) for mounting on a dashboard tile.

## Compatible Sources

{{< compatible-sources >}}

## Requirements

* The `inline_extensions` feature must be enabled on the Looker instance.
* The authenticated Looker user must have `save_content` permission.

## Parameters

| **parameter** | **type** | **required** | **description**                                                                                                 |
|:--------------|:--------:|:------------:|-----------------------------------------------------------------------------------------------------------------|
| `label`       |  string  |     true     | The user-friendly display label for the Data App Extension (up to 255 characters).                              |
| `code`        |  string  |     true     | Uncompressed JavaScript ES module source code payload (up to 5 MB). Must be a native ES module (`<script type="module">`), not CommonJS or an IIFE bundle. To connect to Looker's extension host (avoiding `"Cannot connect to extension"`), import `{ DataApp, html }` from `'https://www.gstatic.com/looker-data-apps/versions/<version>/data-app.js'` (resolve `<version>` from the project's `VERSION` / `@toolkit-version` or `https://dl.google.com/looker-data-apps/latest-version.txt` rather than hardcoding an old version; if offline without file/HTTP tools, fall back to `1.3.0` rather than guessing), extend `DataApp`, and end with `if (!customElements.get(elementName)) { customElements.define(elementName, AppClass); } export default AppClass;`. Inside a `DataApp` subclass, execute Looker queries via `await this.runQuery({ model, explore, fields, filters, sorts, limit })` (returns an array of row objects keyed by dotted LookML fields; do not call `this.query` or `this.sdk`). Rewrite relative imports (e.g. `'/runtime/data-app.js'`) to absolute HTTPS URLs hosted on `https://www.gstatic.com` (bare npm specifiers and non-gstatic CDNs are blocked by Looker's iframe CSP). |
| `description` |  string  |    false     | Optional description of the Data App Extension.                                                                 |
| `name`        |  string  |    false     | Optional unique system name matching `[a-zA-Z0-9-_]+`. Leave empty to auto-generate a collision-free name.      |

## Example

```yaml
kind: tool
name: create_data_app_extension
type: looker-create-data-app-extension
source: looker-source
description: |
  This tool creates a Data App Extension entity in Looker with
  server-enforced dashboard-tile mount points and sandboxed core API entitlements (`POST /api/4.0/data_app_extension`).
  Requires the `inline_extensions` feature to be enabled on the Looker instance.

  NOTE: This tool creates the Extension entity in Looker's database, but does NOT automatically create a dashboard or dashboard tile.

  LIFECYCLE / ORDER OF OPERATIONS:
  1. Create the extension entity FIRST using this tool (`create_data_app_extension`), which validates the code and returns `extension_id` (`"db::<uuid>"`).
  2. Create or identify the target dashboard using `make_dashboard` (leave `folder` empty for personal folder, or pass an explicit folder ID like `'1'` for Shared when using a service account) or `get_dashboards`.
  3. Obtain `dashboard_layout_id` (from `make_dashboard` if returned, or by fetching the dashboard with `get_dashboard` to read `dashboard_layouts[0].id`).
  4. Mount the extension onto the dashboard as a tile by calling `add_dashboard_element` with `type: "extension"`, `extension_id: "db::<uuid>"`, and `title_hidden: true` (omit `model`/`explore`/`fields`).
  5. Configure full-bleed container appearance using `update_dashboard` (`show_dashboard_header: false`, `page_side_margins: 0`, `tile_space_between: 0`, `tile_shadow: false`).
  6. Switch active layout to full bleed using `update_dashboard_layout` with the `dashboard_layout_id` from step 3 and `type: "extension"`, `active: true`.
  IMPORTANT: Execute write steps 2–6 strictly sequentially one tool call at a time and wait for each response before issuing the next (never call `update_dashboard` and `update_dashboard_layout` concurrently in the same turn).

  Required Parameters:
  - label: The user-friendly display label for the Data App Extension (up to 255 characters).
  - code: Uncompressed JavaScript ES module source code payload (up to 5 MB). Must be a native ES module (`<script type="module">`), not CommonJS or an IIFE `bundle.js`. To connect to Looker's extension host (avoiding `"Cannot connect to extension"`), import `{ DataApp, html }` from the Looker Data Apps runtime (`https://www.gstatic.com/looker-data-apps/versions/<version>/data-app.js`, resolving `<version>` from the project's `VERSION` / `@toolkit-version` or `https://dl.google.com/looker-data-apps/latest-version.txt` rather than hardcoding an old version, or falling back to `1.3.0` only when offline without file/HTTP access), extend `DataApp`, and end with `if (!customElements.get(elementName)) { customElements.define(elementName, AppClass); } export default AppClass;`. Inside a `DataApp` subclass, execute Looker queries via `await this.runQuery({ model, explore, fields, filters, sorts, limit })` (returns an array of row objects keyed by dotted LookML fields; do not call `this.query` or `this.sdk`). Rewrite any relative imports (e.g. `/runtime/data-app.js`) to absolute HTTPS URLs hosted on `https://www.gstatic.com` (bare npm specifiers and non-gstatic CDNs are blocked by Looker's iframe CSP).

  Optional Parameters:
  - description: Brief description of the Data App Extension.
  - name: Unique system identifier matching `[a-zA-Z0-9-_]+`. Leave empty to auto-generate a collision-free `data-app-<slug>-<uuid>` name.

  Output:
  Returns the created Data App Extension metadata JSON, including `id` and `extension_id` (`"db::<id>"`) for dashboard tile mounting.
```

## Reference

| **field**   | **type** | **required** | **description**                                    |
|:------------|:--------:|:------------:|----------------------------------------------------|
| type        |  string  |     true     | Must be "looker-create-data-app-extension".        |
| source      |  string  |     true     | Name of the Looker source to execute against.      |
| description |  string  |     true     | Description of the tool that is passed to the LLM. |
