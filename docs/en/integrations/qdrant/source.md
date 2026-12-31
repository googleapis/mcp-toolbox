---
title: "Qdrant Source"
linkTitle: "Source"
type: docs
weight: 1
description: >
  Qdrant is an open source vector search engine.
no_list: true
---

## About

[Qdrant][qdrant-docs] is an open source vector search engine. It stores
vectors and their payloads as points in collections. The `qdrant` source
connects to the Qdrant REST API of a self-hosted instance or a
[Qdrant Cloud][qdrant-cloud] cluster.

[qdrant-docs]: https://qdrant.tech/documentation/
[qdrant-cloud]: https://qdrant.tech/documentation/cloud/

## Available Tools

{{< list-tools >}}

## Requirements

The tools use collections that already exist. Create each collection with the
vector size of your embedding model. See [Collections][qdrant-collections].

When Toolbox starts, it lists the collections to check the connection, so the
API key must allow that call. See [Security][qdrant-security].

[qdrant-collections]: https://qdrant.tech/documentation/manage-data/collections/
[qdrant-security]: https://qdrant.tech/documentation/security/

## Example

```yaml
kind: source
name: my-qdrant-source
type: qdrant
url: https://xyz-example.cloud.qdrant.io:6333
apiKey: ${QDRANT_API_KEY}
```

{{< notice tip >}}
Use environment variable replacement with the format ${ENV_NAME}
instead of hardcoding your secrets into the configuration file.
{{< /notice >}}

## Reference

| **field** | **type** | **required** | **description**                                               |
|-----------|:--------:|:------------:|---------------------------------------------------------------|
| type      |  string  |     true     | Must be "qdrant".                                             |
| url       |  string  |     true     | URL of the Qdrant REST API (e.g. "http://localhost:6333").    |
| apiKey    |  string  |    false     | API key or JWT token.                                         |
