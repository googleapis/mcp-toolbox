---
title: "qdrant-query"
type: docs
weight: 1
description: >
  A "qdrant-query" tool finds the points in a Qdrant collection that are closest to a query vector.
---

## About

A `qdrant-query` tool sends a request to the Qdrant [Query API][qdrant-search]
and returns the closest points with their payloads.

`vectorParameter` names the parameter that supplies the query vector. It is a
`string` parameter with `embeddedBy`, which Toolbox turns into a vector with an
[embedding model][embedding-models], or an `array` of `float` items.

`filter` is a [Qdrant filter][qdrant-filtering] in JSON. Use `{{json .name}}`
to insert the value of the parameter `name`. A parameter that the agent omits
becomes `null`, so make filter parameters required or give them a default.

[qdrant-search]: https://qdrant.tech/documentation/search/search/
[qdrant-filtering]: https://qdrant.tech/documentation/search/filtering/
[embedding-models]: ../../../documentation/configuration/embedding-models/_index.md

## Compatible Sources

{{< compatible-sources >}}

## Example

```yaml
kind: embeddingModel
name: gemini-model
type: gemini
model: gemini-embedding-001
apiKey: ${GOOGLE_API_KEY}
dimension: 768
---
kind: tool
name: search_docs
type: qdrant-query
source: my-qdrant-source
description: Search the documentation. Returns the five closest documents.
collection: docs
vectorParameter: query
limit: 5
filter: '{"must": [{"key": "lang", "match": {"value": {{json .lang}}}}]}'
parameters:
  - name: query
    type: string
    description: The question or the search terms.
    embeddedBy: gemini-model
  - name: lang
    type: string
    description: The language of the documents.
    allowedValues: ["en", "de"]
```

## Output Format

```json
[{"id": "5c56c793-69f3-4fbf-87e6-c4bf54c28c26", "version": 3, "score": 0.87, "payload": {"lang": "en", "content": "..."}}]
```

## Reference

| **field**       | **type** | **required** | **description**                                                                                  |
|-----------------|:--------:|:------------:|--------------------------------------------------------------------------------------------------|
| type            |  string  |     true     | Must be "qdrant-query".                                                                          |
| source          |  string  |     true     | Name of the `qdrant` source.                                                                     |
| description     |  string  |     true     | Description of the tool that is passed to the agent.                                             |
| collection      |  string  |     true     | Name of the collection.                                                                          |
| vectorParameter |  string  |     true     | Name of the parameter that supplies the query vector.                                            |
| parameters      | [parameters](../../../documentation/configuration/tools/_index.md#specifying-parameters) | true | Parameters of the tool. |
| using           |  string  |    false     | Name of the [named vector][qdrant-vectors] to search.                                            |
| filter          |  string  |    false     | Qdrant filter in JSON.                                                                           |
| limit           | integer  |    false     | Maximum number of points to return. Qdrant returns 10 when you do not set it.                    |

[qdrant-vectors]: https://qdrant.tech/documentation/manage-data/vectors/
