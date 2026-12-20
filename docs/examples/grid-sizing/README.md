# D2 grids

## Share a service across rows

Repeat `Logs` in the map to span three rows. The `_` above it leaves the
client row empty on the right. To move the log collector, edit the map.
The connections follow.

![Web and Mobile share an API. The API, Billing and DB send logs to the same service.](platform.svg)

[D2 source](platform.d2) · [SVG](platform.svg)

## Align nested grids

Each stage gets its own row. The five indexing steps set the width of the
pipeline. By default the shorter rows fill the same frame. Add `widths: fit`
to `*.layout` to center the steps, or `widths: equal` to give every step in
a row the same width.

![A five-step index feeds a two-step retrieval stage and a three-step answer stage.](retrieval.svg)

[D2 source](retrieval.d2) · [SVG](retrieval.svg)

## Draw a packet header to scale

`widths: 1 1 2 4` divides the row into eight shares. A 16-bit field takes
half of a 32-bit row. Try `widths: equal` to see it shrink to a quarter.

![The version, type, flags and length fields occupy four, four, eight and sixteen bits.](envelope.svg)

[D2 source](envelope.d2) · [SVG](envelope.svg)

## Fit badges inside a table

`widths: fit 2 1` sizes the first column to the region names and gives the
service twice the space of the status. The two `tag*` rules keep the badges
compact. Change `gap` to spread out the cells while keeping `padding` at 20.

![A checkout rollout with three equal-height rows and centered deployment badges.](rollout.svg)

[D2 source](rollout.d2) · [SVG](rollout.svg)

To reproduce any of these SVGs, run this command with the corresponding file names.

```sh
d2 --layout tala --pad 16 --omit-version platform.d2 platform.svg
```
