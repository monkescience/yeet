package integration_test

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

func TestReleaseUnlabeledOpenPR(t *testing.T) {
	t.Parallel()

	t.Run("gitlab adopts a release MR that lost its pending label", func(t *testing.T) {
		t.Parallel()

		// given: an open release MR on the release branch carrying no labels at all
		existingBody := readTestFile(
			t,
			"testdata/release/gitlab_adopts_unlabeled_release_m_r/"+
				"existing_merge_request_body.input.md",
		)

		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://gitlab.com/group/service.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{Message: "feat: add a thing"},
			})

		server := fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
			Project:                   "group/service",
			LatestTag:                 "v1.0.0",
			BoundarySHA:               shas[0],
			BranchHeadSHA:             shas[1],
			ExistingOpenReleasePRBody: existingBody,
			UnlabeledOpenReleaseMR:    true,
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "gitlab",
			Branch:   "main",
			Host:     "gitlab.com",
			Project:  "group/service",
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitLabEnv(server, "main")...),
		)

		// then: yeet relabels the interrupted MR instead of opening a second one
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/gitlab_adopts_unlabeled_release_m_r/stderr.expected.txt",
			result.Stderr,
		)
	})

	t.Run("gitlab refuses a release MR carrying an unrelated label", func(t *testing.T) {
		t.Parallel()

		// given: an open release MR labelled with something other than the pending label
		existingBody := readTestFile(
			t,
			"testdata/release/gitlab_adopts_unlabeled_release_m_r/"+
				"existing_merge_request_body.input.md",
		)

		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://gitlab.com/group/service.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{Message: "feat: add a thing"},
			})

		server := fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
			Project:                   "group/service",
			LatestTag:                 "v1.0.0",
			BoundarySHA:               shas[0],
			BranchHeadSHA:             shas[1],
			ExistingOpenReleasePRBody: existingBody,
			ForeignLabelOpenReleaseMR: true,
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "gitlab",
			Branch:   "main",
			Host:     "gitlab.com",
			Project:  "group/service",
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitLabEnv(server, "main")...),
		)

		// then: yeet stops rather than guessing that renamed labels are safe to overwrite
		testastic.Equal(t, 1, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/gitlab_refuses_foreign_label_release_m_r/"+
				"stderr.expected.txt",
			result.Stderr,
		)
	})

	t.Run("gitlab relabels an adopted release MR when GitLab drops a requested reviewer", func(t *testing.T) {
		t.Parallel()

		// given: an unlabeled open release MR on a GitLab tier that drops the requested reviewer
		existingBody := readTestFile(
			t,
			"testdata/release/gitlab_adopts_unlabeled_release_m_r/"+
				"existing_merge_request_body.input.md",
		)

		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://gitlab.com/group/service.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{Message: "feat: add a thing"},
			})

		server := fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
			Project:                   "group/service",
			LatestTag:                 "v1.0.0",
			BoundarySHA:               shas[0],
			BranchHeadSHA:             shas[1],
			ExistingOpenReleasePRBody: existingBody,
			UnlabeledOpenReleaseMR:    true,
			Users:                     map[string]int64{"alice": 101},
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider:  "gitlab",
			Branch:    "main",
			Host:      "gitlab.com",
			Project:   "group/service",
			Reviewers: []string{"alice"},
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitLabEnv(server, "main")...),
		)

		// then: yeet warns about the dropped reviewer but still relabels and refreshes the MR
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/gitlab_adopts_unlabeled_release_m_r_with_dropped_reviewer/stderr.expected.txt",
			result.Stderr,
		)
	})

	t.Run("github requests reviewers when adopting an unlabeled release PR", func(t *testing.T) {
		t.Parallel()

		// given: an unlabeled open GitHub PR left behind after reviewer request failed, now with a valid collaborator
		existingBody := readTestFile(
			t,
			"testdata/release/gitlab_adopts_unlabeled_release_m_r/"+
				"existing_merge_request_body.input.md",
		)

		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{Message: "feat: add a thing"},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:                     "testorg",
			Repo:                      "testrepo",
			LatestTag:                 "v1.0.0",
			BoundarySHA:               shas[0],
			BranchHeadSHA:             shas[1],
			ExistingOpenReleasePRBody: existingBody,
			UnlabeledOpenReleasePR:    true,
			Collaborators:             map[string]bool{"alice": true},
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider:  "github",
			Branch:    "main",
			Host:      "github.com",
			Owner:     "testorg",
			Repo:      "testrepo",
			Reviewers: []string{"alice"},
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: yeet requests reviewers before adding the pending label and finishes cleanly
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stderr, "adopting unlabeled pull request")
		testastic.Contains(t, result.Stderr, "updated release pull request")
	})

	t.Run("gitlab reports dropped reviewer on create and leaves the MR unlabeled", func(t *testing.T) {
		t.Parallel()

		// given: a GitLab server that drops one requested reviewer on MR creation
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://gitlab.com/group/service.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{Message: "feat: add a thing"},
			})

		fake := fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
			Project:       "group/service",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
			Users:         map[string]int64{"alice": 101, "bob": 102},
		})

		var labelUpdates atomic.Int32

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/merge_requests") {
				recorder := httptest.NewRecorder()
				fake.Config.Handler.ServeHTTP(recorder, r)

				var payload map[string]any

				err := json.Unmarshal(recorder.Body.Bytes(), &payload)
				testastic.NoError(t, err)
				delete(payload, "reviewers")

				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(recorder.Code)
				err = json.MarshalWrite(w, payload)
				testastic.NoError(t, err)

				return
			}

			if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/merge_requests/") {
				labelUpdates.Add(1)
			}

			fake.Config.Handler.ServeHTTP(w, r)
		}))
		t.Cleanup(server.Close)

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider:  "gitlab",
			Branch:    "main",
			Host:      "gitlab.com",
			Project:   "group/service",
			Reviewers: []string{"alice", "bob"},
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitLabEnv(server, "main")...),
		)

		// then: creation fails with the GitLab tier diagnostic and leaves the MR unlabeled for adoption
		testastic.Equal(t, 1, result.ExitCode)
		testastic.Equal(t, int32(0), labelUpdates.Load())

		stderr := ansi.Strip(result.Stderr)
		testastic.Contains(t, stderr,
			"release reviewer could not be applied: multiple reviewers require GitLab Premium or Ultimate")
		testastic.Contains(t, stderr,
			`hint="check reviewer identity, membership, permissions, and provider limits"`)
	})
}

func TestReleaseUnlabeledMergedPR(t *testing.T) {
	t.Parallel()

	t.Run("github finalizes a merged release PR that lost its pending label", func(t *testing.T) {
		t.Parallel()

		// given: a merged release PR on the release branch carrying no labels at all
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{
					Message: "feat: add a thing",
					Files: map[string]string{
						"CHANGELOG.md": "## Changelog\n\n## [v1.1.0]\n\n* feat: add a thing\n",
					},
				},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:                  "testorg",
			Repo:                   "testrepo",
			LatestTag:              "v1.0.0",
			BoundarySHA:            shas[0],
			BranchHeadSHA:          shas[1],
			MergedPendingRelease:   true,
			UnlabeledMergedRelease: true,
			AssertPublication:      true,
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

		// then: yeet finalizes the unlabeled merged PR and tags the release instead of opening a new PR
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stderr, "finalized release")
		testastic.Contains(t, result.Stderr, "v1.1.0")
		testastic.NotContains(t, result.Stderr, "created release pull request")
	})

	t.Run("gitlab finalizes a merged release MR that lost its pending label", func(t *testing.T) {
		t.Parallel()

		// given: a merged release MR on the release branch carrying no labels at all
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://gitlab.com/group/service.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{
					Message: "feat: add a thing",
					Files: map[string]string{
						"CHANGELOG.md": "## Changelog\n\n## [v1.1.0]\n\n* feat: add a thing\n",
					},
				},
			})

		server := fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
			Project:                "group/service",
			LatestTag:              "v1.0.0",
			BoundarySHA:            shas[0],
			BranchHeadSHA:          shas[1],
			MergedPendingRelease:   true,
			UnlabeledMergedRelease: true,
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "gitlab",
			Branch:   "main",
			Host:     "gitlab.com",
			Project:  "group/service",
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitLabEnv(server, "main")...),
		)

		// then: yeet finalizes the unlabeled merged MR and tags the release instead of opening a new MR
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stderr, "finalized release")
		testastic.Contains(t, result.Stderr, "v1.1.0")
		testastic.NotContains(t, result.Stderr, "created release pull request")
	})

	t.Run("azure devops finalizes a merged release PR that lost its pending label", func(t *testing.T) {
		t.Parallel()

		// given: a completed release PR on the release branch carrying no labels at all
		repoDir, shas := fixture.WriteRepoWithHistory(
			t,
			"https://dev.azure.com/testorg/testproj/_git/testrepo",
			"main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{
					Message: "feat: add a thing",
					Files: map[string]string{
						"CHANGELOG.md": "## Changelog\n\n## [v1.1.0]\n\n* feat: add a thing\n",
					},
				},
			},
		)

		server := fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
			Organization:           "testorg",
			Project:                "testproj",
			Repo:                   "testrepo",
			LatestTag:              "v1.0.0",
			BoundarySHA:            shas[0],
			BranchHeadSHA:          shas[1],
			MergedPendingRelease:   true,
			UnlabeledMergedRelease: true,
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider:     "azuredevops",
			Branch:       "main",
			Host:         "dev.azure.com",
			Organization: "testorg",
			Project:      "testproj",
			Repo:         "testrepo",
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.AzureEnv(server, "main")...),
		)

		// then: yeet finalizes the unlabeled completed PR and tags the release instead of opening a new PR
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stderr, "finalized release")
		testastic.Contains(t, result.Stderr, "v1.1.0")
		testastic.NotContains(t, result.Stderr, "created release pull request")
	})
}
