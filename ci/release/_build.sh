#!/bin/sh
set -eu
cd -- "$(dirname "$0")/../.."
. ./ci/sub/lib.sh

sh_c rm -Rf "$HW_BUILD_DIR"
sh_c mkdir -p "$HW_BUILD_DIR"
sh_c cp ./ci/release/template/LICENSE.txt "$HW_BUILD_DIR"
sh_c cp ./THIRD_PARTY_NOTICES.txt "$HW_BUILD_DIR"
sh_c cp ./ci/release/template/Makefile "$HW_BUILD_DIR"
sh_c cp -R ./ci/release/template/man "$HW_BUILD_DIR"
sh_c cp -R ./ci/release/template/scripts "$HW_BUILD_DIR"
sh_c VERSION="$VERSION" ./ci/release/template/README.md.sh \> "'$HW_BUILD_DIR/README.md'"

ensure_goos
ensure_goarch
PINNED_GO_VERSION=go$(awk '$1 == "go" { print $2; exit }' go.mod)
ACTUAL_GO_VERSION=$(GOTOOLCHAIN=local go env GOVERSION)
if { [ -n "${RELEASE-}" ] || [ -n "${RELEASE_BUILD_IN_CI-}" ]; } &&
  [ "$ACTUAL_GO_VERSION" != "$PINNED_GO_VERSION" ]; then
  echo >&2 "release builds require $PINNED_GO_VERSION, got $ACTUAL_GO_VERSION"
  exit 1
fi
EXPECTED_GO_VERSION=$ACTUAL_GO_VERSION
REVISION=$(git rev-parse HEAD)
SOURCE_DATE_EPOCH=$(git show -s --format=%ct HEAD)
VCS_MODIFIED=false
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  VCS_MODIFIED=true
fi
if [ -n "${RELEASE-}" ] && [ "$VCS_MODIFIED" = true ]; then
  echo >&2 "release builds require a clean tracked worktree"
  exit 1
fi
if [ -z "${DRY_RUN-}" ] && { [ -z "${RELEASE_TOOL-}" ] || [ ! -x "$RELEASE_TOOL" ]; }; then
  echo >&2 "RELEASE_TOOL must name the host release-tool binary"
  exit 1
fi

GOTOOLCHAIN=local
GOWORK=off
GOFLAGS=
GOEXPERIMENT=
CGO_ENABLED=0
unset GOAMD64 GOARM64
case "$GOARCH" in
  amd64) GOAMD64=v1; export GOAMD64 ;;
  arm64) GOARM64=v8.0; export GOARM64 ;;
esac
export GOTOOLCHAIN GOWORK GOFLAGS GOEXPERIMENT CGO_ENABLED

sh_c mkdir -p "$HW_BUILD_DIR/bin"
BINARY="$HW_BUILD_DIR/bin/d2"
if [ "$GOOS" = windows ]; then BINARY=$BINARY.exe; fi
# The standalone executable only uses the built-in light and dark code palettes.
sh_c GOOS="$GOOS" GOARCH="$GOARCH" go build -mod=readonly -pgo=off -tags=d2release \
  -buildvcs=true -trimpath \
  -ldflags "'-s -w -X github.com/d2lang/d2/lib/version.Version=$VERSION'" \
  -o "$BINARY" .

# Allow the bundled TALA engine, native exporters, and animation/layout
# passes on all six release targets while staying under the archive limit below.
# Includes 50,000 bytes above the 46,650,000-byte baseline for TALA's arrowhead
# dedup, label co-evaluation, and RouteEdges label-avoidance fixes, 100,000
# bytes for TALA's multi-rank cyclic container split and incoming tree
# direction fixes, 100,000 bytes for TALA's joint cross-stage leaf-bank
# pipeline ordering, 150,000 bytes for TALA's quality-gated elastic node
# stretching and multi-port routing pass, 50,000 bytes for TALA's 5% to 95%
# side port bounds, center preference, and collinear segment separation,
# 50,000 bytes for TALA's invisible-spacer routing, container-aware OVG
# fallback, starved corridor lanes, and diagonal-aware balancing, 50,000 bytes
# for TALA's peer-cluster crosshatch guards, nested leaf modifier clearances,
# and occluded container-title rerouting, and 100,000 bytes for TALA's SQL
# table column routing, vertical crossing penalties, hierarchy column alignment,
# and compact cylinder star placement. Allow another 50,000 bytes for
# interface anchors and follow-up routing and caption fixes, plus 50,000 bytes
# for the 31-bug TALA stage audit fixes (macOS/amd64 measured 47,362,432 bytes),
# and 50,000 bytes for mixed-cluster sizing, post-relayout bus-bar stretching,
# and post-routing geometry polish (macOS/amd64 measured 47,423,872 bytes).
# Allow 50,000 bytes for final gap, route and caption spacing in TALA
# (macOS/amd64 measured 47,482,208 bytes), 50,000 bytes for self-loop
# obstacle clearance and wide container title inside retention and alignment
# (macOS/amd64 measured 47,507,024 bytes).
# Allow 150,000 bytes for adaptive frame and lane spacing, linked-group
# alignment and route search. Together they add about 125 KB on macOS/amd64.
# Allow 50,000 bytes for nested-diagram proxy anchors, rigid-host placement
# scoring, and container-title routing (macOS/amd64 measured 47,685,568 bytes).
# Allow 100,000 bytes for TALA's direct mesh placement and whole-path
# routing (macOS/amd64 measured 47,826,464 bytes). The compressed archive
# still fits the existing download budget.
# Allow 150,000 bytes for per-shape default node padding, elastic port/bus-bar
# refinements, and sightline/path-lane compatibility (macOS/amd64 measured
# 47,937,776 bytes).
# With route shortcuts and layout alternatives the macOS/amd64 binary is
# 48,075,424 bytes.
# With the v0.11.0 dependencies, macOS/amd64 measures 48,164,576 bytes.
# The MCP Go SDK 1.9.1 update adds about 77 KB in paired builds, including
# exact numeric tool arguments and the SDK's stdio frame limit.
# Multi-start DFS crossing minimization and scored flow-axis hub bars for
# shape: hierarchy bring macOS/amd64 to 48,194,576 bytes.
# Keeping shape: hierarchy {orthogonal: false} in its scope brings macOS/amd64
# from 48,206,960 to 48,236,000 bytes.
# TALA's faster routing, placement, scoring and pipeline passes (#3314) bring
# macOS/amd64 to 48,432,944 bytes. Removing dagre and ELK for 1.0 should win
# this room back: their code is about 215 KB of the binary.
# The combined TALA layout changes in #3318 through #3321 bring the
# macOS/amd64 binary to 48,490,752 bytes.
# The TALA logic fixes in #3324 bring it to 48,511,376 bytes.
# V2 sequence layout, wrapping, lifetime validation and rendering add about
# 116 KB over 09a4f9e on macOS/amd64 (48,473,072 to 48,589,456 bytes).
# Scanning line and grapheme boundaries separately saves 126,976 bytes by
# keeping the unused Unicode word and sentence tables out of the CLI.
# Sequence numbering styles and badge rendering bring a local macOS/amd64
# build from 48,614,368 to 48,631,024 bytes.
# Named ports, routing, rendering and language tools bring the local
# macOS/amd64 binary to 48,788,352 bytes.
# Connection endpoints, routing and editor support brought macOS/amd64 to
# 48,834,768 bytes. TALA junction ranking, spacing and comparison of
# completed routes bring the local build to 48,893,248 bytes.
# TALA port layout, routing, compiler, SVG and LSP fixes bring the local
# macOS/amd64 build to 48,980,528 bytes.
# Aligning connection transitions, folding attached tools and routing
# between parallel runs bring macOS/amd64 to 49,030,928 bytes (+50,400
# over f2c0b02). Keep roughly the same margin for release metadata.
# Aligning opposing ports, spacing cable runs and placing their captions
# bring the local macOS/amd64 binary to 49,076,288 bytes (+45,360).
# Integrating sequence layout, branch handling and terminal rendering
# with 642e801 brings macOS/amd64 from 49,080,416 to 49,270,096 bytes.
# Out-of-order sequence delivery, caption placement and text routing take
# macOS/amd64 from 49,282,592 to 49,303,216 bytes in paired builds.
# Keeping port pipelines aligned across branches brings macOS/amd64
# from 49,304,720 to 49,309,072 bytes in paired builds.
# Grid-map parsing, formatting and layout bring macOS/amd64 from
# 49,309,072 to 49,355,376 bytes in paired builds.
# Automatic grid caption clearance and sibling alignment bring macOS/amd64
# from 49,360,192 to 49,385,648 bytes in paired builds.
# Per-container layouts, including shaped timelines, and editor support
# take macOS/amd64 from 49,385,648 to 49,443,632 bytes in paired builds.
# Cycle placement, routing, text output and editing support take macOS/amd64
# from 49,443,632 to 49,656,080 bytes in paired builds against cee7911.
# Cycle contact and endpoint label clearance take macOS/amd64 from
# 49,660,176 to 49,672,640 bytes in paired builds against 76e5cc0.
# Grid sizing and nested frame fill take macOS/amd64 from 49,672,640
# to 49,715,040 bytes in paired builds against 05c9667.
# Grid validation, map editing and route clearance take macOS/amd64
# from 49,715,040 to 49,760,464 bytes against 8b7cb52.
# Grid panel alignment, nested labels, port frames and map overrides take
# macOS/amd64 from 49,760,464 to 49,781,520 bytes against b48c92b.
# Bounded obstacle indexes let TALA route large linked grids. Paired
# macOS/amd64 builds measure 49,781,488 on bf0492c and 49,810,272 here.
# Grid turns and painted label bounds take paired macOS/amd64 builds
# from 49,814,640 on 8dd5c1f to 49,822,928 bytes.
# Routing panel links through open gaps and pruning caption obstacles
# take macOS/amd64 from 49,822,928 on 5980933 to 49,856,000 bytes.
# Obstacle-aware grid routing takes macOS/amd64 from 49,856,000 on
# 2fd272f to 49,901,472 bytes with the same version string.
# Checking the lanes beside spans and their marker and caption clearance
# takes macOS/amd64 from 49,901,472 on 1d77f97 to 49,922,080 bytes.
# Shorter panel links, collision retries and stable crossing gaps
# take macOS/amd64 from 49,922,080 on 3c42085 to 49,938,480 bytes.
# Separate lanes and staggered captions for parallel grid links take
# paired macOS/amd64 builds from 49,942,576 on 9e8d6c7 to 49,967,904 bytes.
# Coordinated turns and caption clearance around spanning cells take
# macOS/amd64 from 49,967,904 on a7f552a to 49,992,480 bytes.
# Direct grid routes and spatial caption lookup take macOS/amd64
# from 49,992,480 on 00dfe44 to 50,013,584 bytes.
# Reusing measured routes and checking final captions in nested grids
# takes paired macOS/amd64 builds from 50,017,696 bytes on 6c84f4e to 50,050,944.
# Space automatic grid captions and retain short approaches during reflow.
# Paired macOS/amd64 builds go from 50,059,136 on 5e8503c to 50,071,488 bytes.
# Grid marker clearance at narrow seams, panel corners and balanced ports
# takes paired macOS/amd64 builds from 50,071,488 on efde8e6 to 50,083,792.
# Reserving space around Markdown arrows measures 50,083,792 bytes
# on 37ab184 and 50,096,176 here on macOS/amd64.
# Shared sizing and routing for parallel links on shaped grid cells.
# The paired macOS/amd64 builds are 50,096,176 bytes on 511be5c
# and 50,104,416 here. The archive fits the existing limit.
# Projecting routes onto resized cells and separating their arrivals
# takes macOS/amd64 from 50,104,416 bytes on 72c51f5 to 50,145,536 here.
# Check the final positions of grid arrows and captions, including
# parallel calls and resized panels. Paired macOS/amd64 builds measure
# 50,142,096 bytes on 44dfc6e and 50,166,736 here.
# Rerouting grid links behind captions takes paired macOS/amd64 builds
# from 50,170,752 bytes on ab86232 to 50,174,848 here.
# Stopping at the first grid cell outline takes paired macOS/amd64
# builds from 50,174,848 bytes on 60336bb to 50,191,232 here.
# Placing parallel grid labels together takes matching macOS/amd64
# builds from 50,191,232 bytes on 8aa1d7f to 50,207,616 here.
# Reusing parallel grid lanes and trial label positions takes paired
# macOS/amd64 builds from 50,207,616 bytes on 0bf2982 to 50,215,888 here.
# Centering labels on parallel calls takes paired macOS/amd64 builds
# from 50,215,888 bytes on cf1eb3a to 50,232,304 here.
# Exchanging routes between parallel grid calls takes paired macOS/amd64
# builds from 50,232,304 bytes on 10a8525 to 50,248,688 here.
# Routing a blocked grid call between facing sides takes paired macOS/amd64
# builds from 50,252,784 bytes on 80a77c8 to 50,265,184 here.
# Clearing parallel branch crossings takes paired macOS/amd64 builds
# from 50,265,200 bytes on b7a38e4 to 50,269,296 here.
# Both compressed archives fit the existing limit.
# Reserving marker clearance for connection branches takes paired macOS/amd64
# builds from 50,269,296 bytes on 1ade343 to 50,335,360 here.
# Clearing immediate reply markers takes paired macOS/amd64 builds from
# 50,335,392 bytes on fad28b7e to 50,339,504 here.
# Fitting hierarchy arrowheads takes paired macOS/amd64 builds from
# 50,339,504 bytes on 66b495af to 50,347,696 here.
# Temporary grid lanes take paired macOS/amd64 builds from
# 50,347,696 bytes on 0e9333d7 to 50,368,496 here.
# The merged annotation, arrowhead and imported near fixes take macOS/amd64
# from 50,368,496 bytes on 2cda92cb8 to 50,422,016 on b78455820.
# Lossless APNG export adds 20,800 bytes with the same Go and version flags.
# Tappable, keyboard-accessible SVG tooltips take a paired macOS/amd64
# build from 50,442,816 bytes on aafc470e8 to 50,463,504.
# TALA's placement optimizations take the macOS/amd64 v0.12.1 build
# from 50,467,616 bytes on d8b000ff0 to 50,497,232.
# With connection arrays, macOS/amd64 measures 50,522,096 bytes on
# d6a927d34. Scoping SVG resources and preserving paint across boards
# brings the same v0.0.0-pr.3521 build to 50,530,912 bytes.
# Arrays of shape keys take paired macOS/amd64 builds from 50,526,928
# bytes on 14c73e93c to 50,547,712.
# After removing Dagre, then ELK, the largest of the six CI binaries
# (macOS/amd64) measures 49,860,768 and 46,179,408 bytes respectively.
# Leave room for migration diagnostics and variation in build metadata.
# Recursive d2 fmt takes paired macOS/amd64 builds from 46,196,560 bytes
# on 1a0d741e5 to 46,204,752. Keep about 20 KB for build variation.
# Paired macOS/amd64 builds of v0.0.0-pr.3611 measure 46,204,752 bytes
# on 5a91ba51, 46,221,456 with Go 1.27.5 and 46,251,632 with regexp2
# v2.19.0 as well. Keep about 20 KB for build variation.
# The explicit hierarchy layout takes paired macOS/amd64 v0.0.0-ci
# builds from 46,255,728 bytes on dcbda5ced to 46,831,440.
MAX_RELEASE_BINARY_BYTES=${MAX_RELEASE_BINARY_BYTES:-46850000}
# The v0.10.0 archive budget of 19,000,000 bytes plus 50,000 for TALA's
# default-mode layout fixes, 50,000 for endpoint label pills, direct
# cross-node handoffs, and union-reserved layout reuse, 100,000 for TALA's
# dense directed fast path and shape: hierarchy { orthogonal: false },
# 100,000 for TALA's 2D bin-packing and subgraph combination redesign, 50,000
# for TALA's route symmetry and placement correctness fixes, 50,000 for
# TALA's directed container split, child growth push, and tiered scoring fixes,
# 50,000 for TALA's joint cross-stage leaf-bank pipeline ordering, 50,000 for
# TALA's quality-gated elastic node stretching and multi-port routing pass,
# 50,000 for TALA's 5% to 95% side port bounds and collinear separation,
# 50,000 for TALA's invisible-spacer routing and container-aware OVG fallback,
# 50,000 for TALA's peer-cluster crosshatch guards and nested leaf-modifier /
# occluded-title rerouting, and 50,000 for TALA's SQL table routing, hierarchy
# alignment, and cylinder star placement. macOS/amd64 is the largest of the six
# downloads.
# Allow 50,000 bytes for the same TALA refinements. The macOS/amd64
# archive exceeds 19.7 MB with these passes enabled. Allow another 50,000 bytes
# for nested-diagram proxy anchors and container-title routing, plus 100,000
# bytes for direct mesh placement, per-shape node padding, and elastic routing.
# The v0.11.0 dependency update brings the macOS/amd64 archive to 19,918,275 bytes.
# Allow 20,000 bytes for five TALA fixes to scopes with shape: hierarchy: the
# keyword marker, ranked step runs, undirected connections in written order,
# tables along the written direction, and connection labels kept inside their
# frames with ranked connections kept forward. Merged together they bring the
# macOS/amd64 archive from 19,929,116 to 19,947,400 bytes.
# Allow 10,000 bytes for two more: a keyworded scope ordered with both sweeps
# when the finished drawing scores better, and ranked drawings shrunk where the
# source writes shape: hierarchy. Merged together they bring the macOS/amd64
# archive from 19,948,498 to 19,956,731 bytes.
# Allow 15,000 bytes for multi-start DFS crossing minimization, scored
# flow-axis hub bars, and safe nested hierarchy placement for shape: hierarchy.
# Allow 15,000 bytes for keeping shape: hierarchy {orthogonal: false} in its
# scope, which brings the macOS/amd64 archive from 19,974,216 to 19,985,461 bytes.
# Allow 100,000 bytes for TALA's faster routing, placement, scoring and
# pipeline passes (#3314), which bring the macOS/amd64 archive to 20,066,671
# bytes. Removing dagre and ELK for 1.0 should win this room back.
# The combined TALA layout changes in #3318 through #3321 bring the
# macOS/amd64 archive to 20,090,780 bytes.
# The same sequence changes bring the macOS/amd64 archive from 20,095,091
# to 20,144,449 bytes in paired local builds with libdeflate-gzip 1.26.
# The same numbering changes add about 7 KB to that archive (20,154,826
# to 20,162,167 bytes in paired local builds).
# The corresponding macOS/amd64 archive measures 20,230,022 bytes.
# Connection endpoints including TALA placement bring the same local
# archive to 20,271,531 bytes with libdeflate-gzip 1.26.
# TALA port layout, routing, compiler, SVG and LSP fixes bring the same
# local archive to 20,306,408 bytes.
# The same TALA changes bring the macOS/amd64 archive from 20,306,412
# to 20,327,184 bytes with libdeflate-gzip 1.26.
# The corresponding sequence changes bring the macOS/amd64 archive
# from 20,349,451 to 20,417,504 bytes with libdeflate-gzip 1.26.
# The same paired builds with libdeflate-gzip 1.26 take the macOS/amd64
# archive from 20,423,693 to 20,433,100 bytes.
# Grid-map takes the macOS/amd64 archive from 20,430,346 to 20,450,629
# bytes in paired builds with libdeflate-gzip 1.26.
# The same grid changes take the archive from 20,456,875 to 20,465,778
# bytes in paired builds with libdeflate-gzip 1.26.
# The corresponding layout archives with libdeflate-gzip 1.26 measure
# 20,465,753 and 20,489,695 bytes.
# The corresponding cycle archives with libdeflate-gzip 1.26 measure
# 20,489,676 and 20,579,854 bytes.
# The same grid builds with libdeflate-gzip 1.26 take the macOS/amd64
# archive from 20,586,226 to 20,606,148 bytes.
# With libdeflate-gzip 1.26 the corresponding grid fixes take the
# archive from 20,606,396 to 20,627,663 bytes.
# The paired grid panel builds take the libdeflate-gzip 1.26 archive
# from 20,627,662 to 20,637,316 bytes.
# The same TALA grid routing builds take the libdeflate-gzip 1.26
# archive from 20,636,758 to 20,647,983 bytes.
# Grid turns and painted labels take the same archive from 20,649,447
# to 20,653,919 bytes. A second version string measures 20,654,114.
# The same panel routing builds measure 20,653,919 and 20,666,883
# bytes with libdeflate-gzip 1.26.
# The same grid obstacle builds measure 20,666,883 and 20,686,053
# bytes for the libdeflate-gzip 1.26 archive.
# The same builds for span clearance measure 20,685,783 and 20,691,306
# bytes with libdeflate-gzip 1.26.
# The same builds for grid routing and captions measure 20,691,306
# and 20,704,218 bytes with libdeflate-gzip 1.26.
# The same parallel link builds measure 20,703,956 and 20,712,849
# bytes with libdeflate-gzip 1.26.
# The same grid turn builds measure 20,712,849 and 20,723,473 bytes
# with libdeflate-gzip 1.26.
# The same builds produce archives of 20,723,473 and 20,732,133
# bytes with libdeflate-gzip 1.26.
# Separate loop arrivals and protect their captions. Paired macOS/amd64
# archives with libdeflate-gzip 1.26 measure 20,736,781 bytes on d3534b9
# and 20,744,145 here. The binary still fits its existing limit.
# The same nested-grid builds compress to 20,747,536 and 20,761,454
# bytes with libdeflate-gzip 1.26.
# The same two builds compress to 20,762,838 and 20,770,238 bytes
# with libdeflate-gzip 1.26.
# With libdeflate-gzip 1.26 the same marker clearance builds measure
# 20,770,238 and 20,774,894 bytes. Keep room for the release metadata.
# The same builds compress to 20,774,894 and 20,779,900 bytes
# with libdeflate-gzip 1.26.
# The resized grid builds compress to 20,783,658 and 20,802,205 bytes
# with libdeflate-gzip 1.26. Keep room for the release metadata.
# The final grid routing builds compress to 20,804,582 and 20,814,563
# bytes with libdeflate-gzip 1.26.
# The caption changes take the matching archives from 20,816,554 to
# 20,821,013 bytes with libdeflate-gzip 1.26.
# The endpoint changes take the matching archives from 20,821,013 to
# 20,826,614 bytes with libdeflate-gzip 1.26.
# The parallel placement changes take the matching archives from
# 20,826,614 to 20,834,751 bytes with libdeflate-gzip 1.26.
# The matching archives grow from 20,836,096 to 20,844,448 bytes
# with libdeflate-gzip 1.26.
# Exchanging routes takes the matching archives from 20,844,448 to
# 20,851,817 bytes with libdeflate-gzip 1.26.
# The matching archives grow from 20,853,536 to 20,860,539 bytes
# with libdeflate-gzip 1.26.
# The matching archives grow from 20,861,720 to 20,894,879 bytes
# with libdeflate-gzip 1.26.
# The matching archives grow from 20,895,305 to 20,898,795 bytes
# with libdeflate-gzip 1.26.
# The matching archives grow from 20,898,798 to 20,905,152 bytes
# with libdeflate-gzip 1.26.
# The matching libdeflate-gzip 1.26 archives measure 20,907,724 bytes on
# 2cda92cb8, 20,933,375 on b78455820 and 20,941,697 with APNG export.
# The matching libdeflate-gzip archives with focus tooltips measure
# 20,941,676 bytes on aafc470e8 and 20,948,340 here.
# The matching libdeflate-gzip 1.26 archives measure 20,952,428 bytes on
# d8b000ff0 and 20,964,535 here.
# The paired macOS/amd64 archives with libdeflate-gzip 1.26 measure
# 20,971,712 bytes on d6a927d34 and 20,980,985 with scoped SVG paint.
# With arrays of shape keys the matching archives grow from 20,978,934
# to 20,984,999 bytes. Keep room for variation between builds.
# Corresponding CI archive maxima after removing Dagre and then ELK
# are 20,699,874 and 19,197,736 bytes across all six targets.
# The matching macOS/amd64 libdeflate-gzip 1.26 archives measure
# 19,203,542, 19,209,261 and 19,227,004 bytes respectively.
# The matching libdeflate-gzip 1.26 archives for explicit hierarchies
# measure 19,226,820 and 19,477,714 bytes.
MAX_RELEASE_ARCHIVE_BYTES=${MAX_RELEASE_ARCHIVE_BYTES:-19500000}
sh_c "$RELEASE_TOOL" verify-binary \
  --path "'$BINARY'" \
  --goos "$GOOS" \
  --goarch "$GOARCH" \
  --go-version "$EXPECTED_GO_VERSION" \
  --revision "$REVISION" \
  --vcs-modified "$VCS_MODIFIED" \
  --max-size "$MAX_RELEASE_BINARY_BYTES"

ARCHIVE=$PWD/$ARCHIVE
sh_c "$RELEASE_TOOL" archive \
  --compressor "'$RELEASE_COMPRESSOR'" \
  --root "'$HW_BUILD_DIR'" \
  --output "'$ARCHIVE'" \
  --epoch "$SOURCE_DATE_EPOCH"
sh_c "$RELEASE_TOOL" verify-archive \
  --path "'$ARCHIVE'" \
  --root "$(basename "$HW_BUILD_DIR")" \
  --epoch "$SOURCE_DATE_EPOCH" \
  --max-size "$MAX_RELEASE_ARCHIVE_BYTES"
