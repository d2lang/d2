<div align="center">
  <img src="./docs/assets/banner.png" alt="D2" />
  <h2>
    A modern diagram scripting language that turns text to diagrams.
  </h2>

[Docs](https://d2lang.com) | [Examples](https://d2lang.com/examples/overview/) | [Cheat sheet](./docs/assets/cheat_sheet.pdf) | [Comparisons](https://text-to-diagram.com) | [Playground](https://play.d2lang.com)

[![ci](https://github.com/d2lang/d2/actions/workflows/ci.yml/badge.svg)](https://github.com/d2lang/d2/actions/workflows/ci.yml)
[![weekly race tests](https://github.com/d2lang/d2/actions/workflows/weekly-race.yml/badge.svg)](https://github.com/d2lang/d2/actions/workflows/weekly-race.yml)
[![release](https://img.shields.io/github/v/release/d2lang/d2)](https://github.com/d2lang/d2/releases)
[![changelog](https://img.shields.io/badge/changelog-read-blue)](https://d2lang.com/releases/intro/)
[![npm version](https://img.shields.io/npm/v/@d2lang/d2)](https://www.npmjs.com/package/@d2lang/d2)
[![discord](https://img.shields.io/discord/1039184639652265985?label=discord)](https://discord.gg/NF6X8K4eDq)
[![license](https://img.shields.io/github/license/d2lang/d2?color=9cf)](./LICENSE.txt)

<a href="https://play.d2lang.com">
<img src="./docs/assets/playground_button.png" alt="D2 Playground button" width="200" />
</a>

</div>

<p align="center">
    <img width="760px" src="./docs/assets/example.gif" alt="D2 feature showcase: Normal, Sketch, Animated, Terminal, Dark Mode, and ASCII" />
</p>

[Open in Playground](https://play.d2lang.com/?script=bVHBTsMwDL33K_wDmyaOPSDBhACJQ2GTOKKsMZ23NOkSh6mq-u84accQ4hLZzy_287MmjzWTsyV4avZcxIA-lLA2hJYDDGGvOiyhE9TZseiM4k_n28RwUUM15zAUAPpvMwDUjfx-kBceFeNZ9QLWqt4L-oaaAqxT8jOn7g1ZjX4UmupIxjiPcFc9S36KGFOzL1EG9_EqLhfSj7Pzxyz_fQqEwb3BZRsNU2eEyn5i6l0JlQvceNy8vmT1AHO7cDILVjuDGSRdQoykYaidDewVWRY_PLXK94sj9mOmHdzu43-q2IPU2At1nF2Bxe3FiJvVqg2_4Ly4d5FxciFheccUzDteK2mV2rUtcTFO50vo5VDL6QJP2221Kb4B) · [Browse more examples](https://d2lang.com/examples/overview/)

## Trusted by

Organizations around the world use D2 to power blog posts and docs both internally and externally. D2 is also integrated into many popular tools and services.

<p align="center">
  <a href="https://github.com/ai-dynamo/dynamo/blob/c14d1e627ec6d96430ea94cfe340418ce496f5fd/docs/fern/pages/blog/_assets/agentic-inference/kv-memory-hierarchy.d2" title="Dynamo’s KV cache memory hierarchy"><img src="./docs/assets/users/nvidia.svg" alt="NVIDIA" width="240"></a>
  <a href="https://github.com/GoogleCloudPlatform/scion/blob/c1208b6f49cdbd4676df4377c3bc15ba26b96427/docs-site/src/content/docs/contributing/architecture.md?plain=1#L23-L43" title="Google Cloud Scion architecture"><img src="./docs/assets/users/google.svg" alt="Google" width="240"></a>
  <a href="https://github.com/awslabs/nx-plugin-for-aws/blob/dd639aa541e880083d716191299609a02dd20dfa/docs/src/content/docs/en/snippets/agent/architecture.mdx?plain=1#L11-L43" title="AWS Labs’ Bedrock AgentCore architecture"><img src="./docs/assets/users/amazon.svg" alt="Amazon" width="240"></a>
  <a href="https://github.com/gitlabhq/cli/blob/093bdd1b82d84dd066eefc9fac91d382e3128899/internal/commands/cluster/graph/server.go#L232-L248" title="How the GitLab CLI renders cluster graphs with D2"><img src="./docs/assets/users/gitlab.svg" alt="GitLab" width="240"></a>
  <a href="https://github.com/SamsungDS/gears_h/blob/f1dda8c547a7b25468550eabd8ae4a2494111b20/architecture_figures/0_overview.d2" title="Samsung Device Solutions’ GEARS H model architecture"><img src="./docs/assets/users/samsung.svg" alt="Samsung" width="240"></a>
  <a href="https://github.com/stripe/sync-engine/blob/0cb8ca453d7ad266de714f83838f4e38565e8a57/docs/d2.mjs#L15-L25" title="How Stripe Sync Engine renders documentation diagrams with D2.js"><img src="./docs/assets/users/stripe.svg" alt="Stripe" width="240"></a>
  <a href="https://github.com/alibaba/kubeskoop/blob/5da8ccbbc66289c31dd1364170c880bead89e030/pkg/skoop/ui/graph.go#L43-L91" title="How Alibaba KubeSkoop renders network paths with D2"><img src="./docs/assets/users/alibaba.svg" alt="Alibaba Group" width="240"></a>
  <a href="https://github.com/langchain-ai/design-agent/blob/86d8f667796890eb6d3612dbd1b9e941782fe03f/skills/data-viz/scripts/lib/d2.mjs#L99-L114" title="How LangChain’s Design Agent invokes D2"><img src="./docs/assets/users/langchain.svg" alt="LangChain" width="240"></a>
  <a href="https://github.com/ministryofjustice/hmpps-probation-integration-services/blob/b79d1f51670f09e6d60c07c8ffd57dfe72ae5483/doc/diagrams/approved-premises-and-delius-workflow-application.d2" title="HM Prison and Probation Service’s Approved Premises application workflow"><img src="./docs/assets/users/ministry-of-justice.svg" alt="UK Ministry of Justice" width="240"></a>
</p>

## Quickstart

<a name="install"></a>

On macOS or Linux, run the install script.

```sh
curl -fsSL https://d2lang.com/install.sh | sh -s --
```

On x64 Windows, download the MSI installer from the [latest release](https://github.com/d2lang/d2/releases/latest).
The [installation guide](./docs/INSTALL.md) covers other platforms, package managers, and uninstalling.

Save `x -> y -> z` in a file named `hello.d2`, then run the following command to create `hello.svg`.

```sh
d2 hello.d2
```

D2 lays diagrams out with TALA, its built-in layout engine.

With [uv](https://docs.astral.sh/uv/), run the native CLI directly with `uvx d2lang hello.d2`.

Run `d2 validate hello.d2` to check a diagram for errors and warnings. Add
`--max-warnings 0` to fail a CI check on warnings, or `--json` to read the diagnostics programmatically.

For a live preview in your browser, run `d2 --watch hello.d2` and edit the file.

## D2 as a library

You can render diagrams from Go with `d2lib` or from JavaScript and TypeScript with
`@d2lang/d2`. To check source without rendering, call `d2compiler.Validate(path, reader, opts)`
in Go or `await d2.validate(source)` in JavaScript. Both return a report with source ranges and rule codes.

[Go examples](./docs/examples/lib) · [D2.js usage guide](./d2js/js/README.md#usage) · [Embedding SVGs](./docs/embedding-svg.md)

## AI agents

Coding agents can write, check, and render D2 diagrams with the D2 MCP server and agent skill.

- **MCP server**: run `d2 mcp`, or `uvx d2lang mcp` without installing D2. It is listed in the
  official MCP Registry as `io.github.d2lang/d2`. [Set up your client](https://d2lang.com/tour/mcp/)
- **Agent skill**: run `npx skills add d2lang/d2`. [Skill source](./skills/d2/SKILL.md)
- **Claude Code plugin**: install the skill and the MCP server together. The plugin starts the
  server with `uvx`, so it needs [uv](https://docs.astral.sh/uv/).

  ```
  /plugin marketplace add d2lang/d2
  /plugin install d2@d2lang
  ```

## Comparison

For a comparison against other popular text-to-diagram tools, see
[https://text-to-diagram.com](https://text-to-diagram.com).

## Contributing

D2 no longer accepts [external contributions](./docs/CONTRIBUTING.md).
[Bug reports and feature requests](https://github.com/d2lang/d2/issues) are still welcome.

Parser and editor authors can use the [structural grammar](./docs/grammar/structure.ebnf),
[lexical grammar](./docs/grammar/lexical.ebnf), and [conformance cases](./docs/grammar/testdata/).

D2 is an independent open-source project fiscally sponsored by Hack Club.
[Sponsor D2](https://d2lang.com/sponsor/)

## License

Open sourced under the Mozilla Public License 2.0. See [./LICENSE.txt](./LICENSE.txt).

## Related

If you'd like to use D2 in a new tool or share an integration you've built,
[start a discussion](https://github.com/d2lang/d2/discussions).

### Official plugins

- **Agent skill** — Install with `npx skills add d2lang/d2` (for Claude Code, Codex, Cursor, Copilot, Gemini CLI, and other Agent Skills clients). [Skill source](./skills/d2/SKILL.md)
- **VS Code** — Install [d2lang, the official D2 extension](https://marketplace.visualstudio.com/items?itemName=d2lang.d2lang). [Source code](https://github.com/d2lang/d2-vscode)
- **Vim extension**: [https://github.com/d2lang/d2-vim](https://github.com/d2lang/d2-vim)
- **Obsidian plugin**: [https://github.com/d2lang/d2-obsidian](https://github.com/d2lang/d2-obsidian)

### Community integrations

<a name="community-plugins"></a>

**Libraries and publishing**

- [Astro D2](https://astro-d2.vercel.app/getting-started/) — Render D2 code blocks in Astro or remark.
- [MkDocs D2](https://landmaj.github.io/mkdocs-d2-plugin/guide/usage/) — Embed D2 diagrams in MkDocs pages.
- [d2-python](https://github.com/h0rv/d2-python#coming-from-py-d2) — Build D2 source from typed Python. Includes a migration guide for py-d2.
- [VitePress D2](https://github.com/BadgerHobbs/vitepress-plugin-d2#readme) — Render D2 code blocks in VitePress.
- [mdBook D2](https://github.com/danieleades/mdbook-d2#readme) — Render D2 code blocks in mdBook.

**Editors and notes**

- [Zed](https://zed.dev/extensions/d2) — Add D2 language support in Zed.
- [JetBrains IDEs](https://plugins.jetbrains.com/plugin/29542-d2-diagram) — Edit, format, and preview D2 diagrams.
- [Emacs Org Babel](https://github.com/xcapaldi/ob-d2#readme) — Evaluate D2 source blocks in Org documents.
- [Logseq D2](https://github.com/b-yp/logseq-d2#readme) — Render D2 diagrams offline in Logseq using WebAssembly.

**Tools with D2 support**

- [dependency-cruiser](https://github.com/sverweij/dependency-cruiser/blob/main/doc/cli.md#d2) — Export JavaScript and TypeScript dependency graphs to D2.
- [LikeC4](https://likec4.dev/tooling/cli/#generate-mermaid-dot-d2-plantuml) — Export architecture views to D2.
- [Markdown Preview Enhanced](https://github.com/shd101wyy/markdown-preview-enhanced/blob/master/docs/diagrams.md#d2) — Preview D2 code blocks in Markdown using the local D2 CLI.
- [Kroki](https://docs.kroki.io/kroki/setup/configuration/#_d2) — Render D2 through an HTTP API. It also powers D2 previews in [GitLab instances with Kroki enabled](https://docs.gitlab.com/administration/integration/kroki/).
- [KubeDiagrams](https://github.com/philippemerle/KubeDiagrams#d2-diagram-generation) — Generate D2 diagrams from Kubernetes manifests and Helm charts.
- [Mark for Confluence](https://github.com/kovetskiy/mark#readme) — Publish Markdown with rendered D2 diagrams to Confluence.
- [Asciidoctor Diagram](https://docs.asciidoctor.org/diagram-extension/latest/diagram_types/d2/) — Render D2 blocks in AsciiDoc using the D2 CLI.

### Misc

- **Comparison site**: [https://github.com/d2lang/text-to-diagram-site](https://github.com/d2lang/text-to-diagram-site)
- **Playground**: [https://github.com/d2lang/d2-playground](https://github.com/d2lang/d2-playground)
- **Language docs**: [https://github.com/d2lang/d2-docs](https://github.com/d2lang/d2-docs)
- **Hosted icons**: [https://icons.d2lang.com](https://icons.d2lang.com)

## FAQ

- Does D2 collect telemetry?
  - No. The CLI can render a diagram offline using local assets. By default,
    it fetches remote images referenced by your diagram to include them in
    the output. For SVG, use `--bundle=false` to keep those images as links.
- Does D2 need a browser to run?
  - No, D2 can run entirely server-side.
- What's coming in the next release?
  - See [./ci/release/changelogs/next.md](./ci/release/changelogs/next.md).
- I have a question or need help.
  - The best way to get help is to ask on [D2 Discord](https://discord.gg/NF6X8K4eDq)
- I have a feature request, proposal, or bug report.
  - [Open a GitHub issue](https://github.com/d2lang/d2/issues).
- I have a private inquiry.
  - Please reach out at <alex@d2lang.com>.
