---
name: tokens
description: Show Antigravity CLI token usage over time with an asciigraph multi-series line chart by model and a horizontal stacked bar breakdown by token type. Triggered by the /tokens slash command.
---

# `/tokens`

`/tokens` is handled directly at **0 LLM tokens** by the `PreInvocation` hook (`./bin/antigravity-plugin-token hook pre-invocation`), which intercepts the slash command and injects the rendered output inline.

If the hook did not intercept, forward the user's arguments to the bundled binary and display the output verbatim in a ```` ```text ```` (or ```` ```json ```` / ```` ```csv ````) block:

- For `/tokens status [flags]`:
  ```sh
  "${PLUGIN_ROOT}/bin/antigravity-plugin-token" status [flags]
  ```
- For `/tokens help` or `/tokens --help`:
  ```sh
  "${PLUGIN_ROOT}/bin/antigravity-plugin-token" query --help
  ```
- For all other `/tokens [args...]`:
  ```sh
  "${PLUGIN_ROOT}/bin/antigravity-plugin-token" query [args...]
  ```
