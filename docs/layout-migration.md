# Moving from Dagre to TALA

The release after v0.11.0 removes Dagre and makes TALA the built-in default.
A file with no engine selected will render with TALA. If you already select ELK,
you can keep that selection.

## Check how your diagrams will look

Save a Dagre rendering with D2 v0.11.0. If the source sets Dagre spacing
options, remove them after saving this reference. Then use the new D2 binary
to see the automatic TALA layout.

```sh
/path/to/d2-v0.11.0 --layout=dagre diagram.d2 before.svg
/path/to/new/d2 --layout=tala diagram.d2 after.svg
```

Compare node placement, edge routes and labels, canvas size, and any layouts that
depend on a particular reading order. For example, TALA may arrange a simple
chain horizontally. Add `direction: down` at the top of the file to request a
top-to-bottom layout. Check every board in a presentation and
review image snapshots and generated documentation. For an exact reproduction
of an old render, keep the original output or pin the D2 version used to make it.

## Check interactive and batch render times

TALA searches multiple deterministic layouts and selects the best result. Its
runtime can be substantially longer on long chains or graphs with nested
containers. Time your preview, CI, and batch-export workloads with your own
diagrams. If latency matters, compare ELK with `d2 --layout=elk diagram.d2`.
With TALA, `d2 --tala-seeds=1 diagram.d2` tries a single layout. Review the
resulting geometry before using that setting across a project.

## Update explicit selections

| Where you selected Dagre | What to change |
| --- | --- |
| CLI or CI | Remove `-l dagre` or `--layout=dagre`, or select `--layout=tala` or `--layout=elk`. |
| Environment | Unset `D2_LAYOUT=dagre` or set it to `tala` or `elk`. |
| Diagram source | Remove `vars.d2-config.layout-engine: dagre` or set it to `tala` or `elk`. Check imported configuration too. |
| Spacing | Remove `--dagre-nodesep`, `--dagre-edgesep`, and the corresponding keys under `vars.d2-config.data`. The engines use different spacing models. Run `d2 layout tala` or `d2 layout elk` for the available controls. |
| Go | Remove imports of `d2layouts/d2dagrelayout`. For the built-in default, call `d2lib.Compile` with no layout override. For low-level TALA layout and routing, use `d2layouts/d2talalayout`. |
| D2.js, server requests, editor settings | Remove a Dagre override to follow the diagram, or select TALA or ELK. Update the runtime bundled by your application before relying on the new default. |

D2 reports explicitly selected Dagre and retired source spacing options as errors.
The old `nodagre` build tag is no longer needed. ELK can still be omitted from
native builds using `noelk`.
