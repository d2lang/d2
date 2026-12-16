# Sizing D2 grids

Start with [the retrieval pipeline](#retrieval-pipeline) to see how rows fill a shared frame automatically. For a grid with precise proportions, see [the packet header](#packet-header). All the examples use the measured space their labels need. None sets a pixel width or height.

Each example includes a standalone D2 file and the corresponding SVG. To reproduce the first diagram, run this from the directory containing the source.

```sh
d2 --layout tala --pad 12 --omit-version platform.d2 platform.svg
```

[Shared telemetry](#shared-telemetry) · [Retrieval pipeline](#retrieval-pipeline) · [Order processing](#order-processing) · [Regional failover](#regional-failover) · [Observability](#observability) · [Token refresh](#token-refresh) · [Data pipelines](#data-pipelines) · [Webhook retries](#webhook-retries) · [Order schema](#order-schema) · [Release gates](#release-gates) · [Release timeline](#release-timeline) · [Node memory](#node-memory) · [Broker replicas](#broker-replicas) · [Packet header](#packet-header)

## Shared telemetry

Five clients, two gateways, four services and three stores line up beside a single telemetry panel. Repeating `telemetry` in the map spans all four layers. `widths: 4 1` reserves a fifth of the usable width for it. Each layer divides its own space independently.

![One telemetry service for the whole stack](platform.svg)

[D2 source](platform.d2) · [SVG](platform.svg)

## Retrieval pipeline

Index documents, retrieve permitted passages and check the citations before presenting an answer. The source needs only `rows: 1` on each path. The shorter paths share their spare width among flexible boxes. Switch to `fit` to center each path as a group.

![From a document to a cited answer](retrieval.svg)

[D2 source](retrieval.d2) · [SVG](retrieval.svg)

## Order processing

Postgres commits each order and its outbox entry together. A relay publishes to Kafka, which feeds Redis and four downstream consumers. The gateway and event log each span four columns. `widths: equal` gives the command and query sides the same space, even though their labels differ.

![Write an order, then build the read model](orders.svg)

[D2 source](orders.d2) · [SVG](orders.svg)

## Regional failover

The active region ships its write-ahead log and copies snapshots west. The standby accepts writes only after promotion. Each region reuses the same grid class. `padding: 18` sets the inner margin independently of the space between zones and the longer links between regions.

![Fail over to a warm standby](failover.svg)

[D2 source](failover.d2) · [SVG](failover.svg)

## Observability

Read across to trace the collection, retention and use of traces, metrics, logs and deployment events. Matching links align rows across all four panels, including the taller sampling rule. `widths: 2 3 2 2` gives the collectors more room for their processing steps.

![Follow four signals to the on-call team](signals.svg)

[D2 source](signals.d2) · [SVG](signals.svg)

## Token refresh

The app refreshes an expired token, replaces the token pair and retries the original read once. A two-entry list supplies both columns. `widths: 2 1` gives the sequence twice the room of the notes. `heights: equal` spreads the five rules across the available height.

![Keep a sequence beside its client rules](session.svg)

[D2 source](session.d2) · [SVG](session.svg)

## Data pipelines

Clickstream, settlement files and profile changes arrive on different schedules. Rejected profile updates branch to quarantine. `heights: fit 1 1 1 fit` keeps the header and exception path compact. Two `_` cells leave room under the healthy feeds.

![Track three feeds through validation](warehouse.svg)

[D2 source](warehouse.d2) · [SVG](warehouse.svg)

## Webhook retries

A leased webhook ends in an acknowledgement, a delayed retry or a dead letter for operator review. A three-column map leaves two holes under the retry loop. `height: fit` protects the queue shapes and the decision diamond when a row grows.

![Retry a failed delivery without losing it](retries.svg)

[D2 source](retries.d2) · [SVG](retries.svg)

## Order schema

Six SQL tables describe orders, buyers, line items, products, charges and refunds. Each arrow starts at the referencing column. `*.height: fit` keeps each table at its measured height inside the two grid rows. Compare the row spacing in Customers and Orders after removing that one line.

![Connect foreign keys to the right rows](ledger.svg)

[D2 source](ledger.d2) · [SVG](ledger.svg)

## Release gates

The Asia canary exceeds its error threshold. The action spans four columns while the release gates stay compact. `widths: fit 2 1 1 1` sizes the region column to its names. Two globs, `tag*.width: fit` and `tag*.height: fit`, center only the status badges.

![Read a canary rollout at a glance](rollout.svg)

[D2 source](rollout.d2) · [SVG](rollout.svg)

## Release timeline

Builds, tests and policy checks run in parallel. Staging begins when the image is ready. The canary waits for all checks. In `widths: fit 2 3 4 3 2` the first column fits the job labels. Each share is a minute. A seven-minute test spans the four- and three-minute intervals with no gap.

![Show concurrency in a 14-minute release](deployment.svg)

[D2 source](deployment.d2) · [SVG](deployment.svg)

## Node memory

API, batch and search nodes use different allocations. The remaining headroom starts at 2 GiB on each node. Each vertical share is 2 GiB. Repeating `runner` over rows with weights 2, 1 and 2 makes a 10 GiB reservation. Increase the final share to add headroom on every node.

![Compare memory reservations by node](capacity.svg)

[D2 source](capacity.d2) · [SVG](capacity.svg)

## Broker replicas

Each column is a broker. Read across a partition to find its leader, followers and any replication lag. `flow: column` keeps the source grouped by broker. `heights: fit 1 1 1 1` sets the row count and reserves a smaller header above four equally tall partitions.

![Locate a lagging replica across zones](partitions.svg)

[D2 source](partitions.d2) · [SVG](partitions.svg)

## Packet header

This 16-byte telemetry header uses one row per 32-bit word. The first word contains four fields of different lengths. `widths: fit 1 1 2 4` gives the offset column its natural width and divides the rest by bit count. Multiply all four weights by the same number and the geometry stays identical.

![Draw a binary header to scale](envelope.svg)

[D2 source](envelope.d2) · [SVG](envelope.svg)
