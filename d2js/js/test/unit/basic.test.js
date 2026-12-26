import { rejects } from "node:assert/strict";
import { expect, test, describe } from "bun:test";
import { D2 } from "../../dist/node-esm/index.js";

const excessiveLatexGroups = "{".repeat(129) + "x" + "}".repeat(129);
const excessiveLatexGroupsError = "latex group nesting depth 129 exceeds limit 128";

async function expectLatexGroupLimit(run) {
  const d2 = new D2();
  try {
    let caught;
    try {
      await run(d2);
    } catch (err) {
      caught = err;
    }
    expect(caught).toBeDefined();
    expect(caught.message).toContain(excessiveLatexGroupsError);
  } finally {
    await d2.dispose();
  }
}

describe("D2 Unit Tests", () => {
  test("basic compilation works", async () => {
    const d2 = new D2();
    const result = await d2.compile("x -> y");
    expect(result.diagram).toBeDefined();
    await d2.dispose();
  }, 20000);

  test("elk layout works", async () => {
    const d2 = new D2();
    const result = await d2.compile("x -> y", { layout: "elk" });
    expect(result.diagram).toBeDefined();
    await d2.dispose();
  }, 20000);

  test("tala layout works from options and source configuration", async () => {
    const d2 = new D2();
    const direct = await d2.compile("x -> y", { layout: "tala" });
    expect(direct.diagram).toBeDefined();
    const directSvg = await d2.render(direct.diagram);
    expect(directSvg).toContain("<svg");
    expect(directSvg).toContain("</svg>");

    const configured = await d2.compile(`
vars: {
  d2-config: {
    layout-engine: tala
    data: {
      tala-seeds: [1]
    }
  }
}
container: {
  child
}
outside
container.child -> outside
`);
    expect(configured.diagram).toBeDefined();
    await d2.worker.terminate();
  }, 20000);

  test("import works", async () => {
    const d2 = new D2();
    const fs = {
      index: "a: @import",
      "import.d2": "x: {shape: circle}",
    };
    const result = await d2.compile({ fs });
    expect(result.diagram).toBeDefined();
    await d2.dispose();
  }, 20000);

  test("relative import works", async () => {
    const d2 = new D2();
    const fs = {
      "folder/index.d2": "a: @../import",
      "import.d2": "x: {shape: circle}",
    };
    const inputPath = "folder/index.d2";
    const result = await d2.compile({ fs, inputPath });
    expect(result.diagram).toBeDefined();
    await d2.dispose();
  }, 20000);

  test("render works", async () => {
    const d2 = new D2();
    const result = await d2.compile("x -> y");
    const svg = await d2.render(result.diagram);
    expect(svg).toContain("<svg");
    expect(svg).toContain("</svg>");
    await d2.dispose();
  }, 20000);

  test("d2-config read correctly", async () => {
    const d2 = new D2();
    const result = await d2.compile(
      `
  vars: {
    d2-config: {
      theme: 4
      dark-theme: 200
      pad: 10
      center: true
      sketch: true
      layout-engine: elk
    }
  }
  x -> y
  `
    );
    expect(result.renderOptions.sketch).toBe(true);
    expect(result.renderOptions.themeID).toBe(4);
    expect(result.renderOptions.darkThemeID).toBe(200);
    expect(result.renderOptions.center).toBe(true);
    expect(result.renderOptions.pad).toBe(10);
    await d2.dispose();
  }, 20000);

  test("render options take priority", async () => {
    const d2 = new D2();
    const result = await d2.compile(
      `
  vars: {
    d2-config: {
      theme: 4
      dark-theme: 200
      pad: 10
      center: true
      sketch: true
      layout-engine: elk
    }
  }
  x -> y
  `,
      {
        sketch: false,
        themeID: 100,
        darkThemeID: 300,
        center: false,
        pad: 0,
        layout: "tala",
      }
    );
    expect(result.renderOptions.sketch).toBe(false);
    expect(result.renderOptions.themeID).toBe(100);
    expect(result.renderOptions.darkThemeID).toBe(300);
    expect(result.renderOptions.center).toBe(false);
    expect(result.renderOptions.pad).toBe(0);
    await d2.dispose();
  }, 20000);

  test("sketch render works", async () => {
    const d2 = new D2();
    const result = await d2.compile("x -> y", { sketch: true });
    const svg = await d2.render(result.diagram, { sketch: true });
    expect(svg).toContain("<svg");
    expect(svg).toContain("</svg>");
    expect(svg).toContain("sketch-overlay");
    await d2.dispose();
  }, 20000);

  test("center render works", async () => {
    const d2 = new D2();
    const result = await d2.compile("x -> y", { center: true });
    const svg = await d2.render(result.diagram, { center: true });
    expect(svg).toContain("<svg");
    expect(svg).toContain("</svg>");
    expect(svg).toContain("xMidYMid meet");
    await d2.dispose();
  }, 20000);

  test("no XML tag works", async () => {
    const d2 = new D2();
    const result = await d2.compile("x -> y");
    const svg = await d2.render(result.diagram, { noXMLTag: true });
    expect(svg).not.toContain('<?xml version="1.0"');
    await d2.dispose();
  }, 20000);

  test("SVG version is independent of the XML declaration on stills and animations", async () => {
    const d2 = new D2();
    try {
      for (const animateInterval of [0, 1000]) {
        const source = animateInterval ? "x -> y\nsteps.next: { y -> z }" : "x -> y";
        const { diagram, renderOptions } = await d2.compile(source, {
          animateInterval,
          target: animateInterval ? "*" : undefined,
          omitVersion: true,
        });
        expect(renderOptions.omitVersion).toBe(true);
        const omitted = await d2.render(diagram, renderOptions);
        expect(omitted).toStartWith("<?xml");
        expect(omitted).not.toMatch(/ (data-d2-version|d2version)=/i);
        const marked = await d2.render(diagram, {
          ...renderOptions,
          omitVersion: false,
          noXMLTag: true,
        });
        expect(marked).toMatch(/^<svg [^>]* data-d2-version="[^"]+"/);
        expect(marked).not.toMatch(/ d2version=/i);
        expect(marked.includes("data-d2-animation=")).toBe(animateInterval > 0);
      }
    } finally {
      await d2.dispose();
    }
  }, 20000);

  test("one compiled animation can be rendered for two inline placements", async () => {
    const d2 = new D2();
    try {
      const { diagram, renderOptions } = await d2.compile(
        'a: {style.shadow: true; style.fill: "linear-gradient(red, blue)"}\na -> b\nsteps.next: { b -> c }',
        { target: "*", animateInterval: 1000, noXMLTag: true }
      );
      const ids = [];
      for (const salt of ["overview", "detail"]) {
        const svg = await d2.render(diagram, { ...renderOptions, salt });
        expect(svg).toStartWith("<svg ");
        expect(svg).toContain("data-d2-animation=");
        expect(svg).toContain("<linearGradient ");
        expect(svg).toContain("<filter ");
        ids.push(...Array.from(svg.matchAll(/ id="([^"]+)"/g), (match) => match[1]));
      }
      expect(ids.length).toBeGreaterThan(0);
      expect(new Set(ids).size).toBe(ids.length);
    } finally {
      await d2.dispose();
    }
  }, 20000);

  test("force appendix works", async () => {
    const d2 = new D2();
    const result = await d2.compile("x: {tooltip: x appendix}", { forceAppendix: true });
    const svg = await d2.render(result.diagram, { forceAppendix: true });
    expect(svg).toContain("<svg");
    expect(svg).toContain("</svg>");
    expect(svg).toContain('class="appendix"');
    await d2.dispose();
  }, 20000);

  test("animated multi-board works", async () => {
    const d2 = new D2();
    const source = `
  vars.d2-config.animate-progress-color: "#b86afe"
  x -> y
  layers: {
    numbers: {
      1 -> 2
    }
  }
  `;
    const options = { target: "*", animateInterval: 1000 };
    const result = await d2.compile(source, options);
    const svg = await d2.render(result.diagram, result.renderOptions);
    expect(svg).toContain("<svg");
    expect(svg).toContain("</svg>");
    expect(result.renderOptions.animateProgressColor).toBe("#b86afe");
    expect(svg).toContain("#b86afe");
    const recolored = await d2.render(result.diagram, {
      ...result.renderOptions,
      animateProgressColor: "tomato",
    });
    expect(recolored).toContain("tomato");
    const invalidColors = await Promise.allSettled([
      d2.compile(source, { animateProgressColor: "transparent" }),
      d2.render(result.diagram, { animateProgressColor: "currentColor" }),
    ]);
    for (const result of invalidColors) {
      expect(result.status).toBe("rejected");
      expect(result.reason.message).toContain("animateProgressColor");
    }
    expect(svg).toContain('class="d2-progress-');
    const disabled = await d2.render(result.diagram, {
      ...result.renderOptions,
      animateProgress: false,
    });
    expect(disabled).not.toContain("d2-progress-");
    const staticSVG = await d2.render(result.diagram, {
      ...result.renderOptions,
      target: "",
      animateInterval: 0,
    });
    expect(staticSVG).not.toContain("d2-progress-");
    const subtree = { target: "layers.numbers" };
    const timedSource = `vars.d2-config.animate-interval: 400ms\n${source}`;
    expect(await d2.renderSVG(timedSource, subtree)).toContain('class="d2-progress-');
    const optOut = `vars.d2-config.animate-progress: false\n${timedSource}`;
    expect(await d2.renderSVG(optOut, subtree)).not.toContain("d2-progress-");
    expect(await d2.renderSVG(optOut, { ...subtree, animateProgress: true })).toContain(
      'class="d2-progress-'
    );
    await d2.dispose();
  }, 20000);

  test("latex works", async () => {
    const d2 = new D2();
    const result = await d2.compile("x: |latex \\frac{f(x+h)-f(x)}{h} |");
    const svg = await d2.render(result.diagram);
    expect(svg).toContain("<svg");
    expect(svg).toContain("</svg>");
    await d2.dispose();
  }, 20000);

  test("latex compile rejects excessive group nesting", async () => {
    await expectLatexGroupLimit((d2) =>
      d2.compile(`x: |latex
  ${excessiveLatexGroups}
|`)
    );
  }, 20000);

  test("raw latex shape render rejects excessive group nesting", async () => {
    await expectLatexGroupLimit(async (d2) => {
      const result = await d2.compile("x");
      result.diagram.shapes[0].label = excessiveLatexGroups;
      result.diagram.shapes[0].language = "latex";
      await d2.render(result.diagram);
    });
  }, 20000);

  test("raw latex connection render rejects excessive group nesting", async () => {
    await expectLatexGroupLimit(async (d2) => {
      const result = await d2.compile("x -> y: label");
      result.diagram.connections[0].label = excessiveLatexGroups;
      result.diagram.connections[0].language = "latex";
      await d2.render(result.diagram);
    });
  }, 20000);

  test("unicode characters work", async () => {
    const d2 = new D2();
    const result = await d2.compile("こんにちは -> ♒️");
    const svg = await d2.render(result.diagram);
    expect(svg).toContain("<svg");
    expect(svg).toContain("</svg>");
    expect(svg).toContain("こんにちは");
    expect(svg).toContain("♒️");
    await d2.dispose();
  }, 20000);

  test("handles syntax errors correctly", async () => {
    const d2 = new D2();
    try {
      await d2.compile("invalid -> -> syntax");
      throw new Error("Should have thrown syntax error");
    } catch (err) {
      expect(err).toBeDefined();
      expect(err.message).not.toContain("Should have thrown syntax error");
    }
    await d2.dispose();
  }, 20000);

  test("handles unanimated multi-board error correctly", async () => {
    const d2 = new D2();
    const source = `
  x -> y
  layers: {
    numbers: {
      1 -> 2
    }
  }
  `;
    const result = await d2.compile(source);
    try {
      await d2.render(result.diagram, { target: "*" });
      throw new Error("Should have thrown compile error");
    } catch (err) {
      expect(err).toBeDefined();
      expect(err.message).not.toContain("Should have thrown compile error");
    }
    await d2.dispose();
  }, 20000);

  test("handles invalid imports correctly", async () => {
    const d2 = new D2();
    const fs = {
      "folder/index.d2": "a: @../invalid",
      "import.d2": "x: {shape: circle}",
    };
    const inputPath = "folder/index.d2";
    try {
      await d2.compile({ fs, inputPath });
      throw new Error("Should have thrown compile error");
    } catch (err) {
      expect(err).toBeDefined();
      expect(err.message).not.toContain("Should have thrown compile error");
    }
    await d2.dispose();
  }, 20000);

  test("theme overrides work correctly", async () => {
    const d2 = new D2();

    // B1 controls arrow/border color
    const resultOverridden = await d2.compile(`
  vars: {
    d2-config: {
      theme-overrides: {
        B1: "#000000"
      }
    }
  }

  a -> b
  `);

    expect(resultOverridden.renderOptions.themeOverrides).toBeDefined();
    expect(resultOverridden.renderOptions.themeOverrides.b1).toBe("#000000");

    const svgOverridden = await d2.render(
      resultOverridden.diagram,
      resultOverridden.renderOptions
    );

    expect(svgOverridden).toContain("fill:#000000");
    await d2.dispose();
  }, 20000);

  test("grid layout with elk engine matches go rendering", async () => {
    const d2 = new D2();
    const source = `vars: {
    d2-config: {
      layout-engine: elk
    }
  }

  group: "" {
    grid-rows: 1
    grid-gap: 0
    1
    2
    3
  }`;
    const result = await d2.compile(source);
    expect(result.diagram).toBeDefined();

    const svg = await d2.render(result.diagram);
    expect(svg).toContain("<svg");
    expect(svg).toContain("</svg>");

    const groupMatch = svg.match(
      /<g class="Z3JvdXA="[^>]*>[\s\S]*?<rect[^>]*width="([^"]*)"[^>]*height="([^"]*)"[^>]*>/
    );
    expect(groupMatch).not.toBeNull();
    const groupWidth = parseFloat(groupMatch[1]);
    const groupHeight = parseFloat(groupMatch[2]);

    const element1Match = svg.match(
      /<g class="Z3JvdXAuMQ=="[^>]*>[\s\S]*?<rect[^>]*width="([^"]*)"[^>]*height="([^"]*)"[^>]*>/
    );
    expect(element1Match).not.toBeNull();
    const element1Width = parseFloat(element1Match[1]);
    const element1Height = parseFloat(element1Match[2]);

    expect(groupHeight).toBe(element1Height);

    // Verify the grid elements are rendered correctly with elk layout
    expect(svg).toContain("Z3JvdXA="); // "group" base64 encoded
    expect(svg).toContain(">1</text>"); // Should contain the "1" element
    expect(svg).toContain(">2</text>"); // Should contain the "2" element
    expect(svg).toContain(">3</text>"); // Should contain the "3" element
    await d2.dispose();
  }, 20000);

  test("ELK checks the selected board, including when the root uses pins", async () => {
    const d2 = new D2();
    try {
      const source = "pin.top: 40\nlayers: {ok: {x -> y}; bad: {a.left: 20}}";
      const svg = await d2.renderSVG(source, { layout: "elk", target: "layers.ok" });
      expect(svg).toContain(">x</text>");
      await rejects(
        d2.renderSVG(source, { layout: "elk", target: "layers.bad" }),
        /does not support locked positions/
      );
    } finally {
      await d2.dispose();
    }
  });

  test("default layout matches explicit TALA and rejects retired Dagre for SVG and text", async () => {
    const d2 = new D2();
    try {
      const source = "a -> b; a -> c; c -> b";
      for (const ascii of [false, true]) {
        const implicit = await d2.compile(source, { ascii });
        const explicit = await d2.compile(source, { ascii, layout: "tala" });
        expect(implicit.diagram).toEqual(explicit.diagram);
        await rejects(
          d2.compile(source, { ascii, layout: "dagre" }),
          /dagre is deprecated, use tala instead/
        );
      }
      await rejects(
        d2.validate(source, { layout: "dagre" }),
        /dagre is deprecated, use tala instead/
      );
      await rejects(
        d2.compile("", { layout: "dagre" }),
        /dagre is deprecated, use tala instead/
      );
      await rejects(
        d2.compile(source, { layout: "DAGRE" }),
        /dagre is deprecated, use tala instead/
      );
      expect(await d2.format("vars.d2-config.layout-engine: dagre\na -> b")).toBe(
        "vars.d2-config.layout-engine: tala\na -> b\n"
      );
      await rejects(
        d2.compile("vars.d2-config.layout-engine: custom\na -> b"),
        /layout option 'custom' not recognized/i
      );
      await rejects(
        d2.compile('vars.d2-config.layout-engine: "custom;layout"\na -> b'),
        /layout option 'custom;layout' not recognized/
      );
    } finally {
      await d2.dispose();
    }
  }, 30000);

  test("layout engine switching works across bundled engines", async () => {
    const d2 = new D2();

    const testDiagram = `a -> b
  a -> c
  b -> d
  c -> d`;
    const sourceForLayout = (layout) => `${testDiagram}

vars: {
  d2-config: {
    layout-engine: ${layout}
    ${layout === "tala" ? "data: { tala-seeds: [1] }" : ""}
  }
}`;

    for (const layout of ["tala", "elk"]) {
      const result = await d2.compile(sourceForLayout(layout));
      expect(result.diagram).toBeDefined();

      const svg = await d2.render(result.diagram);
      expect(svg).toContain("<svg");
      expect(svg).toContain("</svg>");
    }

    await d2.dispose();
  }, 30000);

  test("layout engine switching works (elk -> tala -> elk)", async () => {
    const d2 = new D2();

    const testDiagram = `a -> b
  a -> c
  b -> d
  c -> d`;
    const sourceForLayout = (layout) => `${testDiagram}

vars: {
  d2-config: {
    layout-engine: ${layout}
    ${layout === "tala" ? "data: { tala-seeds: [1] }" : ""}
  }
}`;

    const results = [];
    // Returning to ELK after switching engines triggered a panic in the past.
    for (const layout of ["elk", "tala", "elk"]) {
      const result = await d2.compile(sourceForLayout(layout));
      expect(result.diagram).toBeDefined();
      results.push(result);
    }

    for (const result of results) {
      const svg = await d2.render(result.diagram);
      expect(svg).toContain("<svg");
      expect(svg).toContain("</svg>");
    }

    await d2.dispose();
  }, 30000);

  test("version returns a string", async () => {
    const d2 = new D2();
    const version = await d2.version();
    expect(version).toBeDefined();
    expect(typeof version).toBe("string");
    expect(version).toMatch(/^(v\d+\.\d+\.\d+(?:-[\w.-]+)?|[0-9a-f]{7,40})$/);
    await d2.dispose();
  }, 20000);

  test("jsVersion returns d2js version string", async () => {
    const d2 = new D2();
    const jsVersion = await d2.jsVersion();
    expect(jsVersion).toBeDefined();
    expect(typeof jsVersion).toBe("string");
    expect(jsVersion.length).toBeGreaterThan(0);
    await d2.dispose();
  }, 20000);

  test("ASCII render works", async () => {
    const d2 = new D2();
    const result = await d2.compile("x -> y");
    const ascii = await d2.render(result.diagram, { ascii: true });
    expect(ascii).toBeDefined();
    expect(typeof ascii).toBe("string");
    expect(ascii).toContain("x");
    expect(ascii).toContain("y");
    // ASCII art uses box drawing characters for connections
    expect(ascii).toContain("┌") ||
      expect(ascii).toContain("└") ||
      expect(ascii).toContain("│");
    await d2.dispose();
  }, 20000);

  test("ASCII render with multiple shapes works", async () => {
    const d2 = new D2();
    const result = await d2.compile(`
      a: {shape: rectangle}
      b: {shape: circle} 
      c: {shape: diamond}
      a -> b
      b -> c
    `);
    const ascii = await d2.render(result.diagram, { ascii: true });
    expect(ascii).toBeDefined();
    expect(typeof ascii).toBe("string");
    expect(ascii).toContain("a");
    expect(ascii).toContain("b");
    expect(ascii).toContain("c");
    await d2.dispose();
  }, 20000);

  test("ASCII mode options work correctly", async () => {
    const d2 = new D2();
    const result = await d2.compile("x -> y");

    // Test extended mode (default)
    const asciiExtended = await d2.render(result.diagram, {
      ascii: true,
      asciiMode: "extended",
    });
    expect(asciiExtended).toBeDefined();
    expect(typeof asciiExtended).toBe("string");
    expect(asciiExtended).toMatch(/[┌┐└┘│─]/); // Should contain Unicode box chars

    // Test standard mode
    const asciiStandard = await d2.render(result.diagram, {
      ascii: true,
      asciiMode: "standard",
    });
    expect(asciiStandard).toBeDefined();
    expect(typeof asciiStandard).toBe("string");
    expect(asciiStandard).not.toMatch(/[┌┐└┘│─]/); // Should not contain Unicode box chars
    expect(asciiStandard).toMatch(/[+\-|]/); // Should contain basic ASCII chars

    // Modes should produce different outputs
    expect(asciiExtended).not.toBe(asciiStandard);

    await d2.dispose();
  }, 20000);
});
