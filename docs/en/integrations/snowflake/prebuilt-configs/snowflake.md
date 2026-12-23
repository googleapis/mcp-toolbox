---
title: "Snowflake"
type: docs
description: "Details of the Snowflake prebuilt configuration."
---

## Snowflake

*   `--prebuilt` value: `snowflake`
*   **Environment Variables:**
    *   `SNOWFLAKE_ACCOUNT`: The Snowflake account.
    *   `SNOWFLAKE_USER`: The database username.
    *   `SNOWFLAKE_PASSWORD`: The password for the database user.
    *   `SNOWFLAKE_DATABASE`: The name of the database to connect to.
    *   `SNOWFLAKE_SCHEMA`: The schema name.
    *   `SNOWFLAKE_WAREHOUSE`: The warehouse name.
    *   `SNOWFLAKE_ROLE`: The role name. Defaults to `ACCOUNTADMIN` if not set.
*   **Tools:**
    *   `execute_sql`: Use this tool to execute SQL.
    *   `list_tables`: Lists detailed schema information for user-created tables.

{{< notice warning >}}
If `SNOWFLAKE_ROLE` is not set, Snowflake connections default to `ACCOUNTADMIN`,
which is **not secure by default**. This default is kept to avoid a breaking
change for existing configurations. If you do not want to use `ACCOUNTADMIN`,
explicitly set `SNOWFLAKE_ROLE` to a least-privilege role.
{{< /notice >}}
