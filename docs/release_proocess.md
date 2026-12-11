# Release workflow

Releases are cut from reviewed commits on `master` and built and published through the external release pipeline. Legacy `branch-*` maintenance branches are deprecated, and creating a GitHub Release in this repository no longer triggers an in-repository publishing workflow.

## Steps

1. Prepare the version bump via a pull request against `master`:

```sh
./bump_version.sh X.Y.Z
```

2. After the pull request is reviewed and merged into `master`, create and push the release tag on the merged `master` commit:

```sh
git fetch origin master
git tag vX.Y.Z origin/master
git push origin vX.Y.Z
```

3. Trigger the release build and publication for `vX.Y.Z` in the release pipeline, which builds, scans, signs, and publishes the multi-platform container images (`linux/amd64` and `linux/arm64`) and release artifacts.

4. Verify the published images and release artifacts, then update `master` to the next development version when needed.
