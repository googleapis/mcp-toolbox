---
title: "Looker"
type: docs
description: "Details of the Looker prebuilt configuration."
---

## Looker

*   `--prebuilt` value: `looker`
*   **Environment Variables:**
    *   `LOOKER_BASE_URL`: The URL of your Looker instance.
    *   `LOOKER_UI_URL`: Optional browser-facing Looker UI URL used for MCP Apps UI asset and CSP origin resolution when it differs from `LOOKER_BASE_URL` (see `looker-render-visualization` and `looker-render-dashboard` for origin precedence).
    *   `LOOKER_CLIENT_ID`: The client ID for the Looker API.
    *   `LOOKER_CLIENT_SECRET`: The client secret for the Looker API.
    *   `LOOKER_VERIFY_SSL`: Whether to verify SSL certificates.
    *   `LOOKER_USE_CLIENT_OAUTH`: Whether to use OAuth for authentication.
    *   `LOOKER_SHOW_HIDDEN_MODELS`: Whether to show hidden models.
    *   `LOOKER_SHOW_HIDDEN_EXPLORES`: Whether to show hidden explores.
    *   `LOOKER_SHOW_HIDDEN_FIELDS`: Whether to show hidden fields.
*   **Permissions:**
    *   A Looker account with permissions to access the desired models,
        explores, and data is required.
*   **Tools:**
    *   `get_models`: Retrieves the list of LookML models.
    *   `get_explores`: Retrieves the list of explores in a model.
    *   `get_explore`: Retrieves detailed metadata for an explore, including
        `always_filter` and `conditionally_filter` constraints.
    *   `get_dimensions`: Retrieves the list of dimensions in an explore.
    *   `get_measures`: Retrieves the list of measures in an explore.
    *   `get_filters`: Retrieves the list of filters in an explore.
    *   `get_parameters`: Retrieves the list of parameters in an explore.
    *   `get_field_value_suggestions`: Retrieves distinct value suggestions for a field.
    *   `query`: Runs an inline query against the LookML model or executes a saved query by ID/slug.
    *   `query_sql`: Generates the SQL for a query.
    *   `query_url`: Generates a URL for a query in Looker.
    *   `render_visualization`: Executes a query or saved query and renders an interactive visualization UI via MCP Apps.
    *   `get_looks`: Searches for saved looks.
    *   `run_look`: Runs the query associated with a look.
    *   `make_look`: Creates a new look.
    *   `get_dashboards`: Searches for saved dashboards.
    *   `run_dashboard`: Runs the queries associated with a dashboard.
    *   `render_dashboard`: Retrieves a dashboard and renders an interactive dashboard UI via MCP Apps.
    *   `make_dashboard`: Creates a new dashboard.
    *   `update_dashboard`: Updates a dashboard container and appearance settings.
    *   `update_dashboard_layout`: Updates a dashboard layout (tab).
    *   `import_dashboard_from_lookml`: Imports a dashboard from a LookML YAML definition.
    *   `add_dashboard_element`: Adds a tile to a dashboard.
    *   `add_dashboard_filter`: Adds a filter to a dashboard.
    *   `generate_embed_url`: Generate an embed url for content.
    *   `create_data_app_extension`: Creates a Data App Extension in Looker.
    *   `update_data_app_extension`: Updates an existing Data App Extension in Looker.
