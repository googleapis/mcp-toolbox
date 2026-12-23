---
title: "SAP HANA Source"
linkTitle: "Source"
type: docs
weight: 1
description: >
  SAP HANA is an in-memory, column-oriented relational database that powers SAP applications and SAP Datasphere.
no_list: true
---

## About

[SAP HANA][hana-docs] is an in-memory relational database management system.
This source connects to a SAP HANA database (including the tenant databases of
SAP HANA Express and SAP Datasphere) using the [go-hdb][go-hdb] driver.

[hana-docs]: https://help.sap.com/docs/SAP_HANA_PLATFORM
[go-hdb]: https://github.com/SAP/go-hdb

## Available Tools

{{< list-tools >}}

## Requirements

### Database User

This source only uses standard authentication. You will need to create a SAP
HANA user with the privileges required by your tools.

### Network Connectivity

`port` is the SQL port of the system database (e.g. `39013` for instance
number `90`). When `database` names a tenant, HANA redirects the client to the
tenant's SQL port using the host name and address that HANA itself advertises.
That address must be reachable from where the toolbox runs.

When HANA runs in a Docker container on the default bridge network, it
advertises its container-internal address (e.g. `172.17.0.2`), and connections
from other machines fail with an `i/o timeout`. To avoid this, either:

- run the container with `--network host`, or
- map the advertised host name to a reachable address in the system database:
  ```sql
  ALTER SYSTEM ALTER CONFIGURATION ('global.ini', 'SYSTEM')
    SET ('public_hostname_resolution', 'use_default_route') = 'no',
        ('public_hostname_resolution', 'map_<container-hostname>') = '<reachable-ip>'
    WITH RECONFIGURE;
  ```

## Example

```yaml
kind: source
name: my-hana-source
type: hana
host: 127.0.0.1
port: "39013"
database: HXE
user: ${HANA_USER}
password: ${HANA_PASS}
queryTimeout: 30s # Optional: query timeout duration
```

{{< notice tip >}}
Use environment variable replacement with the format ${ENV_NAME}
instead of hardcoding your secrets into the configuration file.
{{< /notice >}}

## Reference

| **field**    | **type** | **required** | **description**                                                                                 |
| ------------ | :------: | :----------: |-------------------------------------------------------------------------------------------------|
| type         |  string  |     true     | Must be "hana".                                                                                 |
| host         |  string  |     true     | IP address or host name to connect to (e.g. "127.0.0.1").                                       |
| port         |  string  |     true     | SQL port to connect to (e.g. "39013").                                                          |
| database     |  string  |     true     | Name of the tenant database to connect to (e.g. "HXE").                                         |
| user         |  string  |     true     | Name of the SAP HANA user to connect as.                                                        |
| password     |  string  |     true     | Password of the SAP HANA user.                                                                  |
| queryTimeout |  string  |    false     | Maximum time to wait for query execution (e.g. "30s", "2m"). By default, no timeout is applied. |
