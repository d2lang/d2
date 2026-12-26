import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { test } from "node:test";
import { chromium, webkit } from "playwright-core";
import { PNG } from "pngjs";

const [mode, inputDir] = process.argv.slice(2);
assert.ok(
  ["packed", "native"].includes(mode) && inputDir,
  "usage: node smoke.mjs packed|native INPUT_DIR"
);
const origin = "http://localhost:4173";
const sharedBorderFixtures = {
  "shared-border": "shared-border.d2",
  "shared-grid": "shared-grid.d2",
  "shared-elbow": "shared-elbow.d2",
};
const fixtures = {
  ...sharedBorderFixtures,
  "tooltip-focus": "tooltip-focus.d2",
  playback: "playback.d2",
  "fractional-motion": "fractional-motion.d2",
  "reduced-poster": "reduced-poster.d2",
  departure: "departure.d2",
  "connection-navigation": "connection-navigation.d2",
  "layer-steps": "layer-steps.d2",
  "layer-route": "layer-route.d2",
  "layer-zoom": "../../../../docs/examples/layer-zoom.d2",
  "checkout-rollout": "../../../../docs/examples/connection-icons/checkout-rollout.d2",
};
const fixtureNames = Object.keys(fixtures);

// Set the actual CSS animation clocks. Waiting for paint after a seek avoids
// depending on when the worker, fonts or CI runner finished loading.
async function seek(page, ms) {
  await page.evaluate(async (ms) => {
    const animations = document.getAnimations();
    for (const animation of animations) {
      animation.pause();
      animation.currentTime = ms;
    }
    await document.fonts.ready;
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  }, ms);
}

// Sample between 60 Hz ticks. The same live marker should cover all five
// diagram units continuously across both directions and hold at each endpoint.
async function checkFractionalMotion(page) {
  // Read the browser's own playback state before seek() pauses the clocks.
  const running = () => page.evaluate(() =>
    document.getAnimations().filter((animation) => animation.playState === "running").length
  );
  assert.ok(await running() > 0, "native motion plays with no media preference");
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.reload();
  assert.equal(await running(), 0, "reduced motion pauses unattended native playback");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  const at = async (ms) => {
    await seek(page, ms);
    return page.evaluate(() => {
      const markers = [...document.querySelectorAll(".bWFya2Vy ellipse")].filter(
        (marker) => !marker.closest("defs")
      );
      if (markers.length !== 1) {
        throw new Error("expected one persistent moving marker, found " + markers.length);
      }
      const marker = markers[0];
      const bounds = marker.getBoundingClientRect();
      const world = document.querySelector("svg.d2-svg").getScreenCTM();
      return new DOMPoint(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2)
        .matrixTransform(world.inverse()).x;
    });
  };
  const origin = await at(200);
  const ease = (t) => t < 0.5 ? 4 * t ** 3 : 1 - 4 * (1 - t) ** 3;
  for (const [ms, distance] of [
    [1199, 0], [1450, 5 / 16], [1481, 5 * ease(0.281)],
    [1692, 5 * ease(0.492)], [1697, 5 * ease(0.497)], [1950, 75 / 16],
    [2200, 5], [2350, 5], [2704, 5 * (1 - ease(0.304))], [3420, 0], [3600, 0],
  ]) {
    assert.ok(Math.abs((await at(ms)) - origin - distance) < 0.012, `marker position at ${ms}ms`);
  }
  await seek(page, 1700);
  const paint = await page.locator(".bWFya2Vy ellipse").evaluate((el) => getComputedStyle(el).fill);
  assert.equal(paint, "rgb(128, 0, 128)", "the moving marker is purple halfway through its color change");
  await page.emulateMedia({ reducedMotion: "reduce" });
  assert.ok(Math.abs((await at(1690)) - origin) < 0.012, "reduced motion holds the authored start");
  assert.ok(Math.abs((await at(2350)) - origin - 5) < 0.012, "reduced motion reaches the authored endpoint");
  await page.emulateMedia({ reducedMotion: "no-preference" });
}

// Connection labels wrap their text inside the edge group. Exercise the rendered
// hit target in both directions and verify which board becomes accessible.
async function checkConnectionNavigation(page) {
  const documentURL = origin + "/connection-navigation.svg";
  for (const reducedMotion of ["no-preference", "reduce"]) {
    await page.emulateMedia({ reducedMotion });
    await page.goto(documentURL);
    const requests = [];
    const record = (request) => {
      if (request.isNavigationRequest()) requests.push(request.url());
    };
    page.on("request", record);
    try {
      for (const [from, to] of [
        ["Open detail", "Return to overview"],
        ["Return to overview", "Open detail"],
      ]) {
        const source = page.getByRole("link", { name: from, exact: true });
        assert.equal(await page.getByRole("link", { name: to, exact: true }).count(), 0);
        await source.locator("text").click();
        await page.getByRole("link", { name: to, exact: true }).waitFor();
        assert.equal(await source.count(), 0, "the previous board leaves the accessibility tree");
        assert.equal(new URL(page.url()).pathname, "/connection-navigation.svg");
        assert.equal(await page.evaluate(() => !!document.querySelector(":target")), true);
      }
    } finally {
      page.off("request", record);
    }
    assert.deepEqual(requests, [], "board links must stay within their SVG document");
  }
  await page.emulateMedia({ reducedMotion: "no-preference" });
}

async function checkReducedPoster(page) {
  const artwork = page.locator("svg.d2-svg").first();
  const frame = () => artwork.evaluate((svg) => [...svg.children]
    .filter((g) => g.getAttribute("style")?.includes("d2Transition"))
    .findIndex((g) => getComputedStyle(g).opacity === "1" && getComputedStyle(g).clipPath === "none"));
  const moving = artwork.locator("[data-d2-moving]").first();
  const still = artwork.locator("[data-d2-still]").first();
  await seek(page, 1300);
  assert.ok(await frame() > 0, "ordinary playback displays an intermediate frame");
  assert.equal(await still.isVisible(), false);
  await page.emulateMedia({ reducedMotion: "reduce" });
  assert.equal(await frame(), 0, "enabling reduced motion holds the last authored board");
  assert.equal(await moving.isVisible(), false);
  assert.ok(await still.isVisible(), "embedded motion has a still image on that board");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  assert.ok(await frame() > 0, "restoring the preference returns to the tween");
}

const progressSelector = 'rect[class^="d2-progress-"]';

// Compare all of the board artwork, including the pixels underneath the progress indicator.
async function boardScreenshot(page) {
  const progress = page.locator('[class^="d2-progress-"]');
  await progress.evaluateAll((shapes) => shapes.forEach((s) => s.style.setProperty("visibility", "hidden")));
  try {
    return PNG.sync.read(await page.screenshot());
  } finally {
    await progress.evaluateAll((shapes) => shapes.forEach((s) => s.style.removeProperty("visibility")));
  }
}

async function checkBoundary(page) {
  for (const ms of [0, 1500, 2000]) {
    await seek(page, ms);
    assert.equal(await footerColor(page, "bar", 0.5), "ffffff", `clear board gap at ${ms}ms`);
    assert.equal(await footerColor(page, "bar", 0.25), ms === 1500 ? "000000" : "c2c2c2", `played and unplayed track at ${ms}ms`);
  }
  await page.emulateMedia({ reducedMotion: "reduce" });
  assert.equal(await footerColor(page, "bar", 0.75), "ffffff", "reduced motion hides the unplayed track");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  const pictures = new Map();
  for (const [ms, stage] of [
    [500, "before"],
    [999.9, "before"],
    [1000, "after"],
    [1000.1, "after"],
    [1500, "after"],
    [1999.9, "after"],
    [2000, "before"],
  ]) {
    await seek(page, ms);
    const progress = await page.locator(progressSelector).evaluate((line) => {
      const viewport = line.ownerSVGElement;
      const artwork = viewport.querySelector("svg.d2-svg");
      const bounds = line.getBoundingClientRect();
      const scale = viewport.getScreenCTM().a;
      return {
        visible: getComputedStyle(line).visibility,
        width: bounds.width,
        total: viewport.viewBox.baseVal.width * scale,
        gap: (bounds.top - artwork.getBoundingClientRect().bottom) / scale,
      };
    });
    assert.equal(progress.visible, "visible", `progress hidden at ${ms}ms`);
    assert.ok(Math.abs(progress.gap - 8) < 0.1, `artwork gap at ${ms}ms: ${progress.gap}px`);
    const expected = progress.total * ((ms % 2000) / 2000);
    assert.ok(
      Math.abs(progress.width - expected) <= 1,
      `progress at ${ms}ms: ${progress.width}px, expected ${expected}px`
    );
    const hit = await page.evaluate((ms) => {
      const links = [...document.querySelectorAll("a")].filter(
        (a) => getComputedStyle(a).visibility === "visible"
      );
      // The actor and its detached badge share a destination and one tab stop.
      const actor = links.find((a) => a.tabIndex >= 0);
      const badge = links.find((a) => a.tabIndex === -1);
      if (links.length !== 2 || !actor || !badge) {
        throw new Error(`Expected one visible actor link and badge at ${ms}ms`);
      }
      const icon = badge.querySelector(".appendix-icon > svg").getBoundingClientRect();
      const rect = actor.querySelector("g.shape rect").getBoundingClientRect();
      // Sample midway down the left padding, clear of the centered name.
      // A fixed offset from the corner can land on the rounded outline.
      const x = Math.floor(rect.left + rect.width / 8);
      const y = Math.floor(rect.top + rect.height / 2);
      const linkAt = (x, y) => document.elementFromPoint(x, y)?.closest("a");
      return {
        x, y,
        href: actor.getAttribute("href"),
        actorHit: linkAt(x, y) === actor,
        badgeHit: linkAt(icon.left + icon.width / 2, icon.top + icon.height / 2) === badge,
        badgeHref: badge.getAttribute("href"),
        badgeHidden: badge.getAttribute("aria-hidden"),
      };
    }, ms);
    assert.ok(hit.actorHit && hit.badgeHit, `actor and badge receive clicks at ${ms}ms`);
    assert.equal(hit.href, "https://example.org/" + stage, `active actor link at ${ms}ms`);
    assert.equal(hit.badgeHref, hit.href, `active badge destination at ${ms}ms`);
    assert.equal(hit.badgeHidden, "true", `badge is hidden from assistive technology at ${ms}ms`);
    const { data: pixels, width } = await boardScreenshot(page);
    const offset = (width * hit.y + hit.x) * 4;
    assert.equal(
      pixels.toString("hex", offset, offset + 3),
      stage === "before" ? "fca311" : "0088ff",
      `actor paint at ${ms}ms`
    );
    if (pictures.has(stage)) {
      assert.ok(pictures.get(stage).equals(pixels), "board flashed at " + ms + "ms");
    } else {
      pictures.set(stage, pixels);
    }
  }
  assert.ok(
    !pictures.get("before").equals(pictures.get("after")),
    "both boards painted identically"
  );
}

// An SVG motion-path URL can resolve at a different scale than its painted
// connection in a zoomed document. Check both an inline diagram and the
// gallery's iframe against the actual painted wires.
async function checkConnectionIconPositions(page, svg, embedded) {
  await page.goto(origin);
  let frame = page.mainFrame();
  if (embedded) {
    await page.setContent('<body style="zoom:1.5"><iframe style="width:600px;height:190px;border:0"></iframe>');
    await page.locator("iframe").evaluate((iframe, svg) => {
      iframe.srcdoc = '<style>body{margin:0}body>svg{width:100%;display:block}</style>' + svg;
    }, svg);
    frame = page.frames().find((f) => f.parentFrame() === page.mainFrame());
  } else {
    await page.setContent('<style>body{zoom:1.5}body>svg{width:600px;display:block}</style>' + svg);
  }
  await frame.locator(".d2-moving-icons").first().waitFor({ state: "attached" });
  // Paint a small magenta center in each real dot. A copy of the visible
  // connection drawn over the centers should cover every one of them.
  await frame.evaluate(() => {
    for (const wire of document.querySelectorAll("path.connection")) {
      const edge = wire.parentElement;
      if (!edge.querySelector(".d2-moving-icons")) continue;
      for (const dot of edge.querySelectorAll("defs circle")) {
        dot.style.fill = "#ff00ff";
        dot.setAttribute("r", "1.5");
      }
      const cover = document.createElementNS(wire.namespaceURI, "path");
      cover.setAttribute("d", wire.getAttribute("d"));
      cover.setAttribute("class", "test-wire-cover");
      cover.setAttribute("style", "fill:none;stroke:black;stroke-width:5;display:none");
      edge.append(cover);
    }
  });
  const centerPixels = async () => {
    const { data } = PNG.sync.read(await page.screenshot());
    let count = 0;
    for (let i = 0; i < data.length; i += 4) {
      if (data[i] > 210 && data[i + 1] < 70 && data[i + 2] > 210) count++;
    }
    return count;
  };
  for (const ms of [370, 6420, 9470]) {
    await seek(frame, ms);
    for (const covered of [false, true]) {
      await frame.locator(".test-wire-cover").evaluateAll((paths, show) => {
        for (const path of paths) path.style.display = show ? "inline" : "none";
      }, covered);
      const count = await centerPixels();
      if (covered) assert.equal(count, 0, `icon centers off their wires at ${ms}ms`);
      else assert.ok(count >= 8, `expected visible icon centers at ${ms}ms`);
    }
  }
}

// Compare each frame with the same frame after hiding one fixture paint. This
// measures pixels that paint actually contributed, including SVG <use> copies.
// Unrelated text antialiasing and the browser's color profile cancel out.
async function checkDeparture(page) {
  const probes = {
    client: '[fill="#fca311"]',
    api: '[fill="#02c39a"]',
    message: '[stroke="#8000ff"], [fill="#8000ff"]',
  };
  const style = await page.evaluateHandle(() => {
    const style = document.createElementNS("http://www.w3.org/2000/svg", "style");
    document.documentElement.append(style);
    return style;
  });
  const samples = [500];
  for (let ms = 1001; ms < 1400; ms += 16) samples.push(ms);
  samples.push(1399.9, 1450);
  for (const ms of samples) {
    await seek(page, ms);
    const baseline = PNG.sync.read(await page.screenshot()).data;
    const painted = {};
    for (const [role, selector] of Object.entries(probes)) {
      await style.evaluate((style, selector) => {
        style.textContent = `${selector} { opacity: 0 !important }`;
      }, selector);
      const withoutRole = PNG.sync.read(await page.screenshot()).data;
      painted[role] = !baseline.equals(withoutRole);
    }
    await style.evaluate((style) => {
      style.textContent = "";
    });
    if (ms === 500) {
      assert.deepEqual(
        painted,
        { client: true, api: true, message: true },
        "initial sequence paint"
      );
    }
    if (painted.message) {
      assert.ok(
        painted.client && painted.api,
        `sequence message outlived an actor at ${ms}ms: ${JSON.stringify(painted)}`
      );
    }
    if (ms === 1450) {
      assert.deepEqual(
        painted,
        { client: false, api: false, message: false },
        "departed sequence paint"
      );
    }
  }
}

async function checkLayerZoom(page) {
  const links = page.locator("a[href^='#']");
  async function scales(ms) {
    await seek(page, ms);
    return links.evaluateAll((links) => links.map((link) => link.getScreenCTM().a));
  }
  async function visible() {
    return links.evaluateAll((links) =>
      links.map((link) => getComputedStyle(link).visibility === "visible")
    );
  }

  assert.ok(
    await page.evaluate(() =>
      document.getAnimations().some((clock) => clock.playState === "running")
    ),
    "the positive interval starts playback without a click"
  );
  await seek(page, 500);
  assert.deepEqual(await visible(), [true, false], "playback starts on the overview");
  const entering = await scales(2800);
  const closer = await scales(2950);
  assert.ok(closer.every((scale, i) => scale > entering[i]), "autoplay zooms into the layer");
  await seek(page, 3500);
  assert.deepEqual(await visible(), [false, true], "playback reaches the inner board");
  const leaving = await scales(5100);
  const farther = await scales(5250);
  assert.ok(farther.every((scale, i) => scale < leaving[i]), "autoplay zooms out on wraparound");
  await seek(page, 6000);
  assert.deepEqual(await visible(), [true, false], "the next loop starts on the overview");

  await links.first().click();
  assert.equal(
    await page.locator(progressSelector).evaluate((line) => getComputedStyle(line).animationPlayState),
    "paused",
    "opening a layer pauses the progress clock in the footer"
  );
  const clickEntering = await scales(800);
  const clickCloser = await scales(950);
  assert.ok(clickCloser.every((scale, i) => scale > clickEntering[i]), "clicking zooms in");
  await seek(page, 12500);
  assert.deepEqual(await visible(), [false, true], "manual selection holds the inner board");

  await links.last().click();
  const clickLeaving = await scales(100);
  const clickFarther = await scales(250);
  assert.ok(clickFarther.every((scale, i) => scale < clickLeaving[i]), "clicking back zooms out");
  await seek(page, 9500);
  assert.deepEqual(await visible(), [true, false], "back link restores the overview");

  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(origin + "/layer-zoom.svg");
  assert.equal(
    await page.locator(progressSelector).evaluate((line) => getComputedStyle(line).visibility),
    "hidden",
    "reduced motion hides the moving progress line"
  );
  const reducedScales = await scales(0);
  for (const [ms, expected] of [
    [2999, [true, false]],
    [3000, [false, true]],
    [5999, [false, true]],
    [6000, [true, false]],
  ]) {
    assert.deepEqual(await scales(ms), reducedScales, "reduced motion keeps both boards still");
    assert.deepEqual(await visible(), expected, "reduced motion cuts at the interval boundary");
  }
  await links.first().click();
  await seek(page, 0);
  assert.deepEqual(await visible(), [false, true], "reduced motion enters the layer immediately");
  await links.last().click();
  await seek(page, 0);
  assert.deepEqual(await visible(), [true, false], "reduced motion returns immediately");
}

async function footerColor(page, surface = "matte", fraction = 0) {
  const point = await page.locator(progressSelector).evaluate((line, [surface, fraction]) => {
    const viewport = line.ownerSVGElement;
    const x = surface === "bar" ? Math.round(line.width.baseVal.value * fraction) : 2;
    const y = line.y.baseVal.value + (surface === "matte" ? -4 : line.height.baseVal.value / 2);
    const point = new DOMPoint(x, y).matrixTransform(viewport.getScreenCTM());
    return { x: Math.floor(point.x), y: Math.floor(point.y) };
  }, [surface, fraction]);
  const { data, width } = PNG.sync.read(await page.screenshot());
  const pixel = 4 * (point.y * width + point.x);
  return data.toString("hex", pixel, pixel + 3);
}

async function checkLayerSteps(page) {
  const links = page.locator("a");
  async function checkBoard(ms, label, color) {
    await seek(page, ms);
    const active = await links.evaluateAll((links) =>
      links
        .filter((link) => {
          const r = link.getBoundingClientRect();
          const hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
          return hit?.closest("a") === link;
        })
        .map((link) => link.querySelector("text").textContent)
    );
    assert.deepEqual(active, [label], `active board at ${ms}ms`);
    assert.equal(await footerColor(page), color, `footer below ${label} at ${ms}ms`);
    const ink = { f0cfb0: "0f304f", a0c0e0: "5f3f1f", "757575": "ffffff" }[color];
    assert.equal(await footerColor(page, "line"), ink, `progress on ${label} at ${ms}ms`);
    assert.equal(await footerColor(page, "bar", 0.5), color, `clear board gap on ${label} at ${ms}ms`);
  }

  for (const [ms, label, color] of [
    [500, "Enter detail", "f0cfb0"],
    [1500, "Return to overview", "a0c0e0"],
    [2500, "Return from detail step", "757575"],
    [3500, "Enter from overview step", "f0cfb0"],
    [4500, "Enter detail", "f0cfb0"],
  ]) {
    await checkBoard(ms, label, color);
  }
  await seek(page, 3500);
  await page.getByRole("link", { name: "Enter from overview step" }).click();
  assert.equal(await page.locator(progressSelector).evaluate((line) => getComputedStyle(line).animationPlayState), "paused");
  await seek(page, 150);
  assert.equal(await footerColor(page), "f0cfb0", "the camera pans across the source board first");
  await seek(page, 280);
  const matte = await footerColor(page);
  assert.ok(!["f0cfb0", "a0c0e0"].includes(matte), "footer crossfades on entry");
  const ink = Buffer.from(await footerColor(page, "line"), "hex");
  assert.equal(await footerColor(page, "bar", 0.5), matte, "chapter gap exposes the camera's blended matte");
  const track = Buffer.from(await footerColor(page, "bar", 0.9), "hex");
  assert.ok(Buffer.from(matte, "hex").every((c, i) => Math.abs(track[i] - (0.76 * c + 0.24 * ink[i])) <= 2), "the faint track follows the camera's current ink");
  assert.ok(
    Buffer.from(matte, "hex").every((v, i) => Math.abs(255 - v - ink[i]) <= 3),
    `progress follows the camera's blended background (${matte}, ${ink.toString("hex")})`
  );
  await checkBoard(500, "Return to overview", "a0c0e0");
  await checkBoard(1800, "Return from detail step", "757575");
  await page.getByRole("link", { name: "Return from detail step" }).click();
  await seek(page, 0);
  assert.equal(await footerColor(page), "757575", "return starts with the selected step's color");
  await checkBoard(500, "Enter detail", "f0cfb0");
  await checkBoard(1800, "Enter from overview step", "f0cfb0");
}

async function checkLayerRoute(page) {
  // Make the transparent shipping board visibly different from a white matte.
  const setBackdrop = () => page.evaluate(() => {
    document.documentElement.style.background = "#E3EBF2";
  });
  await setBackdrop();
  await page.mouse.move(1, 1);
  const frames = page.locator("g[id^='d2-frame-']");
  const pictures = [];
  async function picture(ms) {
    await seek(page, ms);
    return boardScreenshot(page);
  }
  for (const ms of [500, 2500, 4500, 6500]) pictures.push(await picture(ms));
  assert.equal(await footerColor(page), "e3ebf2", "the shipping footer preserves transparency");
  assert.equal(await footerColor(page, "line"), "000000", "transparent shipping uses the theme canvas to pick ink");

  // At a fractional display scale, the edge of the filter's sample band must
  // not contribute a row of ink through a chapter gap.
  await seek(page, 4500);
  const untouched = await page.locator(progressSelector).evaluate((line) => {
    const bounds = line.getBoundingClientRect();
    const svg = line.ownerSVGElement;
    const point = new DOMPoint(Math.round(svg.viewBox.baseVal.width * 0.8), 0).matrixTransform(svg.getScreenCTM());
    return { x: Math.floor(point.x), top: Math.floor(bounds.top) - 2, bottom: Math.ceil(bounds.bottom) };
  });
  const strip = PNG.sync.read(await page.screenshot());
  for (let y = untouched.top; y < Math.min(strip.height, untouched.bottom); y++) {
    const off = 4 * (y * strip.width + untouched.x);
    assert.equal(strip.data.toString("hex", off, off + 3), pictures[2].data.toString("hex", off, off + 3), `ink inside a clear chapter gap at row ${y}`);
  }

  async function accessibleBoard(board) {
    await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(resolve)));
    const snapshot = await page.locator("svg").first().ariaSnapshot();
    const labels = [
      "Catalog", "Go to shipping", "Product specifications", "Shipping queue", "Archived orders",
    ];
    for (const [i, label] of labels.entries()) {
      assert.equal(snapshot.includes(label), i === board, `accessible label for board ${i}`);
    }
  }
  async function atBoard(ms, board) {
    const actual = await picture(ms);
    const expected = pictures[board];
    // Chromium can round an antialiased pixel by one level as the camera settles.
    const mismatch = actual.data.findIndex((value, i) => Math.abs(value - expected.data[i]) > 1);
    if (mismatch !== -1) {
      const pixel = Math.floor(mismatch / 4);
      const x = pixel % actual.width;
      const y = Math.floor(pixel / actual.width);
      const rgba = (image) => image.data.toString("hex", pixel * 4, pixel * 4 + 4);
      assert.fail(`board ${board} at ${ms}ms, pixel (${x}, ${y}): expected #${rgba(expected)}, got #${rgba(actual)}`);
    }
  }
  async function scales(ms, from, to) {
    await seek(page, ms);
    return frames.evaluateAll(
      (frames, pair) => pair.map((i) => frames[i].querySelector("text").getScreenCTM().a),
      [from, to]
    );
  }
  async function settledCamera(board) {
    const state = await frames.nth(board).locator(":scope > g > g").evaluate((camera) => {
      const s = getComputedStyle(camera);
      const animated = camera.getAnimations().some((a) => a.effect.getComputedTiming().progress !== null);
      return [s.transform, s.opacity, s.visibility, animated];
    });
    assert.deepEqual(state, ["none", "1", "visible", false], `camera released board ${board}`);
  }
  async function checkLeg(start, duration, from, to, inward, portalLabel) {
    // The scale changes early on exit and late on entry. The other phase pans.
    const a = await scales(start + duration * (inward ? 0.8 : 0.1), from, to);
    const b = await scales(start + duration * (inward ? 0.95 : 0.25), from, to);
    assert.ok(
      b.every((scale, i) => (inward ? scale > a[i] : scale < a[i])),
      `zoom ${inward ? "in" : "out"} from board ${from} to ${to}`
    );
    const parent = frames.nth(inward ? from : to);
    const distance = await parent.locator("a").filter({ hasText: portalLabel }).evaluate((link) => {
      const svg = link.closest("svg.d2-svg");
      const view = svg.viewBox.baseVal;
      const center = new DOMPoint(view.x + view.width / 2, view.y + view.height / 2);
      const screen = center.matrixTransform(svg.getScreenCTM());
      const rect = link.querySelector(".shape rect").getBoundingClientRect();
      return Math.hypot(rect.x + rect.width / 2 - screen.x, rect.y + rect.height / 2 - screen.y);
    });
    assert.ok(distance < 1, `camera centers the enclosing board's ${portalLabel} portal`);
  }

  // Product detail → catalog → overview → shipping. Each waypoint holds
  // for 250ms in addition to the three 300ms camera moves.
  await atBoard(4599, 2);
  await accessibleBoard(2);
  await checkLeg(4600, 300, 2, 1, false, "Product detail");
  for (const ms of [4925, 5125]) {
    await atBoard(ms, 1);
    assert.equal(await footerColor(page), "d1e0ca", "the catalog matte holds with its artwork");
  }
  // Switching motion preferences mid-route preserves the tour's current time.
  await page.emulateMedia({ reducedMotion: "reduce" });
  await accessibleBoard(2);
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await accessibleBoard(1);
  await checkLeg(5150, 300, 1, 0, false, "Catalog");
  for (const ms of [5475, 5675]) {
    await atBoard(ms, 0);
    assert.equal(await footerColor(page), "efe4d5", "the overview matte holds with its artwork");
  }
  await checkLeg(5700, 300, 0, 3, true, "Shipping");
  await atBoard(6000, 3);

  // An arrowhead can be defined in another board that is currently hidden.
  const markerID = await frames.first().locator("marker").first().getAttribute("id");
  const arrow = frames.nth(3).locator("[marker-end]").first();
  await arrow.evaluate((edge, id) => edge.setAttribute("marker-end", `url(#${id})`), markerID);
  await atBoard(6500, 3);
  await seek(page, 8500);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await accessibleBoard(4);
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await accessibleBoard(4);

  await seek(page, 2500);
  await page.getByText("Go to shipping", { exact: true }).click();
  await page.mouse.move(1, 1);
  await checkLeg(0, 450, 1, 0, false, "Catalog");
  for (const ms of [475, 675]) {
    await atBoard(ms, 0);
    assert.equal(await footerColor(page), "efe4d5", "the manual waypoint holds the overview matte");
  }
  await checkLeg(700, 450, 0, 3, true, "Shipping");
  await atBoard(1150, 3);
  await settledCamera(3);
  await atBoard(8500, 3);
  await accessibleBoard(3);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await accessibleBoard(3);
  await page.emulateMedia({ reducedMotion: "no-preference" });

  // The return trip starts on the manually selected board.
  await page.getByRole("link", { name: "Back to overview" }).press("Enter");
  await atBoard(0, 3);
  await atBoard(900, 0);
  await settledCamera(0);
  await accessibleBoard(0);

  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(origin + "/layer-route.svg");
  await setBackdrop();
  // Paint the opening board before advancing the newly loaded timeline.
  await atBoard(0, 0);
  await atBoard(5400, 2);
  await atBoard(5999, 2);
  await atBoard(6000.1, 3);
  await seek(page, 2500);
  await page.getByRole("link", { name: "Go to shipping" }).press("Enter");
  await accessibleBoard(3);
  assert.equal(await footerColor(page), "e3ebf2", "reduced motion immediately opens the transparent board");
  assert.equal(await footerColor(page, "line"), "e3ebf2", "reduced motion hides the line over the host");
  assert.equal(await footerColor(page, "bar", 0.9), "e3ebf2", "reduced motion hides the track over the host");
  await settledCamera(3);
  await page.getByRole("link", { name: "Back to overview" }).press("Enter");
  await accessibleBoard(0);
  assert.equal(await footerColor(page), "efe4d5", "reduced motion restores the overview background");
  await page.goBack();
  await accessibleBoard(3);
  await page.goBack();
  await accessibleBoard(1);
  await page.goForward();
  await accessibleBoard(3);
  await page.emulateMedia({ reducedMotion: "no-preference" });
}

// Compare real CLI and packed-worker output to a single uninterrupted frame.
async function checkSharedBorder(page, svg, fixture) {
  const diffs = await page.evaluate(async ({ source, fixture }) => {
    const doc = new DOMParser().parseFromString(source, "image/svg+xml");
    const board = doc.querySelector("svg.d2-svg");
    // The link badges overlap the right-hand junction. Inspect the underlying
    // border here and exercise the unmodified, linked SVG with Tab below.
    for (const icon of board.querySelectorAll(".appendix-icon")) icon.remove();
    const { x, y, width, height } = board.viewBox.baseVal;
    const reference = doc.cloneNode(true);
    const refBoard = reference.querySelector("svg.d2-svg");
    // Keep the viewport and CSS. Rebuild all reference ink independently from
    // the authored cell coordinates so the control cannot inherit a broken path.
    const paper = refBoard.querySelector(":scope > rect").cloneNode(false);
    refBoard.replaceChildren(paper, ...refBoard.querySelectorAll("style"));
    const geometry = reference.createElementNS("http://www.w3.org/2000/svg", "g");
    geometry.setAttribute("class", "shape");
    refBoard.append(geometry);
    function outline(tag, attributes) {
      const el = reference.createElementNS("http://www.w3.org/2000/svg", tag);
      el.setAttribute("fill", "none");
      el.setAttribute("stroke", "#101010");
      el.setAttribute("stroke-width", "1");
      for (const [key, value] of Object.entries(attributes)) el.setAttribute(key, value);
      geometry.append(el);
    }
    const probes = [[0, 40], [60, 40], [120, 40]];
    if (fixture === "shared-elbow") {
      outline("path", { d: "M 0 0 H 240 V 40 H 120 V 80 H 0 Z" });
      outline("line", { x1: 0, x2: 120, y1: 40, y2: 40 });
      outline("line", { x1: 120, x2: 120, y1: 0, y2: 40 });
      probes.push([120, 0], [240, 40], [120, 80]);
    } else {
      const width = fixture === "shared-grid" ? 240 : 120;
      outline("rect", { x: 0, y: 0, width, height: 80 });
      outline("line", { x1: 0, x2: width, y1: 40, y2: 40 });
      if (fixture === "shared-grid") {
        outline("line", { x1: 120, x2: 120, y1: 0, y2: 80 });
        probes.push([120, 0], [120, 80], [240, 40]);
      }
    }
    async function load(xml) {
      const image = new Image();
      image.src = "data:image/svg+xml;charset=utf-8," +
        encodeURIComponent(new XMLSerializer().serializeToString(xml));
      await image.decode();
      return image;
    }
    const images = await Promise.all([load(doc), load(reference)]);
    const results = [];
    for (const [scale, phase] of [[1, 0], [1, 0.375], [1.25, 0.25], [2, 0.5]]) {
      const frames = images.map(image => {
        const canvas = document.createElement("canvas");
        canvas.width = Math.ceil(width * scale) + 16;
        canvas.height = Math.ceil(height * scale) + 16;
        const ctx = canvas.getContext("2d", { willReadFrequently: true });
        ctx.fillStyle = "white";
        ctx.fillRect(0, 0, canvas.width, canvas.height);
        ctx.drawImage(image, 8 + phase, 8 + phase, width * scale, height * scale);
        return ctx;
      });
      for (const [worldX, worldY] of probes) {
        const px = 8 + Math.floor((worldX - x) * scale + phase);
        const py = 8 + Math.floor((worldY - y) * scale + phase);
        const [actual, control] = frames.map(ctx => ctx.getImageData(px - 3, py - 4, 7, 9).data);
        let max = 0, darkest = 255;
        for (let i = 0; i < actual.length; i += 4) {
          darkest = Math.min(darkest, control[i]);
          max = Math.max(max, Math.abs(actual[i] - control[i]));
        }
        results.push({ fixture, worldX, worldY, scale, phase, max, darkest });
      }
    }
    return results;
  }, { source: svg, fixture });
  for (const result of diffs) {
    assert.ok(result.darkest < 200, "expected ink in control crop " + JSON.stringify(result));
    assert.ok(result.max <= 1, "shared border differs from an uninterrupted frame " + JSON.stringify(result));
  }
}

// Exercise the version reader from the embedding guide in both XML and HTML.
// A legacy animation has a mixed-case XML attribute that HTML lowercases.
async function checkInlineSVG(page, still, animation) {
  await page.goto(origin);
  const result = await page.evaluate((sources) => {
    const legacy = '<svg xmlns="http://www.w3.org/2000/svg" d2Version="v0.12.0"></svg>';
    const version = (svg) => svg.getAttribute("data-d2-version")
      ?? svg.getAttribute("d2Version")
      ?? svg.getAttribute("d2version");
    const xml = new DOMParser();
    document.body.innerHTML = '<svg><path class="shape connection"/></svg>';
    const host = document.querySelector("path");
    const styles = () => {
      const css = getComputedStyle(host);
      return [css.getPropertyValue("stroke-linejoin"), css.getPropertyValue("stroke-linecap")];
    };
    const before = styles();
    const versions = [...sources, legacy].map((source) => {
      const root = xml.parseFromString(source, "image/svg+xml").documentElement;
      const container = document.createElement("div");
      document.body.append(container);
      container.innerHTML = source;
      const inline = container.querySelector("svg");
      return [version(root), version(inline), inline.getAttribute("data-d2-version")];
    });
    const ids = [...document.querySelectorAll("[id]")].map((element) => element.id);
    return { versions, before, after: styles(), duplicates: ids.length - new Set(ids).size };
  }, [still, animation]);
  const current = result.versions[0][0];
  assert.ok(current);
  assert.deepEqual(result.versions, [
    [current, current, current],
    [current, current, current],
    ["v0.12.0", "v0.12.0", null],
  ]);
  assert.ok(result.before.every(Boolean));
  assert.deepEqual(result.after, result.before, "inline diagrams changed host strokes");
  assert.equal(result.duplicates, 0);

  // A long description must not become part of the image name.
  for (const [name, description] of [
    ["Linked cells", "A and B share a border."],
    ["API request", "The client sends a request and then confirms it."],
  ]) {
    const image = page.getByRole("img", { name, exact: true });
    assert.equal(await image.count(), 1, `expected one image named ${name}`);
    assert.equal(
      await image.evaluate((svg) => {
        const desc = document.getElementById(svg.getAttribute("aria-describedby"));
        return desc?.parentElement === svg ? desc.textContent : null;
      }),
      description
    );
  }
}

// The inline SVG has no script. Focus alone should open the right box,
// and a tap inside the diagram must dismiss it even on mobile WebKit.
async function checkTooltipFocus(browser, page, svg) {
  await page.goto(origin);
  await page.setContent("<button>Before</button>" + svg + "<button>After</button>");
  await page.locator("button").first().focus();
  for (const label of ["API contract", "Queue length"]) {
    await page.keyboard.press("Tab");
    assert.equal(await page.locator(".tooltip-trigger:focus").getAttribute("aria-label"), label);
    assert.equal(await page.locator(".focus-tooltip:visible").textContent(), label);
  }
  await page.keyboard.press("Tab");
  assert.equal(await page.locator(".focus-tooltip:visible").count(), 0);

  const mobile = await browser.newPage({
    isMobile: true,
    hasTouch: true,
    viewport: { width: 390, height: 844 },
  });
  try {
    mobile.setDefaultTimeout(5000);
    await mobile.setContent('<meta name="viewport" content="width=device-width, initial-scale=1">' +
      '<style>body>svg { width: 320px }</style>' + svg);
    const boxes = mobile.locator(".focus-tooltip");
    const icons = mobile.locator(".tooltip-trigger circle");
    for (let i = 0; i < 2; i++) {
      await icons.nth(i).tap();
      await boxes.nth(i).waitFor({ state: "visible" });
      assert.equal(await mobile.locator(".focus-tooltip:visible").count(), 1);
    }
    const frame = await mobile.locator("body > svg").boundingBox();
    await mobile.touchscreen.tap(frame.x + 5, frame.y + 5);
    await boxes.nth(1).waitFor({ state: "hidden" });
    assert.equal(await mobile.locator(".focus-tooltip:visible").count(), 0);
  } finally {
    await mobile.close();
  }
}

for (const engine of [chromium, webkit]) {
  test(engine.name() + " " + mode + " board playback", { timeout: 120_000 }, async (t) => {
    const browser = await engine.launch();
    t.after(() => browser.close());
    const page = await browser.newPage({
      viewport: { width: 720, height: 500 },
      reducedMotion: "no-preference",
    });
    // Only the local consumer page and the files actually shipped by npm
    // are available to the browser. No dev server or CDN can mask a bad pack.
    const assets = new Map([
      ["/", { contentType: "text/html", body: "<!doctype html><title>D2 consumer</title>" }],
    ]);
    await page.route("**/*", (route) => {
      const url = new URL(route.request().url());
      if (url.protocol === "blob:" || url.protocol === "data:") return route.continue();
      const asset = url.origin === origin && assets.get(url.pathname);
      return asset ? route.fulfill(asset) : route.abort();
    });
    if (mode === "packed") {
      const pkg = JSON.parse(await readFile(path.join(inputDir, "package.json"), "utf8"));
      const entry = pkg.exports["."].browser;
      assets.set("/d2.js", {
        contentType: "text/javascript",
        body: await readFile(path.join(inputDir, entry)),
      });
      const sources = await Promise.all(
        Object.entries(fixtures).map(async ([name, file]) => ({
          source: await readFile(path.join(import.meta.dirname, file), "utf8"),
          options: Object.hasOwn(sharedBorderFixtures, name) || name === "tooltip-focus" ? {} : { target: "*" },
        }))
      );
      const tile = "data:image/svg+xml," + encodeURIComponent(
        '<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10" viewBox="0 0 20 10"><rect width="20" height="10" fill="purple"/></svg>'
      );
      const fits = ["contain", "cover", "fill", "none", "scale-down"];
      sources.push({
        source: fits.map((fit) => `sample-${fit}: "" {
  shape: image {src: "${tile}"; fit: ${fit}; position: center-right}
  width: 90
  height: 60
}`).join("\n"),
        options: {},
      });
      await page.goto(origin);
      const workerStarted = page.waitForEvent("worker", { timeout: 30_000 });
      const [svgs] = await Promise.all([
        page.evaluate(async (sources) => {
          const { D2 } = await import("/d2.js");
          const d2 = new D2();
          try {
            const report = await d2.validate("panel.grid-gap: 4");
            if (!report.valid || report.diagnostics[0]?.code !== "grid-gap-without-grid") {
              throw new Error("expected a non-fatal grid gap warning from the browser worker");
            }
            const output = [];
            // A static board uses the default target. Playback includes child steps.
            for (const { source, options } of sources) output.push(await d2.renderSVG(source, options));
            return output;
          } finally {
            await d2.dispose();
          }
        }, sources),
        workerStarted,
      ]);
      for (const [i, name] of fixtureNames.entries()) {
        assets.set("/" + name + ".svg", { contentType: "image/svg+xml", body: svgs[i] });
      }
      assets.set("/image-fit.svg", { contentType: "image/svg+xml", body: svgs.at(-1) });
      await page.goto(origin + "/image-fit.svg");
      const mappings = await page.locator("svg[overflow=hidden] > image").evaluateAll((images) =>
        images.map((image) => image.getAttribute("transform"))
      );
      assert.deepEqual(mappings, [
        "matrix(4.5 0 0 4.5 0 7.5)",
        "matrix(6 0 0 6 -30 0)",
        "matrix(4.5 0 0 6 0 0)",
        "matrix(1 0 0 1 70 25)",
        "matrix(1 0 0 1 70 25)",
      ]);
      await page.goto(origin);
    } else {
      for (const name of fixtureNames) {
        assets.set("/" + name + ".svg", {
          contentType: "image/svg+xml",
          body: await readFile(path.join(inputDir, name + ".svg")),
        });
      }
    }
    await checkInlineSVG(
      page,
      assets.get("/shared-border.svg").body.toString(),
      assets.get("/playback.svg").body.toString()
    );
    await checkTooltipFocus(browser, page, assets.get("/tooltip-focus.svg").body.toString());
    const linkedCells = assets.get("/shared-border.svg").body.toString();
    for (const fixture of Object.keys(sharedBorderFixtures)) {
      await checkSharedBorder(page, assets.get("/" + fixture + ".svg").body.toString(), fixture);
    }
    await page.goto(origin);
    await page.setContent("<!DOCTYPE html><body>" + linkedCells + "</body>");
    for (const href of ["https://example.com/a", "https://example.com/b"]) {
      // macOS WebKit can omit links from its default Tab cycle.
      if (engine === webkit) await page.locator(`a[href="${href}"]`).focus();
      else await page.keyboard.press("Tab");
      const focused = await page.evaluate(() => {
        const link = document.activeElement;
        if (link?.localName !== "a") return { element: link?.localName };
        const bounds = element => {
          const { x, y, width, height } = element.getBBox();
          return [x, y, width, height];
        };
        return { href: link.getAttribute("href"), bounds: bounds(link), cell: bounds(link.querySelector("g.shape rect")) };
      });
      assert.equal(focused.href, href, "tab reaches each cell in draw order");
      assert.deepEqual(focused.bounds, focused.cell, "the keyboard focus outline fits its own cell");
    }
    await page.goto(origin + "/playback.svg");
    await checkBoundary(page);
    await page.goto(origin + "/fractional-motion.svg");
    await checkFractionalMotion(page);
    await page.goto(origin + "/reduced-poster.svg");
    await checkReducedPoster(page);
    await page.goto(origin + "/departure.svg");
    await checkDeparture(page);
    await checkConnectionNavigation(page);
    await page.goto(origin + "/layer-steps.svg");
    await checkLayerSteps(page);
    await page.goto(origin + "/layer-route.svg");
    await checkLayerRoute(page);
    await page.goto(origin + "/layer-zoom.svg");
    await checkLayerZoom(page);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    const checkoutSVG = assets.get("/checkout-rollout.svg").body.toString();
    await checkConnectionIconPositions(page, checkoutSVG, true);
    await checkConnectionIconPositions(page, checkoutSVG, false);
  });
}
