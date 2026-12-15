# D2 plugin

The official D2 plugin gives coding agents everything they need to write software diagrams in
[D2](https://d2lang.com), check them for errors, render them, and review animated diagrams.

It bundles two parts:

- **The D2 skill** in [`d2/`](./d2/SKILL.md). It teaches the agent D2 syntax, house style, and a
  validate, render, and inspect loop, with deeper references for common patterns and animation.
- **The D2 MCP server**, started locally with `uvx d2lang==0.11.0 mcp`. It provides the `guide`,
  `check`, `render`, `storyboard`, and `lint_motion` tools.

## Install in Claude Code

```
/plugin marketplace add d2lang/d2
/plugin install d2@d2lang
```

The MCP server needs [uv](https://docs.astral.sh/uv/). If you already have the D2 CLI, you can
also add the server yourself with `claude mcp add --transport stdio d2 -- d2 mcp`.

## What runs and what it connects to

- On first start, `uvx` downloads the `d2lang` package from PyPI. After that the server runs on
  your machine and needs no account or API key.
- Diagram source stays on your machine. Rendering fetches an image only when a diagram links to
  one by URL, and only from public addresses.
- The server reads local `.d2` files only when you start it with `--root` (or `D2_MCP_ROOT`) and
  only inside that directory.

## Learn more

- [MCP setup guide](https://d2lang.com/tour/mcp/)
- [D2 documentation](https://d2lang.com)
- [Report an issue](https://github.com/d2lang/d2/issues)

D2 is open source under the Mozilla Public License 2.0.
