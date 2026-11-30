# Updating

<!-- description: Update EmailFilter to a new release, pin an exact image version in production, and check which version is running. -->

```sh
git pull
docker compose pull
docker compose up -d
```

Images are published to `ghcr.io/stefanpejcic/emailfilter` for `linux/amd64` and `linux/arm64`, signed with cosign, with an SBOM and build provenance. The tag `stable` follows the latest release; pin an exact version such as `2.0.0` in production. `GET /healthz` reports the running version.
