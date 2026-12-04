---
title: "Hybrid QueryData + Static SQL with Per-User PSV"
type: docs
weight: 10
description: >
  Reference tools.yaml combining authenticated static SQL tools, a dedicated
  write source, QueryData analytics with a Managed Context Set, and per-user
  Parameterized Secure Views (PSV) across separated trust-boundary groups.
sample_filters: ["Gemini Data Analytics (QueryData)", "AlloyDB", "OAuth"]
is_sample: true
---

## Overview

With a Managed Context Set, `cloud-gemini-data-analytics-query` can serve both recurring operational lookups and open-ended exploration on its own. This reference sample demonstrates how to combine it with optional static SQL tools while enforcing strict authentication and tenant isolation across **two separate `group` trust boundaries**:

1. **`end_user_billing_agent` (multi-tenant end-user group, `app_oidc_auth`)**:
   - **Authenticated hot-path lookup (`get_order_by_id`)** on a read-only `alloydb-postgres` source (`readOnly: true`, least-privilege `DB_RO_USER`) with `annotations: { readOnlyHint: true }` and a JWT-bound `user_id` parameter (`WHERE order_id = $1 AND user_id = $2`).
   - **Controlled write action (`update_order_status`)** on a separate read-write source (`app-alloydb-rw`) with `annotations: { readOnlyHint: false }`, JWT-bound `user_id` ownership check, and `allowedValues` restricting `new_status` to `OPEN`, `HOLD`, `COMPLETED`, or `CANCELLED`.
   - **Multi-tenant Row-Level Access Control (`query_user_invoices`)** using `cloud-gemini-data-analytics-query` with `authRequired` + `psvParameters` bound to the verified OIDC `sub` claim (`app_user_id`), redacting sensitive values from server logs and parse errors.
2. **`internal_ops_analytics_agent` (internal operations group, `ops_oidc_auth`)**:
   - **Aggregate QueryData analytics (`query_billing_analytics`)** over `billing.*` tables with an optional Knowledge Catalog context set, `generateNaturalLanguageAnswer: false`, and `maxResults: 100`.

{{< notice warning >}}
**Separate database principals for PSV isolation in production:** Both QueryData tools in this single-file sample reference `app-gda-source` for illustration. In production, deploy `end_user_billing_agent` and `internal_ops_analytics_agent` as **separate Toolbox deployments with separate ADC service accounts** (or set `useClientOAuth: true`). The ADC principal serving `query_user_invoices` must have `SELECT` granted **only** on `billing.v_user_invoices` and **zero** privileges on underlying `billing.orders`, `billing.order_items`, or `billing.accounts` base tables so PSV isolation is enforced at the database layer.
{{< /notice >}}

## Configuration (`hybrid-querydata.yaml`)

{{< include "hybrid-querydata.yaml" "yaml" >}}

## Running Locally

{{< production-security-warning >}}

```bash
export CLOUD_GDA_PROJECT="my-project"
export ALLOYDB_POSTGRES_PROJECT="my-project"
export ALLOYDB_POSTGRES_REGION="us-central1"
export ALLOYDB_POSTGRES_CLUSTER="my-cluster"
export ALLOYDB_POSTGRES_INSTANCE="primary-instance"
export ALLOYDB_POSTGRES_DATABASE="app_db"
export DB_RO_USER="ro_user"
export DB_RO_PASSWORD="your-ro-password"
export DB_RW_USER="rw_user"
export DB_RW_PASSWORD="your-rw-password"
export OIDC_ISSUER="https://auth.example.com"
export OIDC_AUDIENCE="my-toolbox-app"
export OPS_OIDC_ISSUER="https://ops-auth.example.com"
export OPS_OIDC_AUDIENCE="my-toolbox-ops"

toolbox --config hybrid-querydata.yaml --port 5000
```

Connect end-user agents to `/mcp/end_user_billing_agent` and internal ops agents to `/mcp/internal_ops_analytics_agent`.

## Calling Authenticated Tools

Because `app_oidc_auth` and `ops_oidc_auth` use `type: generic` with `mcpEnabled: false` (default), callers pass the **raw JWT with no `Bearer ` prefix** in the `<authService_name>_token` HTTP header:

```text
app_oidc_auth_token: <raw_end_user_jwt>
```

```text
ops_oidc_auth_token: <raw_ops_jwt>
```
