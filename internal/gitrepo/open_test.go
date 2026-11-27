package gitrepo_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v6"
	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/gitrepo"
)

func TestOpen(t *testing.T) {
	t.Parallel()

	t.Run("opens repository from a symlinked subdirectory", func(t *testing.T) {
		t.Parallel()

		// given: a git repository with a nested directory accessed through a symlink
		repoDir := t.TempDir()
		_, err := git.PlainInit(repoDir, false)
		testastic.NoError(t, err)

		nestedDir := filepath.Join(repoDir, "services", "api")
		err = os.MkdirAll(nestedDir, 0o750)
		testastic.NoError(t, err)

		symlinkDir := filepath.Join(t.TempDir(), "api-link")
		err = os.Symlink(nestedDir, symlinkDir)
		testastic.NoError(t, err)

		// when: opening the repository via the symlink path
		repo, openErr := gitrepo.Open(symlinkDir)

		// then: the repository opens without error
		testastic.NoError(t, openErr)
		testastic.NotNil(t, repo)
	})

	t.Run("returns ErrRepositoryNotExists outside a git repository", func(t *testing.T) {
		t.Parallel()

		// given: an empty directory outside any git repository
		emptyDir := t.TempDir()

		// when: opening the repository
		repo, err := gitrepo.Open(emptyDir)

		// then: ErrRepositoryNotExists is preserved
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, git.ErrRepositoryNotExists)
		testastic.Equal(t, (*git.Repository)(nil), repo)
	})
}

func TestOpenFromSymlinkWorkingDir(t *testing.T) {
	t.Run("opens repository via dot when working directory is a symlink", func(t *testing.T) {
		// given: a git repository whose subdirectory is the current working directory via symlink
		repoDir := t.TempDir()
		_, err := git.PlainInit(repoDir, false)
		testastic.NoError(t, err)

		nestedDir := filepath.Join(repoDir, "cmd", "yeet")
		err = os.MkdirAll(nestedDir, 0o750)
		testastic.NoError(t, err)

		symlinkDir := filepath.Join(t.TempDir(), "yeet-link")
		err = os.Symlink(nestedDir, symlinkDir)
		testastic.NoError(t, err)
		t.Chdir(symlinkDir)

		// when: opening the repository via "."
		repo, openErr := gitrepo.Open(".")

		// then: the repository opens without error
		testastic.NoError(t, openErr)
		testastic.NotNil(t, repo)
	})
}
