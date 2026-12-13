# Named ports

A port is an address on the boundary of a shape. An edge can end at that address from either side. The examples below use TALA and keep all their assets in the D2 source. See [shape options](../../shape-options.md#named-ports) for syntax and defaults.

## Follow a refund through two APIs

[payments-api.d2](payments-api.d2) starts with six public ports and eight external connections. Its first step opens the payments service. The next opens the ledger. The last follows a refund across four named ports, from the customer care tool to the returns service. The callers and event subscribers are declared only once.

![Payments API with its ledger open](payments-api.png)

Render the whole walkthrough or a single step.

```sh
d2 --animate-interval 2400 --animate-progress=false payments-api.d2 walkthrough.svg
d2 --target steps.journal payments-api.d2 ledger.svg
d2 --target steps.trace payments-api.d2 refund.svg
```

## Patch a synth voice

[synthesizer.d2](synthesizer.d2) uses eight modules and 35 named sockets. Orange cables carry audio, green cables carry control voltage, and pink cables carry gate signals. The module positions are fixed. D2 routes the cables between the selected sockets.

![Glass Pluck synthesizer with oscillator, filter, amplifier, delay and envelopes](synthesizer.png)

To change the oscillator waveform, connect `osc.sine` to `filter.in` in place of `osc.saw`. Move the `audio` class to the sine output and the `empty` class to the saw output so the socket colors match the patch.

## Move a physical cable

[fabric.d2](fabric.d2) connects three leaf switches to two spines. Each leaf has two links to each spine. The four outlined ports are spares. To reroute one uplink, change `spineA.A02 -- compute.49` to `spineA.A01 -- compute.49` and swap the `a` and `spare` classes on the two spine ports. Both sockets stay on the same side in declaration order.

![Redundant 100 GbE fabric with twelve cables and four spare ports](fabric.png)

## Decide whether to promote a canary

[canary.d2](canary.d2) sends 5% of requests to a new release. Invisible ports give the canary three independent attachment points for deployment, traffic and metrics. The monitoring decision has two labeled exits. The traffic split, observation window and threshold are illustrative.

![Canary rollout showing the traffic split and separate promotion and rollback exits](canary.png)

## Smaller starting points

- [Payments](payments.d2) shows two callers and a shared output.
- [Orders](orders.d2) continues a connection inside a service.
- [Switches](switches.d2) uses fixed port positions and crossed cables.
- [Decision](decision.d2) anchors labeled edges to two corners of a diamond.
