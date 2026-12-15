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

## Send measurements and commands in opposite directions

[sonar.d2](sonar.d2) connects a sonar head, receiver, beamformer and survey console. Measurements travel to the right. Commands and clock signals travel back to the left. Follow `nav.sector -> beam.sector` to see the console tell the beamformer which sector to scan.

The source sets the side of each port and leaves the box positions and diagram direction open. TALA lines up the four stages because each pair of neighboring port rows faces the other in the same order.

![Four sonar stages with eighteen straight connections carrying data and return signals](sonar.png)

To record a copy of the samples, add this line to `sonar.d2`.

```d2
(receiver.raw -> beam.raw)[0] -> Recorder: copy
```

The branch starts on the wire between the receiver and beamformer. TALA places the recorder above the wire and keeps all 18 connections between the four stages straight.

![A recorder connected to the samples wire above the sonar pipeline](sonar-recorder.png)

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

## Follow a live broadcast

[broadcast.d2](broadcast.d2) patches six cameras to a vision mixer and a replay server. Follow camera 2 into the router. Its live output ends at `vision.cam2` and its isolated recording goes to `replays.iso2`. The score graphic uses separate fill and key signals.

![Matchday control room with six live feeds, six isolated recordings and two audio mixes](broadcast.png)

## Cross a chip boundary

[silicon.d2](silicon.d2) shows a stereo camera with two image sensors. The left camera connects to `s2.camL` from outside the processor. Inside, that same port feeds the left image processor. Frame sync travels in the opposite direction through a different port.

![Two sensors, a stereo processor and shared frame memory](silicon.png)

## Trace a field through a payout

[lineage.d2](lineage.d2) computes a sample weekly settlement in cents. The bank transfer, seller statement and reconciliation all consume `ledger.net`. Pick a different field on the same side of the ledger to trace refunds or fees separately.

## Look inside D2

[anatomy.d2](anatomy.d2) follows one diagram through compilation, layout and SVG rendering. The orange connections show how the router gets the pins and wires back after TALA places the boxes.

All four drawings set component positions with `left` and `top`. The ports and wire paths are laid out by D2. The illustrations are embedded in each source file.
