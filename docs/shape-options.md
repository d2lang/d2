# Shape options

An object’s `shape` can own a map of settings. The shape name selects which
options are available. For example, these two declarations configure the same
sequence diagram:

```d2
checkout: {
  shape: sequence-diagram {numbered: tinted; mirrored: true}
  buyer -> shop: Pay
}
```

```d2
checkout.shape: sequence-diagram
checkout.shape.numbered: tinted
checkout.shape.mirrored: true
checkout: {buyer -> shop: Pay}
```

Each sequence diagram can choose how to number messages and repeat actors.

| Shape | Option | Values | Default | Effect |
| --- | --- | --- | --- | --- |
| `sequence-diagram` | `numbered` | `paired`, `filled`, `tinted`, `inline`, `true`, `false` | `paired` | Number arrows in timeline order, skipping `--` waits. `true` selects `paired` and `false` hides numbers. |
| `sequence-diagram` | `mirrored` | `true`, `false` | `false` | Repeat the participant headers at the bottom. |
| `edge-group` | `branched` | `true`, `false` | `false` | Divide a frame into named alternatives. |
| `edge-group` | `numbered` | `true`, `false` | `false` | In a branched frame, start alternatives at the same step and add letters such as `2a` and `2b`. The diagram controls the number style. |

Other shapes use the same convention with different value types. An image
accepts `shape.src`, `shape.fit` and `shape.position`. A SQL table accepts an
ordered list of columns, such as `shape.primary-key: [tenant_id; project_id]`.
See the [image sizing example](examples/image-shape-options/diagram.d2) and
the [composite primary key example](examples/composite-primary-keys.d2).

Each shape defines its keys and accepted values. The compiler checks options
against the object’s resolved shape, including a shape supplied by a class.
A typo on a sequence diagram or message frame reports the available keys.
Shapes without declared options continue to use a scalar, such as
`shape: rectangle`. Existing settings such as `grid-rows` keep their own syntax.

Option names are local to the map. A child named `numbered` is an ordinary
object. A glob such as `*: {&shape.numbered: paired; style.stroke: blue}`
matches diagrams that declare `paired` or `true` and those that use the default.

For examples of branches, headers and message numbering, see
[Sequence diagrams v2](sequence-diagrams.md).
