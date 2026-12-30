---
title: "looker-dev-mode"
type: docs
weight: 1
description: >
  A "looker-dev-mode" tool changes the current session into and out of dev mode

---

## About

A `looker-dev-mode` tool changes the session into and out of dev mode.

`looker-dev-mode` accepts one optional boolean parameter, `devMode`, which
defaults to `true`. Set `devMode` to `true` to enter dev mode, or to `false` to
exit dev mode and return to production mode. Because omitting `devMode` enters
dev mode, pass `devMode: false` explicitly to switch to production mode.

## Compatible Sources

{{< compatible-sources >}}

## Parameters

`devMode` is an argument that the agent passes when it calls the tool, for
example `{"devMode": false}`. It is not a field in the tool configuration.

| **parameter** | **type** | **required** | **default** | **description**                                                                          |
|:--------------|:--------:|:------------:|:-----------:|------------------------------------------------------------------------------------------|
| devMode       | boolean  |    false     |    true     | `true` switches the session to Development Mode; `false` switches it to Production Mode. |

## Example

```yaml
kind: tool
name: dev_mode
type: looker-dev-mode
source: looker-source
description: |
  This tool allows toggling the Looker IDE session between Development Mode and Production Mode.
  Development Mode enables making and testing changes to LookML projects.

  Parameters:
  - devMode (optional): A boolean value. Defaults to `true`.
    - `true`: Switches the current session to Development Mode.
    - `false`: Switches the current session to Production Mode.
  Always pass `devMode` explicitly. If it is omitted, the session switches to Development Mode.
```

## Reference

| **field**   | **type** | **required** | **description**                                    |
|-------------|:--------:|:------------:|----------------------------------------------------|
| type        |  string  |     true     | Must be "looker-dev-mode".                         |
| source      |  string  |     true     | Name of the source Looker instance.                |
| description |  string  |     true     | Description of the tool that is passed to the LLM. |
