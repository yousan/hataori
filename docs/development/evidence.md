# Screenshot and video evidence

Keep screenshot/video evidence on the orphan branch `evidence-store`, using
the same repository-relative paths (`docs/notes/...` or `docs/evidence/...`).
Only images rendered by the README or user-facing documentation belong in
`docs/images/` on `main`. CI rejects tracked PNG, JPG, JPEG, GIF, WebP, WebM,
MP4 and MOV files anywhere else, including uppercase extensions.

Use a separate checkout so changing branches cannot disturb implementation
work. For example, from outside an existing workspace:

```sh
git clone --single-branch --branch evidence-store https://github.com/yousan/hataori.git evidence-checkout
cd evidence-checkout
# Copy the new captures into docs/notes/<concern>/ or docs/evidence/<concern>/.
git add docs/notes/<concern>/
git commit -m "Record screenshot evidence for <concern>"
git push origin HEAD:evidence-store
git rev-parse HEAD
```

In the implementation checkout, link that full commit SHA from the Markdown
note or PR. Use raw URLs for both embedded images and image links:

```text
https://raw.githubusercontent.com/yousan/hataori/<full-commit-sha>/docs/notes/<concern>/after.png
```

Preserve earlier evidence; append commits without force pushing. Pull before
adding evidence if another author has advanced the branch. Never link the
moving branch name: a later capture must not change what an earlier PR shows.
The branch contains evidence only; do not merge it into `main`. Existing Git
history is preserved, so this reduces new checkout content, not historical
repository object storage.

For the initial migration, fetch the original source commit and the pinned
`evidence-store` commit, then run:

```sh
python3 .github/ci/verify_evidence_migration.py <source-commit> <evidence-commit>
```

This checks every moved path and blob against the source, and checks the
Markdown references against their pinned destinations without downloading
each image over HTTP. The PR records the exact commits and checkout sizes.
