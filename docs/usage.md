# Using the OKF MCP server

The OKF MCP server gives AI assistants (Claude Code, VS Code Copilot, and other MCP clients) access to curated knowledge and live Crossplane provider data through the [Model Context Protocol](https://modelcontextprotocol.io).

It serves two tool-packs:

| Tool-pack | Purpose |
|-----------|---------|
| `crossplane` | Look up Crossplane provider versions, CRDs, examples, and Terraform docs straight from the provider sources on GitHub |
| `okf` | Search and read curated knowledge in Open Knowledge Format (OKF) bundles, see [Adding OKF bundles](okf-bundles.md) |

## Endpoint

The server speaks Streamable HTTP on `/mcp`. The examples use `https://mcp.example.com/mcp`; replace it with the address of your deployment.

The server has no authentication. Do not expose it outside a trusted network.

## Connecting a client

### Claude Code

```sh
claude mcp add --transport http okf https://mcp.example.com/mcp
```

Add `--scope user` to make it available in all projects, or `--scope project` to share it through the repository's `.mcp.json`.

Check the connection with `claude mcp list`, or `/mcp` inside a session.

#### Claude Code skill

This repository is a Claude Code plugin marketplace named `pflege-de-labs-okf-mcp`. Its plugin `crossplane-v2-okf` tells Claude when and how to use the server for Crossplane v2 questions.

```sh
claude plugin marketplace add pflege-de-labs/okf-mcp
claude plugin install crossplane-v2-okf@pflege-de-labs-okf-mcp
```

Restart running sessions, or run `/reload-plugins`. The plugin does not register the MCP server, so add the server as shown above.

The skill needs both tool-packs and expects the [Crossplane v2 bundle](https://github.com/jkroepke/okf-crossplane-v2) under the name `crossplane`.

### VS Code (GitHub Copilot)

Add to `.vscode/mcp.json` in a workspace, or to your user configuration via the command **MCP: Open User Configuration**:

```json
{
  "servers": {
    "okf": {
      "type": "http",
      "url": "https://mcp.example.com/mcp"
    }
  }
}
```

### Other clients

Any MCP client that supports the Streamable HTTP transport works. Configure it with the URL above and no authentication.

## Tools

### crossplane

| Tool | Arguments | What it does |
|------|-----------|--------------|
| `get_versions` | `name` | Resolves a package (e.g. `provider-aws`, `function-go-templating`, or a full `xpkg.upbound.io/...` reference) to its GitHub repository and lists available versions |
| `provider_crd_search` | `provider_name`, `provider_version`, `crd_search_term` | Finds CRDs in one provider version; the search term is a shell wildcard such as `*Bucket*` |
| `provider_crd_get_definition` | `provider_name`, `provider_version`, `crd_name`, optional `path` | Returns a CRD definition as YAML; `path` selects a subtree such as `.spec` |
| `provider_crd_get_examples` | `provider_name`, `provider_version`, `crd_name` | Returns the locations (repository, ref, path) of the provider's example manifests for a CRD |
| `provider_crd_get_terraform_docs` | `provider_name`, `provider_version`, `crd_name` | Returns the Terraform documentation (content and location) an Upjet CRD was generated from |

`provider_version` accepts an explicit version or `latest`.

### okf

| Tool | Arguments | What it does |
|------|-----------|--------------|
| `okf_search` | `query`, `limit` (optional, default 10, max 100) | Searches concept titles, descriptions, tags, and bodies; returns ids such as `crossplane/core/composition` and the total match count |
| `okf_get` | `id` | Returns one concept with type, description, tags, sources, and Markdown body |
| `okf_relations` | `id` | Lists the concepts a concept links to (`links_to`) and the concepts linking to it (`linked_by`) |

## Example prompts

You normally do not call tools directly; ask the assistant and it picks the tools.

- "Which versions of provider-upjet-aws are available?"
- "Show me the spec of the S3 Bucket CRD in provider-upjet-aws latest."
- "Find example manifests for `RDSInstance` in provider-upjet-aws v1.20.0."
- "What Terraform resource is the `Bucket` CRD generated from, and what do its docs say about versioning?"
- "Search the OKF knowledge for composition functions and explain how readiness is determined."
- "Using the Crossplane OKF bundle, how do I publish connection details safely from function-go-templating?"

## Limits and behaviour

- **GitHub rate limits:** the `crossplane` pack queries GitHub without a token by default, so heavy use can hit GitHub's anonymous rate limit (60 requests per hour). Set `githubToken` in the Helm chart to raise it. Provider sources are cached in the pod after first use.
- **Sessions are in memory:** the server runs as a single replica. A pod restart (deployment, catalog update) drops open sessions; clients reconnect automatically or after a restart of the client.
- **Catalog freshness:** OKF bundles are loaded at startup, git bundles pinned to a commit. Updates go live when you change the commit and restart the pod.

## Running locally

From a checkout of https://github.com/pflege-de-labs/okf-mcp:

```sh
# stdio, e.g. for a local Claude Code config
go run ./cmd/okf-mcp serve --packs okf,crossplane --bundle test=./testdata/catalog

# HTTP on :8000
go run ./cmd/okf-mcp serve --transport http --packs okf,crossplane --bundle test=./testdata/catalog
```

`serve` is the default command, so `okf-mcp --transport http ...` works as well.

Or with the container image:

```sh
docker run --rm -p 8000:8000 ghcr.io/pflege-de-labs/okf-mcp:main
```

Health endpoints: `/healthz` (liveness) and `/readyz` (readiness). In http mode, `/` serves an info page listing the hosted OKF bundles with their versions and the client setup.

### Configuration file

Defaults for the flags of `serve` can be set in a YAML file. `okf-mcp` reads `$XDG_CONFIG_HOME/okf-mcp/config.yaml` (`~/.config/okf-mcp/config.yaml` if the variable is unset) when it exists. `--config FILE` loads an additional file that overrides it. Flags on the command line override both. Flags are nested under the command name:

```yaml
serve:
  transport: http
  packs: [okf, crossplane]
  bundle:
    - crossplane=https://github.com/jkroepke/okf-crossplane-v2.git//catalog?ref=<commit>
```

Caches (git snapshots and bundles) default to `$XDG_CACHE_HOME/okf-mcp` (`~/.cache/okf-mcp`).

### Version

`okf-mcp version` prints the version, taken from `git describe --always --dirty --broken` at build time (`dev` for plain `go build`/`go run`). The info page and the MCP `serverInfo` report the same value.

### Man page and shell completions

```sh
okf-mcp man > okf-mcp.1
okf-mcp completion zsh > "${fpath[1]}/_okf-mcp"      # also: bash, fish
```

From a checkout, `make man completions` writes them to `dist/`. CI generates and validates them on every change and publishes them as a build artifact.
