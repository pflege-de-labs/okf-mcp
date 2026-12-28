# mcp Helm chart

Deploys okf-mcp in streamable HTTP mode (`/mcp`), with an info page at `/`. Liveness and readiness probes use `/healthz` and `/readyz`; an optional `startupProbe` covers slow startups such as fetching git bundles.

```sh
helm install mcp oci://ghcr.io/pflege-de-labs/charts/mcp -f my-values.yaml
helm test mcp
```

## Key values

| Value | Default | Description |
|-------|---------|-------------|
| `image.repository` / `image.tag` | `ghcr.io/pflege-de-labs/okf-mcp` / appVersion | Container image |
| `config.packs` | `[crossplane]` | Tool-packs to enable (`--packs`) |
| `config.bundles` | `{}` | OKF bundles for the `okf` pack, `name: source`; source is a git URL (`https://host/repo.git//dir?ref=<commit>`) or a mounted directory |
| `startupProbe` | `{}` | Optional startup probe, e.g. while git bundles are fetched |
| `config.extraArgs` | `[]` | Extra CLI args |
| `githubToken.value` / `githubToken.existingSecret` | `""` | GitHub token for the crossplane pack; `existingSecret` wins |
| `cache.emptyDir` | `sizeLimit: 1Gi` | Git snapshot cache at `/cache` |
| `ingress.enabled` | `false` | Expose via `networking.k8s.io/v1` Ingress |
| `httpRoute.enabled` | `false` | Expose via Gateway API `HTTPRoute`; rules without `backendRefs` target the chart Service |
| `commonLabels` | `{}` | Labels on all resources, including pods |
| `deploymentAnnotations` | `{}` | Annotations on the Deployment, e.g. Stakater Reloader |
| `extraObjects` | `[]` | Extra manifests, see below |

See [`values.yaml`](values.yaml) for all options.

## Exposing

Ingress:

```yaml
ingress:
  enabled: true
  className: nginx
  hosts:
    - host: mcp.example.com
      paths:
        - path: /mcp
          pathType: Prefix
        - path: /
          pathType: Exact
  tls:
    - secretName: mcp-tls
      hosts: [mcp.example.com]
```

Gateway API:

```yaml
httpRoute:
  enabled: true
  parentRefs:
    - name: gateway
      namespace: gateway-system
      sectionName: https
  hostnames: [mcp.example.com]
```

Streamable HTTP holds long-lived connections, so raise proxy/gateway timeouts if sessions drop.

## extraObjects

A list or a map (keys are ignored). Items may be objects or strings; both are rendered through `tpl`, so templates like `{{ .Release.Name }}` work. Overriding the list default with a map makes Helm log a harmless "Not a table" warning.

```yaml
extraObjects:
  - apiVersion: v1
    kind: ConfigMap
    metadata:
      name: '{{ include "mcp.fullname" . }}-catalog'
    data: {}
```

Example value sets live in [`ci/`](ci/).
