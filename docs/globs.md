# Glob rules

## Selecting objects and creating children

A path containing a wildcard selects objects by their full path. D2 can
add properties to a match. Every object in the path must exist, even when
the final object name is literal.

```d2
*.api.style.fill: salmon
prod.api
qa.db
```

This colors `prod.api` and leaves `qa` with just its database. The rule
works on either side of the object declarations.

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

## Matching objects at any depth

Before an object name, `**.` matches zero or more levels of containers.
One rule gives all three questions a diamond shape, including
`Question1` at the top level.

```d2
classes.question.shape: diamond
**.Question*.class: question

Question1
survey.Question2
survey.details.Question3
```

If you previously wrote both `Question*.class: question` and
`**.Question*.class: question`, remove the first rule. Keep just the
recursive rule for connections too, since two declarations can create
parallel connections.

To require at least one container, use `*.**.Question*.class: question`.
To limit the search to `survey`, use `survey.**.Question*.class: question`.
That selects `Question2` and `Question3`.

A property after `**` still applies to the objects in scope.
For example, `**.style.fill: salmon` leaves the canvas background alone.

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

## Filtering connection endpoints

Match a source with `&src` and a destination with `&dst`. D2 compares
the full ID one segment at a time, ignoring case. Quoting or escaping
a dot keeps it in one segment. The same rules apply to `!&src` and `!&dst`.

```d2
API.East -> log
"API.East" -> archive

(** -> **)[*]: {
  &src: "api.east"
  style.stroke: blue
}
```

Only the connection to `archive` turns blue. Use `&src: api.east` to
select the nested source and color the connection to `log` instead.
