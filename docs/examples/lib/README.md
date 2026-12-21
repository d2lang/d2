# D2 library examples

We have a few examples in this directory on how to use the D2 library to turn D2 scripts
into rendered svg diagrams and more.

Each example is runnable though does not include error handling for readability.

### [./1-d2lib](./1-d2lib)

A minimal example showing you how to compile the diagram `x -> y` into an svg.

### [./2-d2oracle](./2-d2oracle)

D2 is built to be hackable -- the language has an API built on top of it to make edits
programmatically.

Modifying the previous example, this example demonstrates how
[d2oracle](../../../d2oracle) can be used to create a new shape, style it programmatically
and then output the modified d2 script.

This makes it easy to build functionality on top of D2. Terrastruct uses the
[d2oracle](../../../d2oracle) API to implement editing of D2 from mouse actions in a
visual interface.

#### Editing a connection

Use `board.BoardPath()` and `edge.SourceID()` from the same compile. A board
path is a slice of names below the root, one per layer, scenario or step.
This example edits the first wire on the first step of a compiled graph.

```go
board := graph.Steps[0]
edge := board.Edges[0]
if id := edge.SourceID(); id != "" {
    graph, err = d2oracle.Set(graph, board.BoardPath(), id+".style.stroke", nil, new("red"))
}
```

`SourceIndex()` counts within the source family. After `(a -> b)[0]: null`,
the surviving edge can still be `(a -> b)[1]` even if `AbsID()` is
`(a -> b)[0]`. `SourceID()` also retains table columns, class members and
sequence scopes. Pass it to `GetEdge`, `Set` or `Delete`. If your code used
`GetEdge(graph, path, edge.AbsID())`, switch to `edge.SourceID()`. Both IDs
can be valid selectors for different connections. `Create` and arrow changes
through `Rename` return the new selector directly.

An empty selector means there is no independently
editable declaration, as with a lifeline or a variable-only connection.

Selectors are positional. Removing declarations or changing earlier imports can
renumber later edges. Look up the selector again in the updated graph. Use
`AbsID()` for matching connections in a render or animation.

### [./3-lowlevel](./3-lowlevel)

`d2lib` from the first example is just a wrapper around the lower level APIs. They
can be used directly and this example demonstrates such usage.

This shouldn't be necessary for most use cases.
