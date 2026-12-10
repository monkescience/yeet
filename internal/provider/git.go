package provider

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v6"
	gitconfig "github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/storage/filesystem"
	"github.com/monkescience/yeet/internal/gitrepo"
)

var (
	ErrGitRemoteNotFound = errors.New("git remote not found")
	ErrGitRemoteHasNoURL = errors.New("git remote has no url")
	ErrGitRemoteURLBlank = errors.New("git remote url is blank")
)

type gitRepoPaths struct {
	gitDirs    []string
	configPath string
}

func gitRemoteURL(ctx context.Context, remote string) (string, error) {
	repository, err := gitrepo.Open(".")
	if err != nil {
		return "", fmt.Errorf("open remote repository: %w", err)
	}

	repositoryConfig, err := repository.Config()
	if err != nil {
		return "", fmt.Errorf("read git config: %w", err)
	}

	remoteConfig, exists := repositoryConfig.Remotes[remote]
	if !exists {
		return "", fmt.Errorf("%w: %q", ErrGitRemoteNotFound, remote)
	}

	if len(remoteConfig.URLs) == 0 {
		return "", fmt.Errorf("%w: %q", ErrGitRemoteHasNoURL, remote)
	}

	remoteURL := rawGitRemoteURL(repositoryConfig, remote, remoteConfig.URLs[0])
	if remoteURL == "" {
		return "", fmt.Errorf("%w: %q", ErrGitRemoteURLBlank, remote)
	}

	rules := loadGitInsteadOfRules(ctx, repositoryConfig, repositoryGitPaths(repository))

	return rewriteGitRemoteURL(remoteURL, rules), nil
}

func rawGitRemoteURL(repositoryConfig *gitconfig.Config, remote, fallback string) string {
	if repositoryConfig != nil && repositoryConfig.Raw != nil {
		urls := repositoryConfig.Raw.Section("remote").Subsection(remote).Options.GetAll("url")
		if len(urls) > 0 {
			return strings.TrimSpace(urls[0])
		}
	}

	return strings.TrimSpace(fallback)
}

func repositoryGitPaths(repository *git.Repository) gitRepoPaths {
	storage, ok := repository.Storer.(*filesystem.Storage)
	if !ok {
		return gitRepoPaths{}
	}

	gitDir := filepath.Clean(storage.Filesystem().Root())

	return gitRepoPaths{
		gitDirs:    uniqueStrings(evalSymlinksIfPossible(gitDir), gitDir),
		configPath: filepath.Join(resolveGitCommonDir(gitDir), "config"),
	}
}

func resolveGitCommonDir(gitDir string) string {
	//nolint:gosec // Reads standard git worktree commondir pointer file.
	data, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return gitDir
	}

	common := strings.TrimSpace(string(data))
	if common == "" {
		return gitDir
	}

	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}

	return filepath.Clean(common)
}

func rewriteGitRemoteURL(remoteURL string, rules []gitInsteadOfRule) string {
	rewrittenURL := remoteURL
	longestMatchLength := 0

	for _, rule := range rules {
		if rule.insteadOf == "" || !strings.HasPrefix(remoteURL, rule.insteadOf) {
			continue
		}

		if len(rule.insteadOf) <= longestMatchLength {
			continue
		}

		rewrittenURL = rule.base + remoteURL[len(rule.insteadOf):]
		longestMatchLength = len(rule.insteadOf)
	}

	return rewrittenURL
}
