"""Check that Markdown labels remain legible in an SVG viewer using a substitute font."""

import io
import os
import subprocess
import tempfile
from pathlib import Path
from xml.etree import ElementTree as ET

from PIL import Image

NS = "{http://www.w3.org/2000/svg}"
ET.register_namespace("", NS[1:-1])
FIRST, LAST = "Hosts worker nodes for", "other clusters as virtual machines."


def check(lines, stylesheet, markdown=None):
    # The two trailing spaces request a hard line break in Markdown.
    label = markdown or "  \n    ".join(lines)
    source = f'''hyp: "Hypervisor cluster" {{
  layout: grid {{columns: 1; padding: 60}}
  description: |md
    {label}
    <br/>
  | {{
    shape: text
  }}
}}
'''
    svg = subprocess.check_output([os.environ.get("D2", "d2"), "-", "-"], input=source.encode())

    def raster(xml):
        png = subprocess.check_output(["rsvg-convert", "--stylesheet", stylesheet], input=xml)
        return Image.open(io.BytesIO(png)).convert("RGB")

    actual = raster(svg)
    doc = ET.fromstring(svg)
    viewport = doc.find(f".//{NS}g[@class='md md-native']/..")
    assert viewport is not None and viewport.tag == NS + "svg", "missing Markdown viewport"
    painted_lines = ["".join(node.itertext()) for node in viewport.iter(NS + "text")]
    if markdown:
        assert "".join(painted_lines) == lines[0]
    else:
        assert painted_lines == lines

    # Paint the same text at the same coordinates with no viewport around it.
    # This reference uses the host's actual glyphs and antialiasing.
    x, y = viewport.attrib["x"], viewport.attrib["y"]
    assert viewport.attrib["viewBox"].split() == ["0", "0", viewport.attrib["width"], viewport.attrib["height"]]
    viewport.tag = NS + "g"
    viewport.attrib.clear()
    viewport.set("transform", f"translate({x} {y})")
    reference = raster(ET.tostring(doc))
    assert actual == reference, f"librsvg clipped the label: {lines!r}"

    # Clipping the label at the enclosing grid must also leave the image intact.
    container = doc.find(f".//{NS}g[@class='shape']/{NS}rect")
    assert container is not None, "missing grid container"
    group = doc.find(f".//{NS}g[@class='md md-native']/../..")
    clip = ET.SubElement(group, NS + "clipPath", id="grid-bounds")
    ET.SubElement(clip, NS + "rect", {key: container.attrib[key] for key in ("x", "y", "width", "height")})
    group.set("clip-path", "url(#grid-bounds)")
    assert raster(ET.tostring(doc)) == reference, f"label escaped the grid: {lines!r}"
    if markdown:
        # Compose the same styled runs in one line, preserving shaping
        # boundaries but letting the viewer advance between runs.
        content = viewport.find(f"{NS}g")
        first = content.find(NS + "text")
        attrs = ("x", "y", "text-anchor", "textLength", "lengthAdjust")
        line = ET.Element(NS + "text", {k: first.attrib[k] for k in attrs if k in first.attrib})
        for run in content.iter():
            if run.tag in (NS + "text", NS + "tspan") and run.text:
                span = ET.SubElement(line, NS + "tspan", {
                    k: v for k, v in run.attrib.items() if k not in attrs and k not in ("dx", "dy")
                })
                span.text = run.text
                # The fixture explicitly asks for these words to be emphasized.
                if run.text == "other":
                    span.set("font-weight", "bold")
                elif run.text == "virtual machines":
                    span.set("font-style", "italic")
        content[:] = [line]
        assert raster(ET.tostring(doc)) == reference, "styled words moved or overlapped"

    group.remove(viewport)
    assert raster(ET.tostring(doc)) != reference, f"label painted no pixels: {lines!r}"


if __name__ == "__main__":
    font = subprocess.check_output(["fc-match", "-f", "%{family}", "DejaVu Sans"], text=True)
    assert "DejaVu Sans" in font.split(","), f"test requires DejaVu Sans, got {font!r}"
    with tempfile.TemporaryDirectory() as tmp:
        stylesheet = Path(tmp) / "fallback.css"
        stylesheet.write_text('text, tspan { font-family: "DejaVu Sans" !important; }\n')
        check([FIRST + " " + LAST], stylesheet)
        check([FIRST, LAST], stylesheet)
        check([FIRST + " " + LAST], stylesheet, FIRST + " **other** clusters as *virtual machines*.")
