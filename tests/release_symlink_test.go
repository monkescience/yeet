package integration_test

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

func TestReleaseSymlinkedFiles(t *testing.T) {
	t.Parallel()

	t.Run("refuses a symlinked changelog before changing any branch or pull request", func(t *testing.T) {
		t.Parallel()

		// given: a repository where CHANGELOG.md is a symlink to docs/CHANGELOG.md
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{
					Message:  "chore: release v1.0.0",
					Files:    map[string]string{"docs/CHANGELOG.md": "# Changelog\n"},
					Symlinks: map[string]string{"CHANGELOG.md": "docs/CHANGELOG.md"},
					Tag:      "v1.0.0",
				},
				{Message: "feat: add a feature"},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:          "testorg",
			Repo:           "testrepo",
			LatestTag:      "v1.0.0",
			BoundarySHA:    shas[0],
			BranchHeadSHA:  shas[1],
			FailOnMutation: true,
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.com",
			Owner:    "testorg",
			Repo:     "testrepo",
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: yeet fails without mutating any branch or PR and names the path, link target, and remedy
		testastic.Equal(t, 1, result.ExitCode)
		testastic.Equal(t, "", result.Stdout)
		testastic.AssertFile(
			t,
			"testdata/release/symlinked_changelog/stderr.expected.txt",
			ansi.Strip(result.Stderr),
		)
	})

	t.Run("refuses a symlinked version file before changing any branch or pull request", func(t *testing.T) {
		t.Parallel()

		// given: a repository where configured VERSION.txt is a symlink to meta/VERSION.txt
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{
					Message:  "chore: release v1.0.0",
					Files:    map[string]string{"meta/VERSION.txt": "version = 1.0.0 # x-yeet-version\n"},
					Symlinks: map[string]string{"VERSION.txt": "meta/VERSION.txt"},
					Tag:      "v1.0.0",
				},
				{Message: "feat: add a feature"},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:          "testorg",
			Repo:           "testrepo",
			LatestTag:      "v1.0.0",
			BoundarySHA:    shas[0],
			BranchHeadSHA:  shas[1],
			FailOnMutation: true,
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider:     "github",
			Branch:       "main",
			Host:         "github.com",
			Owner:        "testorg",
			Repo:         "testrepo",
			VersionFiles: []fixture.VersionFileOptions{{Path: "VERSION.txt"}},
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: yeet fails without mutating any branch or PR and names the path, link target, and remedy
		testastic.Equal(t, 1, result.ExitCode)
		testastic.Equal(t, "", result.Stdout)
		testastic.AssertFile(
			t,
			"testdata/release/symlinked_version_file/stderr.expected.txt",
			ansi.Strip(result.Stderr),
		)
	})

	t.Run("refuses a symlinked changelog before mutating an existing unlabeled pull request", func(t *testing.T) {
		t.Parallel()

		// given: an existing unlabeled release PR and a symlinked CHANGELOG.md on main
		existingBody := readTestFile(
			t,
			"testdata/release/gitlab_adopts_unlabeled_release_m_r/existing_merge_request_body.input.md",
		)
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{
					Message:  "chore: release v1.0.0",
					Files:    map[string]string{"docs/CHANGELOG.md": "# Changelog\n"},
					Symlinks: map[string]string{"CHANGELOG.md": "docs/CHANGELOG.md"},
					Tag:      "v1.0.0",
				},
				{Message: "feat: add a feature"},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:                     "testorg",
			Repo:                      "testrepo",
			LatestTag:                 "v1.0.0",
			BoundarySHA:               shas[0],
			BranchHeadSHA:             shas[1],
			ExistingOpenReleasePRBody: existingBody,
			UnlabeledOpenReleasePR:    true,
			FailOnMutation:            true,
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.com",
			Owner:    "testorg",
			Repo:     "testrepo",
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: yeet fails without adopting, labeling, or updating the pull request
		testastic.Equal(t, 1, result.ExitCode)
		testastic.Equal(t, "", result.Stdout)
		testastic.AssertFile(
			t,
			"testdata/release/symlinked_changelog/stderr.expected.txt",
			ansi.Strip(result.Stderr),
		)
	})

	t.Run("refuses an independent release before any unit creates a branch or pull request", func(t *testing.T) {
		t.Parallel()

		// given: an independent monorepo where api has a regular changelog and web's changelog is a symlink
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{
					Message: "chore(api): release api-v1.0.0",
					Files:   map[string]string{"api/CHANGELOG.md": "# API Changelog\n"},
					Tag:     "api-v1.0.0",
				},
				{
					Message:  "chore(web): release web-v2.0.0",
					Files:    map[string]string{"docs/web-changelog.md": "# Web Changelog\n"},
					Symlinks: map[string]string{"web/CHANGELOG.md": "../docs/web-changelog.md"},
					Tag:      "web-v2.0.0",
				},
				{Message: "feat(api): add endpoint", Files: map[string]string{"api/main.go": "package api\n"}},
				{Message: "fix(web): repair view", Files: map[string]string{"web/index.html": "<main></main>\n"}},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:          "testorg",
			Repo:           "testrepo",
			LatestTag:      "api-v1.0.0",
			ExtraTags:      []string{"web-v2.0.0"},
			BoundarySHA:    shas[0],
			TagSHAs:        map[string]string{"api-v1.0.0": shas[0], "web-v2.0.0": shas[1]},
			BranchHeadSHA:  shas[3],
			FailOnMutation: true,
		})

		configPath := absoluteTestFile(t, "testdata/release/independent_create/input.yaml")

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: neither unit mutates any branch or PR and stderr names web's symlinked changelog
		testastic.Equal(t, 1, result.ExitCode)
		testastic.Equal(t, "", result.Stdout)
		testastic.AssertFile(
			t,
			"testdata/release/symlinked_independent_unit/stderr.expected.txt",
			ansi.Strip(result.Stderr),
		)
	})

	t.Run("refuses a symlinked changelog during dry-run", func(t *testing.T) {
		t.Parallel()

		// given: a repository where CHANGELOG.md is a symlink to docs/CHANGELOG.md
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{
					Message:  "chore: release v1.0.0",
					Files:    map[string]string{"docs/CHANGELOG.md": "# Changelog\n"},
					Symlinks: map[string]string{"CHANGELOG.md": "docs/CHANGELOG.md"},
					Tag:      "v1.0.0",
				},
				{Message: "feat: add a feature"},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:          "testorg",
			Repo:           "testrepo",
			LatestTag:      "v1.0.0",
			BoundarySHA:    shas[0],
			BranchHeadSHA:  shas[1],
			FailOnMutation: true,
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.com",
			Owner:    "testorg",
			Repo:     "testrepo",
		})

		// when: invoking `yeet release --dry-run`
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: dry-run refuses the symlink with the same diagnostic
		testastic.Equal(t, 1, result.ExitCode)
		testastic.Equal(t, "", result.Stdout)
		testastic.AssertFile(
			t,
			"testdata/release/symlinked_changelog/stderr.expected.txt",
			ansi.Strip(result.Stderr),
		)
	})

	t.Run("refuses a symlinked changelog when finalizing a merged pull request", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR whose base branch CHANGELOG.md is a symlink
		dir := "testdata/release/manifest_after_unclosed_backticks/"
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{
					Message:  "chore: release v1.1.0",
					Files:    map[string]string{"docs/CHANGELOG.md": readTestFile(t, dir+"changelog.input.md")},
					Symlinks: map[string]string{"CHANGELOG.md": "docs/CHANGELOG.md"},
				},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:                    "testorg",
			Repo:                     "testrepo",
			LatestTag:                "v1.0.0",
			BoundarySHA:              shas[0],
			BranchHeadSHA:            shas[1],
			MergedPendingRelease:     true,
			MergedPendingReleaseBody: readTestFile(t, dir+"pull_request.input.md"),
			FailOnMutation:           true,
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.com",
			Owner:    "testorg",
			Repo:     "testrepo",
		})

		// when: finalizing the merged release
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: finalization fails without creating a release or updating labels
		testastic.Equal(t, 1, result.ExitCode)
		testastic.Equal(t, "", result.Stdout)
		testastic.AssertFile(
			t,
			"testdata/release/symlinked_finalization_changelog/stderr.expected.txt",
			ansi.Strip(result.Stderr),
		)
	})
}
