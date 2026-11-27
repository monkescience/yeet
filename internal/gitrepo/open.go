package gitrepo

import (
	"fmt"
	"path/filepath"

	"github.com/go-git/go-git/v6"
)

func Open(dir string) (*git.Repository, error) {
	repo, err := git.PlainOpenWithOptions(resolveDir(dir), &git.PlainOpenOptions{
		DetectDotGit: true,
	})
	if err != nil {
		return nil, fmt.Errorf("open git repository: %w", err)
	}

	return repo, nil
}

func resolveDir(dir string) string {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}

	resolvedDir, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return dir
	}

	return resolvedDir
}
