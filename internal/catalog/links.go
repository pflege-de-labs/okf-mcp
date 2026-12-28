package catalog

import (
	"path"
	"regexp"
	"strings"
)

// inlineLink matches [text](target) and [text](target "title").
var inlineLink = regexp.MustCompile(`\[[^\]]*\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)`)

// extractLinks returns the ids of concepts that body links to (OKF v0.2 §6.1).
// Links inside fenced code blocks, external URLs, and non-.md targets are ignored.
func extractLinks(bundle, docPath, body string) []string {
	var ids []string
	for _, line := range outsideCodeFences(body) {
		for _, m := range inlineLink.FindAllStringSubmatch(line, -1) {
			if id, ok := linkID(bundle, docPath, m[1]); ok {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func linkID(bundle, docPath, target string) (string, bool) {
	if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "#") {
		return "", false
	}
	if i := strings.IndexAny(target, "#?"); i >= 0 {
		target = target[:i]
	}
	if !strings.HasSuffix(strings.ToLower(target), ".md") {
		return "", false
	}

	var p string
	if strings.HasPrefix(target, "/") {
		p = path.Clean(strings.TrimPrefix(target, "/"))
	} else {
		p = path.Join(path.Dir(docPath), target)
	}
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return bundle + "/" + strings.TrimSuffix(p, path.Ext(p)), true
}

// outsideCodeFences returns body lines that are not inside ``` or ~~~ fences.
func outsideCodeFences(body string) []string {
	var lines []string
	fence := ""
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		lines = append(lines, line)
	}
	return lines
}
