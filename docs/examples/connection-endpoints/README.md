# Connecting to a connection

Use an indexed connection anywhere you would put a shape at the end of a line. The original line keeps its label, arrowheads and index. In this example, the carrier's first scan triggers a charge.

```d2
packed -> transit: Carrier pickup
auth -> held: Capture
(packed -> transit)[0] -> (auth -> held)[0]: Charge buyer
```

[escrow.d2](escrow.d2) follows the shipment and the payment through delivery. The pink arrows connect the two changes of state. A hold can block pickup, and pickup sends an update to tracking.

![Shipment and payment with two connections between transitions](escrow.png)

The index starts at zero. It selects a connection, not a position along it. You can declare the connection before or after the branch. D2 prefers the middle of the line and spreads multiple branches along the route. An end without an arrow gets a solid dot. An arrow points at the line. Use `target-arrowhead.shape: circle` for a hollow junction.

## Try a new model on live traffic

[shadow.d2](shadow.d2) mirrors the exact inputs to the live model and copies its output for comparison. Only the live model can affect checkout. TALA positions every shape in this example.

![Checkout scoring with a parallel model and a comparison report](shadow.png)

## Follow one of two parallel downlinks

[downlink.d2](downlink.d2) has two links between the same satellite and station. The recorder listens to telemetry on `[0]`. The frame counter checks imagery on `[1]`. At the mission hub a branch carries time tags between the two streams.

![Parallel telemetry and imagery with separate instruments](downlink.png)

## Migrate a database while writes continue

[migration.d2](migration.d2) uses [named ports](../ports/) to route a snapshot and verification around the change stream. Two dashed arrows show when replay and verification can start.

![Copy, change stream and verification between two databases](migration.png)

## Monitor a concert mix

[audio.d2](audio.d2) taps the cables before and after the mixing desk. The in-ear console gets separate stage and playback feeds. A monitor compares the house and broadcast mixes.

![Live audio patch with recorders, meters and monitors](audio.png)

## Work on a shared translation catalog

[localization.d2](localization.d2) uses hollow circles for contributions and solid dots for consumers. Try adding another tool to the same connection. TALA makes room for it automatically.

![Six tools connected to the same translation catalog](localization.png)

## Render the examples

Run `d2 --layout=tala shadow.d2 shadow.svg` from this directory. The checkout and translation examples use automatic placement throughout. The other four pin the shapes with `top` and `left`. D2 routes all six diagrams, including the junctions. All assets are embedded in the sources.

A reference needs a numeric index and an existing connection between shapes or ports on the same board. Two references on the same branch must point at different connections. References to branches, sequence messages and legend entries are unsupported.
