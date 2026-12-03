# D2 Animations & Annotations (v0.10+)

Load this file when creating animated SVG/GIF/MP4/WebM explainers, step-by-step walkthroughs, or annotated diagrams.

---

## 1. Choosing Boards & Timing

- **`steps`**: cumulative narrative (each step inherits the previous step). Best for walkthroughs and explainers.
- **`scenarios`**: independent variations of the base board (e.g. normal vs. failover).
- **`layers`**: drill-downs opened via `link: layers.name` (supports linked-layer zoom transitions).

Always pair step animations with `layout-engine: tala` so unchanged nodes stay anchored across frames.

Key timing rules:
- **`animate-interval` includes `animate-duration`**: hold time is `animate-interval - animate-duration` (e.g. `1800ms` interval + `450ms` duration gives `450ms` transition + `1350ms` hold). Never set them equal or frames have zero dwell time.
- **Progress bar**: a positive `animate-interval` shows a bottom progress bar by default. Hide it with `vars.d2-config.animate-progress: false` or tint it with `animate-progress-color`.
- **Declare baseline values**: before fading or mutating a property in a step (e.g. `old.style.opacity: 0.25`), declare its starting value (`old.style.opacity: 1`) on the root board and keep each step to small, readable deltas.

---

## 2. Step Animation + Annotations + Cue Captions

Annotations draw marks (`circle`, `box`, `underline`, `brace`, `cross`, `highlight`, `arrow`, `lasso`, or `trace` on connections) and Markdown notes **without shifting layout**.

- Direct board annotations last **one board only**, cleaning up automatically on the next step.
- Annotations applied via a `class` or `glob` **persist across boards** — and `annotation.shape: lasso` on a class or glob draws one loop around all matched shapes.
- A root `annotation` draws a board caption whose Markdown links (`[text](shape_id)`) cue shapes in caption order. Wrap shape IDs containing spaces in angle brackets: `[the balancer](<load balancer>)`.

```d2
vars: {
  d2-config: {
    layout-engine: tala
    theme: "Neutral Grey"
    animate-interval: 1800ms
    animate-duration: 450ms
    title: "Shield Cache Coalescing"
    description: "Edge traffic coalesces at the shield cache so only one read hits origin."
  }
}

direction: right

edge: "Edge PoPs" {style.multiple: true}
cache: "Shield cache"
origin: "Origin DB" {shape: cylinder}

edge -> cache: "requests" {
  icon.style.animated: 3/s
}
cache -> origin: "miss"

steps: {
  coalesce: {
    annotation: |md
      Burst traffic collapses inside [the shield cache](cache), protecting [origin](origin).
    |
    cache.annotation: "singleflight" {
      shape: circle
      style.stroke: "#bf4520"
    }
    (edge -> cache)[0].icon.style.animated: 6/s
    (cache -> origin)[0]: "1 read" {
      annotation.shape: trace
      style.stroke: "#bf4520"
    }
  }
  drain: {
    annotation: "Traffic subsides and in-flight streams drain cleanly."
    (edge -> cache)[0].icon.style.animated: 0/s
  }
}
```

---

## 3. Connection Icon Streams

Animate flowing traffic on any connection without extra steps:

- `icon.style.animated: 2/s` — launches 2 markers per second (capped at 64 icons in flight per wire).
- `icon.style.animated: 200ms` — fixed trip duration per icon (loops immediately on arrival).
- `icon.style.animated: 0/s` — drains an active stream in a later step.
- `icon.shape`: `circle` (default), `square`, `triangle`, or `diamond` (inherits the edge stroke color).

### Send a label once

Move the same text from one end of a connection to the other in a step. With a positive `animate-duration`, the text follows the wire once and stays at the receiving end. On a straight horizontal connection, endpoint labels default to the bottom even in a static diagram. A caption below the wire puts the endpoints above it. In the example below, `GET` starts below the wire and stays at the same height all the way to the API. Swap the source and target assignments to send it back. Two messages exchanging ends use separate lanes.

```d2
vars.d2-config.animate-interval: 1800ms
vars.d2-config.animate-duration: 700ms
direction: right
client -> api: HTTPS {source-arrowhead.label: GET}
steps.delivered: {
  (client -> api)[0]: {
    source-arrowhead.label: null
    target-arrowhead.label: GET
  }
}
```

---

## 4. Mandatory Motion Review Loop

Before declaring an animated diagram done:

1. **Run motion lint** (catches flashing labels, unreadable dwell times, hidden caption targets, and continuity breaks):
   ```bash
   d2 lint --motion explainer.d2
   ```
   (Or MCP `lint_motion`.)
2. **Render and inspect the storyboard contact sheet** (shows every board and timestamp in one PNG):
   ```bash
   d2 storyboard explainer.d2 /tmp/storyboard.png
   ```
   (Or MCP `storyboard`.)
3. **Check pacing**: give boards with new captions or annotations enough hold time (`animate-interval` typically `1500ms`-`2500ms` with `animate-duration` around `300ms`-`500ms`).
4. **Export target**:
   - Web/docs: `.svg` (respects `prefers-reduced-motion: reduce` automatically)
   - Chat/README preview: `.gif`
   - Talks/video: `.mp4` or `.webm` (requires FFmpeg >= 5.1)
