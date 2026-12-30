# okf-mcp

MCP server that gives AI assistants access to [Open Knowledge Format (OKF)](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md) bundles and to live Crossplane provider data (versions, CRDs, examples).

## Documentation

- [Using the MCP server](docs/usage.md): client setup, Claude Code skill, tools, configuration
- [Adding OKF bundles](docs/okf-bundles.md): document format and deployment with the Helm chart

## Container image

The image is built by `.github/workflows/image.yaml`, pushed to `ghcr.io/pflege-de-labs/okf-mcp`, and signed with cosign (keyless). To build locally:

```sh
docker build --build-arg VERSION="$(git describe --always --dirty --broken)" -t okf-mcp:dev .
docker run -p 8000:8000 okf-mcp:dev
curl localhost:8000/readyz
```

Open http://localhost:8000/ for the info page: hosted OKF bundles, their versions, and client setup.

The image defaults to `serve --transport=http --addr=:8000 --cache-dir=/cache`. It is based on Alpine because the crossplane tool-pack needs `git`.

## Kubernetes

Deploy with the Helm chart in [`charts/mcp`](charts/mcp/README.md):

```sh
helm install mcp oci://ghcr.io/pflege-de-labs/charts/mcp --set httpRoute.enabled=true --set httpRoute.hostnames[0]=mcp.example.com
```

## License

[Apache-2.0](LICENSE)
