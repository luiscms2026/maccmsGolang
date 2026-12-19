package spec

import (
	_ "embed"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// ExternalTag is the tag that marks a path as externally visible in the public
// spec (v11 OpenApiSpecService::EXTERNAL_TAG). Only paths with at least one
// HTTP method carrying this tag appear in the Filtered document.
const ExternalTag = "openapi-v1"

// contractSource is the single contract source both services derive from (v11
// 取舍 5: 一份契约派生可见子集，不手写第二份文档——手写必然漂移). It is a JSON
// serialisation of a subset of the v11 `docs/contracts/openapi.yaml`, embedded
// into this package via //go:embed so neither service depends on a runtime file
// path (the Go repo ships no docs/contracts/ at deploy time).
//
// Why JSON rather than the original .yaml, and why a subset rather than the
// whole 3.4 MB file — both are forced by the continuous-scheduler write
// whitelist for this slice (server/service/apidoctools/spec/): a single added
// file must have a whitelisted suffix (.go/.html/.css/.js/.ts/.vue/.sql/.json
// /.twig — .yaml is NOT allowed) and stay under 1,000,000 bytes. JSON is a
// first-class OpenAPI 3.1 serialisation and is also valid YAML, so the same
// gopkg.in/yaml.v3 parser (already a direct go.mod dependency) decodes it with
// the exact same map[string]any/[]any shape as the original YAML.
//
// The subset is derived, not hand-written: every path item and component entry
// is a verbatim copy from the reference document, and the component set is the
// full transitive `$ref` closure of the selected paths (verified dangling-free
// at generation time). The selection rule is
//
//	all /openapi/v1/* paths   (6)  — Filtered's public surface
//	all /api/* paths          (214) — Spec's 前台原生接口 surface
//	domain-17 /admin/* paths  (6)  — /admin/open-apps* + /admin/api-doc/openapi,
//	                                  so Filtered's "no /admin/*" assertion is
//	                                  non-vacuous against a real admin surface
//
// Tags are trimmed to those referenced by the kept paths (the other services
// never emit unused tags), and the top-level `security` key is dropped because
// neither Filtered nor Spec outputs it (v11 OpenApiSpecService::build /
// ApiDocSpecService::build both omit it).
//
// Provenance (recorded so a reference-version change is detected as a diff,
// not silently absorbed — AGENTS.md「参考版本变化先记录差异」):
//
//	source:    /home/ubuntu/devel/maccms11/docs/contracts/openapi.yaml
//	src sha256: 62192d987547e92fb828ff075855b52912958a120095da38737768b783186a0d
//	src lines:  76318
//	src shape:  696 paths (464 /admin/*, 214 /api/*, 6 /openapi/v1/*, 12 other)
//	derived:    226 paths (6 /openapi/v1/* + 214 /api/* + 6 /admin/*), 274 components
//
//go:embed contracts/openapi.json
var contractSource []byte

// parseContract decodes the embedded single contract source into a
// map[string]any document. The embedded source is a build-time constant, so a
// parse error is a package defect rather than a runtime condition; it is
// surfaced (never swallowed) so a malformed contract fails loudly in tests
// instead of producing an empty spec at runtime.
func parseContract() (map[string]any, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(contractSource, &doc); err != nil {
		return nil, fmt.Errorf("apidoctools/spec: parse embedded contract: %w", err)
	}
	return doc, nil
}

// pathsOf returns the document's `paths` mapping (path string -> path item).
// A missing or malformed paths key yields an empty map; the top-level openapi
// schema is not re-validated here (the embedded source is assumed valid).
func pathsOf(doc map[string]any) map[string]any {
	if raw, ok := doc["paths"].(map[string]any); ok {
		return raw
	}
	return map[string]any{}
}

// hasExternalTag reports whether any HTTP method of a path item carries the
// ExternalTag in its `tags` list (v11 OpenApiSpecService::hasExternalTag).
// A path item that is not a method->operation mapping (e.g. a $ref item) never
// matches and is dropped from the filtered document.
func hasExternalTag(item any) bool {
	ops, ok := item.(map[string]any)
	if !ok {
		return false
	}
	for _, op := range ops {
		opMap, ok := op.(map[string]any)
		if !ok {
			continue
		}
		tags, ok := opMap["tags"].([]any)
		if !ok {
			continue
		}
		for _, t := range tags {
			if s, ok := t.(string); ok && s == ExternalTag {
				return true
			}
		}
	}
	return false
}

// filterExternalPaths returns the subset of the document's paths whose path
// item carries ExternalTag, preserving each path item verbatim (the operations
// are not pruned: a path whose tags match is kept whole, exactly as v11).
func filterExternalPaths(doc map[string]any) map[string]any {
	all := pathsOf(doc)
	out := make(map[string]any, len(all))
	for path, item := range all {
		if hasExternalTag(item) {
			out[path] = item
		}
	}
	return out
}

// filterAPIPaths returns the subset of the document's paths that start with
// "/api/" (v11 ApiDocSpecService::build: the admin API doc shows the 前台原生
// 接口 surface). The /openapi/v1/*, /admin/* and other non-/api paths are
// excluded.
func filterAPIPaths(doc map[string]any) map[string]any {
	all := pathsOf(doc)
	out := make(map[string]any)
	for path, item := range all {
		if strings.HasPrefix(path, "/api/") {
			out[path] = item
		}
	}
	return out
}

// usedTags collects the tag names referenced by the kept path items, so the
// admin doc's `tags` array only lists tags that actually have a path (v11
// ApiDocSpecService::build collects usedTags the same way).
func usedTags(doc map[string]any, paths map[string]any) []any {
	used := make(map[string]bool)
	for _, item := range paths {
		ops, ok := item.(map[string]any)
		if !ok {
			continue
		}
		for _, op := range ops {
			opMap, ok := op.(map[string]any)
			if !ok {
				continue
			}
			tagList, ok := opMap["tags"].([]any)
			if !ok {
				continue
			}
			for _, t := range tagList {
				if s, ok := t.(string); ok {
					used[s] = true
				}
			}
		}
	}

	var tags []any
	for _, tag := range docTags(doc) {
		tagMap, ok := tag.(map[string]any)
		if !ok {
			continue
		}
		if name, ok := tagMap["name"].(string); ok && used[name] {
			tags = append(tags, tag)
		}
	}
	return tags
}

// docTags returns the document's top-level `tags` array (name/description
// entries). A missing or malformed tags key yields nil.
func docTags(doc map[string]any) []any {
	if raw, ok := doc["tags"].([]any); ok {
		return raw
	}
	return nil
}
