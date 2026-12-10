#### Breaking Changes

- A property set directly on a shape or connection takes precedence over a class value, and a class value takes precedence over a glob default, even if the glob appears last. If a diagram relied on a glob to override a class, set the property directly or update the class. [#1766](https://github.com/d2lang/d2/issues/1766)

#### Features 🚀

- Export animations as APNG with `d2 input.d2 out.apng` or `--stdout-format=apng`. APNG plays 60fps motion with lossless full-color frames and loops like a GIF. It needs no FFmpeg and accepts `--video-duration` and `--video-size`. `d2 serve` also renders it at `/render/apng`. Each frame stores only the pixels that changed, so APNGs are often smaller than the equivalent GIF. [#3286](https://github.com/d2lang/d2/issues/3286)

#### Improvements 🧹

#### Bugfixes ⛑️

- Shared imports and repeated class applications no longer use up the default variable-substitution budget. This restores diagrams that failed to compile after upgrading from v0.9.0. [#3198](https://github.com/d2lang/d2/issues/3198)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
