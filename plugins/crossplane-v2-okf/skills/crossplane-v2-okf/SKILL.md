---
name: crossplane-v2-okf
description: Use the OKF MCP server as the primary knowledge source for Crossplane v2 core, API, Composition, provider, function, runtime, Upjet, security, multi-tenancy, and example facts. Use when building, reviewing, or answering questions about Crossplane v2 Compositions, XRDs, managed resources, providers, or composition functions.
---

# Crossplane v2 OKF

<!-- Adapted from https://github.com/jkroepke/okf-crossplane-v2/blob/main/skills/crossplane-v2-okf/SKILL.md (Apache-2.0); tool names and workflow changed for https://github.com/pflege-de-labs/okf-mcp. -->

For every Crossplane v2 ecosystem question, use the OKF MCP tools before answering or creating artifacts. The server is usually registered as `okf` (tools appear as `mcp__okf__<tool>`).

## Workflow

1. Call `okf_search` with the key terms of the user's question. Results are concept ids such as `crossplane/core/composition`.
2. For building, authoring, designing, or substantially reviewing a Crossplane v2 Composition, call `okf_get` with id `crossplane/composition-developer-starter` (**Develop a Crossplane v2 Composition**). It is the primary routing guide. Follow its links to the required API, provider, function, security, readiness, identity, testing, and packaging concepts.
3. Resolve links in a concept body to ids: `crossplane/` plus the link target resolved against the current concept's directory, without `.md`. Links starting with `/` are relative to the bundle root. Example: in `crossplane/composition-developer-starter`, the link `core/composition-project-layout.md` is `crossplane/core/composition-project-layout`. `okf_relations` lists them for you (`links_to`) together with concepts that link back (`linked_by`).
4. Use `okf_get` for exact concepts or API details. Each concept carries `sources` with pinned upstream locations; cite them.

Before creating files for a new Composition or Composition-backed API, ask the requester this question unless they already selected a structure:

> Would you like this wrapped as a Crossplane control plane project (CLI Beta),
> or should I create standalone Composition manifests?

Treat the project wrapper as an explicit opt-in. Do not initialize a project, add `crossplane-project.yaml`, or reorganize existing manifests unless the requester chooses project mode. This is an agent authoring policy, not a Crossplane requirement.

The Composition developer starter is a navigation route, not provider-specific evidence. Use the provider workflow below for concrete managed-resource schemas, examples, and upstream Terraform documentation.

## Provider-family packages

Before emitting a `pkg.crossplane.io/v1` `Provider`, retrieve provider-family guidance (`okf_get` `crossplane/providers/provider-families`) and determine whether the selected release is monolithic or split into family and service packages.

- A source repository is not necessarily an installable package: do not turn `crossplane-contrib/provider-upjet-aws` into `xpkg.upbound.io/crossplane-contrib/provider-upjet-aws` without selected-release package evidence.
- For a new AWS, Azure, or GCP Upjet composition that needs one service, select its service package. For example, an S3-only AWS composition uses `xpkg.upbound.io/upbound/provider-aws-s3:<version>`, not the deprecated AWS monolithic package. Resolve Azure and GCP identities from selected-release family evidence, never from an API group or service name.
- Do not install a family/configuration package directly unless selected package documentation requires it.
- If selected-release evidence does not identify the installable service package, stop and report the gap. Never infer it from a CRD group, Terraform resource, or source repository name.

## Versions

Use `get_versions(name)` before choosing a provider or function release unless the user or local project supplied an exact version. Prefer `latest` (the highest stable semantic version), never a prerelease. Preserve the resolved name and version in later calls and the answer; honor supplied pins without silently upgrading.

## Provider CRDs

For provider-specific resource questions, use this sequence. Keep the resolved provider name and version throughout; never mix a CRD definition from one release with examples or Terraform documentation from another.

1. Discover candidates: `provider_crd_search(provider_name, provider_version, crd_search_term)` with a focused kind, API group, or wildcard such as `*Bucket*`.
2. Retrieve the schema: `provider_crd_get_definition(provider_name, provider_version, crd_name)`, optionally with `path` such as `.spec`.
3. For manifest creation or review, retrieve example locations: `provider_crd_get_examples(provider_name, provider_version, crd_name)`. It returns `repository`, `ref`, and `path` per example.
4. For an Upjet-managed resource, retrieve the mapped Terraform documentation with `provider_crd_get_terraform_docs(provider_name, provider_version, crd_name)` when field semantics, constraints, or import behavior matter.

`crd_name` may be a kind, `group/Kind`, `group/version/Kind`, or a YAML fragment containing `apiVersion` and `kind`. After discovery, prefer `group/version/Kind`.

When fetching a returned example, fetch only that exact `repository`, `ref`, and `path`; do not substitute `main` or another version, and cite the location.

## Evidence boundaries

Treat the OKF concepts and the provider tools as the primary external sources for Crossplane-specific facts. Local project files and user-supplied material remain in scope. Do not replace a Crossplane API, Composition, provider-package, function, runtime, or CRD result with general documentation.

An external service configured by a Composition (access controls, retention, encryption, networking, limits) is a separate evidence domain: use the vendor's official documentation for it, and never to infer Crossplane API shape, provider package identity, or a Terraform mapping.

Preserve cited versions, feature states, limitations, and CRD API versions. Do not introduce Crossplane v1 Claims unless explicitly requested. If the OKF knowledge lacks the information, say so and name the gap instead of guessing a schema, example path, or Terraform mapping.

If the MCP server is unavailable, say so and stop Crossplane-specific retrieval.
