# Embedding D2 SVGs

## Use an image for a self-contained illustration

Serve the bundled file as `image/svg+xml`. You can use the same URL more than once.

```html
<img src="/diagrams/orders.svg" alt="Checkout sends orders to the warehouse.">
```

Write the text alternative in the page's `alt` attribute, even when the SVG has
a title and description.

This keeps the SVG and page styles separate. The page must allow the image URL
under its Content Security Policy (CSP). Check the SVG response's own policy too.
An [SVG used as an image](https://developer.mozilla.org/en-US/docs/Web/SVG/Guides/SVG_as_an_image)
doesn't expose its internal links or tooltips to the reader. Bundle any external
assets the diagram needs.

## Use inline SVG for interaction

When inserting trusted SVG markup into HTML, give **each placement** its own
stable salt. Even two copies of one diagram share the page's ID namespace.

```sh
d2 --no-xml-tag --salt=orders-overview orders.d2 overview.svg
d2 --no-xml-tag --salt=orders-detail orders.d2 detail.svg
```

D2 mixes the salt into the diagram hash used by its resource IDs, font names
and styles. The salt doesn't appear as a literal suffix. Rendering the same
input with the same options is deterministic. Copying the same markup twice
also copies every ID.

With D2.js you can compile once and render each placement separately.

```js
import { D2 } from "@d2lang/d2";

const d2 = new D2();
try {
  const { diagram, renderOptions } = await d2.compile("Checkout -> Warehouse");
  for (const salt of ["orders-overview", "orders-detail"]) {
    const svg = await d2.render(diagram, { ...renderOptions, salt, noXMLTag: true });
    document.getElementById(salt).innerHTML = svg;
  }
} finally {
  await d2.dispose();
}
```

The example assumes the page has containers with those two IDs. Each SVG
carries its own font subsets. Built-in D2 rules are scoped to the drawing.
Page styles can still affect inline SVG, and custom stylesheets supplied to
the renderer are the caller's responsibility.

D2 uses both `<style>` blocks and `style` attributes for text, shapes and animation.
A nonce on a style block doesn't authorize individual attributes. If the page
blocks [style attributes](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Content-Security-Policy/style-src-attr),
[style blocks](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Content-Security-Policy/style-src-elem)
or [embedded fonts](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Content-Security-Policy/font-src),
use an image for reliable appearance.

## Name and describe the diagram

Give a standalone or inline SVG a short title. Use the description to explain
what a reader should take away from the diagram.

```d2
vars.d2-config: {
  title: Order fulfillment
  description: Checkout sends each order to the warehouse for shipping.
}
Checkout -> Warehouse: Ship order
```

With both fields set, D2 marks static and animated SVGs as `role="img"` and points
`aria-labelledby` at the title and `aria-describedby` at the description.
A description on its own names the image. For some titled sequence diagrams,
D2 can generate a description from the messages. Your own description takes
precedence. You can also set these fields with `--title` and `--description`.

## Find diagrams and target shapes

New stills and animations carry `data-d2-version` on the outer SVG by default.
Treat its value as an opaque build identifier. Older animations used
`d2Version`, which HTML parsers lowercase. A reader supporting both can use

```js
const version = svg.getAttribute("data-d2-version")
  ?? svg.getAttribute("d2Version")
  ?? svg.getAttribute("d2version");
```

`--omit-version` or `omitVersion: true` omits the marker. `--no-xml-tag` or
`noXMLTag: true` only removes the XML declaration. A missing marker doesn't
rule out D2.

For page code, give the object an explicit class in D2 and query inside the
diagram. For example, `my-shape: {class: customer-facing}` can be selected with
`svg.querySelector(".customer-facing")`. The encoded object class for this
example is also available via `svg.querySelector('[class~="bXktc2hhcGU="]')`.
Generated paint IDs, animation names and the arrangement of internal SVG
elements may change as the renderer optimizes a drawing.
