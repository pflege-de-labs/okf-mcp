# Adding OKF bundles

The `okf` tool-pack of the MCP server serves knowledge written in the [Open Knowledge Format (OKF) v0.2](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md): Markdown concept documents with YAML frontmatter, linked to each other through ordinary Markdown links.

A **bundle** is a directory tree of such documents about one topic. The server can load several bundles at once; each gets a short name, for example `crossplane`.

Public bundles:

| Bundle | Source |
|--------|--------|
| `crossplane` | https://github.com/jkroepke/okf-crossplane-v2 (directory `catalog/`) |
| `kubernetes` | https://github.com/pflege-de-labs/okf-kubernetes (directory `catalog/`) |

## How bundles are loaded

Each bundle is configured as `name=source`. The source is either:

- **a git repository** (recommended): the server fetches it at startup, pinned to a commit. Best for bundles maintained in their own repository, including third-party bundles.
- **a local directory**: a directory mounted into the pod, e.g. from a ConfigMap. Only suitable for small in-house bundles (ConfigMaps are limited to about 1 MiB).

## Concept ids

Every concept gets the id `<bundle>/<path without .md>`, for example `crossplane/core/composition` for `core/composition.md` in the `crossplane` bundle. These ids are what `okf_search` returns and `okf_get` and `okf_relations` accept.

## Writing documents

One `.md` file per concept, organised in any directory structure:

```markdown
---
type: concept
title: Composition Functions
description: Packaged units of logic invoked by a Composition pipeline.
tags: [crossplane, functions]
sources:
  - id: crossplane-docs
    resource: https://docs.crossplane.io/latest/composition/
    title: Crossplane composition documentation
---
Composition functions are invoked by a [Composition](/core/composition.md)
pipeline to render desired resources. See also [packaging](../packaging.md).
```

| Field | Required | Meaning |
|-------|----------|---------|
| `type` | yes | Kind of concept, e.g. `concept`, `api`, `pattern`, `playbook`. Free text |
| `title` | no | Display name. Defaults to the file name |
| `description` | recommended | One sentence; shown in search results and boosts search ranking |
| `resource` | no | Canonical URI of the thing the concept describes |
| `tags` | no | List of short keywords; boosts search ranking |
| `sources` | recommended | Where the content comes from: `resource` (required per entry), `id`, `title` |

Additional keys are allowed and preserved.

### Links and relationships

Relationships are plain Markdown links to other concepts. `okf_relations` lists both directions: what a concept links to, and what links to it.

- `/core/composition.md` is relative to the **bundle root** (recommended, stable when files move)
- `../packaging.md` or `composition.md` is relative to the current file
- Anchors (`#section`) are ignored; links to external URLs, inside code blocks, or to files that do not exist are not relationships
- Links cannot cross bundles

### Reserved files

`index.md` (directory listing) and `log.md` (update history) are allowed in any directory but are not concepts and are not searchable. Files and directories starting with `.` are ignored.

### Robustness

Documents without `type` or with invalid frontmatter are still loaded and logged as warnings at startup, so one broken file does not take the server down. Fix warnings when you see them in the pod log.

## Validating locally

From a checkout of https://github.com/pflege-de-labs/okf-mcp:

```sh
# a local bundle directory
go run ./cmd/okf-mcp serve --transport http --packs okf --bundle mine=path/to/bundle

# or a git bundle, exactly as deployed
go run ./cmd/okf-mcp serve --transport http --packs okf \
  --bundle 'crossplane=https://github.com/jkroepke/okf-crossplane-v2.git//catalog?ref=<commit>'
```

The log shows `loaded OKF catalog bundles=1 documents=N` plus a warning per problematic document. Then connect a client to `http://localhost:8000/mcp`, for example:

```sh
claude mcp add --transport http okf-local http://localhost:8000/mcp
```

## Adding a git bundle

Set the bundle in the values of the Helm chart:

```yaml
config:
  bundles:
    crossplane: https://github.com/jkroepke/okf-crossplane-v2.git//catalog?ref=15c708624a0a017be48a80ca690c76f3adac2fd5
    platform: https://github.com/example/okf-platform.git//?ref=<commit>
```

Source format: `https://<host>/<owner>/<repo>.git//<directory in repo>?ref=<ref>`.

- Use `//` to separate the repository from the bundle directory. Omit the directory (`.git//?ref=...`) if the bundle is the repository root.
- Pin `ref` to a **full commit hash**. Commits are cached in the pod and reproducible; branch or tag refs are refetched on every start.
- Only `https://` and `ssh://` URLs are accepted. Repositories must currently be public.

To **update** a bundle, change the commit in `ref`. The upgrade rolls the pod, which fetches the new commit at startup.

To **remove** a bundle, delete its line. Removing the last bundle also requires removing `okf` from `config.packs`.

## Adding a small in-house bundle without a repository

For a handful of documents, mount them from a ConfigMap and point the bundle at the mount. ConfigMap keys cannot contain `/`, so these bundles are flat: all files directly in the bundle directory. Total size must stay below about 1 MiB.

1. Create the ConfigMap:

   ```sh
   kubectl create configmap okf-platform --from-file=okf/platform/
   ```

2. Mount it and register the bundle in the Helm values:

   ```yaml
   config:
     bundles:
       platform: /bundles/platform

   # needs Stakater Reloader: restart when a ConfigMap changes, because bundles are read at startup
   deploymentAnnotations:
     reloader.stakater.com/auto: "true"

   extraVolumes:
     - name: okf-platform
       configMap:
         name: okf-platform

   extraVolumeMounts:
     - name: okf-platform
       mountPath: /bundles/platform
       readOnly: true
   ```
