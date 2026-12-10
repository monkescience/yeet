package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/go-git/gcfg/v2"
	gitconfig "github.com/go-git/go-git/v6/config"
)

const (
	maxGitConfigFileSize     = 10 << 20
	maxGitConfigIncludeDepth = 10
	maxGitConfigEnvEntries   = 1024
)

var errGitConfigTooLarge = errors.New("git config file exceeds maximum size")

var utf8ByteOrderMark = []byte{0xEF, 0xBB, 0xBF}

type gitInsteadOfRule struct {
	base      string
	insteadOf string
}

type gitConfigEntry struct {
	section    string
	subsection string
	key        string
	value      string
}

type gitInsteadOfLoader struct {
	home    string
	gitDirs []string
	rules   []gitInsteadOfRule
}

func loadGitInsteadOfRules(
	ctx context.Context,
	local *gitconfig.Config,
	repoPaths gitRepoPaths,
) []gitInsteadOfRule {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}

	loader := &gitInsteadOfLoader{home: home, gitDirs: repoPaths.gitDirs}

	for _, path := range systemGitConfigPaths() {
		loader.loadFile(ctx, "system", path, 0)
	}

	for _, path := range globalGitConfigPaths(home) {
		loader.loadFile(ctx, "global", path, 0)
	}

	if repoPaths.configPath != "" {
		loader.loadFile(ctx, "local", repoPaths.configPath, 0)
	} else {
		loader.appendLocalConfigURLRules(local)
	}

	loader.appendEnvRules()

	return loader.rules
}

func (l *gitInsteadOfLoader) appendLocalConfigURLRules(local *gitconfig.Config) {
	if local == nil {
		return
	}

	for _, rule := range local.URLs {
		if rule == nil || rule.Name == "" {
			continue
		}

		for _, insteadOf := range rule.InsteadOfs {
			l.appendRule(rule.Name, insteadOf)
		}
	}
}

func (l *gitInsteadOfLoader) appendRule(base, insteadOf string) {
	if insteadOf == "" {
		return
	}

	l.rules = append(l.rules, gitInsteadOfRule{base: base, insteadOf: insteadOf})
}

func (l *gitInsteadOfLoader) loadFile(ctx context.Context, scope, path string, depth int) {
	if depth > maxGitConfigIncludeDepth {
		slog.WarnContext(ctx, "skipping git config include exceeding maximum depth",
			slog.String("scope", scope),
			slog.String("path", path),
			slog.Int("depth", depth),
		)

		return
	}

	absPath, err := filepath.Abs(path)
	if err == nil {
		path = absPath
	}

	data, err := readGitConfigFile(path, scope)
	if err == nil {
		err = l.parseFile(ctx, scope, path, depth, data)
	}

	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.WarnContext(ctx, "skipping unreadable git config file",
			slog.String("scope", scope),
			slog.String("path", path),
			slog.Any("error", err),
		)
	}
}

func (l *gitInsteadOfLoader) parseFile(ctx context.Context, scope, path string, depth int, data []byte) error {
	baseDir := filepath.Dir(path)
	rulesBefore := len(l.rules)

	err := gcfg.ReadWithCallback(bytes.NewReader(bytes.TrimPrefix(data, utf8ByteOrderMark)),
		func(section, subsection, key, value string, isBlank bool) error {
			if key != "" && !isBlank {
				l.applyEntry(ctx, scope, baseDir, depth, gitConfigEntry{
					section:    section,
					subsection: subsection,
					key:        key,
					value:      value,
				})
			}

			return nil
		},
	)
	if err != nil {
		l.rules = l.rules[:rulesBefore]

		return fmt.Errorf("parse %s git config %q: %w", scope, path, err)
	}

	return nil
}

func (l *gitInsteadOfLoader) applyEntry(
	ctx context.Context,
	scope, baseDir string,
	depth int,
	entry gitConfigEntry,
) {
	isPathKey := strings.EqualFold(entry.key, "path")

	switch {
	case strings.EqualFold(entry.section, "url") && entry.subsection != "" &&
		strings.EqualFold(entry.key, "insteadof"):
		l.appendRule(entry.subsection, entry.value)
	case strings.EqualFold(entry.section, "include") && entry.subsection == "" && isPathKey:
		l.loadInclude(ctx, scope, baseDir, depth, entry.value)
	case strings.EqualFold(entry.section, "includeif") && entry.subsection != "" && isPathKey:
		if matchesGitIncludeIf(entry.subsection, baseDir, l.home, l.gitDirs) {
			l.loadInclude(ctx, scope, baseDir, depth, entry.value)
		}
	}
}

func (l *gitInsteadOfLoader) loadInclude(ctx context.Context, scope, baseDir string, depth int, rawPath string) {
	if resolved := resolveGitIncludePath(rawPath, baseDir, l.home); resolved != "" {
		l.loadFile(ctx, scope, resolved, depth+1)
	}
}

func (l *gitInsteadOfLoader) appendEnvRules() {
	rawCount, exists := os.LookupEnv("GIT_CONFIG_COUNT")
	if !exists {
		return
	}

	count, err := strconv.Atoi(strings.TrimSpace(rawCount))
	if err != nil || count <= 0 {
		return
	}

	count = min(count, maxGitConfigEnvEntries)

	for index := range count {
		base, ok := parseEnvInsteadOfKey(os.Getenv("GIT_CONFIG_KEY_" + strconv.Itoa(index)))
		if !ok {
			continue
		}

		l.appendRule(base, os.Getenv("GIT_CONFIG_VALUE_"+strconv.Itoa(index)))
	}
}

func parseEnvInsteadOfKey(key string) (string, bool) {
	const (
		prefix = "url."
		suffix = ".insteadof"
	)

	if len(key) <= len(prefix)+len(suffix) {
		return "", false
	}

	if !strings.EqualFold(key[:len(prefix)], prefix) || !strings.EqualFold(key[len(key)-len(suffix):], suffix) {
		return "", false
	}

	return key[len(prefix) : len(key)-len(suffix)], true
}

func readGitConfigFile(path, scope string) ([]byte, error) {
	//nolint:gosec // Git config locations come from standard env vars and user/system paths.
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("load %s git config %q: %w", scope, path, err)
	}

	defer func() {
		_ = file.Close()
	}()

	data, err := io.ReadAll(io.LimitReader(file, maxGitConfigFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("read %s git config %q: %w", scope, path, err)
	}

	if len(data) > maxGitConfigFileSize {
		return nil, fmt.Errorf("read %s git config %q: %w", scope, path, errGitConfigTooLarge)
	}

	return data, nil
}

func resolveGitIncludePath(rawPath, baseDir, home string) string {
	if rawPath == "" {
		return ""
	}

	if rest, ok := cutGitHomePrefix(rawPath); ok {
		if home == "" {
			return ""
		}

		return filepath.Join(home, rest)
	}

	if filepath.IsAbs(rawPath) {
		return rawPath
	}

	return filepath.Join(baseDir, rawPath)
}

func cutGitHomePrefix(path string) (string, bool) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return rest, true
	}

	return strings.CutPrefix(path, `~\`)
}

func systemGitConfigPaths() []string {
	if isGitConfigNoSystem() {
		return nil
	}

	if path, ok := os.LookupEnv("GIT_CONFIG_SYSTEM"); ok {
		if path == "" {
			return nil
		}

		return []string{path}
	}

	if runtime.GOOS == "windows" {
		if pf := os.Getenv("PROGRAMFILES"); pf != "" {
			return []string{filepath.Join(pf, "Git", "etc", "gitconfig")}
		}

		return nil
	}

	return []string{"/etc/gitconfig"}
}

func globalGitConfigPaths(home string) []string {
	if path, ok := os.LookupEnv("GIT_CONFIG_GLOBAL"); ok {
		if path == "" {
			return nil
		}

		return []string{path}
	}

	var paths []string
	if xdg := xdgGitConfigPath(home); xdg != "" {
		paths = append(paths, xdg)
	}

	if home != "" {
		paths = append(paths, filepath.Join(home, ".gitconfig"))
	}

	return paths
}

func xdgGitConfigPath(home string) string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "git", "config")
	}

	if home == "" {
		return ""
	}

	return filepath.Join(home, ".config", "git", "config")
}

func isGitConfigNoSystem() bool {
	value := os.Getenv("GIT_CONFIG_NOSYSTEM")
	if value == "" {
		return false
	}

	switch strings.ToLower(value) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}
