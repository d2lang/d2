# Combining shapes and layouts

A container’s `shape` draws its outline. Its `layout` controls the contents.
Each of these examples is a single D2 file. Render one with
`d2 --omit-version --pad 22 one-model.d2 one-model.svg`.

## One gateway, three hosts

[Open the source](hosts.d2). The load balancer sends requests to the three
web servers. Each API writes to shared storage in green and sends logs in
orange. The monitor also checks the database.

Add `Host D: {class: host; Web -> API}` after Host C. The four connections
that use `Host*` pick up the new host, and the hierarchy makes space for
its connections to the shared services.

![Three hosts share a cache, database and log collector](hosts.svg)

## One checkout, two views

[Open the source](one-model.d2). The calls live in `vars.checkout`. Both packages
expand the same variable. The hierarchy shows which services Orders calls.
The timeline shows that Orders reserves stock before it authorizes payment.
Swap those two lines to change the order in the timeline.

![Checkout dependencies beside the numbered sequence](one-model.svg)

## An event between two timelines

[Open the source](handoff.d2). The outer graph connects two packages with
`orders -> delivery: OrderPlaced`. Each package uses `layout: sequence` and
numbers its own messages starting at 1. The event belongs to the outer graph.

![Checkout sends OrderPlaced to Fulfillment](handoff.svg)

## What a cache hit saves

[Open the source](cache.d2). A grid map spans the read path across both columns.
The two traces inherit their layout and numbering from one class. A hit skips
the round trip to Origin. Keeping the idle actor visible makes the two paths
easy to compare.

![Shared read path above a warm cache hit and a cold cache miss](cache.svg)
