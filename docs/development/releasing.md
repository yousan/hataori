# Releasing

Only the maintainer creates a tag or publishes a release.

1. Try the builds without a release: run the [Release workflow](../../.github/workflows/release.yml) by hand on `main` (`gh workflow run release.yml`). It builds linux and darwin on amd64 and arm64, installs each archive with `site/install.sh` on its own platform and checks `hataori version`.
2. Tag a commit on `main` whose CI is green, and push the tag:

   ```sh
   git tag v0.1.0 <commit>
   git push origin v0.1.0
   ```

   The tag is `vMAJOR.MINOR.PATCH`. One with a suffix, such as `v0.1.0-rc.1`, becomes a prerelease, which the installer takes only when `HATAORI_VERSION` names it.
3. The workflow puts four archives and `SHA256SUMS` on a **draft** release. Write its notes and check that it holds these five files and nothing else.
4. Publish the draft. From then on `install.sh` installs it.

If the workflow fails after it made the draft, delete the draft before you rerun it: it never changes a release that is already there.

The unsigned desktop files do not go on this draft (see [desktop/README.md](../../desktop/README.md)).
