---
title: "qdrant-upsert"
type: docs
weight: 2
description: >
  A "qdrant-upsert" tool stores a point in a Qdrant collection.
---

## About

A `qdrant-upsert` tool stores one [point][qdrant-points] with a new UUID.
The parameter that `vectorParameter` names supplies the vector. All other
parameters go into the payload.

Use `valueFromParam` on the vector parameter to embed the text of another
parameter. The agent then sends the text one time, and the point stores both
the text and its vector.

[qdrant-points]: https://qdrant.tech/documentation/manage-data/points/

## Compatible Sources

{{< compatible-sources >}}

## Example

```yaml
kind: tool
name: store_doc
type: qdrant-upsert
source: my-qdrant-source
description: Store a document so that search_docs can find it.
collection: docs
vectorParameter: content_vector
parameters:
  - name: content
    type: string
    description: The text of the document.
  - name: content_vector
    type: string
    description: The vector of the document.
    valueFromParam: content
    embeddedBy: gemini-model
```

## Output Format

```json
{"id": "5c56c793-69f3-4fbf-87e6-c4bf54c28c26"}
```

## Reference

| **field**       | **type** | **required** | **description**                                                    |
|-----------------|:--------:|:------------:|--------------------------------------------------------------------|
| type            |  string  |     true     | Must be "qdrant-upsert".                                           |
| source          |  string  |     true     | Name of the `qdrant` source.                                       |
| description     |  string  |     true     | Description of the tool that is passed to the agent.               |
| collection      |  string  |     true     | Name of the collection.                                            |
| vectorParameter |  string  |     true     | Name of the parameter that supplies the vector.                    |
| parameters      | [parameters](../../../documentation/configuration/tools/_index.md#specifying-parameters) | true | Parameters of the tool. |
| using           |  string  |    false     | Name of the [named vector][qdrant-vectors] to store.               |

[qdrant-vectors]: https://qdrant.tech/documentation/manage-data/vectors/
