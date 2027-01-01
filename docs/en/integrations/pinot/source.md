---
title: "Apache Pinot Source"
type: docs
weight: 1
linkTitle: "Source"
description: >
  Apache Pinot is an open-source, real-time distributed OLAP database.
no_list: true
---

## About

[Apache Pinot][pinot-docs] is an open-source, distributed OLAP database built
for low-latency analytics on fresh data, such as user-facing dashboards.

This source talks to Pinot over its HTTP API. Queries go to the **broker**'s
SQL endpoint, and table metadata comes from the **controller**.

[pinot-docs]: https://docs.pinot.apache.org/

## Available Tools

{{< list-tools >}}

## Requirements

### Network Access

Toolbox needs to reach the broker, which listens on port `8099` by default.
The `pinot-list-tables` tool also needs the controller, on port `9000` by
default.

### Authentication

An open cluster needs no credentials. A cluster with
[basic authentication][pinot-auth] takes a `user` and `password`. A managed
cluster that issues API tokens takes an `authToken`, which is sent as a bearer
token unless it already starts with `Basic ` or `Bearer `.

[pinot-auth]: https://docs.pinot.apache.org/operators/tutorials/authentication/basic-auth-access-control

### Read-only Access

Pinot's broker doesn't only run queries. It also accepts
`INSERT INTO ... FROM FILE`, which starts an ingestion task on the cluster.
Set `readOnly: true` to accept only `SELECT`, `WITH` and `EXPLAIN` statements,
optionally preceded by `SET` options. With it set, the source rejects every
other statement before sending it to Pinot.

## Example

```yaml
kind: source
name: my-pinot-source
type: pinot
brokerUrl: http://localhost:8099
controllerUrl: http://localhost:9000
readOnly: true
```

A secured cluster with a named database:

```yaml
kind: source
name: my-secure-pinot-source
type: pinot
brokerUrl: https://pinot-broker.example.com
controllerUrl: https://pinot-controller.example.com
database: analytics
user: ${PINOT_USER}
password: ${PINOT_PASSWORD}
queryTimeout: 30s
readOnly: true
```

{{< notice tip >}}
Use environment variable replacement with the format ${ENV_NAME}
instead of hardcoding your secrets into the configuration file.
{{< /notice >}}

## Reference

| **field**           | **type** | **required** | **description**                                                                                                                     |
|---------------------|:--------:|:------------:|-------------------------------------------------------------------------------------------------------------------------------------|
| type                |  string  |     true     | Must be "pinot".                                                                                                                    |
| brokerUrl           |  string  |     true     | URL of a Pinot broker, including its scheme and port (e.g. "http://localhost:8099").                                                |
| controllerUrl       |  string  |    false     | URL of the Pinot controller (e.g. "http://localhost:9000"). Required by `pinot-list-tables`.                                         |
| database            |  string  |    false     | Pinot logical database to query (Pinot 1.1 and later). Default: "default".                                                          |
| user                |  string  |    false     | User for basic authentication.                                                                                                      |
| password            |  string  |    false     | Password for basic authentication.                                                                                                  |
| authToken           |  string  |    false     | Token for the `Authorization` header, instead of `user` and `password`.                                                             |
| queryTimeout        |  string  |    false     | Maximum time a query may run, as a duration (e.g. "30s"). Sent to Pinot as the `timeoutMs` query option.                            |
| useMultistageEngine |   bool   |    false     | Whether to run queries on Pinot's multi-stage engine, which supports joins. Default: true. Set to false for the single-stage engine. |
| readOnly            |   bool   |    false     | Whether to reject statements other than `SELECT`, `WITH` and `EXPLAIN`, optionally preceded by `SET` options. Default: false.       |
