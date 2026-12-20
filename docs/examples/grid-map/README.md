# Explicit grid placement

Set `layout: grid` and put one row of object IDs on each line of `map`. Repeat an ID to span cells. D2 sizes each row and column to fit its contents.

```d2
layout: grid {
  gap: 10
  map: |
    Web     Mobile   Kiosk   Logs
    API     API      API     Logs
    Orders  Billing  Search  Logs
    SQL     SQL      Cache   Logs
  |
}
```

[Stack source](stack.d2) includes the colors and text styles.

![API spans three columns, SQL spans two and Logs spans four rows](stack.svg)

Add a label anywhere in the same scope. The first column grows to fit it. API and SQL stretch with that column, and the others keep their widths.

```d2
Web: Merchant dashboard
```

[Dashboard source](dashboard.d2) imports the stack and adds just that label.

![The longer Web label widens the first column and the two bars crossing it](dashboard.svg)

## Shared services

Repeat a service's ID across a row to share it across columns. Connect to that ID as usual. Each simple arrow from a neighboring cell meets the service directly above or below that cell. The same rule works sideways for a service spanning rows.

```d2
layout: grid {
  map: |
    web      app        kiosk    sdk
    api      api        api      api
    orders   inventory  billing  tax
    stream   stream     stream   stream
    metrics  audit      alerts   reports
  |
}

web -> api -> orders -> stream -> metrics
app -> api -> inventory -> stream -> audit
kiosk -> api -> billing -> stream -> alerts
sdk -> api -> tax -> stream -> reports
```

[Shared service source](shared-service.d2) includes labels, spacing and colors.

![Four columns of arrows connect through one API gateway and one event stream](shared-service.svg)

## Placement rules

- Each nonblank line must have the same number of cells. Spaces and tabs separate cells. Run `d2 fmt` to align the columns.
- Repeat a name across columns, rows or both to fill a single rectangle. Use `_` for each empty cell. Quote `"_"` to name an object with a literal underscore.
- Use simple IDs or quote names such as `"us.east"`, `"New York"` and `"shape"`. Put labels, styles, nested diagrams and connections outside the block.
- Place every direct grid child in the map. A child can itself contain a grid.
- Set `gap`, `horizontal-gap` or `vertical-gap` inside `layout` to control spacing. For automatic placement, replace `map` with `rows` or `columns`, e.g. `layout: grid {columns: 3}`.
