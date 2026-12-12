# Releasing

For maintainers.

## Signing key

Each release's `checksums.txt` is signed with an Ed25519 SSH key. The
public half is `RELEASE_KEY` in `scripts/install.sh`; the private half is
the `RELEASE_SIGNING_KEY` secret of the repository, without a passphrase,
and kept nowhere else but an offline backup.

Replacing the key means installers of older releases can no longer install
newer ones, so do it only if the key is lost or exposed, and say so in the
release notes.

## Making a release

1. Move the entries under `[Unreleased]` in `CHANGELOG.md` to a new
   section `## [X.Y.Z] - YYYY-MM-DD`, update the links at the bottom, and
   merge that to `main`.
2. Tag the merge commit and push the tag:

   ```sh
   git tag -a vX.Y.Z -m vX.Y.Z
   git push origin vX.Y.Z
   ```

3. The release workflow runs every check, then GoReleaser builds static
   binaries for linux/amd64 and linux/arm64, signs the checksums and
   uploads a draft release with the changelog section as its notes and
   `install.sh` attached.
4. Read the draft. Draft files are not public, so to try the installer,
   download the draft's files into a directory on a test server and run
   `KAGEOS_BASE_URL=file:///path/to/dir sh install.sh`. Then publish the
   draft; only published releases are served at
   `releases/latest/download/`.
