# Contributing to D2

D2 no longer accepts external contributions. Please don't open pull requests.

Bug reports and feature requests are still welcome in [GitHub Issues](https://github.com/d2lang/d2/issues).
For help using D2, join the [D2 Discord](https://discord.gg/NF6X8K4eDq).

Thank you to everyone who has contributed to D2.

<details>
<summary>Maintainer reference</summary>

## CI

Most of D2's CI is open sourced in its own
[repository](https://github.com/d2lang/ci), included as a submodule. After you clone
D2, make sure you initialize the submodules:

```sh
git submodule update --init --recursive
```

`./make.sh ci` runs the native Go checks, D2.js formatting, and TypeScript
declaration tests used on pull requests. Install the Go version from `go.mod`,
the Bun version from `d2js/js/package.json`, and Node.js 24 with npm.

`./make.sh` also builds the D2.js WebAssembly package, tests its browser and Node
entry points, and runs the Go WebAssembly tests. These checks use TinyGo and
Binaryen and run daily, on release tags, and on demand in the **WASM tests**
workflow. PRs that change the CI policy, Go toolchain, or WASM test suite also
run these checks. Chromium and WebKit exercise the packed library and animated SVGs.

The required `ci` check waits for native tests, Windows imports, commit signatures,
and the jobs selected by the PR's complete diff. Animation changes exercise SVG
playback in both browsers. Changes to D2.js or its build chain also test a real
worker from the packed npm library. Layout and Go dependency changes check all
six targets against their binary and compressed archive size budgets. Packaging, installer, platform-specific, and Go
toolchain changes also verify reproducibility, run native archive smoke tests,
and exercise the Windows installers when enabled. To request all checks for a
branch, run the **ci** workflow manually on that branch.

Subcommands to run individual parts of CI:

- `./make.sh fmt`
- `./make.sh lint`
- `./make.sh test`
- `./make.sh test-wasm`
- `./make.sh race`
- `./make.sh build`

Here's what a successful run should look like:

<img width="1582" alt="Screen Shot 2023-02-19 at 7 46 34 PM" src="https://user-images.githubusercontent.com/3120367/220004975-7a218b82-c5c1-4a71-b2bb-8695bbfd600c.png">

Be sure to update the submodule whenever there are changes:

```sh
git submodule update --recursive
```

## Logistics

- Use the Go version specified in `go.mod`.
- Please sign your commits
  ([https://github.com/d2lang/d2/pull/557#issuecomment-1367468730](https://github.com/d2lang/d2/pull/557#issuecomment-1367468730)).
- D2 uses Issues as TODOs. No auto-closing on staleness.
- Branch off `master`.
- If there's an Issue related, include it by adding "[one-word] #[issue]", e.g. "Fixes
  #123" somewhere in the description.
- Whenever possible and relevant, include a screenshot or screen-recording.

## Tests

D2 has extensive tests, and all code changes must include tests.

Write a test in the package you are changing. Run it with `go test` and the
package path, for example `go test ./d2compiler`. For visual changes, include
a small D2 example and its before-and-after renders in the pull request.

If you're testing labels and strings, it's encouraged to use 1-letter strings (`x`) in small
functional tests to minimally pinpoint issues. If you are testing something that exercises
variations in strings, or want to mimic more realistic diagram text, it's encouraged you
generate random strings and words from `fortune`. It gives a good range of the English
language. (Sometimes it gives controversial sentences -- don't use those.)

Script to generate one line of random text:
```
ipsum1() {
  fortune | head -n1 | sed 's/^ *//;s/ *$//' | tr -d '\n' | tee /dev/stderr | pbcopy
}
```

### Running tests

Run: `./ci/test.sh`

The weekly CI workflow runs tests with `-race -count=1` to catch race conditions
without using cached test results. Run the same check locally with
`./ci/test.sh -race -count=1 ./...`, or use `./make.sh race` during development.

If you add a new test and run, it will show failure. That's because the vast majority of
D2's tests are comparing outputs. You don't define the expected output manually. The
testing library generates it and it's checked into version control if it looks right. So
for the first run of a new test, it has no expected output, and will fail. To accept the
  result as the expected, run the test with environment variable `TESTDATA_ACCEPT=1`.

### Chaos tests

D2 has [chaos tests](https://en.wikipedia.org/wiki/Chaos_engineering) which produce random
configurations of diagrams. It can be helpful to run a few iterations (N~=100) to spot
cover your manual tests.

`D2_CHAOS_MAXI=100 D2_CHAOS_N=100 ./ci/test.sh ./internal/d2chaos`

## Documentation

Record user-facing D2 and D2.js changes in the [upcoming D2 release notes](../ci/release/changelogs/next.md). Include the npm package version for D2.js changes.

The code itself should be documented as appropriate with Go-style comments. No rules here,
`GetX()` doesn't need a `// GetX gets X`.

Document new features in the [D2 language docs](https://github.com/d2lang/d2-docs).

</details>
