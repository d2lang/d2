/// <reference lib="esnext.disposable" />

// The shared Prettier 2 formatter skips .mts files and cannot parse await using.
import { D2 } from "../../index.js";

declare const d2: D2;
const asyncDisposed: Promise<void> = d2[Symbol.asyncDispose]();

async function renderWithAutomaticDisposal(): Promise<string> {
  await using scoped = new D2();
  return await scoped.renderSVG("x -> y");
}
