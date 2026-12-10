---
title: "Gemini Data Analytics Source"
type: docs
weight: 1
linkTitle: "Source"
description: >
  A "cloud-gemini-data-analytics" source connects to the Gemini Data Analytics
  API for QueryData over operational databases (AlloyDB, Cloud SQL, Spanner,
  Bigtable, Firestore) and Conversational Analytics Data Agents.
no_list: true
---

## About

The `cloud-gemini-data-analytics` source provides a client for the [Gemini Data Analytics API](https://cloud.google.com/gemini/data-agents/conversational-analytics-api/reference/rest) (also known as the Conversational Analytics API and QueryData API).

A single `cloud-gemini-data-analytics` source powers two tool families:

- **QueryData (`cloud-gemini-data-analytics-query`)** — Single-turn, stateless natural-language-to-query generation and read-only execution over operational Google Cloud databases (**AlloyDB for PostgreSQL**, **Cloud SQL for PostgreSQL & MySQL**, **Spanner** including GoogleSQL, PostgreSQL, and Spanner Graph, **Bigtable**, and **Firestore (Enterprise edition)**) over gRPC (`v1beta`), with support for **Knowledge Catalog context sets** and per-user **Parameterized Secure Views (PSV)** row-level security.
- **Conversational Analytics Data Agents (`conversational-analytics-*`)** — Listing, inspecting, creating, updating, deleting, and multi-turn querying of persistent Data Agents over HTTP (`v1`).

### Choosing the Right Tool

| Capability | `cloud-gemini-data-analytics-query` (QueryData) | `conversational-analytics-ask-data-agent` | `bigquery-conversational-analytics` / `looker-conversational-analytics` |
| :--- | :--- | :--- | :--- |
| **Underlying API** | `DataChatService.QueryData` (`v1beta` gRPC) | `DataChatService.Chat` (`v1` HTTP) | Stateless `Chat` over BigQuery / Looker |
| **Toolbox Source** | `cloud-gemini-data-analytics` | `cloud-gemini-data-analytics` | `bigquery` / `looker` |
| **Target Engines** | AlloyDB, Cloud SQL (PG/MySQL), Spanner (GoogleSQL/PG/Graph), Bigtable, Firestore | Published Data Agents (BigQuery, Looker, authored DB agents) | BigQuery tables / Looker Explores |
| **Interaction Model** | Stateless single-turn NL -> query + optional execution & summary | Stateful/multi-turn conversation against a saved Data Agent ID | Stateless analytical chat with SQL + Python code interpreter |
| **Per-User Row-Level Security (PSV)** | **Yes** (`psvParameters` on AlloyDB & Cloud SQL PG/MySQL) | No | No |
| **Authored Business Context** | Knowledge Catalog context sets (`contextSetId`) + per-table `databaseTableReferences.schema` | Published Data Agent context | Inline / table or explore metadata |
| **Prebuilt Starters** | `--prebuilt alloydb-postgres-querydata`, `bigtable-querydata`, `cloud-sql-postgres-querydata`, `cloud-sql-mysql-querydata`, `firestore-querydata`, `spanner-querydata` | `--prebuilt conversational-analytics-with-data-agent` | `--prebuilt bigquery`, `looker-conversational-analytics` |

### Get Started

- **[QueryData tool reference](./tools/cloud-gda-query.md)**: Configure `cloud-gemini-data-analytics-query` across all five operational engines, dynamic per-user PSV (`psvParameters`), Context Sets, payload caps, and hybrid agent routing.
- **[QueryData prebuilt configurations](./prebuilt-configs/querydata.md)**: Launch QueryData immediately with `--prebuilt`.
- **[Hybrid QueryData + static SQL sample](./samples/hybrid-querydata.md)**: Reference pattern combining authenticated static SQL tools, QueryData, and per-user PSV across separate trust-boundary groups.

## Available Tools

{{< list-tools >}}

## Requirements

### 1. Enable Required APIs

Enable the Gemini Data Analytics API, the Knowledge Catalog API (`dataplex.googleapis.com`, if using context sets), and the API for each target database engine:

```bash
gcloud services enable geminidataanalytics.googleapis.com --project="${PROJECT_ID}"
# Optional: required for Knowledge Catalog context sets
gcloud services enable dataplex.googleapis.com --project="${PROJECT_ID}"
# Enable the API for your target database engine (for example, AlloyDB or Cloud SQL):
# gcloud services enable alloydb.googleapis.com --project="${PROJECT_ID}"
# gcloud services enable sqladmin.googleapis.com --project="${PROJECT_ID}"
# gcloud services enable spanner.googleapis.com --project="${PROJECT_ID}"
# gcloud services enable bigtable.googleapis.com --project="${PROJECT_ID}"
# gcloud services enable firestore.googleapis.com --project="${PROJECT_ID}"
```

### 2. Runtime IAM Roles & Database Grants

The calling identity (Toolbox's ADC principal by default, or the end-user OAuth principal when `useClientOAuth: true`) calls the Gemini Data Analytics API **and** is forwarded by the backend to execute generated queries against the target database. Grant **only** the runtime permissions required for the tools you serve:

| Layer / Engine | Required Runtime Roles, Flags & Grants |
| :--- | :--- |
| **QueryData RPC (`cloud-gemini-data-analytics-query`)** | `roles/geminidataanalytics.queryDataUser` (`geminidataanalytics.locations.queryData`) and `roles/serviceusage.serviceUsageConsumer` on `projectId` |
| **Stateless Chat API** | `roles/geminidataanalytics.dataAgentStatelessUser` (`geminidataanalytics.locations.chat`; used for stateless Chat API tools, does not grant QueryData access) |
| **Data Agent Access & CRUD (`conversational-analytics-*`)** | `roles/geminidataanalytics.dataAgentUser` to query saved Data Agents; `roles/geminidataanalytics.dataAgentCreator` or `roles/geminidataanalytics.dataAgentOwner` for `create`, `update`, and `delete` |
| **Knowledge Catalog Context Sets (Runtime Read)** | `roles/dataplex.catalogViewer` (keep build-time authoring/upload roles on separate CI/developer principals, never on the Toolbox runtime service account) |
| **AlloyDB for PostgreSQL** | Cluster flag `alloydb.iam_authentication=on`, IAM roles `roles/alloydb.client` + `roles/alloydb.databaseUser`, IAM database user registered on the cluster, and PostgreSQL `GRANT USAGE` on schemas + `GRANT SELECT` on target tables or Parameterized Secure Views |
| **Cloud SQL (PostgreSQL / MySQL)** | Instance flag `cloudsql.iam_authentication=on`, IAM roles `roles/cloudsql.client` + `roles/cloudsql.instanceUser`, IAM database user created on the instance, and `GRANT SELECT` (plus `GRANT USAGE` on schemas in PostgreSQL) |
| **Spanner (GoogleSQL / PG / Graph)** | `roles/spanner.databaseReader` (or an IAM-bound fine-grained access control database role) |
| **Bigtable** | `roles/bigtable.reader` (including table/view metadata read permissions for schema discovery) |
| **Firestore (Enterprise edition)** | `roles/datastore.viewer` (requires a Firestore Enterprise edition database with MongoDB compatibility; Standard edition is not supported) |

### 3. Authentication Modes

1. **Application Default Credentials (ADC) — Default (`useClientOAuth: false`)**:
   - Toolbox authenticates using server-side ADC (user credentials locally via `gcloud auth application-default login`, or the attached service account on Cloud Run / GKE / Compute Engine).
   - The ADC principal must also exist as an IAM database user with `SELECT` grants on the target tables or secure views.
   - To enforce per-user Row-Level Access Control under ADC, bind an OIDC `authService` to [`psvParameters`](./tools/cloud-gda-query.md#parameterized-secure-views-psv-row-level-access-control) on `cloud-gemini-data-analytics-query`.

2. **Client-Side OAuth (`useClientOAuth: true`)**:
   - Callers pass a Google Cloud OAuth 2.0 access token (scoped to `https://www.googleapis.com/auth/cloud-platform`) in the `Authorization: Bearer <token>` HTTP header.
   - Toolbox reuses a pooled TLS gRPC channel and attaches each caller's Bearer token via per-RPC credentials.
   - **Cloud Run note**: When hosting Toolbox behind Cloud Run IAM with `useClientOAuth: true`, pass the Cloud Run ID token in `X-Serverless-Authorization` so the `Authorization` header remains available for the Google Cloud OAuth access token.
   - **MCP OAuth note**: Do not combine `useClientOAuth: true` with an MCP `authService` (`mcpEnabled: true`) that also consumes the `Authorization` header for a different IdP token.

### 4. Data Residency (DRZ) Regional Endpoints

Set `endpoint` to route **both** QueryData gRPC calls (`cloud-gemini-data-analytics-query`) and Conversational Analytics HTTP calls (`conversational-analytics-*`) on this source to a Google Cloud Regional Endpoint (REP) instead of the default global endpoint (`geminidataanalytics.googleapis.com:443`):

- US regional endpoint: `geminidataanalytics.us.rep.googleapis.com:443` (pair with tool `location: us` for strict US DRZ routing)
- EU regional endpoint: `geminidataanalytics.eu.rep.googleapis.com:443` (pair with tool `location: eu` for strict EU DRZ routing)

Only `https://` or bare `host[:port]` targets are accepted; TLS is always enforced and plaintext `http://` endpoints are rejected.

{{< notice warning >}}
The configured `endpoint` receives `cloud-platform`-scoped OAuth Bearer tokens (either server ADC tokens or forwarded client OAuth tokens). Point `endpoint` **only** to trusted Google Cloud Regional Endpoints (`*.rep.googleapis.com`) or operator-controlled Private Service Connect (PSC) endpoints.
{{< /notice >}}

## Example

### Standard ADC Source

```yaml
kind: source
name: my-gda-source
type: cloud-gemini-data-analytics
projectId: my-project-id
```

### Data Residency (DRZ) Regional Endpoint & Read-Only Mode

```yaml
kind: source
name: my-gda-eu-source
type: cloud-gemini-data-analytics
projectId: my-project-id
endpoint: geminidataanalytics.eu.rep.googleapis.com:443
readOnly: true
```

### Client-Side OAuth Source

```yaml
kind: source
name: my-oauth-gda-source
type: cloud-gemini-data-analytics
projectId: my-project-id
useClientOAuth: true
```

## Reference

| **field**      | **type** | **required** | **description** |
| -------------- | :------: | :----------: | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| type           |  string  |     true     | Must be `"cloud-gemini-data-analytics"`. |
| projectId      |  string  |     true     | Google Cloud project ID used as the parent/billing project (`projects/{projectId}/locations/{location}`). Does not have to match the database's project ID. |
| endpoint       |  string  |    false     | Optional regional or custom TLS endpoint (`https://` or `host[:port]`, for example `geminidataanalytics.us.rep.googleapis.com:443` or `geminidataanalytics.eu.rep.googleapis.com:443`). Applied to both QueryData gRPC and Conversational Analytics HTTP tools on this source. Plaintext `http://` is rejected. Receives `cloud-platform`-scoped OAuth Bearer tokens; target only trusted Google Cloud or operator-controlled PSC endpoints. Defaults to the global API endpoint. |
| useClientOAuth | boolean  |    false     | When `true`, forwards the caller's `Authorization: Bearer <token>` OAuth 2.0 access token per RPC over a pooled TLS channel. When `false`, uses server-side ADC. Default: `false`. |
| readOnly       | boolean  |    false     | When `true`, suppresses write-capable Data Agent CRUD tools (`create`, `update`, `delete`). Has no effect on `cloud-gemini-data-analytics-query`, which defaults to `readOnlyHint: true`. Default: `false`. |
