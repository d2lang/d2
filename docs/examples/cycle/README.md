# Cycles and hubs

Use `shape: cycle` when the order of peers matters or you want to put a shared service at the center. Each example selects TALA in the source. Run `d2 token-ring.d2 token-ring.svg` to render the first one. The [shape options guide](../../shape-options.md#cycles-and-hubs) covers the placement rules.

## Give two clients a short route to a token ring

In [token-ring.d2](token-ring.d2), the arrows on the rim show token order. Two clients connect to B and E. Change their targets to A and D to rotate the ring while preserving its clockwise order. To hold A on the left across both drawings, set `cluster.shape.start: left`.

![Two clients facing opposite members of a six-node token ring](token-ring.svg)

## Show every link in a five-member ensemble

In [ensemble.d2](ensemble.d2), the first chain connects five neighbors. The second adds the other five pairs. Together they show all ten peer links. The gaps where the diagonals cross distinguish them from junctions. The client reaches A directly.

![A client connected to one of five ZooKeeper peers with links between every pair](ensemble.svg)

## Fan out events to independent consumers

In [fanout.d2](fanout.d2), `center: bus` places the event bus at the center and `bus -> *` supplies the six spokes. Try removing the connection. The seven shapes stay in the same arrangement, with no implied connections between subscribers.

![An event bus publishing directly to six consumers](fanout.svg)

## Combine spokes, a partial ring and an observer

In [distribution.d2](distribution.d2), the origin sends to all six sites. Five links around the rim leave an opening for Deploy to reach the origin’s release port. The audit branch attaches to the link from IAD to FRA. Add `edge.SYD -> edge.SFO` to close the ring and see the crossing.

![A release arriving through the open side of a ring with a branch from a curved connection to Audit](distribution.svg)
