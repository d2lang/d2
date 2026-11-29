# Shape options

An object’s `shape` can own a map of settings. The shape name selects which
options are available. For example, these two declarations configure the same
sequence diagram:

```d2
checkout: {
  shape: sequence-diagram {numbered: true; mirrored: true}
  buyer -> shop: Pay
}
```

```d2
checkout.shape: sequence-diagram
checkout.shape.numbered: true
checkout.shape.mirrored: true
checkout: {buyer -> shop: Pay}
```

| Shape | Option | Values | Default | Effect |
| --- | --- | --- | --- | --- |
| `sequence-diagram` | `numbered` | `true`, `false` | `false` | Number messages in timeline order. |
| `sequence-diagram` | `mirrored` | `true`, `false` | `false` | Repeat the participant headers at the bottom. |
| `edge-group` | `branched` | `true`, `false` | `false` | Divide a frame into named alternatives. |

Each shape opts in by declaring its keys, accepted values and defaults. The
compiler checks options against the object’s resolved shape, including a shape
supplied by a class. A typo on a registered shape reports the available keys.
Shapes without declared options continue to use a scalar, such as
`shape: rectangle`. Existing settings such as `grid-rows` keep their own syntax.

Option names are local to the map. A child named `numbered` is an ordinary
object. A glob such as `*: {&shape.numbered: false; style.stroke: blue}` can
match sequence diagrams that omit the option because its declared default is
`false`.

For examples of branches, headers and message numbering, see
[Sequence diagrams v2](sequence-diagrams.md).
