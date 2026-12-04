---
title: "QueryData Prebuilt Configurations"
type: docs
description: "Starter prebuilt configurations for querying AlloyDB, Bigtable, Cloud SQL (PostgreSQL and MySQL), Firestore, and Spanner in natural language with Gemini Data Analytics QueryData."
---

## Overview

Use the QueryData `--prebuilt` starter configurations to launch an MCP Toolbox server with a ready-to-use `cloud-gemini-data-analytics-query` tool without authoring a `tools.yaml` from scratch. All six prebuilts share a single deduplicated read-only source (`cloud-gda-querydata-source`) with engine-specific tool and group names, so combining multiple `--prebuilt` configurations in one server shares a single gRPC connection without resource name collisions.

| `--prebuilt` value | Database engine | Tool name | Group name |
| :--- | :--- | :--- | :--- |
| `alloydb-postgres-querydata` | AlloyDB for PostgreSQL | `alloydb_query_data` | `alloydb_postgres_querydata_tools` |
| `bigtable-querydata` | Bigtable | `bigtable_query_data` | `bigtable_querydata_tools` |
| `cloud-sql-postgres-querydata` | Cloud SQL for PostgreSQL | `cloud_sql_postgres_query_data` | `cloud_sql_postgres_querydata_tools` |
| `cloud-sql-mysql-querydata` | Cloud SQL for MySQL | `cloud_sql_mysql_query_data` | `cloud_sql_mysql_querydata_tools` |
| `firestore-querydata` | Firestore (Enterprise edition) | `firestore_query_data` | `firestore_querydata_tools` |
| `spanner-querydata` | Spanner (GoogleSQL or PostgreSQL) | `spanner_query_data` | `spanner_querydata_tools` |

{{< notice tip >}}
Prebuilt configurations are designed for fast exploration and prototyping. For production agents that require table scoping (`tableIds`), multi-tenant Row-Level Access Control (`psvParameters`), or a hybrid mix of static SQL tools and QueryData, author a custom `tools.yaml` using the [QueryData tool reference](../tools/cloud-gda-query.md).
{{< /notice >}}

## Shared Environment Variables

All six QueryData prebuilt configurations read the following shared environment variables:

- `CLOUD_GDA_PROJECT` **(required)**: Google Cloud project ID used as the parent/billing project for the QueryData API.
- `CLOUD_GDA_LOCATION` *(optional)*: Processing location for the QueryData API (`projects/{project}/locations/{location}`). Defaults to `us-central1`.
- `CLOUD_GDA_ENDPOINT` *(optional)*: Regional endpoint override for Data Residency (for example, `geminidataanalytics.us.rep.googleapis.com:443` or `geminidataanalytics.eu.rep.googleapis.com:443`). Leave unset for the global endpoint. Because this endpoint receives `cloud-platform`-scoped OAuth Bearer tokens, point it only to trusted Google Cloud or operator-controlled PSC endpoints.
- `CLOUD_GDA_USE_CLIENT_OAUTH` *(optional)*: Set to `true` to forward the caller's OAuth 2.0 Bearer token instead of using server-side ADC. Defaults to `false`.
- `CLOUD_GDA_MAX_RESULTS` *(optional)*: Maximum rows returned per invocation (`0` disables client-side row capping). Defaults to `100`.

## Engine-Specific Configurations

### AlloyDB for PostgreSQL (`alloydb-postgres-querydata`)

- `--prebuilt` value: `alloydb-postgres-querydata`
- **Source / Tool / Group:** `cloud-gda-querydata-source` / `alloydb_query_data` / `alloydb_postgres_querydata_tools`
- **Environment Variables:**
  - `ALLOYDB_POSTGRES_PROJECT`: Project ID hosting the AlloyDB cluster.
  - `ALLOYDB_POSTGRES_REGION`: Region of the AlloyDB cluster (for example, `us-central1`).
  - `ALLOYDB_POSTGRES_CLUSTER`: AlloyDB cluster ID.
  - `ALLOYDB_POSTGRES_INSTANCE`: AlloyDB primary or read-pool instance ID.
  - `ALLOYDB_POSTGRES_DATABASE`: Target PostgreSQL database name.
  - `ALLOYDB_POSTGRES_CONTEXT_SET_ID` *(optional)*: Full resource name of a Knowledge Catalog context set (`projects/{project}/locations/{location}/contextSets/{id}`).
- **Required APIs & Permissions:** Enable `geminidataanalytics.googleapis.com` and `alloydb.googleapis.com`. Grant `roles/geminidataanalytics.queryDataUser`, `roles/serviceusage.serviceUsageConsumer`, `roles/alloydb.client`, and `roles/alloydb.databaseUser`, enable `alloydb.iam_authentication=on`, and grant PostgreSQL `USAGE` + `SELECT` on target schemas/tables to the IAM principal.

```bash
export CLOUD_GDA_PROJECT="my-project"
export ALLOYDB_POSTGRES_PROJECT="my-project"
export ALLOYDB_POSTGRES_REGION="us-central1"
export ALLOYDB_POSTGRES_CLUSTER="my-cluster"
export ALLOYDB_POSTGRES_INSTANCE="my-instance"
export ALLOYDB_POSTGRES_DATABASE="my_db"
toolbox --prebuilt alloydb-postgres-querydata
```

### Cloud SQL for PostgreSQL (`cloud-sql-postgres-querydata`)

- `--prebuilt` value: `cloud-sql-postgres-querydata`
- **Source / Tool / Group:** `cloud-gda-querydata-source` / `cloud_sql_postgres_query_data` / `cloud_sql_postgres_querydata_tools`
- **Environment Variables:**
  - `CLOUD_SQL_POSTGRES_PROJECT`: Project ID hosting the Cloud SQL instance.
  - `CLOUD_SQL_POSTGRES_REGION`: Region of the Cloud SQL instance.
  - `CLOUD_SQL_POSTGRES_INSTANCE`: Cloud SQL instance ID.
  - `CLOUD_SQL_POSTGRES_DATABASE`: Target PostgreSQL database name.
  - `CLOUD_SQL_POSTGRES_CONTEXT_SET_ID` *(optional)*: Full resource name of a Knowledge Catalog context set.
- **Required APIs & Permissions:** Enable `geminidataanalytics.googleapis.com` and `sqladmin.googleapis.com`. Grant `roles/geminidataanalytics.queryDataUser`, `roles/serviceusage.serviceUsageConsumer`, `roles/cloudsql.client`, and `roles/cloudsql.instanceUser`, enable `cloudsql.iam_authentication=on`, and grant PostgreSQL `USAGE` + `SELECT` to the IAM principal.

### Cloud SQL for MySQL (`cloud-sql-mysql-querydata`)

- `--prebuilt` value: `cloud-sql-mysql-querydata`
- **Source / Tool / Group:** `cloud-gda-querydata-source` / `cloud_sql_mysql_query_data` / `cloud_sql_mysql_querydata_tools`
- **Environment Variables:**
  - `CLOUD_SQL_MYSQL_PROJECT`: Project ID hosting the Cloud SQL instance.
  - `CLOUD_SQL_MYSQL_REGION`: Region of the Cloud SQL instance.
  - `CLOUD_SQL_MYSQL_INSTANCE`: Cloud SQL instance ID.
  - `CLOUD_SQL_MYSQL_DATABASE`: Target MySQL database name.
  - `CLOUD_SQL_MYSQL_CONTEXT_SET_ID` *(optional)*: Full resource name of a Knowledge Catalog context set.
- **Required APIs & Permissions:** Enable `geminidataanalytics.googleapis.com` and `sqladmin.googleapis.com`. Grant `roles/geminidataanalytics.queryDataUser`, `roles/serviceusage.serviceUsageConsumer`, `roles/cloudsql.client`, and `roles/cloudsql.instanceUser`, enable `cloudsql.iam_authentication=on`, and grant MySQL `SELECT` to the IAM principal.

### Spanner (`spanner-querydata`)

- `--prebuilt` value: `spanner-querydata`
- **Source / Tool / Group:** `cloud-gda-querydata-source` / `spanner_query_data` / `spanner_querydata_tools`
- **Environment Variables:**
  - `SPANNER_PROJECT`: Project ID hosting the Spanner instance.
  - `SPANNER_INSTANCE`: Spanner instance ID.
  - `SPANNER_DATABASE`: Target Spanner database ID.
  - `SPANNER_ENGINE` *(optional)*: `GOOGLE_SQL` (default) or `POSTGRESQL`.
  - `SPANNER_CONTEXT_SET_ID` *(optional)*: Full resource name of a Knowledge Catalog context set.
- **Required APIs & Permissions:** Enable `geminidataanalytics.googleapis.com` and `spanner.googleapis.com`. Grant `roles/geminidataanalytics.queryDataUser`, `roles/serviceusage.serviceUsageConsumer`, and `roles/spanner.databaseReader`.

### Bigtable (`bigtable-querydata`)

- `--prebuilt` value: `bigtable-querydata`
- **Source / Tool / Group:** `cloud-gda-querydata-source` / `bigtable_query_data` / `bigtable_querydata_tools`
- **Environment Variables:**
  - `BIGTABLE_PROJECT`: Project ID hosting the Bigtable instance.
  - `BIGTABLE_INSTANCE`: Bigtable instance ID.
  - `BIGTABLE_CONTEXT_SET_ID` *(optional)*: Full resource name of a Knowledge Catalog context set.
- **Required APIs & Permissions:** Enable `geminidataanalytics.googleapis.com` and `bigtable.googleapis.com`. Grant `roles/geminidataanalytics.queryDataUser`, `roles/serviceusage.serviceUsageConsumer`, and `roles/bigtable.reader`.

### Firestore (`firestore-querydata`)

- `--prebuilt` value: `firestore-querydata`
- **Source / Tool / Group:** `cloud-gda-querydata-source` / `firestore_query_data` / `firestore_querydata_tools`
- **Environment Variables:**
  - `FIRESTORE_PROJECT`: Project ID hosting the Firestore database.
  - `FIRESTORE_DATABASE` *(optional)*: Target **Firestore Enterprise edition** database ID (with MongoDB compatibility). Defaults to `(default)` (only supported if `(default)` is an Enterprise edition database; Standard edition databases are not supported by QueryData).
  - `FIRESTORE_CONTEXT_SET_ID` *(optional)*: Full resource name of a Knowledge Catalog context set.
- **Required APIs & Permissions:** Enable `geminidataanalytics.googleapis.com` and `firestore.googleapis.com`. Grant `roles/geminidataanalytics.queryDataUser`, `roles/serviceusage.serviceUsageConsumer`, and `roles/datastore.viewer`. Requires a **Firestore Enterprise edition** database (with MongoDB compatibility); Standard edition databases are not supported.
