---
title: "Looker Agents"
type: docs
description: "Details of the Looker Agents prebuilt configuration."
---

## Looker Agents

*   `--prebuilt` value: `looker-agents`
*   Can be used standalone (`--prebuilt looker-agents`) or combined with Looker BI and development configs (`--prebuilt looker,looker-agents` or `--prebuilt looker,looker-dev,looker-agents`), sharing a single `looker-source` session.
*   Uses Looker API 4.0 directly (no Google Cloud project or Gemini Data Analytics IAM roles required).
*   **Environment Variables:**
    *   `LOOKER_BASE_URL`: The URL of your Looker instance.
    *   `LOOKER_CLIENT_ID`: The client ID for the Looker API.
    *   `LOOKER_CLIENT_SECRET`: The client secret for the Looker API.
    *   `LOOKER_VERIFY_SSL`: Whether to verify SSL certificates.
    *   `LOOKER_USE_CLIENT_OAUTH`: Whether to use OAuth for authentication.
    *   `LOOKER_SHOW_HIDDEN_MODELS`: Whether to show hidden models.
    *   `LOOKER_SHOW_HIDDEN_EXPLORES`: Whether to show hidden explores.
    *   `LOOKER_SHOW_HIDDEN_FIELDS`: Whether to show hidden fields.
*   **Permissions:**
    *   Conversational Analytics must be enabled on the Looker instance.
    *   A Looker account with agent permissions (such as `save_agents` or `admin_agents`) and access to the models underlying the agent's Explores is required.
*   **Tools:**
    *   `list_agents`: Retrieves a list of Looker Conversational Analytics Data Agents.
    *   `get_agent`: Retrieves detailed configuration for a specific Looker Data Agent by ID.
    *   `create_agent`: Creates a new Looker Conversational Analytics Data Agent.
    *   `update_agent`: Updates an existing Looker Conversational Analytics Data Agent.
    *   `delete_agent`: Deletes an existing Looker Conversational Analytics Data Agent.
