# Settings-required failure provenance

`settings-required.txt` is the normalized real failure published in
[issue #1350](https://github.com/yousan/hataori/issues/1350), copied from its
recorded-reason table. The sentence contains no session, thread, repository,
or deployment identifier requiring further normalization. The adapter name
is retained only in this source fixture; context-free scrubbing must hide it.
No production access or new capture was performed for #1358.

The resume, alternate-name, marker, and malformed-form cases in
`settings_refusal_test.go` are generated invariants and adversarial controls,
not additional real captures.
