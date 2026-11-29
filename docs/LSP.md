# D2 language server

`d2 lsp` runs a Language Server Protocol server on stdin and stdout. It needs no configuration.

The server provides diagnostics as you type, formatting, completion, hover, document outline, folding, color pickers, and links for imports and URLs. Go to definition, find references, and shape rename follow imports, including unsaved changes in open files.

Editors receive the same default source warnings as `d2 validate`. For example, `a -> b: {width: 6}` produces warning `inapplicable-edge-attribute`. Changing `width` to `style.stroke-width` clears it. Each warning includes its rule code and the range to highlight. An error elsewhere in the file can appear alongside an independently confirmed warning.

Pass an optional `initializationOptions` object when starting the language server. Its `warn` array adds either or both checks to the defaults. `unmatched-glob` reports style selectors that match nothing. `overwritten-style` reports a literal style assignment that the following assignment replaces. Its optional `layout` setting (`dagre`, `elk`, or `tala`) overrides the diagram’s layout engine for warning checks.

```json
{
  "initializationOptions": {
    "warn": ["unmatched-glob", "overwritten-style"],
    "layout": "dagre"
  }
}
```

## Visual Studio Code

Install [d2lang, the official D2 extension](https://marketplace.visualstudio.com/items?itemName=d2lang.d2lang), from the Marketplace or with this command.

```sh
code --install-extension d2lang.d2lang
```

Open a `.d2` file to start the server. The extension uses the `d2` executable on your `PATH`, which must support `d2 lsp`. To use a different build, set `D2.execPath` to its executable path in VS Code.

## Neovim (0.11 or later)

```lua
vim.filetype.add({ extension = { d2 = "d2" } })
vim.lsp.config("d2", {
  cmd = { "d2", "lsp" },
  filetypes = { "d2" },
  root_markers = { ".git" },
  flags = { debounce_text_changes = 0 },
})
vim.lsp.enable("d2")
```

Sending changes immediately keeps cross-file renames in sync when you switch between unsaved buffers. The server already debounces diagnostics.

## Helix

In `languages.toml`:

```toml
[language-server.d2]
command = "d2"
args = ["lsp"]

[[language]]
name = "d2"
scope = "source.d2"
file-types = ["d2"]
comment-token = "#"
language-servers = ["d2"]
```

## Any other editor

Point the editor's LSP client at the command `d2` with the argument `lsp`, for files ending in `.d2`. The server speaks LSP 3.17 over stdio with UTF-16 positions.

## Claude Code

In a plugin's `.lsp.json`:

```json
{
  "d2": {
    "command": "d2",
    "args": ["lsp"],
    "extensionToLanguage": { ".d2": "d2" }
  }
}
```

## Limits

- Go to definition and find references work on shapes and connections. Rename is available for shapes. Class names and variable substitutions support go to definition.
- References and rename cover open documents and the files they import. Open the diagrams that use a shared file before renaming one of its shapes.
- Open an imported file to see warnings on its own declarations. Each open file is also checked as a standalone diagram, so it may show errors that do not occur when it is imported.
- Renaming a shape that has no label also changes the text shown on it, because the name is the label.
- Files larger than 2 MiB receive an informational diagnostic. Language features resume when the file is within that limit.
- Shape rename updates literal `near` paths. The server reports a conflict if a placement uses a variable, a shared value resolves to different targets on different boards, or the new name would turn a placement constant such as `top-left` into a shape reference.
- Rename can also report a conflict when a related file has a syntax error, a selective import uses the name, or the server cannot resolve the name inside a removed or suspended shape or connection. The diagnostic or rename message identifies what needs attention.
