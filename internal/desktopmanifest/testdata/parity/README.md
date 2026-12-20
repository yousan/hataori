# Format-1 manifest parity corpus

Shared acceptance cases for the two format-1 desktop release manifest decoders:

- Go: `internal/desktopmanifest` (`parity_test.go`)
- JavaScript: `desktop/src/update-manifest.mjs` (`desktop/test/update-manifest-parity.test.mjs`)

Both tests read every file in `inputs/` as raw bytes and compare the outcome with `cases.json`:

- `accepted`: the decoder must return exactly the `manifest` record (all nine fields and both digests, compared value for value).
- `rejected`: the decoder must fail and return no usable manifest. `why` says what the input exercises.

Every input file must be listed exactly once. The expected records are written by hand from the format-1 rules, not produced by either decoder.

These are hataori-owned example manifests, not captures of a service, an agent or a signed release.
Inputs are bytes, not text: some are not UTF-8 or not JSON, and `**/testdata/**` is stored with `-text`.

Only cases both decoders support belong here. The Go decoder also accepts `"platform":"linux"`; the desktop decoder accepts only `darwin`, so no `linux` case is in this corpus.
