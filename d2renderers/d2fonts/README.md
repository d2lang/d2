# d2fonts

The SVG renderer embeds fonts directly into the SVG as base64 data. This is to give
deterministic outputs and load without a network call.

To include your own font, e.g. `Helvetica`, you must include the Truetype glyphs:
- `./ttf/Helvetica-Bold.ttf`
- `./ttf/Helvetica-Italic.ttf`
- `./ttf/Helvetica-Regular.ttf`

You must also include an encoded version of these of mimetype `application/font-woff`:
- `./ttf/Helvetica-Bold.txt`
- `./ttf/Helvetica-Italic.txt`
- `./ttf/Helvetica-Regular.txt`

Native builds embed four historical SVG faces as binary WOFFs in `encoded/`
and encode their data URLs during registration. The two semibold WOFFs also
provide their matching TTFs. All other native faces use the original TTFs.

The WebAssembly build reads the TrueType files from `./ttf_stream.br`, which holds all of
`./ttf/*.ttf` as one brotli stream. After adding, removing or changing a file in `./ttf`,
run `go generate` in this directory and commit `ttf_stream.br` and `ttf_stream_table.go`;
`TestBundledTTFStream` fails until you do.

If you include a font to contribute, it must have an open license.
