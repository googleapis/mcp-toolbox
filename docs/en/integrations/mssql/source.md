---
title: "SQL Server Source"
linkTitle: "Source"
type: docs
weight: 1
description: >
  SQL Server is a relational database management system (RDBMS).
no_list: true
---

## About

[SQL Server][mssql-docs] is a relational database management system (RDBMS)
developed by Microsoft that allows users to store, retrieve, and manage large
amount of data through a structured format.

[mssql-docs]: https://www.microsoft.com/en-us/sql-server



## Available Tools

{{< list-tools >}}

## Requirements

### Database User

This source supports both standard **SQL Server Authentication** (`user` and
`password`) and native pure-Go **Windows Authentication (Active Directory /
Kerberos `krb5`)**:

- **SQL Server Authentication:** [Create a SQL Server login and database user][mssql-users]
  and provide `user` and `password`.
- **Windows Authentication (Active Directory / Kerberos):** Grant database
  access to an Active Directory user or service account and configure the
  `kerberos` block. Because Toolbox uses a pure-Go Kerberos implementation,
  Linux containers (including serverless platforms such as Cloud Run) do **not**
  need to be domain-joined or have OS-level Kerberos C libraries installed, as
  long as network connectivity to the Key Distribution Center (KDC, typically
  TCP/UDP port `88`) and SQL Server instance is available.

[mssql-users]:
    https://learn.microsoft.com/en-us/sql/relational-databases/security/authentication-access/create-a-database-user?view=sql-server-ver16

## Example

```yaml
kind: source
name: my-mssql-source
type: mssql
host: 127.0.0.1
port: 1433
database: my_db
user: ${USER_NAME}
password: ${PASSWORD}
# encrypt: strict
```

{{< notice tip >}}
Use environment variable replacement with the format ${ENV_NAME}
instead of hardcoding your secrets into the configuration file.
{{< /notice >}}

## Reference

| **field** | **type** | **required** | **description**                                                                                                                                                                                                                                                          |
|-----------|:--------:|:------------:|--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| type      |  string  |     true     | Must be "mssql".                                                                                                                                                                                                                                                         |
| host      |  string  |     true     | IP address or hostname to connect to (e.g. "127.0.0.1" or "sqlprod01.corp.example.com").                                                                                                                                                                                 |
| port      |  string  |     true     | Port to connect to (e.g. "1433").                                                                                                                                                                                                                                        |
| database  |  string  |     true     | Name of the SQL Server database to connect to (e.g. "my_db").                                                                                                                                                                                                            |
| user      |  string  | conditional  | Database username or Active Directory account name (e.g. "svc_mcp_reader"). Required for SQL Server Authentication and for Kerberos password or keytab modes. Must be omitted when using `kerberos.credCacheFile` (the principal is read from the credential cache). |
| password  |  string  | conditional  | Password for SQL Server Authentication or Kerberos Active Directory password authentication. Must be omitted when using `kerberos.keytabFile`, `kerberos.keytabBase64`, or `kerberos.credCacheFile`.                                                                     |
| encrypt   |  string  |    false     | Encryption level for data transmitted between the client and server (e.g., "strict"). If not specified, defaults to the [github.com/microsoft/go-mssqldb](https://github.com/microsoft/go-mssqldb?tab=readme-ov-file#common-parameters) package's default encrypt value. |
| kerberos  |  object  |    false     | Optional pure-Go Kerberos (`krb5`) Windows Authentication configuration. See [Kerberos Parameters](#kerberos-parameters) below.                                                                                                                                          |

### Kerberos Parameters

When `kerberos` is configured, `kerberos.realm` is required and **exactly one**
credential method must be provided: Active Directory `password` (with `user`), a
keytab (`keytabFile` or `keytabBase64`, with `user`), or `credCacheFile`.

| **field**                 | **type** | **required** | **description**                                                                                                                                                                       |
|---------------------------|:--------:|:------------:|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| kerberos.realm            |  string  |     true     | Kerberos realm name, typically uppercase (e.g. `"CORP.EXAMPLE.COM"`).                                                                                                                 |
| kerberos.kdc              |  string  |    false     | Explicit Key Distribution Center `host[:port]` (e.g. `"dc01.corp.example.com:88"`). Written under `[realms]` when auto-generating `krb5.conf`. Mutually exclusive with `krb5ConfigFile`.                              |
| kerberos.krb5ConfigFile   |  string  |    false     | Path to an existing `krb5.conf` file (e.g. `"/etc/krb5.conf"`). Mutually exclusive with `kdc`. When omitted, Toolbox automatically generates an isolated temporary `krb5.conf` (`0600` permissions) for the source.   |
| kerberos.keytabFile       |  string  |    false     | Path to a mounted Kerberos keytab file (e.g. `"/secrets/svc_mcp_reader.keytab"`). Mutually exclusive with `keytabBase64`, `password`, and `credCacheFile`.                            |
| kerberos.keytabBase64     |  string  |    false     | Base64-encoded Kerberos keytab content (for serverless environments such as Cloud Run using Secret Manager env vars). Mutually exclusive with `keytabFile`, `password`, and `credCacheFile`. |
| kerberos.credCacheFile    |  string  |    false     | Path to an existing Kerberos credential cache file (e.g. `"/tmp/krb5cc_1000"`). Mutually exclusive with `password`, `keytabFile`, and `keytabBase64`.                                 |
| kerberos.dnsLookupKdc     | boolean  |    false     | Whether to discover KDCs via DNS `SRV` records (defaults to `true`). Note that `go-mssqldb` defaults this to `true` even when a custom `krb5ConfigFile` sets `dns_lookup_kdc = false`, so set `dnsLookupKdc: false` explicitly to disable DNS KDC lookups. |
| kerberos.spn              |  string  |    false     | Explicit SQL Server Service Principal Name (`ServerSPN`) override (e.g. `"MSSQLSvc/sqlprod01.corp.example.com:1433"`).                                                                |

## Advanced Usage

### Windows Authentication (Active Directory / Kerberos)

Configure the `kerberos` block to authenticate to Active Directory-joined SQL
Server instances over `authenticator=krb5`. If `krb5ConfigFile` is omitted,
Toolbox creates a minimal `krb5.conf` with `udp_preference_limit = 1` (preferring
TCP to avoid UDP fragmentation on large AD tickets) in an isolated `0700`
temporary directory for that source (`0600` file permissions).

#### Active Directory Password Mode

Authenticate using an Active Directory service account username and password:

```yaml
kind: source
name: my-mssql-krb5-password
type: mssql
host: sqlprod01.corp.example.com
port: 1433
database: FinanceDB
user: svc_mcp_reader
password: ${AD_PASSWORD}
kerberos:
  realm: CORP.EXAMPLE.COM
  kdc: dc01.corp.example.com:88
  dnsLookupKdc: true
  spn: MSSQLSvc/sqlprod01.corp.example.com:1433
```

#### Keytab Mode (Cloud Run / Serverless & Mounted Volumes)

For passwordless service-account authentication in stateless containers such as
Cloud Run, store a base64-encoded keytab (`base64 -w0 svc_mcp_reader.keytab`) in
Secret Manager and reference it via `keytabBase64` (or provide `keytabFile` when
mounting a secret volume):

```yaml
kind: source
name: my-mssql-krb5-keytab
type: mssql
host: sqlprod01.corp.example.com
port: 1433
database: FinanceDB
user: svc_mcp_reader
kerberos:
  realm: CORP.EXAMPLE.COM
  kdc: dc01.corp.example.com:88
  keytabBase64: ${AD_KEYTAB_BASE64}
  # Alternatively, if mounted as a file:
  # keytabFile: /secrets/svc_mcp_reader.keytab
  spn: MSSQLSvc/sqlprod01.corp.example.com:1433
```

#### Credential Cache Mode

If a sidecar or host process maintains a renewed Kerberos ticket cache (for
example via `kinit`), specify `credCacheFile`:

```yaml
kind: source
name: my-mssql-krb5-ccache
type: mssql
host: sqlprod01.corp.example.com
port: 1433
database: FinanceDB
kerberos:
  realm: CORP.EXAMPLE.COM
  krb5ConfigFile: /etc/krb5.conf
  credCacheFile: /tmp/krb5cc_1000
```
