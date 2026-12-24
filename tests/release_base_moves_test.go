package integration_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

type movingBaseProvider struct {
	name      string
	remoteURL string
	config    fixture.ConfigOptions
	env       func(server *httptest.Server, branch string) []string
	handler   func(
		t *testing.T,
		base *fakeprovider.MovingBase,
		boundarySHA, plannedSHA string,
		files map[string]string,
	) http.Handler
}

func movingBaseProviders() []movingBaseProvider {
	return []movingBaseProvider{
		{
			name:      "github",
			remoteURL: "https://github.com/testorg/testrepo.git",
			config:    fixture.ConfigOptions{Host: "github.com", Owner: "testorg", Repo: "testrepo"},
			env:       fixture.GitHubEnv,
			handler: func(
				t *testing.T,
				base *fakeprovider.MovingBase,
				boundarySHA, plannedSHA string,
				files map[string]string,
			) http.Handler {
				t.Helper()

				return base.GitHub(t, fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
					Owner: "testorg", Repo: "testrepo", LatestTag: "v1.0.0",
					BoundarySHA: boundarySHA, BranchHeadSHA: plannedSHA, Files: files,
				}).Config.Handler)
			},
		},
		{
			name:      "gitlab",
			remoteURL: "https://gitlab.com/group/service.git",
			config:    fixture.ConfigOptions{Host: "gitlab.com", Project: "group/service"},
			env:       fixture.GitLabEnv,
			handler: func(
				t *testing.T,
				base *fakeprovider.MovingBase,
				boundarySHA, plannedSHA string,
				files map[string]string,
			) http.Handler {
				t.Helper()

				return base.GitLab(t, fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
					Project: "group/service", LatestTag: "v1.0.0",
					BoundarySHA: boundarySHA, BranchHeadSHA: plannedSHA, Files: files,
				}).Config.Handler)
			},
		},
		{
			name:      "azuredevops",
			remoteURL: "https://dev.azure.com/contoso/platform/_git/yeet",
			config: fixture.ConfigOptions{
				Host: "dev.azure.com", Organization: "contoso", Project: "platform", Repo: "yeet",
			},
			env: fixture.AzureEnv,
			handler: func(
				t *testing.T,
				base *fakeprovider.MovingBase,
				boundarySHA, plannedSHA string,
				files map[string]string,
			) http.Handler {
				t.Helper()

				return base.Azure(t, fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
					Organization: "contoso", Project: "platform", Repo: "yeet", LatestTag: "v1.0.0",
					BoundarySHA: boundarySHA, BranchHeadSHA: plannedSHA, Files: files,
				}).Config.Handler)
			},
		},
	}
}

func TestReleaseKeepsPushThatLandsDuringTheRun(t *testing.T) {
	t.Parallel()

	const testdata = "testdata/release/base_branch_moves_during_run/"

	for _, provider := range movingBaseProviders() {
		t.Run(provider.name, func(t *testing.T) {
			t.Parallel()

			// given: a push that edits a version file right after yeet checks the base branch head
			planned := map[string]string{"VERSION.txt": readTestFile(t, testdata+"VERSION.planned.txt")}
			pushed := map[string]string{"VERSION.txt": readTestFile(t, testdata+"VERSION.pushed.txt")}
			repoDir, shas := fixture.WriteRepoWithHistory(t, provider.remoteURL, "main", []fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{Message: "feat: add a thing", Files: planned},
			})
			base := fakeprovider.NewMovingBase(shas[1], planned, pushed)
			server := httptest.NewServer(provider.handler(t, base, shas[0], shas[1], planned))
			t.Cleanup(server.Close)

			opts := provider.config
			opts.Provider = provider.name
			opts.Branch = "main"
			opts.VersionFiles = []fixture.VersionFileOptions{{Path: "VERSION.txt"}}

			// when: the CLI releases and merges in the same run
			result := binary.RunWithOptions(t,
				[]string{
					"release", "--auto-merge", "--auto-merge-mode", "direct",
					"--config", fixture.WriteConfig(t, opts),
				},
				testastic.WithRunWorkDir(repoDir),
				testastic.WithRunEnv(provider.env(server, "main")...),
			)

			// then: the release commit is built on the planned base and merging it keeps the pushed change
			testastic.Equal(t, 0, result.ExitCode)
			testastic.Equal(t, shas[1], base.ReleaseParent())
			testastic.AssertFile(t, testdata+"VERSION.expected.txt", base.MergedFile(t, "VERSION.txt"))
		})
	}
}
