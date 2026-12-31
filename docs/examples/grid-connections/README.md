# Grid connections

## Connect to cells from outside the grid

Name the cell at the end of a connection. Here, `Gateway -> *.API` connects the gateway to the API in each region. D2 can shift a grid with a single connection to line up its cell with the gateway.

![Four straight arrows connect the gateway to regional APIs](gateway.svg)

[View the source](gateway.d2)

The London grid puts its title below the cell to keep the arrow from above clear. To keep a title at the top, set `London.label.near: top-center`. The arrow can then bend around it.

## Leave room for labels

In a rectangular grid, D2 measures the captions on horizontal and vertical connections before routing. If a caption needs more room, D2 widens the gap it uses. Connections that skip a cell can go around the intervening boxes.

![Build and deploy jobs with hotfix and error links outside the grid](clearance.svg)

[View the source](clearance.d2)

The example uses ordinary connections. No routing setting is needed. The extra spacing applies to individual links between aligned rectangular cells. The layout engine retains control of special cases such as self-loops, parallel edges and table ports.

## Align connected panels

Place single-column grids side by side. Connect at least two distinct pairs of corresponding rows between neighbors. D2 uses the tallest cell in each row across the connected panels. In this example the first worker has four lines of text, and all eight connections stay level.

![Events, workers and outputs share row heights](shared-rows.svg)

[View the source](shared-rows.d2)

The same rule aligns columns in single-row grids stacked vertically. The panels need matching track counts, spacing and compatible headings. Cells inside a panel can also link to their neighbors. D2 keeps the sizes independent if links connect different row numbers, if only one pair of rows is linked, or if a link inside a panel skips a cell, repeats a pair or loops back to its own cell.
