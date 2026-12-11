---
title: Releases
audience: contributor
kind: guide
status: current
summary: How a release pins every image, and how to move a pin so the quickstart and the cluster run the same set.
---

# Releases

A release, `releases/<tag>.yaml`, names every image a deployment can run, each by a `sha-` tag (the commit it was built from) or, for a third party's image, by digest. Both targets take every image from it, so the quickstart, the demo and the local cluster run the same set when they name the same release. A moving tag such as `latest` fails `make test`.

```yaml
release: v2026.12.10.3
images:
  workbench: ghcr.io/xiant10/workbench:sha-07fe21f
  postgres: postgres:17-alpine@sha256:69bacad2…
```

## Moving pins

1. Copy the newest release to `releases/<new tag>.yaml`, with `release:` set to the new tag: `vYYYY.MM.DD`, with a `.N` suffix for a second one that day.
2. Point each moved image at a `sha-` tag of its repo's `main` that `ghcr.io` has. For a third party's image, take the digest with `docker buildx imagetools inspect <image>:<version>` and write `<image>:<version>@<digest>`.
3. `make ci` here, then in t10-quickstart change `release:` in its configs, re-render and run its `make ci`, and bring `t10.all.yaml`'s output up.
4. Tag this repo and the quickstart with the same tag.

A module that runs a new image adds the image to the release in the same change; `make test` fails while any catalog module's image is missing from the newest release.
