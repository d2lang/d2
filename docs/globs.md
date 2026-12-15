# Migrating glob rules to D2 1.0

## Selecting objects and creating children

A path containing a wildcard selects objects by their full path. D2 can
add properties to a match. Every object in the path must exist, even when
the final object name is literal.

```d2
*.api.style.fill: salmon
prod.api
qa.db
```

This colors `prod.api` and leaves `qa` with just its database. In D2 0.x,
the same rule also created `qa.api`. The rule works on either side of the
object declarations.

To give each top-level object an API, move the child declaration into
the body of the rule.

```d2
prod.api
qa.db
*: {
  api.style.fill: salmon
}
```

The same distinction applies to connections. With `prod.api` and `qa.db`,
`*.api -> *.db` creates one connection from `prod.api` to `qa.db`.
A literal endpoint still declares an object, so `*.api -> metrics`
can introduce `metrics`.

## Filtering by class properties

A filter can match a property supplied by a class. In this example,
`primary` and `backup` get a red stroke. The explicit shape on `cache`
overrides its class.

```d2
*: {
  &shape: cylinder
  style.stroke: red
}
primary.class: store
backup.shape: cylinder
cache: {class: store; shape: rectangle}
classes.store.shape: cylinder
```

For a list of classes, the last class that supplies a property wins.
Use `&class: store` to select members of the class regardless of their
shape. Use `&shape: cylinder` to select cylinders regardless of which
class supplied the shape.
