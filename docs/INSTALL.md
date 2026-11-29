# install

You may install `d2` through any of the following methods.

<!-- toc -->
- [install.sh](#installsh)
  - [Security](#security)
- [uv and uvx](#uv-and-uvx)
- [GitHub Actions](#github-actions)
- [macOS (Homebrew)](#macos-homebrew)
- [Linux](#linux)
  - [Debian and Ubuntu](#debian-and-ubuntu)
  - [Fedora and RHEL](#fedora-and-rhel)
  - [Void Linux](#void-linux)
- [Standalone](#standalone)
  - [Manual](#manual)
  - [PREFIX](#prefix)
- [From source](#from-source)
  - [Source Release](#source-release)
- [Windows](#windows)
  - [Release archives](#release-archives)
  - [WSL](#wsl)
  - [Native Package managers](#native-package-managers)
- [Docker](#docker)
- [Coming soon](#coming-soon)

## install.sh

The recommended and easiest way to install is with our install script, which will detect
the OS and architecture you're on and use the best method:

```sh
# With --dry-run the install script will print the commands it will use
# to install without actually installing so you know what it's going to do.
curl -fsSL https://d2lang.com/install.sh | sh -s -- --dry-run
# If things look good, install for real.
curl -fsSL https://d2lang.com/install.sh | sh -s --
```

For help on the terminal run, including the supported package managers and detection
methods:

```sh
curl -fsSL https://d2lang.com/install.sh | sh -s -- --help
```

To uninstall D2 with the same script, run

```sh
curl -fsSL https://d2lang.com/install.sh | sh -s -- --uninstall
```

### Security

The install script is not the most secure way to install d2. We recommend that if
possible, you use your OS's package manager directly or install from source with `go` as
described below.

But this does not mean the install script is insecure. There is no major flaw that
the install script is more vulnerable to than any other method of manual installation.
The most secure installation method involves a second independent entity, i.e your OS
package repos or Go's proxy server.

We're careful shell programmers and are aware of the many footguns of the Unix shell. Our
script was written carefully and with detail. For example, it is not vulnerable to partial
execution and the entire script runs with `set -eu` and very meticulous quoting.

It follows the XDG standards, installs `d2` properly into a Unix hierarchy path
(`/usr/local` unless `/usr/local` requires sudo in which case `~/.local` is used) and
allows for easy uninstall. You can easily adjust the used path with `--prefix`.

Some other niceties are that it'll tell you if you need to adjust `$PATH` or `$MANPATH` to
access `d2` and its manpages. For releases that bundle TALA, select it with
`d2 --layout=tala`; run `d2 layout` to check the installed engines.
This installer installs only D2 and rejects the obsolete `--tala` option before
installation. Omit that option when installing D2. Older D2 releases require the
separate plugin available from the [legacy TALA releases](https://github.com/terrastruct/TALA/releases).
You can install a specific version of `d2` with `--version`. Run the script with
`--help` for detailed docs on its options and features.

If you're still concerned, remember you can run with `--dry-run` to avoid writing anything.

The standalone installer includes the SHA-256 of each supported archive starting with
v0.8.2. During release review, D2 checks the signed checksum manifest against the release
workflow, tag, and source commit. Your installer checks the downloaded or cached archive
against that reviewed digest before extraction using your system's SHA-256 tool.
Upgrades and forced reinstalls run the archive's installation recipe in a temporary
prefix. The installer replaces the executable after the new release tree and manpage
are in place. These steps require no additional download.

Pass `--verify-provenance` to check the signed build provenance on your machine as well.
The installer also performs this check automatically when installing a new release that
postdates its embedded digests. It verifies the repository, workflow, tag, and exact archive
name and digest. This check uses GitHub CLI (`gh`) 2.102.0 or newer from your PATH or a
temporary, checksum-pinned download. Neither path requires a GitHub account or token.

An explicitly requested historical release through v0.7.1 uses GitHub's SHA-256 digest
when available and prints a warning. Strict verification rejects these unsigned releases.

You can also verify a downloaded archive yourself. For example:

```sh
gh attestation verify d2-v0.9.0-linux-amd64.tar.gz --repo d2lang/d2 \
  --signer-workflow d2lang/d2/.github/workflows/release-archives.yml \
  --source-ref refs/tags/v0.9.0
```

## uv and uvx

With [uv](https://docs.astral.sh/uv/), render a diagram with the native D2 CLI:

```sh
uvx d2lang input.d2 output.svg
```

The `d2lang` package on PyPI includes the D2 release executable for Linux, macOS, or
Windows on x86-64 and ARM64. Pass D2 flags directly, for example
`uvx d2lang --watch input.d2`. To install the `d2` command on your PATH, run
`uv tool install d2lang`.

## GitHub Actions

Use [`d2lang/setup-d2`](https://github.com/d2lang/setup-d2) to put the native
`d2` CLI on a Linux, macOS, or Windows runner. After checking out your repository,
add these steps to render a diagram:

```yaml
- uses: d2lang/setup-d2@v1
  with:
    version: v0.9.0
- run: d2 architecture.d2 architecture.svg
```

Omit `version` to use the latest stable D2 release.

## macOS (Homebrew)

D2 binaries built with Go 1.27 require macOS 13 Ventura or newer.

If you're on macOS, you can install with `brew`.

```sh
brew install d2
```

> The install script above does this automatically if you have `brew` installed and
> are running it on macOS.

You can also install from source with:

```d2
brew install d2 --HEAD
```

## Linux

### Debian and Ubuntu

For D2 releases after v0.9.0, download the `.deb` matching `dpkg --print-architecture`
(`amd64` or `arm64`) from [GitHub Releases](https://github.com/d2lang/d2/releases).
From the directory containing the download, run:

```sh
sudo apt install ./d2_*_"$(dpkg --print-architecture)".deb
d2 --version
```

To upgrade, download the newer package and pass its path to `sudo apt install`.
To uninstall, run `sudo apt remove d2`.

### Fedora and RHEL

On Fedora, `sudo dnf install d2` installs the version packaged by Fedora.
For a specific D2 release after v0.9.0, download the `.rpm` matching
`uname -m` (`x86_64` or `aarch64`) from [GitHub Releases](https://github.com/d2lang/d2/releases).
From the directory containing the download, run:

```sh
sudo dnf install ./d2-*."$(uname -m)".rpm
d2 --version
```

To upgrade, pass the newer RPM's path to `sudo dnf install`. To uninstall, run
`sudo dnf remove d2`.

To verify a downloaded RPM before installing, run `gh attestation verify` on
the file with `--repo d2lang/d2 --signer-workflow d2lang/d2/.github/workflows/release-archives.yml`
and `--source-ref refs/tags/<tag>` for the release you downloaded.

### Void Linux

All supported platforms:

```sh
xbps-install d2
```

## Standalone

We publish standalone release archives for every release on Github.

Here's a minimal example script that downloads a standalone release, extracts it into the
current directory and then installs it.
Adjust VERSION, OS, and ARCH as needed.

```sh
VERSION=v0.0.13 OS=macos ARCH=amd64 curl -fsSLO \
    "https://github.com/d2lang/d2/releases/download/$VERSION/d2-$VERSION-$OS-$ARCH.tar.gz" \
    && tar -xzf "d2-$VERSION-$OS-$ARCH.tar.gz" \
    && make -sC "d2-$VERSION" install
```

To uninstall:

```sh
VERSION=v0.0.13 make -sC "d2-$VERSION" uninstall
```

### Manual

You can also manually download the `.tar.gz` release for your OS/ARCH combination and then
run the following inside the extracted directory to install:

```sh
make install
```

Run the following to uninstall:

```sh
make uninstall
```

### PREFIX

You can control the Unix hierarchy installation path with `PREFIX=`. For example:

```sh
# Install under ~/.local.
# Binaries will be at ~/.local/bin
# And manpages will be under ~/.local/share/man
# And supporting data like icons and fonts at ~/.local/share/d2
make install PREFIX=$HOME/.local
```

The install script places the standalone release into `$PREFIX/lib/d2/d2-<version>`
and we recommend doing the same with manually installed releases so that you
know where the release directory is for easy uninstall.

## From source

You can always install from source:

```sh
go install github.com/d2lang/d2@latest
```

D2 requires Go 1.27.4 or newer.

### Source Release

To install a release from source clone the repository and then:

```sh
./ci/release/build.sh --install
# To uninstall:
# ./ci/release/build.sh --uninstall
```

Installing a real release will also install manpages and in the future other assets like
fonts and icons. Furthermore, when installing a non versioned commit, installing a release
will ensure that `d2 --version` works correctly by embedding the commit hash into the `d2`
binary.

Use the Go version declared in [go.mod](../go.mod) when building release archives.
The build script uses `libdeflate-gzip` 1.26 from `PATH` to compress the archive.
If that version is unavailable, install curl, tar, Make, CMake and a C compiler so the
script can build it from verified source.

## Windows

We have prebuilt [releases](https://github.com/d2lang/d2/releases) of d2 available for Windows via `.msi` installers. The installer
will add the `d2` binary to your `$PATH` so that you can execute `d2` in `cmd.exe` or
`pwsh.exe`.

### Release archives

We also have release archives for Windows structured in the same way as our Unix releases
for use with MSYS2.

<img width="1680" alt="Screenshot 2022-12-06 at 2 55 27 AM" src="https://user-images.githubusercontent.com/10180857/205892927-6f3e116c-1c4a-440a-9972-82c306aa9779.png">

See [MSYS2](https://www.msys2.org/) or [Git Bash](https://gitforwindows.org/#bash) (Git
Bash is based on MSYS2).

MSYS2 provides a unix style shell environment that is native to Windows (unlike
[Cygwin](https://www.cygwin.com/)). MSYS2 allows `install.sh` to work, enables automatic
installation of our standalone releases via `make install` and makes the manpage
accessible via `man d2`.

The MSYS2 terminal also enables `d2` to display colors like in the above screenshot.

In addition, all of our development and CI scripts work under MSYS2 whereas they do not
under plain Windows.

### WSL

`d2` works perfectly under [WSL](https://learn.microsoft.com/en-us/windows/wsl/install)
aka Windows Subsystem for Linux if that's what you prefer. Installation is just like any
other Linux system.

### Native Package managers

The following are community-managed Windows releases of d2 on popular package managers

#### Scoop

[![scoop/d2 badge](https://img.shields.io/scoop/v/d2)](https://scoop.sh/#/apps?q=d2&id=06d1259ce6446dd25dafa1a6c57285159ec927b0)
```sh
scoop install main/d2
```

#### Chocolatey
[![chocolatey/d2_badge](https://img.shields.io/chocolatey/v/d2)](https://community.chocolatey.org/packages/d2)
```sh
choco install d2
```

## Docker

The canonical image is [`d2lang/d2`](https://hub.docker.com/r/d2lang/d2).
`terrastruct/d2` remains available as a maintained compatibility mirror for existing
installations, but new usage should use `d2lang/d2`.

The v0.10.0 image is based on Ubuntu 24.04 and supports Linux on `amd64` and `arm64`.

Example usage:

```sh
echo 'x -> y' >helloworld.d2
docker run --rm -it -u "$(id -u):$(id -g)" -v "$PWD:/home/debian/src" \
  -p 127.0.0.1:8080:8080 d2lang/d2:v0.10.0 --watch helloworld.d2
```

Open the session URL that D2 prints. Use `127.0.0.1:8080` as the host and port,
and keep the full path and query string from the printed URL.

## Coming soon

- package repositories for APT and RPM
