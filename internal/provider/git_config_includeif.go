package provider

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
)

func matchesGitIncludeIf(condition, baseDir, home string, gitDirs []string) bool {
	if len(gitDirs) == 0 {
		return false
	}

	pattern, ignoreCase, ok := parseGitDirCondition(condition)
	if !ok || pattern == "" {
		return false
	}

	for _, candidatePattern := range expandGitDirPatterns(pattern, baseDir, home) {
		normalizedPattern := normalizeGitDirPattern(candidatePattern)
		if ignoreCase {
			normalizedPattern = strings.ToLower(normalizedPattern)
		}

		for _, gitDir := range gitDirs {
			candidateDir := filepath.ToSlash(gitDir)
			if ignoreCase {
				candidateDir = strings.ToLower(candidateDir)
			}

			if matchGitDirGlob(normalizedPattern, candidateDir) {
				return true
			}
		}
	}

	return false
}

func parseGitDirCondition(condition string) (string, bool, bool) {
	if pattern, ok := strings.CutPrefix(condition, "gitdir:"); ok {
		return pattern, false, true
	}

	if pattern, ok := strings.CutPrefix(condition, "gitdir/i:"); ok {
		return pattern, true, true
	}

	return "", false, false
}

func expandGitDirPatterns(pattern, baseDir, home string) []string {
	trailingSlash := strings.HasSuffix(pattern, "/") || strings.HasSuffix(pattern, `\`)

	joinWithTrailingSlash := func(prefix, rest string) string {
		joined := filepath.Join(prefix, rest)
		if trailingSlash && !strings.HasSuffix(joined, string(filepath.Separator)) && !strings.HasSuffix(joined, "/") {
			joined += "/"
		}

		return joined
	}

	if rest, ok := cutGitHomePrefix(pattern); ok {
		if home == "" {
			return nil
		}

		return uniqueStrings(
			joinWithTrailingSlash(home, rest),
			joinWithTrailingSlash(evalSymlinksIfPossible(home), rest),
		)
	}

	if rest, ok := cutGitRelativePrefix(pattern); ok {
		return uniqueStrings(
			joinWithTrailingSlash(baseDir, rest),
			joinWithTrailingSlash(evalSymlinksIfPossible(baseDir), rest),
		)
	}

	return []string{pattern}
}

func cutGitRelativePrefix(path string) (string, bool) {
	if rest, ok := strings.CutPrefix(path, "./"); ok {
		return rest, true
	}

	return strings.CutPrefix(path, `.\`)
}

func normalizeGitDirPattern(pattern string) string {
	slashPattern := filepath.ToSlash(pattern)
	if !strings.HasPrefix(slashPattern, "/") &&
		!strings.HasPrefix(slashPattern, "**/") &&
		!hasWindowsDrivePrefix(slashPattern) {
		slashPattern = "**/" + slashPattern
	}

	if strings.HasSuffix(slashPattern, "/") {
		slashPattern += "**"
	}

	return slashPattern
}

func hasWindowsDrivePrefix(path string) bool {
	if len(path) < 3 || path[1] != ':' || path[2] != '/' {
		return false
	}

	c := path[0]

	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func matchGitDirGlob(pattern, target string) bool {
	return matchGitDirSegments(strings.Split(pattern, "/"), strings.Split(target, "/"))
}

func matchGitDirSegments(patternSegments, targetSegments []string) bool {
	if len(patternSegments) == 0 {
		return len(targetSegments) == 0
	}

	if patternSegments[0] == "**" {
		if matchGitDirSegments(patternSegments[1:], targetSegments) {
			return true
		}

		return len(targetSegments) > 0 && matchGitDirSegments(patternSegments, targetSegments[1:])
	}

	if len(targetSegments) == 0 {
		return false
	}

	if !matchGitDirSegment(patternSegments[0], targetSegments[0]) {
		return false
	}

	return matchGitDirSegments(patternSegments[1:], targetSegments[1:])
}

func matchGitDirSegment(pattern, value string) bool {
	matched, err := path.Match(pattern, value)

	return err == nil && matched
}

func evalSymlinksIfPossible(path string) string {
	if path == "" {
		return ""
	}

	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}

	return resolved
}

func uniqueStrings(values ...string) []string {
	result := make([]string, 0, len(values))

	for _, value := range values {
		if value == "" || slices.Contains(result, value) {
			continue
		}

		result = append(result, value)
	}

	return result
}
