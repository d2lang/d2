# Sequence diagrams v2

Use `layout: sequence` for new sequence diagrams. The old
`shape: sequence_diagram` still compiles and renders with the original
sequence rules. It emits a deprecation warning ahead of the planned cutover
in D2 1.0. See [Migrating an existing diagram](#migrating-an-existing-diagram).

Actors normally appear across the top. Messages and actor events follow their
source order down the diagram. Actors do not need to be declared before messages refer
to them. Declare actors first when you want to choose their order or appearance.

## Example

The [light example](examples/sequence-v2/diagram.d2) gives the Outcome frame
a blue fill and caption. The [dark example](examples/sequence-v2/diagram-dark.d2)
imports the same timeline and resets those two fills to use theme 200’s colors.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="examples/sequence-v2/diagram-dark.svg">
  <img src="examples/sequence-v2/diagram.svg" alt="Client, API and Database sequence with Found and Missing branches in the Outcome frame">
</picture>

The following example also demonstrates an event and messages that share a row.
Save it as `sequence.d2` and run `d2 sequence.d2 sequence.svg`:

```d2
layout: sequence {
  mirrored: true
  numbered: paired
  horizontal-gap: 120
  vertical-gap: 56
}

client: Client {shape: person}
service: Service {
  shape: actor-group
  api: API
  db: Database {shape: cylinder}
}

request: Request {
  shape: edge-group
  client -> service.api.work: GET /items {vertical-gap: 0}
  service.api.work -> service.db: Read items
  service.db -> service.api.work: Items
}
service.api.work: Query {label.near: top-left}
service.api.work -> client: 200 OK

client.note: Response received {shape: page}
client.done: Complete {shape: diamond}
client.again: {shape: actor}
client -> service.api: Next request
```

`service` groups two actors. `request` groups messages and may introduce actors
or spans through its connections. `service.api.work` is a labeled activation
span. The note and diamond are events on the client's timeline. `client.again`
repeats the client actor partway down, and `layout.mirrored` repeats the actors
still present at the bottom.

## Actors and actor groups

A top-level object positioned with a constant `near` (for example, a diagram title) sits outside the timeline. A top-level `actor-group` groups participants, an `edge-group` frames messages, and a `sequence-diagram-checkpoint` repeats the participant headers. Other top-level objects are actors and can use ordinary labels, shapes, and styles.

Setting `Cache.style.opacity: 0` hides both the header and its lifeline
while keeping the lane in place. Use `Cache: suspend` to remove the lane
and its messages. A frame’s opacity also applies to its branch dividers.

Use `Shop.tooltip.near: center-right` to keep a tooltip visible beside
Shop. D2 leaves room for pinned tooltips on headers and timeline events
when spacing actors and messages.

Use `shape: actor-group` to show which actors belong together on one timeline.
In the [payment example](examples/sequence-v2/payment-groups.d2), PayCo sends
the webhook to Shop's Orders service (4) before Checkout saves the payment ID
(5). Keeping both systems in view makes the race easy to spot.

![Shop receives PayCo's webhook before it saves the payment ID](examples/sequence-v2/payment-groups.svg)

Refer to members by their full names, as in `PayCo.Events -> Shop.Orders`.
Groups can nest. Give each group its own `shape: actor-group`.

The title uses the full width of the group. It adds space only if it needs
more room than the actors and messages already occupy. Groups use a bold
title and a borderless theme fill by default. Set `style.stroke-width: 2`
for an outline or `style.bold: false` for a regular-weight title.
Neighboring groups at the same level align their default headings even
when one contains a taller actor. Use `label.near: bottom-center` to put a
group name below the participants, including any mirrored headers.

On both actor groups and message groups, `icon` puts a small icon next to
the title. For example, add `icon: ./shop.svg` inside the Shop group.
An icon without a title sits above the contents. Set `icon.near` to place
the icon independently.

## Message groups

Use `shape: edge-group` to put a box and label around a sequence of messages:

```d2
layout: sequence
handshake: {
  shape: edge-group
  alice -> bob: Hello
  bob -> alice: Welcome
}
```

This creates the actors `alice` and `bob` without separate declarations. Message
groups do not add a namespace to their message endpoints. Groups can nest; mark
each nested message group with `shape: edge-group` too. Keep each frame’s
timeline items together. A reopened group can add a message while the group is
still consecutive. After an outside item, it can still edit an earlier message.
The frame covers its participants. If its title needs more room, D2 widens
the frame around them and makes space between neighboring lifelines so
the frame stays clear of unrelated actors.
The title takes space on the side you choose. For example, use
`label.near: bottom-center` to put it under the last message inside the
frame or `label.near: outside-bottom-center` to put it before the next
message outside the frame.

Indexed message overrides still use the group that defines the message. For
example, `handshake.(alice -> bob)[0].style.stroke: blue` styles the first message
in `handshake`. Inside that group, use `(alice -> bob)[0].style.stroke: blue`.
An exported message ID is also its D2 source address. The first `alice -> bob`
in `handshake` has ID `handshake.(alice -> bob)[0]`. The first such message
outside the frame has ID `(alice -> bob)[0]`. Inserting another message in
`handshake` preserves the root message’s ID. Deleting a message leaves
the others at their original indexes. If you delete `[0]` and keep `[1]`,
the next message with those endpoints and direction gets `[2]`. Visible
step numbers still start at 1 and skip waits.

Deleting or suspending the only message to `Worker.job` also removes the
activation that the message created. Declare `Worker.job` separately to keep
the bar. A reply or a nested event also keeps it on the timeline.

If the only mention of an actor is a message to `Worker.create`, removing
that message removes the actor too. Declare `Worker` separately to keep
its lane visible even when the creation message is suspended.

Suspending or deleting a frame hides the messages and notes it declares,
including those that refer to a participant outside the frame with `_`.
Other occurrences of the same imported frame keep their own contents.

If a scenario sets `Cloud: suspend`, D2 hides Cloud and its messages
throughout that sequence, including inside frames and branches. Other
participants and their messages stay visible. Use `Cloud: unsuspend`
to bring the participant back in a later step.

To style every reply to App, including replies from activations such as
`API.work` inside frames, write `(** -> App)[*].style.stroke-dash: 4` at
the diagram level. Use `*` for a single path component and `**` for a
path that can include multiple components.

A rule like `**.shape: oval` gives the actors oval headers. In a message
such as `Shop -> Bank.job: Charge`, the implicit `Bank.job` still opens an
activation. The same rule lets `Worker.create` and `Worker.delete` start
and end the worker’s lifeline.

An imported group keeps its place in the timeline. Save the following
group as `attempt.d2`.

```d2
shape: edge-group
Client -> API: Upload
API -> Client: Timeout {style.stroke-dash: 3}
```

In the importing file, the status check appears between attempts. The
override changes only the second reply.

```d2
layout: sequence
First: @attempt
Client -> API: Check status
Second: @attempt
Second.(API -> Client)[0].label: Stored
```

Each imported frame also owns its notes and events. Add
`API.log: Save attempt {shape: page}` to `attempt.d2`, then set
`Second.API.log.label: Save retry` in the importing diagram. The first
page still says **Save attempt**. Both attempts use the same API lifeline.
A named activation such as `API.work` can still span both frames.

For a group assigned from a map variable such as `handshake: ${template}`,
D2 resolves indexed message styles before expanding the variable. Put the
style in the template, or import the group from a D2 file when each instance
needs its own indexed override.

### Slanted messages

Set `height` on a one-way message to draw its arrowhead below its tail.
The value is the vertical distance in pixels from sending to receiving.
The caption stays level. In this [payment example](examples/sequence-v2/height.d2),
the request and reply each descend 24 pixels.

```d2
layout: sequence
Shop -> Bank: Authorize $80 {height: 24}
Bank -> Shop: Approved {height: 24; style.stroke-dash: 3}
```

![Payment request and reply slanting down between the Shop and Bank activations](examples/sequence-v2/height.svg)

`Shop <- Bank: Approved {height: 24}` also places the arrowhead at Shop,
24 pixels below Bank. Use a non-negative integer. Omit `height` or set it
to `0` for a horizontal message. Self-calls, `--` and `<->` keep their
usual geometry.

An explicit gap starts at receipt. For example, `a -> b: Send {height: 24; vertical-gap: 0}`
followed by `b -> c: Forward` puts the start of Forward at the tip of Send.
A reply from that same endpoint can also leave immediately. Use
`b -> a: ACK` for a horizontal reply or `b -> a: Reply {height: 24}` for
a slanted one. D2 puts the reply caption below the turn by default.
Two horizontal messages still cannot share a wire.
Use `vertical-gap` alone to change the space after a horizontal message.

### Overlapping deliveries

A negative `vertical-gap` starts the next item while a message is in
flight. In this [example](examples/sequence-v2/race.d2), the origin
sends first. The cached copy arrives first and the app acknowledges it
immediately.

```d2
layout: sequence
Origin
App
CDN

App -> Origin: Fetch {vertical-gap: 0}
App -> CDN: Fetch
Origin -> App: Fresh data {height: 160; vertical-gap: -100}
CDN -> App: Cached copy {height: 40; vertical-gap: 0}
App -> CDN: ACK {style.stroke-dash: 3}
App -> Origin: ACK {style.stroke-dash: 3}
```

![The CDN sends second and gets an acknowledgement before the origin response arrives](examples/sequence-v2/race.svg)

The CDN sends 100 pixels before the first arrival. Its message takes 40
pixels, so it arrives 60 pixels ahead. Numbers follow send order. Omit
the gap to let the next step wait for all outstanding deliveries.

Use a negative gap only on a one-way message between different actors
with a positive `height`. For a height of 160, the smallest allowed gap
is `-160`, which starts both messages together. Keep overlapping items
in the same frame and branch. Messages can meet at a participant.
Use separate lane segments for concurrent routes with different endpoints.
The ASCII and Unicode renderers keep earlier and later arrivals at the
same participant on distinct rows, even for small differences in timing.

### Pipelined messages

Send multiple parts between the same two endpoints by starting each part
before the previous one arrives. In this [upload](examples/sequence-v2/pipeline.d2),
each part travels 120 pixels and the next leaves 46 pixels before receipt.
The three sends are 74 pixels apart. Store replies after Part C arrives.

```d2
layout: sequence {horizontal-gap: 168}
App -> Store: Part A {height: 120; vertical-gap: -46}
App -> Store: Part B {height: 120; vertical-gap: -46}
App -> Store: Part C {height: 120}
Store -> App: Saved {style.stroke-dash: 3}
```

![Three overlapping diagonal messages from App to Store, followed by a single Saved reply](examples/sequence-v2/pipeline.svg)

Use the same sender and receiver for every part, down to the activation
name. Give each part a distinct send time and a distinct arrival time.

### Out-of-order delivery

A later message can arrive first on the same route. In this
[example](examples/sequence-v2/overtaking.d2), Part B leaves 60 pixels
after Part A (`160 - 100`). It travels 40 pixels, so it arrives at 100,
60 pixels ahead of Part A. Store waits for both before replying.

```d2
layout: sequence {horizontal-gap: 192}
App -> Store: Part A {height: 160; vertical-gap: -100}
App -> Store: Part B {height: 40; style.stroke: "#008363"}
Store -> App: Both received {style.stroke-dash: 3}
```

![Part B crosses Part A and reaches Store first. The reply follows both arrivals.](examples/sequence-v2/overtaking.svg)

Leave off Part B's `height` for an immediate delivery. Numbers still
follow send order. D2 can move automatic captions or widen the space
between actors to keep the crossing clear. If the arrowheads touch,
increase the time between arrivals.

### Events during delivery

A local event can occur while a message is traveling. In this
[timeout](examples/sequence-v2/timeout.d2), the client gives up halfway
through the return trip. It discards the result after delivery.

```d2
layout: sequence {horizontal-gap: 72}
Client -> Server: Fetch
Server -> Client: Result {height: 180; vertical-gap: -90}
Client.limit: Timeout {shape: diamond}
Client -> Client: Discard
```

![The client times out before receiving the result](examples/sequence-v2/timeout.svg)

D2 tries the other side of the slanted arrow when its caption would
otherwise push lanes apart to clear a single event. A plain circular
event only needs clearance to its rim. Neither adjustment changes the
send or arrival time. Set `label.near` to fix the caption position.
If the event
would cover the arrowhead, leave more time between the event and the
delivery. A self-call advances time by its full height, including any
extra space needed for an inline label or labels on the arrowheads.

### Crossed messages

Two participants can send messages before either receives the other’s
message. In this [order](examples/sequence-v2/crossing.d2), the buyer
cancels 80 pixels before seeing the shipping confirmation.

```d2
layout: sequence {horizontal-gap: 156}
Buyer -> Store: Order
Store -> Buyer: Shipped {height: 120; vertical-gap: -80}
Buyer -> Store: Cancel {height: 120}
Store -> Buyer: Too late {style.stroke-dash: 3}
```

![Shipped and Cancel cross between Store and Buyer](examples/sequence-v2/crossing.svg)

Use opposite directions between the same endpoints, including activation
names. Give both messages a positive height. Use distinct send times and
distinct arrival times. A flat reply can leave as soon as its request arrives.

### Lost messages

To show a response that never reached the client, put a cross on the
receiving end and set the distance from the sender in pixels.

```d2
layout: sequence
Client -> Server: Place order
Server -> Client: 201 {
  style.stroke-dash: 3
  target-arrowhead.shape: cross
  width: 90
}
Client -- Client: Timeout
Client -> Server: Retry
Server -> Client: Already saved
```

![A lost 201 response followed by a timeout and retry](examples/sequence-v2/lost-reply.svg)

The distance is horizontal, even on a slant. For `Client <- Server` use
`source-arrowhead.shape: cross`. If the label needs more room or the cross
would land on a lifeline, D2 adjusts the distance and warns during layout.
Omit `width` to put the cross at the receiving actor. Only a one-way
message between different actors can stop in transit. Both actors keep
their lifelines and the connection keeps its intended destination.

A lost message cannot start or end a lifeline. To show a lost stop request,
use `API -> Worker: Stop {target-arrowhead.shape: cross; width: 92}`.
If the request arrived, use `API -> Worker.delete: Stop`. Combining the
two keeps the lifetime event and produces a warning about the ignored width.

### Self-calls

`Worker -> Worker.audit: Inspect` and `Worker.audit <- Worker: Inspect`
draw the same loop. Time runs down the page, so the arrow enters the
audit activation on the lower leg. Use `source-arrowhead` and
`target-arrowhead` to label the two ends. The loop grows to fit both labels.
If you add an icon, D2 keeps it beside the step number and caption on the
upper leg. Use `label.near: outside-bottom-center` to place them below the loop.
A tall caption above or below the loop takes up space only on that side.
The next actor needs to clear the bend and anything that extends beyond it.

Self-calls normally bend to the right. When `--sequence-width` would
force line breaks or leave the diagram too wide, D2 can turn the final
actor’s loop to the left. It does so only if the loop clears the other
messages and shapes and improves the fit. A self-deletion keeps its
usual direction.
A caption that already fits over the loop adds no further horizontal gap.

```d2
layout: sequence
API -> API.auth: Validate token {source-arrowhead: raw; target-arrowhead: valid}
API.auth -> Store: Read profile
```

### Parallel messages and waits

Use an ordinary `edge-group` to frame related work. Its title is free text.
A zero gap places the following message on the same row. In this example
Stock replies while Risk waits, then Checkout confirms the order below the
frame. D2 leaves the join point implicit and adds no footer.

```d2
layout: sequence
Stock
Checkout
Risk

In parallel: {
  shape: edge-group
  Checkout -> Stock: Check stock {vertical-gap: 0}
  Checkout -> Risk: Check risk
  Checkout -- Risk: Wait 2 seconds {vertical-gap: 0}
  Stock -> Checkout: In stock {style.stroke-dash: 3}
  Risk -> Checkout: Approved {style.stroke-dash: 3}
}

Checkout -> Checkout: Confirm order
```

An undirected connection such as `shop -- bank: Wait 2 seconds` draws a
dotted separator between the two endpoints. The caption is centered on the
line, with room to move aside for an active bar. Only the `--` operator
selects this style. Use any caption, such as `Next morning`, or omit it.
The text does not change the duration or spacing of the row. A wait never
gets a number or advances the counter, even with a custom style or an empty label.

For a pause on just one lifeline, use the same actor at both ends.
If you add an icon, D2 centers the icon and caption together on the lifeline.
When two operations on the same actor overlap, name the one that pauses.
For example, `API.pay -- API.pay: Wait 2s` puts the wait beside the Pay
bar while Refund continues. Use `API -- API` to pause the whole actor.

In this [report example](examples/sequence-v2/local-wait.d2), the app
waits while the service builds the report. The two actions share one
row. Only the self-call gets a number.

```d2
layout: sequence
App -> Service: Request report
Service -> App: Pending {style.stroke-dash: 3}

App -- App: Retry in 5s {vertical-gap: 0}
Service -> Service: Build report {icon.shape: diamond}

App -> Service: Get report
Service -> App: Ready {style.stroke-dash: 3}
```

![A short wait on App shares a row with step 3 on Service](examples/sequence-v2/local-wait.svg)

The defaults are `style.stroke-dash: 2`, `style.stroke-width: 1`,
`style.font-size: 16` and `style.bold: true`. Explicit settings, classes and
globs can override each one. Set `label.near` to fix the caption position.
On a wait such as `App -- Bank: Pending {icon.shape: diamond}`, D2 keeps
the icon and text together in a clear stretch of the dotted line.

For example, to draw the earlier solid style on every undirected message,
place this rule inside the sequence diagram.

```d2
(* -- *)[*]: {
  label.near: outside-top-center
  style: {stroke-dash: 0; stroke-width: 1.5; font-size: 18; bold: false}
}
```

### Branches

Set `branched: true` on the **edge-group’s shape** to draw alternatives in one
frame. Each direct child map provides a branch and its label. Each guard starts on its own row below the title tab. Guards line up
in source order, with a dashed divider between branches. Keep the timeline items of
each branch together. An indexed override can still style a message from an
earlier branch. Plain branch labels such as `Approved` appear as `[Approved]`.
Quoting an already bracketed guard keeps its single pair of brackets. Quote frame titles that contain
brackets, for example `"loop [every 5s]"`. The frame title is ordinary text. A lifeline leaves a gap
where it passes behind a branch label or other sequence text.

```d2
layout: sequence
result: Payment outcome {
  shape: edge-group {branched: true}
  approved: Approved {api -> client: Receipt}
  declined: Declined {api -> client: Retry}
}
```

You can also declare the branches first and add messages using their
full paths. Both `result.approved.api -> result.approved.client: Receipt`
and `result.approved.(api -> client): Receipt` place the arrow inside
Approved. Use the same paths for notes, events and repeated actors.
For example, `result.approved.api.paid: Settled {shape: diamond}` puts
a diamond on the API lifeline inside Approved. Finish a branch before
moving on to another one.

Give each branch’s notes and events distinct IDs, such as `api.granted` and
`api.refused`. Both branches share the same actor. If you declare
`api.status: Granted {shape: diamond}` in one branch and
`api.status: Refused {shape: diamond}` in another, the first diamond gets
the second caption. `d2 validate` points to both declarations when two
branches declare the same labeled page or give the same event conflicting
captions or shapes. You can still override individual properties.

A single `DB.write` activation runs through both alternatives if each one
uses it for a request and reply. D2 warns about this when the calls are
otherwise independent. Use separate names such as `DB.write` and `DB.log`
to show two bars. Declare `DB.write` explicitly to share one bar.

The dotted spelling is `result.shape.branched: true`. A nested `edge-group`
inside a branch still has its own frame. A plain frame has a one-pixel
outline and a title centered on its top edge. If the title needs more room
or would cross an activation, D2 gives it a filled tab inside the frame.
The title also leaves room for the frame’s link and tooltip icons.
Use `style.stroke` and `style.stroke-width` for the outline or
`label.style.fill` to give the title a tab in a chosen color. A frame with
an explicit `style.fill` tints the areas it covers and uses that fill at
full strength for the title tab by default.

D2 aligns the branch conditions and makes room between activation bars
when needed. Explicit actor spacing or a narrow `--sequence-width` can
still put a condition over a bar.

## Spans, notes, and events

An actor's descendants have an explicit role:

| Declaration | Role |
| --- | --- |
| No `shape` | Activation span; messages can attach to it |
| `shape: page` | Note on the actor's timeline |
| `shape: actor` | Repeat of the containing actor |
| Another ordinary shape | Event on the actor's timeline |

An event ID names one position in time. For example, declaring
`API.status: Queued {shape: diamond}` before a status check and
`API.status: Processed {shape: diamond}` afterward changes the earlier diamond.
`d2 validate` warns about the conflicting captions. Give the second event
its own ID, such as `API.done`, to draw both. To deliberately edit the first
caption, use `API.status.label: Processed`.

You can set `API.status.style.fill: gold` or `API.status.tooltip: Deadline`
at the top of the file without moving the event. The same applies to links,
dimensions and label placement on events, notes and repeated headers.
A declaration such as `API.status.shape: diamond` sets the event's position
even if you add its caption later.

Actors with `shape: class` or `shape: sql-table` retain their ordinary member or
column syntax. Give a child an explicit shape to create a timeline item instead.

For a person or image on the timeline, the caption goes below the shape
by default. D2 measures outside captions when spacing the lanes, and uses
the tallest item to make room for a shared row.

Spans can nest, such as `api.request.query`. Sibling spans that overlap in
time appear side by side. Each message connects to its own bar. In
[this example](examples/sequence-v2/concurrent.d2), Web reads a profile
while Mobile changes the avatar. Both operations use the same API.

![Overlapping Read and Save activations on the API lifeline with separate replies to Web and Mobile](examples/sequence-v2/concurrent.svg)

A span's identifier is hidden by default. A caption normally sits to the
right of the bar. If a message or frame caption would cover it, D2 tries
the other side before opening a local gap. When an event or a repeated
actor header covers the middle of the bar, D2 can place the caption
near either end. An explicit `label.near` fixes its position. An inside position,
such as `top-left`, widens the bar to fit its label. If a message connects
to a narrower bar inside it, D2 can move the message caption along the
visible part of the arrow to keep the pinned label clear.
For a pinned middle caption, D2 can open a gap between rows to clear a
crossing message, nested span, or wait. D2 can extend either end of the
bar to make room for a caption pinned there. Explicit gaps and span heights
take precedence.

```d2
layout: sequence
client -> api.request
api.request: Handling request {label.near: top-left}
api.request -> client: Done
```

A span can have a link and a tooltip. D2 places their icons beside the bar,
starting on the side opposite the first message. When both sides are busy,
D2 can extend the top of the bar to clear the arrowheads.

Messages connect actors or spans. A note, event, or actor repeat cannot be a
message endpoint; connect to its actor instead. To attach a message to an
active bar, use the span's full name. Using the actor's name attaches it to the
lifeline. A note moves beside a bar when the two occupy the same row.
Use `API.name.check: Name valid {shape: page}` to keep the note beside
the `API.name` bar when several spans are active. A note directly on the
actor, such as `API.check`, can use free space on either side of the bars.

### Creating and deleting an actor

Send a message to `Worker.create` to place the Worker header on that row.
Send a message to `Worker.delete` to end the lifeline with a cross. The lane
keeps its horizontal position. The actor can use ordinary activation spans
while it is alive. If an outside label faces the incoming creation arrow,
the arrow stops before the label. With automatic placement on a rectangular
header, link and tooltip badges sit on the side opposite the creation arrow.

```d2
layout: sequence
Queue -> Worker.create: Start
Queue -> Worker.job: Run export
Worker.job -> Queue: CSV ready {style.stroke-dash: 3}
Queue -> Worker.delete: Retire
```

In the [checkout example](examples/sequence-v2/checkout.d2), Checkout waits
for stock and risk checks, then creates a worker to confirm the order.

![Parallel checks followed by worker creation, a confirmation and deletion](examples/sequence-v2/checkout.svg)

Outside branches, both boundaries are optional. Without creation the actor
starts at the top. Without deletion the lifeline continues to the bottom.
The arrow can point either way in the source, for example
`Worker.create <- Queue: Start`. An actor can end its own lifeline with
`Worker -> Worker.delete: Idle timeout`.
The cross marks the return of the self-call. Incoming messages must arrive
before the cross. D2 checks this during layout, when it knows the height
of the loop. Use a [lost message](#lost-messages) for a job that never
reaches the worker.

A sender can retire while its last message travels. Here Pool retires
Worker halfway through delivery. The retirement arrow approaches from
the other side and the cross clears the outgoing message. Client must
stay alive until the result arrives.

```d2
layout: sequence
Client
Worker
Pool
Worker -> Client: Result {height: 180; vertical-gap: -90}
Pool -> Worker.delete: Retire
```

Numbering counts each of these messages once. Checkpoints and mirrored headers
only repeat actors that are alive at that point.

An actor has one lifetime per timeline. Place its messages and events within
that interval. To share a worker across alternatives, create it before the
branched frame and delete it afterwards.

To start a worker only on one path, put both `Worker.create` and
`Worker.delete` in that branch. In the [camera example](examples/sequence-v2/camera.d2),
the pipeline starts a worker for a new source. A blank frame needs no worker.

![Worker created and retired in the New source branch, absent from Blank field](examples/sequence-v2/camera.svg)

Ordinary message groups can separate the two boundaries. If you nest
alternatives, both boundaries must belong to the same innermost branch.
For example, a worker created before a nested decision and deleted after
it can serve all paths through that decision.

Only unquoted lowercase `create` and `delete` directly under an actor have this
meaning, and only when used exclusively as implicit receivers of one-way
messages. To keep an ordinary activation, write `Worker."create"` or
`Worker."delete"`. A span declared explicitly, used to send a reply, or
nested inside another span also keeps its ordinary meaning. These rules
apply only to `layout: sequence`.

### Sharing a note across actors

Give the first actor a labeled page. On the next actor, repeat the page ID
and omit the label. In this [reservation example](examples/sequence-v2/shared-note.d2),
one note spans Shop and Bank. The App lifeline stays clear.

```d2
layout: sequence
App
Shop
Bank

App -> Shop: Place order
Shop -> Bank: Reserve $84
Bank -> Shop: Hold H7 {style.stroke-dash: 3}
Shop.expiry: "Hold H7 expires\nat noon" {shape: page}
Bank.expiry: {shape: page}
Shop -> App: Order reserved {style.stroke-dash: 3}
```

![The expiry note covers Shop and Bank between messages 3 and 4](examples/sequence-v2/shared-note.svg)

To include App, add `App.expiry: {shape: page}` immediately after
`Bank.expiry`. Each new page must be a direct child of an actor next to
either end of the note. A message or other timeline item between the pages
keeps them separate, as does a frame or branch boundary.

The first page supplies the text and style. The last explicit `vertical-gap`
applies after the whole note. If a scenario or step hides the first actor
or removes only its page with `suspend` or `null`, the remaining pages
keep the original text, style, icon, link and tooltip.
Override these on the first visible page, or use `icon: null`,
`link: null` or `tooltip: null` there to remove an inherited value.

A page with `style.opacity: 0` still reserves its row. The lifeline
continues through that space. The invisible page takes no clicks or keyboard
focus and adds no printed footnotes. A partially visible page keeps its links.

To keep two notes separate, give each a label
or use different IDs. A second page with its own icon, annotation, tooltip,
or link also stays separate.

### Attaching a note to a message

Use a named `page` under an actor when a note needs its own place in the
timeline. To comment on a particular message, put an `annotation` on the
message. It follows that arrow when earlier messages are added.

```d2
layout: sequence
client -> api: Read {annotation: Cache hit}
api.memo: Ready to reply {shape: page}
api -> client: Result
```

Here **Cache hit** marks the Read arrow. **Ready to reply** is a folded-corner
note on the API lifeline and reserves space between Read and Result.
Annotations are placed after layout and leave the message spacing intact.
A ring around an event or note fits more closely when it would cross a
nearby message or caption.
Placement is automatic. To choose a side, write
`annotation: Cache hit {near: center-left}` or use `center-right`.

## Rich message labels

A request title and its data can share a single connection. Use Markdown
with a fenced code block for a title, or put the language directly on the
connection for code alone. D2 applies the diagram theme to both code panels.

````d2
layout: sequence

App -> API: |md
  **POST /orders**

  ```json
  {
    "sku": "TEA-42",
    "quantity": 2
  }
  ```
|
API -> App: |json
  {"status": "created"}
|
````

Each arrow gets one number when numbering is on. The ordinal stays
out of the Markdown and code, even when two messages share a row.
Markdown and LaTeX captions get the same background as plain text where
they cross an activation. To highlight a formula, set a fill on the
message, as in `App -> Bank: |latex r = p (1+i)^n | {style.fill: lightgreen}`.
A fenced code block keeps its own panel.
Text exports show the visible Markdown words and keep the step number.
For example, `|md [Pay now](https://example.org/pay) |` on the first
message reads as `1. Pay now`.

For a message with only an icon, set `layout.numbered: false` on the diagram
and omit the message caption. D2 leaves room for the icon at its
`icon.near` position, including inside a message group.

Plain message and wait links keep their underline and use the caption
color from the theme or an explicit `style.font-color`.

## Spacing

A standalone sequence diagram has 24 pixels of outer padding by default.
Use `--pad`, `vars.d2-config.pad` or the render option to set an explicit
margin, including zero. Use `--pad 100` for the previous margin. Selecting
one sequence board with `--target` also gives it the 24 px default. Nested
sequences and multi-board exports keep the surrounding canvas policy.

D2 measures the distances required by all messages before assigning actor
positions. Reordering messages with the same spacing constraints leaves the
actor columns in place. If a long message spans several participants,
D2 shares spare width among the intermediate lanes without moving the
outer actors. Set `layout.horizontal-gap` or `layout.gap` for explicit spacing.

Plain rectangular participants use the theme fill, gently rounded corners
and a 1.5-pixel outline. A single-line header fits its name in 34 pixels
of height and uses 16-pixel bold type. Set `width`, `height` or
`style.font-size` on a participant to adjust its header.
When actors have different heights, D2 centers their headers vertically
in the opening row, at checkpoints and in the mirrored row, including
outside labels.

Directed message captions use upright 18-pixel type. A solid message uses
the theme's primary text color. To draw a reply with an open arrowhead and
a quieter caption, set `style.stroke-dash: 3` on a one-way message. Either
direction works. An explicit arrowhead or `style.font-color` takes precedence.
For example, `target-arrowhead.shape: triangle` keeps a solid tip on `a -> b`.
Ordinary message rows are 46 pixels apart by default, with extra room for
wrapped labels and self-calls.
On a horizontal message, a caption and an arrowhead label on opposite
sides of the line can share the same horizontal space.
For a close reply, D2 can place the arrowhead label above the request
and the reply caption below the return arrow. This keeps the requested
gap even when a call goes to `API.job` and the reply comes from `API`.
When a wait or a second send would cross the first arrowhead label, D2
can move that label above the arrow. The diagram may grow wider to fit
the label beside the caption while keeping the specified vertical gap.
The icon, number and text are centered together on the arrow. When a
horizontal arrow crosses another participant’s activation bar, D2 can
move the caption to a clear part of the arrow. Setting `label.near` fixes
the position.

To fit a documentation column, request a width when compiling a standalone
sequence. The width includes outer padding and is measured before scaling.

```sh
d2 --sequence-width 640 export.d2 export.svg
d2 --target scenarios.delayed --sequence-width 640 export.d2 delayed.svg
```

The second command fits only the selected scenario. Use `--target ''` for
the root alone. A subtree target such as `scenarios.delayed.*` keeps the
shared board layout.

In Go, set `CompileOptions.SequenceWidth` to a pointer to a positive `int64`.
To fit one board, also set `SequenceTarget` to its path, for example
`[]string{"scenarios", "delayed"}`, and pass that path to `Diagram.GetBoard`.
In D2.js, pass `{ sequenceWidth: 640 }` to `compile` or `renderSVG`. Add
`target: "scenarios.delayed"` to fit just that board.

The CLI also accepts `D2_SEQUENCE_WIDTH`. With no width set, D2 uses natural
message widths. With a width set, D2 first reduces unused space between actors
unless you set `layout.horizontal-gap` or `layout.gap`. If necessary, it then adds line
breaks to plain messages and auto-sized page notes, including shared notes.
A note with an explicit width, height, icon or label position keeps its
original line breaks. D2 preserves font sizes, authored breaks, code and
Markdown. If wrapping makes a caption too tall for the time between two
messages, D2 tries fewer lines. If the content still needs more room, D2
warns and keeps the wider layout. Compile again for a different column width.

Printed footnotes, such as those added by `--force-appendix` in SVG,
use the same width target. D2 leaves room for the numbered marker and
wraps the text between words. A long URL can still require a wider
column. The link destination and original tooltip stay intact.
A tooltip pinned with `tooltip.near` is already visible, so it takes
no footnote number in PNG or SVG output.

In a PNG, a message tooltip appears under its step number and caption.
For a wait or an unnumbered message, the heading names the participants.
When two actors share a name, D2 includes their group labels. For example,
a transfer can read `Sync · DB (East) → DB (West)`.
Repeated identical calls also show which occurrence owns the tooltip.

Use these layout options to set spacing for the whole sequence.

- `layout.horizontal-gap` controls the space between actors.
- `layout.vertical-gap` controls the space between successive messages and events.
- `layout.gap` sets both gaps. The directional settings take precedence.

Set `vertical-gap` on a message, note, event, checkpoint, or midway actor repeat to change
the spacing **after** that item. A value of `0` puts the next item on the same
row as the previous arrival. See [overlapping deliveries](#overlapping-deliveries)
to start a step earlier. On a message group, `vertical-gap` sets the space below the frame before
the next item. Consecutive zeroes within a frame can join three or more items:

```d2
layout: sequence
a.ready: Ready {shape: page; vertical-gap: 0}
b.ready: Listening {shape: page}
a -> b: Request {label.near: outside-top-center}
```

Messages on one row can meet at a participant. Their wires must occupy
different segments, and a note, event, single-actor wait, or repeated header
needs a free lane.
Opening or closing a frame always starts a new row.

When a quick reply would put its caption on the request arrow, D2 tries
the other side of the reply. The requested gap stays the same. An explicit
`label.near` takes precedence.

A lost message can share a row with another wire beyond its cross.
For example, if Ping stops before Hub, Sync can start at Hub on the same
row. D2 checks the actual wire and caption widths during layout, so a
collision that depends on those measurements can pass `d2 validate`
and still fail when rendered.

```d2
layout: sequence
App
Hub
DB
App -> DB: Ping {width: 90; target-arrowhead.shape: cross; vertical-gap: 0}
Hub -> DB: Sync
```

Directed message text appears above the wire by default. An immediate
reply that turns back at the end of a slanted message goes below the wire.
D2 puts arrowhead labels on the open side of each turn. Between two
immediate turns, the middle message carries its caption on the wire.
If both captions are pinned to the same side of a shallow turn, they
can stack in reading order.

With several messages close together, D2 can slide an automatic caption
along its wire, move an arrowhead label to the other side, or widen the
space between actors. These adjustments preserve the specified times.
Two labels pinned to the same spot or tightly packed arrowhead labels
can still overlap. If their boxes collide, D2 warns once for the diagram
and keeps the specified times. Change one `label.near` position,
increase `height`, or leave more time between messages with `vertical-gap`.

Use `outside-bottom-center` for text below. Left and right alternatives move
the label toward that side of the page, including on replies that point left.
`center-center` keeps it on the wire. On a self-message the top and bottom
positions follow the outgoing and returning legs.

Choose enough spacing for your labels and events. Connections written as a chain
still advance through the sequence; use an explicit message gap when they should
share a row.

## Repeating actors and numbering messages

D2 numbers arrows in timeline order by default. The `paired` style makes a
request and its dashed reply easy to distinguish. Each arrow gets its own
number, even when two share a row. A `--` wait leaves the counter alone.

```d2
layout: sequence {numbered: paired}
Shop -> Bank: Authorize
Shop -- Bank: 2 seconds later
Bank -> Shop: Approved {style.stroke-dash: 3}
```

Here **Authorize** gets a filled 1 and **Approved** gets an outlined 2.
Set `layout.numbered` separately on each diagram.

| Value | Appearance |
| --- | --- |
| `paired` (default) or `true` | Filled markers with outlines in place of fills on dashed, single-headed arrows |
| `filled` | Solid markers on all arrows |
| `tinted` | Darker digits on a light tint of the theme accent in light themes, reversed in dark themes |
| `inline` | A text prefix, such as `1. Authorize` |
| `false` | No numbering |

Text exports use inline numbers for all enabled styles. See the
[ticketing example](examples/sequence-v2/tickets.svg) and its
[D2 source](examples/sequence-v2/tickets.d2) for a longer flow with parallel
checks, a payment challenge, a delivery timeout and three unnumbered waits.

To number each path through a decision, opt in on the frame with
`shape: edge-group {branched: true; numbered: true}`. In this
[payment example](examples/sequence-v2/branch-numbers.d2), the buyer sees
steps **1, 2a, 3a, 4** on approval and **1, 2b, 3b, 4** on decline.

![Two alternative paths resume at step four](examples/sequence-v2/branch-numbers.svg)

Numbering resumes after the longest path, so a shorter path can skip a
step at the join. Letters follow the order of the branches as drawn,
including empty branches. Moving a style rule leaves the letters unchanged.
A nested numbered decision adds another letter, such as `3a.b`. Waits
never consume a step. The diagram still controls the style and can hide
all numbers. Other frames keep counting across alternatives.

Set `layout.mirrored: true` to repeat the remaining actors at the bottom.
Mirroring defaults to `false`. See [Sequence options](layout.md#sequence-options).

To redraw participant headers midway, declare a checkpoint between messages.
Give it any object ID. Actors in groups and actors first mentioned later also
appear on its row. A checkpoint skips actors awaiting creation and those already
deleted. The same declaration works inside a frame or a named branch.

```d2
layout: sequence
alice -> bob: First exchange
checkpoint: {shape: sequence-diagram-checkpoint}
bob -> alice: Later exchange
```

Each checkpoint redraws the original headers with their labels and styling.
It occupies all participant lanes. Its `vertical-gap` controls the distance
to the next item. The original actors keep their IDs and connections.
In an appendix, repeated headers reuse the same footnote number for
each unchanged tooltip or link belonging to that participant.

To repeat a single participant, add a child with `shape: actor` at the point
where its header should reappear.

```d2
layout: sequence
alice -> bob: First exchange
alice.reminder: {shape: actor}
alice -> bob: Later exchange
```

To set a shared default, filter a glob to the v2 diagrams in its scope. An
individual diagram can override the glob. Here the checkout message is
numbered and the refund message keeps its original label.

```d2
vars: {show-steps: true}
*: {
  &layout: sequence
  layout.numbered: ${show-steps}
  layout.mirrored: true
}
checkout: {layout: sequence; buyer -> shop: Pay}
refund: {layout: sequence; shop -> buyer: Refund; layout.numbered: false}
```

The same [glob filter](globs.md#filtering-by-class-properties) also matches
diagrams that get their layout from a class. Use `&class: trace` to select
members of that class even when they override the layout.

## Migrating an existing diagram

For an existing v2 diagram, replace `shape: sequence-diagram` with
`layout: sequence`. Move `shape.numbered` and `shape.mirrored` on the
diagram to `layout.numbered` and `layout.mirrored`. Options on
`shape: edge-group` still belong to that frame. The old diagram shape
is deprecated ahead of D2 1.0.

Through D2 0.x, `shape: sequence_diagram` selects the original sequence
compiler and layout. Existing files keep their implicit message groups,
participant ordering, and note and activation behavior. A deprecation
warning points to the old spelling. The following diagram still works:

```d2
shape: sequence_diagram
alice
bob
conversation: {
  alice -> bob: Hello
  bob -> alice: Welcome
}
```

To opt into v2 ahead of D2 1.0, set `layout: sequence` and
mark the message group with `shape: edge-group`:

```d2
layout: sequence
conversation: {
  shape: edge-group
  alice -> bob: Hello
  bob -> alice: Welcome
}
```

Actor declarations remain useful for ordering and styling, but message groups
no longer require them. Mark notes with `shape: page`; an actor child without a
shape is a span. Explicit span labels now appear, so remove a span's label if it
should remain hidden. Use `shape: actor-group` when a container represents a
group of participants rather than an activation span.

When migrating, check every unmarked v1 message group. V2 can interpret it
as a participant and its children as activations. Marking the group with
`shape: edge-group` preserves its purpose.

An outside edge such as `checkout.api -> queue: Enqueue` attaches to the
participant’s original header. The enclosing graph routes the edge after placing
the sequence diagram. It can also connect two participants in different sequence
diagrams. Only internal messages take timeline rows and sequence numbers. Use
the participant ID for an outside edge, even when a span is active or the
diagram repeats its headers.

Inside a sequence diagram, `*.style.fill: honeydew` also styles participants
first mentioned inside a frame or branch. An existing-message selector such as
`(* -> *)[*].style.stroke: red` reaches messages between matching participants
across those frames. A selector written inside a frame keeps its local scope.
Use `frame.(a -> b)[0]` to address a specific message there.

## Terminal output

ASCII and Unicode output keep arrows at distinct times on separate rows
when rounding would draw one over the other. Disjoint simultaneous calls
can still share a row. Branch conditions have room inside their frame,
including both brackets, even with a narrow `layout.horizontal-gap`.

### Terminal titles and footers

Place a standalone `text` shape above or below the exchange. Both Unicode
and standard ASCII output include its text at the chosen anchor.

```d2
layout: sequence
title: Refunds {shape: text; near: top-center}
App -> API: Refund
API -> App: Accepted
foot: No retry {shape: text; near: bottom-center}
```

## Accessible SVG

Set `vars.d2-config.title` or compile with `--title` to give a standalone
sequence an accessible name. For a short exchange, D2 can also describe
the messages in order, including the direction, waits and alternative
outcomes. In the [card check](examples/sequence-v2/card-check.d2), the
accessible name is **Card check** and the separate description reads

> Shop sends “Authorize $40” to Bank. Wait 2 seconds. Result. If approved, Bank sends “Hold H7” to Shop. If declined, Bank sends “Try again” to Shop.

D2 also reads labels at the ends of a message. For example,
`API -> App: Denied {target-arrowhead: 401}` reads “API sends ‘Denied’
to App (receiver label ‘401’).” For a wait, the description identifies
each labeled end by participant name.

A local wait names the participant. For example, `Client -- Client: 2 seconds`
reads “Client waits 2 seconds.” A wait across participants keeps the neutral
wording in the card check above. D2 reads `Waiting for cache` as
“waits for cache” for a local wait.

If two actors share a label, the description includes their group names
when available, for example “Database (US East)” and “Database (US West)”.

An explicit decision title such as `Card valid?` is read once before
the first alternative. An unnamed decision skips the internal frame ID.
For a branch with multiple actions, the description keeps them under the
same condition. It reads `If approved` once and `Else` as “Otherwise”.
It preserves expressions such as `User == owners[0]` and
introduces the first shared action after two branches with “After either
outcome”.

The automatic English description covers up to 12 messages including
waits and up to 600 characters. It skips diagrams it cannot describe in
full, including rich payloads, notes, simultaneous sends and nested
alternatives. Supply `vars.d2-config.description` or `--description` to
write your own description in any language. An authored description
always takes precedence.

## Sequence roles in JSON and D2.js

The compiled diagram exposes sequence semantics through the optional
`sequenceRole` field. A diagram uses `container`. Shapes use `actor` for
a participant header, `group` for a participant group or message frame,
`branch` for a branch guard, `span` for an activation, `note` for a page,
`event` for another timeline event, `delete` for the end-of-lifeline cross,
and `repeat` for a repeated header. A creation message keeps its authored ID
and connects directly to the actor header.
Connections use `message`, `lifeline`, or `divider` (a branch separator).
An undelivered message has `sequenceLost: true` and retains both endpoint IDs.
Ordinary shapes and connections omit the field.

Numbered arrows have a one-based `sequenceNumber` and a `sequenceNumberStyle`
of `paired`, `filled`, `tinted` or `inline`. Waits omit both fields.
The optional `sequenceNumberText` holds the visible number when path
numbering changes it, including after a join. The global `sequenceNumber`
and connection ID stay the same. A generated SVG description is stored
in `sequenceDescription` on the compiled diagram.
For messages and notes, `label` holds the authored caption, including any
Markdown or code. When wrapping adds line breaks, `wrappedLabel` holds
the display version of the plain caption. The message number stays
separate in both fields.
