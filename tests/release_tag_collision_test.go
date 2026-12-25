package integration_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

const tagCollisionRemote = "https://github.com/testorg/testrepo.git"

func tagCollisionConfig(t *testing.T, targets ...fixture.TargetOptions) string {
	t.Helper()

	return fixture.WriteConfig(t, fixture.ConfigOptions{
		Provider: "github", Branch: "main", Host: "github.com", Owner: "testorg", Repo: "testrepo",
		Targets: targets,
	})
}

func hotfixTagRepo(t *testing.T, mainCommits ...fixture.RepoCommit) (string, []string) {
	t.Helper()

	return fixture.WriteRepoWithHistory(t, tagCollisionRemote, "main", append([]fixture.RepoCommit{
		{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
		{Message: "fix: urgent repair", Tag: "v1.1.0", Branch: "hotfix"},
	}, mainCommits...))
}

func hotfixTagOptions(shas []string, headSHA string) fakeprovider.GitHubOptions {
	return fakeprovider.GitHubOptions{
		Owner: "testorg", Repo: "testrepo",
		LatestTag: "v1.0.0", ExtraTags: []string{"v1.1.0"},
		BoundarySHA: shas[0], TagSHAs: map[string]string{"v1.1.0": shas[1]},
		BranchHeadSHA: headSHA, FailOnMutation: true,
	}
}

func mergeHotfix(t *testing.T, repoDir string, shas []string) string {
	t.Helper()

	repository, err := git.PlainOpen(repoDir)
	testastic.NoError(t, err)

	worktree, err := repository.Worktree()
	testastic.NoError(t, err)

	testastic.NoError(t, os.WriteFile(filepath.Join(repoDir, "merged.txt"), []byte("merged\n"), 0o600))

	_, err = worktree.Add("merged.txt")
	testastic.NoError(t, err)

	signature := &object.Signature{
		Name: "yeet test", Email: "yeet@example.test", When: time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC),
	}

	merge, err := worktree.Commit("chore: merge hotfix", &git.CommitOptions{
		Author: signature, Committer: signature,
		Parents: []plumbing.Hash{plumbing.NewHash(shas[len(shas)-1]), plumbing.NewHash(shas[1])},
	})
	testastic.NoError(t, err)

	return merge.String()
}

func TestReleaseTagCollision(t *testing.T) {
	t.Parallel()

	modes := []struct {
		name string
		args []string
	}{
		{name: "release"},
		{name: "dry_run", args: []string{"--dry-run"}},
	}

	for _, mode := range modes {
		t.Run("single_target_"+mode.name, func(t *testing.T) {
			t.Parallel()

			// given: the next version is already tagged on a hotfix branch
			repoDir, shas := hotfixTagRepo(t, fixture.RepoCommit{Message: "feat: add a thing"})
			server := fakeprovider.NewGitHub(t, hotfixTagOptions(shas, shas[2]))

			// when: releasing from the main branch at both verbosities
			output := blockedRelease{
				configPath: tagCollisionConfig(t),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     "tag_collision",
				args:       mode.args,
			}.assert(t)

			// then: the error names the hotfix commit and the provider receives no write request
			testastic.Contains(t, output, " tag=v1.1.0 commit="+shas[1])
		})

		for _, scenario := range []struct {
			name      string
			golden    string
			collision map[string]int
		}{
			{
				name: "one_of_several_targets", golden: "tag_collision_one_of_several",
				collision: map[string]int{"api-v1.1.0": 2},
			},
			{
				name: "several_targets", golden: "tag_collision_several",
				collision: map[string]int{"api-v1.1.0": 2, "web-v2.0.1": 2, "suite-v3.1.0": 2},
			},
		} {
			t.Run(scenario.name+"_"+mode.name, func(t *testing.T) {
				t.Parallel()

				// given: path and derived targets whose next versions are tagged on a hotfix branch
				repoDir, shas := fixture.WriteRepoWithHistory(t, tagCollisionRemote, "main", []fixture.RepoCommit{
					{Message: "chore(api): release", Files: map[string]string{"api/a.txt": "1\n"}, Tag: "api-v1.0.0"},
					{Message: "chore(web): release", Files: map[string]string{"web/w.txt": "1\n"}, Tag: "web-v2.0.0"},
					{Message: "fix: urgent repair", Files: map[string]string{"fix.txt": "1\n"}, Branch: "hotfix"},
					{Message: "feat(api): add endpoint", Files: map[string]string{"api/a.txt": "2\n"}},
					{Message: "fix(web): repair page", Files: map[string]string{"web/w.txt": "2\n"}},
				})
				opts := fakeprovider.GitHubOptions{
					Owner: "testorg", Repo: "testrepo",
					LatestTag: "api-v1.0.0", ExtraTags: []string{"web-v2.0.0", "suite-v3.0.0"},
					BoundarySHA:   shas[0],
					TagSHAs:       map[string]string{"web-v2.0.0": shas[1], "suite-v3.0.0": shas[1]},
					BranchHeadSHA: shas[4], FailOnMutation: true,
				}

				for tag, commit := range scenario.collision {
					opts.ExtraTags = append(opts.ExtraTags, tag)
					opts.TagSHAs[tag] = shas[commit]
				}

				server := fakeprovider.NewGitHub(t, opts)

				// when: releasing every target from the main branch at both verbosities
				output := blockedRelease{
					configPath: tagCollisionConfig(t,
						fixture.TargetOptions{Name: "api", Path: "api", TagPrefix: "api-v"},
						fixture.TargetOptions{Name: "web", Path: "web", TagPrefix: "web-v"},
						fixture.TargetOptions{
							Name: "suite", Type: "derived", TagPrefix: "suite-v", Includes: []string{"api", "web"},
						},
					),
					repoDir: repoDir,
					env:     blockedGitHubEnv(server),
					golden:  scenario.golden,
					args:    mode.args,
				}.assert(t)

				// then: every collision names its commit and the provider receives no write request
				for tag, commit := range scenario.collision {
					testastic.Contains(t, output, " tag="+tag+" commit="+shas[commit])
				}
			})
		}
	}

	for _, mode := range modes {
		t.Run("first_release_"+mode.name, func(t *testing.T) {
			t.Parallel()

			// given: a target without a release on main whose first version is tagged on a hotfix branch
			repoDir, shas := fixture.WriteRepoWithHistory(t, tagCollisionRemote, "main", []fixture.RepoCommit{
				{Message: "chore: setup"},
				{Message: "fix: urgent repair", Tag: "v0.0.1", Branch: "hotfix"},
				{Message: "fix: repair a thing"},
			})
			server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
				Owner: "testorg", Repo: "testrepo", LatestTag: "v0.0.1",
				BoundarySHA: shas[1], BranchHeadSHA: shas[2], FailOnMutation: true,
			})

			// when: releasing from the main branch at both verbosities
			output := blockedRelease{
				configPath: tagCollisionConfig(t),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     "tag_collision_first_release",
				args:       mode.args,
			}.assert(t)

			// then: the error names the hotfix commit and the provider receives no write request
			testastic.Contains(t, output, " ref=v0.0.1 commit="+shas[1])
		})

		t.Run("requested_version_"+mode.name, func(t *testing.T) {
			t.Parallel()

			// given: a pushed footer requests the version that is tagged on a hotfix branch
			repoDir, shas := hotfixTagRepo(t, fixture.RepoCommit{Message: "feat: add a thing\n\nRelease-As: 1.1.0"})
			server := fakeprovider.NewGitHub(t, hotfixTagOptions(shas, shas[2]))

			// when: releasing from the main branch at both verbosities
			output := blockedRelease{
				configPath: tagCollisionConfig(t),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     "tag_collision_requested_version",
				args:       mode.args,
			}.assert(t)

			// then: the error does not suggest a second footer or a merge, which the first footer would block
			testastic.NotContains(t, output, "Release-As")
			testastic.NotContains(t, output, "merge")
		})
	}

	t.Run("newer_tag_replaces_the_requested_version", func(t *testing.T) {
		t.Parallel()

		// given: a newer tag on the release branch covers the footer that requested a tagged version
		repoDir, shas := hotfixTagRepo(t,
			fixture.RepoCommit{Message: "feat: add a thing\n\nRelease-As: 1.1.0", Tag: "v1.2.0"},
			fixture.RepoCommit{Message: "fix: repair a thing"},
		)
		opts := hotfixTagOptions(shas, shas[3])
		opts.ExtraTags = append(opts.ExtraTags, "v1.2.0")
		opts.TagSHAs["v1.2.0"] = shas[2]
		server := fakeprovider.NewGitHub(t, opts)

		// when: previewing the release
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", tagCollisionConfig(t)},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: planning continues after the newer tag
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stdout, "v1.2.1")
	})

	t.Run("newer_tag_replaces_the_requested_first_version", func(t *testing.T) {
		t.Parallel()

		// given: a newer tag on the release branch covers the footer that requested a tagged first version
		repoDir, shas := fixture.WriteRepoWithHistory(t, tagCollisionRemote, "main", []fixture.RepoCommit{
			{Message: "chore: setup"},
			{Message: "fix: urgent repair", Tag: "v1.0.0", Branch: "hotfix"},
			{Message: "feat: add a thing\n\nRelease-As: 1.0.0", Tag: "v1.0.1"},
			{Message: "fix: repair a thing"},
		})
		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner: "testorg", Repo: "testrepo", LatestTag: "v1.0.0", ExtraTags: []string{"v1.0.1"},
			BoundarySHA: shas[1], TagSHAs: map[string]string{"v1.0.1": shas[2]},
			BranchHeadSHA: shas[3], FailOnMutation: true,
		})

		// when: previewing the release
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", tagCollisionConfig(t)},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: planning continues after the newer tag
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stdout, "v1.0.2")
	})

	t.Run("release_as_picks_another_version", func(t *testing.T) {
		t.Parallel()

		// given: a tag on a hotfix branch and a commit that requests a version after it
		repoDir, shas := hotfixTagRepo(t,
			fixture.RepoCommit{Message: "feat: add a thing"},
			fixture.RepoCommit{Message: "chore: skip the hotfix version\n\nRelease-As: 1.2.0"},
		)
		server := fakeprovider.NewGitHub(t, hotfixTagOptions(shas, shas[3]))

		// when: previewing the release
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", tagCollisionConfig(t)},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: the requested version is planned
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stdout, "v1.2.0")
	})

	t.Run("merged_hotfix_becomes_the_current_version", func(t *testing.T) {
		t.Parallel()

		// given: the tagged hotfix commit was merged into the release branch
		repoDir, shas := hotfixTagRepo(t, fixture.RepoCommit{Message: "feat: add a thing"})
		server := fakeprovider.NewGitHub(t, hotfixTagOptions(shas, mergeHotfix(t, repoDir, shas)))

		// when: previewing the release
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", tagCollisionConfig(t)},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: planning continues after the hotfix version
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stdout, "v1.2.0")
	})

	t.Run("unselected_child_does_not_block", func(t *testing.T) {
		t.Parallel()

		// given: only an included target that this run does not release has a collision
		repoDir, shas := fixture.WriteRepoWithHistory(t, tagCollisionRemote, "main", []fixture.RepoCommit{
			{Message: "chore: release", Files: map[string]string{"api/a.txt": "1\n"}, Tag: "api-v1.0.0"},
			{Message: "fix: urgent repair", Files: map[string]string{"fix.txt": "1\n"}, Branch: "hotfix"},
			{Message: "feat(api): add endpoint", Files: map[string]string{"api/a.txt": "2\n"}},
		})
		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner: "testorg", Repo: "testrepo",
			LatestTag: "api-v1.0.0", ExtraTags: []string{"suite-v3.0.0", "api-v1.1.0"},
			BoundarySHA: shas[0], TagSHAs: map[string]string{"api-v1.1.0": shas[1]},
			BranchHeadSHA: shas[2], FailOnMutation: true,
		})
		configPath := tagCollisionConfig(t,
			fixture.TargetOptions{Name: "api", Path: "api", TagPrefix: "api-v"},
			fixture.TargetOptions{Name: "suite", Type: "derived", TagPrefix: "suite-v", Includes: []string{"api"}},
		)

		// when: previewing only the derived target
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--target", "suite", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: the derived target is planned
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stdout, "suite-v3.1.0")
	})
}
