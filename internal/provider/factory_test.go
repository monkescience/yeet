package provider //nolint:testpackage // validates unexported provider construction directly

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	git "github.com/go-git/go-git/v6"
	gitconfig "github.com/go-git/go-git/v6/config"
	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/config"
)

func TestCreateGitHubProviderPrefersGitHubURLOverRepositoryHost(t *testing.T) {
	// given: a custom github enterprise host and an explicit GITHUB_URL
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("GITHUB_URL", "https://ghe-proxy.example/api/v3/")

	// when: creating the github provider
	githubProvider, err := createConfigured(&resolvedGitHubRepository{
		Host:  "github.company.com",
		Owner: "platform",
		Repo:  "yeet",
	}, providerSettings{})

	// then: the explicit GITHUB_URL wins over the URL derived from the repository host
	testastic.NoError(t, err)
	testastic.Equal(t, "https://ghe-proxy.example/platform/yeet", githubProvider.RepoURL())
}

func TestCreateGitHubProviderDerivesURLFromRepositoryHost(t *testing.T) {
	// given: a custom github enterprise host and no GITHUB_URL
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("GITHUB_URL", "")

	// when: creating the github provider
	githubProvider, err := createConfigured(&resolvedGitHubRepository{
		Host:  "github.company.com",
		Owner: "platform",
		Repo:  "yeet",
	}, providerSettings{})

	// then: the API URL is derived from the repository host
	testastic.NoError(t, err)
	testastic.Equal(t, "https://github.company.com/platform/yeet", githubProvider.RepoURL())
}

func TestCreateGitHubProviderUsesConfiguredAPIAndWebURLs(t *testing.T) {
	// given: distinct trusted API and browser paths on one GitHub Enterprise host
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv(githubURLEnv, "")

	// when: creating the GitHub provider
	created, err := createConfigured(&resolvedGitHubRepository{
		Host:   "github.company.com",
		APIURL: "https://github.company.com/root/api/v3/",
		WebURL: "https://github.company.com/root",
		Owner:  "platform",
		Repo:   "yeet",
	}, providerSettings{})

	// then: API requests and browser links use their separately configured roots
	testastic.NoError(t, err)

	githubProvider, ok := created.(*GitHub)
	testastic.True(t, ok)
	testastic.Equal(t, "https://github.company.com/root/api/v3/", githubProvider.client.BaseURL())
	testastic.Equal(t, "https://github.company.com/root/platform/yeet", githubProvider.RepoURL())
}

func TestCreateGitHubProviderEnvironmentURLWinsOverConfiguredAPIURL(t *testing.T) {
	// given: an operator URL override plus checked-in API and web URLs
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv(githubURLEnv, "https://proxy.example/api/v3/")

	// when: creating the GitHub provider
	created, err := createConfigured(&resolvedGitHubRepository{
		Host:   "github.company.com",
		APIURL: "https://github.company.com/root/api/v3/",
		WebURL: "https://github.company.com/root",
		Owner:  "platform",
		Repo:   "yeet",
	}, providerSettings{})

	// then: the environment controls API requests while browser links retain their configured root
	testastic.NoError(t, err)

	githubProvider, ok := created.(*GitHub)
	testastic.True(t, ok)
	testastic.Equal(t, "https://proxy.example/api/v3/", githubProvider.client.BaseURL())
	testastic.Equal(t, "https://github.company.com/root/platform/yeet", githubProvider.RepoURL())
}

func TestCreateGitHubProviderAppliesConfiguredReleaseBranch(t *testing.T) {
	// given: GitHub coordinates and a rendered custom release branch
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("GITHUB_URL", "")

	// when: creating the configured provider
	created, err := createConfigured(&resolvedGitHubRepository{
		Host:  DefaultGitHubHost,
		Owner: "platform",
		Repo:  "yeet",
	}, providerSettings{
		releaseBranch: "automation/main/release",
		mergePolling: &config.ReleaseMergePollingConfig{
			InitialInterval: time.Second,
			MaxInterval:     7 * time.Second,
			Timeout:         3 * time.Minute,
		},
	})

	// then: provider queries and trust checks share that exact branch
	testastic.NoError(t, err)

	githubProvider, ok := created.(*GitHub)
	testastic.True(t, ok)
	testastic.Equal(t, "automation/main/release", githubProvider.releaseBranch)
	testastic.Equal(t, time.Second, githubProvider.polling.interval)
	testastic.Equal(t, 7*time.Second, githubProvider.polling.maxInterval)
	testastic.Equal(t, 3*time.Minute, githubProvider.polling.timeout)
}

func TestCreateConfiguredProviderAppliesRequestTimeoutPerAttempt(t *testing.T) {
	network := config.Default().Network
	network.RequestTimeout = 500 * time.Millisecond
	network.Retry.MaxAttempts = 2
	network.Retry.MinBackoff = 200 * time.Millisecond
	network.Retry.MaxBackoff = 200 * time.Millisecond
	settings := providerSettings{network: &network}

	slowFirstAttemptServer := func(t *testing.T) (*httptest.Server, *atomic.Int32) {
		t.Helper()

		var attempts atomic.Int32

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if attempts.Add(1) == 1 {
				time.Sleep(350 * time.Millisecond)
				w.WriteHeader(http.StatusBadGateway)

				return
			}

			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(server.Close)

		return server, &attempts
	}

	assertAttemptTimesOut := func(t *testing.T, client *http.Client) {
		t.Helper()

		var attempts atomic.Int32

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)

			select {
			case <-time.After(700 * time.Millisecond):
				w.WriteHeader(http.StatusOK)
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(server.Close)

		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
		testastic.NoError(t, err)

		response, err := client.Do(request)
		if err == nil {
			testastic.NoError(t, response.Body.Close())
		}

		testastic.Error(t, err)
		testastic.Equal(t, int32(network.Retry.MaxAttempts), attempts.Load())
	}

	t.Run("github", func(t *testing.T) {
		// given: a GitHub adapter whose first attempt is slow and fails with a retryable status
		t.Setenv("GITHUB_TOKEN", "test-token")
		t.Setenv(githubURLEnv, "")

		server, attempts := slowFirstAttemptServer(t)

		created, err := createConfigured(&resolvedGitHubRepository{
			Host:  DefaultGitHubHost,
			Owner: "platform",
			Repo:  "yeet",
		}, settings)
		testastic.NoError(t, err)

		githubProvider, ok := created.(*GitHub)
		testastic.True(t, ok)
		assertAttemptTimesOut(t, githubProvider.client.Client())

		// when: sending a request through the effective GitHub HTTP client
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
		testastic.NoError(t, err)

		response, err := githubProvider.client.Client().Do(request)

		// then: the timeout bounds each attempt, so the retry succeeds
		testastic.NoError(t, err)

		if err != nil {
			return
		}

		testastic.Equal(t, http.StatusOK, response.StatusCode)
		testastic.NoError(t, response.Body.Close())
		testastic.Equal(t, int32(2), attempts.Load())
	})

	t.Run("azure devops", func(t *testing.T) {
		// given: an Azure DevOps adapter whose first attempt is slow and fails with a retryable status
		t.Setenv("AZURE_DEVOPS_EXT_PAT", "test-token")
		t.Setenv(azureURLEnv, "")

		server, attempts := slowFirstAttemptServer(t)

		created, err := createConfigured(&resolvedAzureDevOpsRepository{
			Host:         DefaultAzureDevOpsHost,
			Organization: "platform",
			Project:      "release-tools",
			Repo:         "yeet",
		}, settings)
		testastic.NoError(t, err)

		azureProvider, ok := created.(*AzureDevOps)
		testastic.True(t, ok)
		assertAttemptTimesOut(t, azureProvider.httpClient)

		// when: sending a request through the HTTP client used by the Azure DevOps git client
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
		testastic.NoError(t, err)

		response, err := azureProvider.httpClient.Do(request)

		// then: the timeout bounds each attempt, so the retry succeeds
		testastic.NoError(t, err)

		if err != nil {
			return
		}

		testastic.Equal(t, http.StatusOK, response.StatusCode)
		testastic.NoError(t, response.Body.Close())
		testastic.Equal(t, int32(2), attempts.Load())

		// then: the non-retrying SDK connection keeps the configured timeout
		expectedTimeout := network.RequestTimeout
		testastic.DeepEqual(t, &expectedTimeout, azureProvider.conn.Timeout)
	})
}

func TestCreateConfiguredProviderRetriesTimedOutAttempt(t *testing.T) {
	network := config.Default().Network
	network.RequestTimeout = 300 * time.Millisecond
	network.Retry.MinBackoff = time.Millisecond
	network.Retry.MaxBackoff = time.Millisecond
	settings := providerSettings{network: &network}

	hungFirstAttemptServer := func(t *testing.T) (*httptest.Server, *atomic.Int32) {
		t.Helper()

		var attempts atomic.Int32

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if attempts.Add(1) == 1 {
				time.Sleep(500 * time.Millisecond)
			}

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}))
		t.Cleanup(server.Close)

		return server, &attempts
	}

	sendGet := func(t *testing.T, client *http.Client, url string) error {
		t.Helper()

		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		testastic.NoError(t, err)

		response, err := client.Do(request)
		if err != nil {
			return err
		}

		return response.Body.Close()
	}

	t.Run("github", func(t *testing.T) {
		// given: a GitHub adapter whose first attempt exceeds the request timeout
		t.Setenv("GITHUB_TOKEN", "test-token")
		t.Setenv(githubURLEnv, "")

		server, attempts := hungFirstAttemptServer(t)

		created, err := createConfigured(&resolvedGitHubRepository{
			Host:  DefaultGitHubHost,
			Owner: "platform",
			Repo:  "yeet",
		}, settings)
		testastic.NoError(t, err)

		githubProvider, ok := created.(*GitHub)
		testastic.True(t, ok)

		// when: sending a read through the effective GitHub HTTP client
		err = sendGet(t, githubProvider.client.Client(), server.URL)

		// then: the timed-out attempt is retried
		testastic.NoError(t, err)
		testastic.Equal(t, int32(2), attempts.Load())
	})

	t.Run("gitlab", func(t *testing.T) {
		// given: a GitLab adapter whose first attempt exceeds the request timeout
		server, attempts := hungFirstAttemptServer(t)

		t.Setenv("GITLAB_TOKEN", "test-token")
		t.Setenv(gitlabURLEnv, server.URL)

		created, err := createConfigured(&resolvedGitLabRepository{Project: "group/service"}, settings)
		testastic.NoError(t, err)

		gitlabProvider, ok := created.(*GitLab)
		testastic.True(t, ok)

		// when: sending a read through the GitLab SDK
		_, _, err = gitlabProvider.client.Version.GetVersion()

		// then: the timed-out attempt is retried
		testastic.NoError(t, err)
		testastic.Equal(t, int32(2), attempts.Load())
	})

	t.Run("azure devops", func(t *testing.T) {
		// given: an Azure DevOps adapter whose first attempt exceeds the request timeout
		t.Setenv("AZURE_DEVOPS_EXT_PAT", "test-token")
		t.Setenv(azureURLEnv, "")

		server, attempts := hungFirstAttemptServer(t)

		created, err := createConfigured(&resolvedAzureDevOpsRepository{
			Host:         DefaultAzureDevOpsHost,
			Organization: "platform",
			Project:      "release-tools",
			Repo:         "yeet",
		}, settings)
		testastic.NoError(t, err)

		azureProvider, ok := created.(*AzureDevOps)
		testastic.True(t, ok)

		// when: sending a read through the HTTP client used by the Azure DevOps git client
		err = sendGet(t, azureProvider.httpClient, server.URL)

		// then: the timed-out attempt is retried
		testastic.NoError(t, err)
		testastic.Equal(t, int32(2), attempts.Load())
	})
}

func TestCreateGitHubProviderFallsBackToGHToken(t *testing.T) {
	// given: only the GH_TOKEN fallback in the environment
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "test-token")
	t.Setenv("GITHUB_URL", "")

	// when: creating the github provider
	githubProvider, err := createConfigured(&resolvedGitHubRepository{
		Host:  DefaultGitHubHost,
		Owner: "platform",
		Repo:  "yeet",
	}, providerSettings{})

	// then: the fallback variable authenticates the client
	testastic.NoError(t, err)
	testastic.Equal(t, "https://github.com/platform/yeet", githubProvider.RepoURL())
}

func TestCreateGitHubProviderReportsBothTokenNames(t *testing.T) {
	// given: no github token in the environment
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")

	// when: creating the github provider
	_, err := createConfigured(&resolvedGitHubRepository{
		Host:  DefaultGitHubHost,
		Owner: "platform",
		Repo:  "yeet",
	}, providerSettings{})

	// then: the error names both supported environment variables
	testastic.ErrorIs(t, err, ErrMissingToken)
	testastic.Equal(
		t,
		"missing auth token: GITHUB_TOKEN or GH_TOKEN environment variable is required",
		err.Error(),
	)
}

func TestCreateGitLabProviderFallsBackToGLToken(t *testing.T) {
	// given: only the GL_TOKEN fallback in the environment
	t.Setenv("GITLAB_TOKEN", "")
	t.Setenv("GL_TOKEN", "test-token")
	t.Setenv("GITLAB_URL", "")

	// when: creating the gitlab provider
	gitlabProvider, err := createConfigured(&resolvedGitLabRepository{
		Host:    DefaultGitLabHost,
		Project: "group/subgroup/service",
	}, providerSettings{})

	// then: the fallback variable authenticates the client
	testastic.NoError(t, err)
	testastic.Equal(t, "https://gitlab.com/group/subgroup/service", gitlabProvider.RepoURL())
}

func TestCreateGitLabProviderReportsBothTokenNames(t *testing.T) {
	// given: no gitlab token in the environment
	t.Setenv("GITLAB_TOKEN", "")
	t.Setenv("GL_TOKEN", "")

	// when: creating the gitlab provider
	_, err := createConfigured(&resolvedGitLabRepository{
		Host:    DefaultGitLabHost,
		Project: "group/subgroup/service",
	}, providerSettings{})

	// then: the error names both supported environment variables
	testastic.ErrorIs(t, err, ErrMissingToken)
	testastic.Equal(
		t,
		"missing auth token: GITLAB_TOKEN or GL_TOKEN environment variable is required",
		err.Error(),
	)
}

func TestCreateGitLabProviderPrefersGitLabURLOverRepositoryHost(t *testing.T) {
	// given: a custom gitlab host and an explicit GITLAB_URL
	t.Setenv("GITLAB_TOKEN", "test-token")
	t.Setenv("GITLAB_URL", "https://gitlab-proxy.example/api/v4")

	// when: creating the gitlab provider
	gitlabProvider, err := createConfigured(&resolvedGitLabRepository{
		Host:    "gitlab.company.com",
		Project: "group/subgroup/service",
	}, providerSettings{})

	// then: the explicit GITLAB_URL wins over the URL derived from the repository host
	testastic.NoError(t, err)
	testastic.Equal(t, "https://gitlab-proxy.example/group/subgroup/service", gitlabProvider.RepoURL())
}

func TestCreateGitLabProviderDerivesURLFromRepositoryHost(t *testing.T) {
	// given: a custom gitlab host and no GITLAB_URL
	t.Setenv("GITLAB_TOKEN", "test-token")
	t.Setenv("GITLAB_URL", "")

	// when: creating the gitlab provider
	gitlabProvider, err := createConfigured(&resolvedGitLabRepository{
		Host:    "gitlab.company.com",
		Project: "group/subgroup/service",
	}, providerSettings{})

	// then: the API URL is derived from the repository host
	testastic.NoError(t, err)
	testastic.Equal(t, "https://gitlab.company.com/group/subgroup/service", gitlabProvider.RepoURL())
}

func TestCreateGitLabProviderUsesConfiguredAPIAndWebURLs(t *testing.T) {
	// given: distinct trusted API and browser paths on one GitLab host
	t.Setenv("GITLAB_TOKEN", "test-token")
	t.Setenv(gitlabURLEnv, "")

	// when: creating the GitLab provider
	created, err := createConfigured(&resolvedGitLabRepository{
		Host:    "gitlab.company.com",
		APIURL:  "https://gitlab.company.com/root/api/v4",
		WebURL:  "https://gitlab.company.com/root",
		Project: "group/service",
	}, providerSettings{})

	// then: API requests and browser links use their separately configured roots
	testastic.NoError(t, err)

	gitlabProvider, ok := created.(*GitLab)
	testastic.True(t, ok)
	testastic.Equal(t, "https://gitlab.company.com/root/api/v4/", gitlabProvider.client.BaseURL().String())
	testastic.Equal(t, "https://gitlab.company.com/root/group/service", gitlabProvider.RepoURL())
}

func TestCreateGitHubProviderHonorsGitHubURLOnDefaultHost(t *testing.T) {
	// given: the default github host with GITHUB_URL overriding the API endpoint
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("GITHUB_URL", "https://example.test/api/v3/")

	// when: creating the github provider
	githubProvider, err := createConfigured(&resolvedGitHubRepository{
		Host:  DefaultGitHubHost,
		Owner: "platform",
		Repo:  "yeet",
	}, providerSettings{})

	// then: GITHUB_URL is honored on the default host
	testastic.NoError(t, err)
	testastic.Equal(t, "https://example.test/platform/yeet", githubProvider.RepoURL())
}

func TestCreateGitLabProviderHonorsGitLabURLOnDefaultHost(t *testing.T) {
	// given: the default gitlab host with GITLAB_URL overriding the API endpoint
	t.Setenv("GITLAB_TOKEN", "test-token")
	t.Setenv("GITLAB_URL", "https://example.test/api/v4")

	// when: creating the gitlab provider
	gitlabProvider, err := createConfigured(&resolvedGitLabRepository{
		Host:    DefaultGitLabHost,
		Project: "group/subgroup/service",
	}, providerSettings{})

	// then: GITLAB_URL is honored on the default host
	testastic.NoError(t, err)
	testastic.Equal(t, "https://example.test/group/subgroup/service", gitlabProvider.RepoURL())
}

func TestCreateAzureDevOpsProviderUsesNativePATEnv(t *testing.T) {
	// given: a PAT supplied via AZURE_DEVOPS_EXT_PAT
	t.Setenv("AZURE_DEVOPS_EXT_PAT", "test-token")

	// when: creating the Azure DevOps provider
	azureDevOpsProvider, err := createConfigured(&resolvedAzureDevOpsRepository{
		Host:         "dev.azure.com",
		Organization: "platform",
		Project:      "release-tools",
		Repo:         "yeet",
	}, providerSettings{})

	// then: the provider is constructed with the configured repository URL
	testastic.NoError(t, err)
	testastic.Equal(t, "https://dev.azure.com/platform/release-tools/_git/yeet", azureDevOpsProvider.RepoURL())
}

func TestCreateAzureDevOpsProviderUsesConfiguredAPIAndWebURLs(t *testing.T) {
	// given: distinct API and browser roots on an Azure DevOps Server host
	t.Setenv("AZURE_DEVOPS_EXT_PAT", "test-token")
	t.Setenv(azureURLEnv, "")

	// when: creating the Azure DevOps provider
	created, err := createConfigured(&resolvedAzureDevOpsRepository{
		Host:         "devops.company.com",
		APIURL:       "https://devops.company.com/api/tfs",
		WebURL:       "https://devops.company.com/web/tfs",
		Organization: "platform",
		Collection:   "collection",
		Project:      "release-tools",
		Repo:         "yeet",
	}, providerSettings{})

	// then: API requests and browser links use their separately configured roots
	testastic.NoError(t, err)

	azureProvider, ok := created.(*AzureDevOps)
	testastic.True(t, ok)
	testastic.Equal(t, "https://devops.company.com/api/tfs/collection", azureProvider.conn.BaseUrl)
	testastic.Equal(
		t,
		"https://devops.company.com/web/tfs/collection/release-tools/_git/yeet",
		azureProvider.RepoURL(),
	)
}

func TestCreateAzureDevOpsProviderNormalizesLegacyHost(t *testing.T) {
	// given: configured legacy Azure DevOps coordinates and no endpoint override
	t.Setenv("AZURE_DEVOPS_EXT_PAT", "test-token")
	t.Setenv(azureURLEnv, "")

	// when: creating the Azure DevOps provider
	azureDevOpsProvider, err := createConfigured(&resolvedAzureDevOpsRepository{
		Host:         "contoso.visualstudio.com",
		Organization: "contoso",
		Project:      "release-tools",
		Repo:         "yeet",
	}, providerSettings{})

	// then: the legacy host is normalized before the organization is appended
	testastic.NoError(t, err)
	testastic.Equal(t, "https://dev.azure.com/contoso/release-tools/_git/yeet", azureDevOpsProvider.RepoURL())
}

func TestCreateAzureDevOpsProviderUsesNativeSystemAccessTokenEnv(t *testing.T) {
	// given: a token supplied via AZURE_DEVOPS_SYSTEM_ACCESSTOKEN
	t.Setenv("AZURE_DEVOPS_SYSTEM_ACCESSTOKEN", "test-token")

	// when: creating the Azure DevOps provider
	azureDevOpsProvider, err := createConfigured(&resolvedAzureDevOpsRepository{
		Host:         "dev.azure.com",
		Organization: "platform",
		Project:      "release-tools",
		Repo:         "yeet",
	}, providerSettings{})

	// then: the provider is constructed with the configured repository URL
	testastic.NoError(t, err)
	testastic.Equal(t, "https://dev.azure.com/platform/release-tools/_git/yeet", azureDevOpsProvider.RepoURL())
}

func TestCreateAzureDevOpsProviderReportsNativeTokenNames(t *testing.T) {
	// given: no Azure DevOps token in the environment
	t.Setenv("AZURE_DEVOPS_SYSTEM_ACCESSTOKEN", "")
	t.Setenv("AZURE_DEVOPS_EXT_PAT", "")

	// when: creating the Azure DevOps provider
	_, err := createConfigured(&resolvedAzureDevOpsRepository{
		Host:         "dev.azure.com",
		Organization: "platform",
		Project:      "release-tools",
		Repo:         "yeet",
	}, providerSettings{})

	// then: the error names both supported environment variables
	testastic.Error(t, err)
	testastic.Equal(
		t,
		"missing auth token: AZURE_DEVOPS_SYSTEM_ACCESSTOKEN or AZURE_DEVOPS_EXT_PAT environment "+
			"variable is required",
		err.Error(),
	)
}

func TestGetGitRemoteURL(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	unsetEnvForTest(t, "GIT_CONFIG_COUNT")

	t.Run("reads origin url from repository root", func(t *testing.T) {
		// given: a repository with an origin remote
		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "git@github.com:platform/yeet.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, err := gitRemoteURL(context.Background(), "origin")

		// then: the configured URL is returned
		testastic.NoError(t, err)
		testastic.Equal(t, "git@github.com:platform/yeet.git", remoteURL)
	})

	t.Run("detects repository from nested directory", func(t *testing.T) {
		// given: a nested directory inside a repository with a custom remote
		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "upstream", "git@gitlab.com:group/subgroup/service.git")

		nestedPath := filepath.Join(repositoryPath, "internal", "cli")
		err := os.MkdirAll(nestedPath, 0o755)
		testastic.NoError(t, err)
		t.Chdir(nestedPath)

		// when: reading the custom remote URL
		remoteURL, getErr := gitRemoteURL(context.Background(), "upstream")

		// then: the repository is discovered automatically
		testastic.NoError(t, getErr)
		testastic.Equal(t, "git@gitlab.com:group/subgroup/service.git", remoteURL)
	})

	t.Run("applies insteadOf rewrite rules", func(t *testing.T) {
		// given: a repository with a remote URL rewritten by git config
		repositoryPath := t.TempDir()
		repository := initializeRepositoryWithRemote(t, repositoryPath, "origin", "https://example.com/platform/yeet.git")

		repositoryConfig, err := repository.Config()
		testastic.NoError(t, err)

		repositoryConfig.URLs = []*gitconfig.URL{
			{
				Name:       "ssh://git@example.com/",
				InsteadOfs: []string{"https://example.com/"},
			},
		}

		err = repository.SetConfig(repositoryConfig)
		testastic.NoError(t, err)
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(context.Background(), "origin")

		// then: the rewritten URL matches git behavior
		testastic.NoError(t, getErr)
		testastic.Equal(t, "ssh://git@example.com/platform/yeet.git", remoteURL)
	})

	t.Run("reads repositories with worktree config enabled", func(t *testing.T) {
		// given: a repository shaped like modern CI checkouts that enable worktree-specific config
		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "https://dev.azure.com/org/project/_git/repo")
		configPath := filepath.Join(repositoryPath, ".git", "config")
		configContent, err := os.ReadFile(configPath)
		testastic.NoError(t, err)

		configContent = append(configContent, []byte("\n[extensions]\n\tworktreeConfig = true\n")...)
		err = os.WriteFile(configPath, configContent, 0o644)
		testastic.NoError(t, err)
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(context.Background(), "origin")

		// then: worktreeConfig does not block repository discovery
		testastic.NoError(t, getErr)
		testastic.Equal(t, "https://dev.azure.com/org/project/_git/repo", remoteURL)
	})

	t.Run("fails when remote is missing", func(t *testing.T) {
		// given: a repository without the requested remote
		repositoryPath := t.TempDir()
		_, err := git.PlainInit(repositoryPath, false)
		testastic.NoError(t, err)
		t.Chdir(repositoryPath)

		// when: reading an unknown remote
		remoteURL, getErr := gitRemoteURL(context.Background(), "origin")

		// then: a clear error is returned
		testastic.Equal(t, "", remoteURL)
		testastic.Error(t, getErr)
		testastic.ErrorIs(t, getErr, ErrGitRemoteNotFound)
		testastic.Equal(t, "git remote not found: \"origin\"", getErr.Error())
	})

	t.Run("applies global insteadOf rewrite rules", func(t *testing.T) {
		// given: a repository using shorthand remote URL and a global gitconfig with insteadOf
		globalConfig := filepath.Join(t.TempDir(), "gitconfig")
		err := os.WriteFile(globalConfig, []byte("[url \"git@github.com:\"]\n\tinsteadOf = gh:\n"), 0o600)
		testastic.NoError(t, err)
		t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)

		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/widgets.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: the global insteadOf rewrite rule is applied
		testastic.NoError(t, getErr)
		testastic.Equal(t, "git@github.com:acme/widgets.git", remoteURL)
	})

	t.Run("applies system insteadOf rewrite rules", func(t *testing.T) {
		// given: a repository using shorthand remote URL and a system gitconfig with insteadOf
		systemConfig := filepath.Join(t.TempDir(), "systemconfig")
		err := os.WriteFile(systemConfig, []byte("[url \"https://gitlab.com/\"]\n\tinsteadOf = gl:\n"), 0o600)
		testastic.NoError(t, err)
		t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
		t.Setenv("GIT_CONFIG_SYSTEM", systemConfig)

		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gl:group/service.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: the system insteadOf rewrite rule is applied
		testastic.NoError(t, getErr)
		testastic.Equal(t, "https://gitlab.com/group/service.git", remoteURL)
	})

	t.Run("longer global prefix beats shorter local rule", func(t *testing.T) {
		// given: global config with a longer prefix than the matching local rule
		globalConfig := filepath.Join(t.TempDir(), "gitconfig")
		err := os.WriteFile(globalConfig, []byte("[url \"https://github.com/acme/\"]\n\tinsteadOf = gh:acme/\n"), 0o600)
		testastic.NoError(t, err)
		t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)

		repositoryPath := t.TempDir()
		repository := initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/yeet.git")
		setLocalInsteadOfRules(t, repository, "https://local.example/", "gh:")
		t.Chdir(repositoryPath)

		// when: reading origin with a longer global match
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: the longer global prefix wins over the shorter local rule
		testastic.NoError(t, getErr)
		testastic.Equal(t, "https://github.com/acme/yeet.git", remoteURL)
	})

	t.Run("first matching rule wins equal-length global and local ties", func(t *testing.T) {
		// given: equal-length prefixes defined in both global and local configs
		globalConfig := filepath.Join(t.TempDir(), "gitconfig")
		err := os.WriteFile(globalConfig, []byte("[url \"https://global.example/\"]\n\tinsteadOf = short:\n"), 0o600)
		testastic.NoError(t, err)
		t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)

		repositoryPath := t.TempDir()
		repository := initializeRepositoryWithRemote(t, repositoryPath, "origin", "short:repo.git")
		setLocalInsteadOfRules(t, repository, "https://local.example/", "short:")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: the first matching rule (global) wins the equal-length tie, matching git
		testastic.NoError(t, getErr)
		testastic.Equal(t, "https://global.example/repo.git", remoteURL)
	})

	t.Run("applies absolute-symlink ~/.gitconfig without GIT_CONFIG_GLOBAL", func(t *testing.T) {
		// given: unset GIT_CONFIG_GLOBAL and a ~/.gitconfig symlinked to an absolute dotfiles target
		unsetEnvForTest(t, "GIT_CONFIG_GLOBAL")
		unsetEnvForTest(t, "XDG_CONFIG_HOME")

		homeDir := t.TempDir()
		dotfilesDir := t.TempDir()
		targetConfig := filepath.Join(dotfilesDir, "gitconfig")
		err := os.WriteFile(targetConfig, []byte("[url \"git@github.com:\"]\n\tinsteadOf = gh:\n"), 0o600)
		testastic.NoError(t, err)
		testastic.NoError(t, os.Symlink(targetConfig, filepath.Join(homeDir, ".gitconfig")))
		t.Setenv("HOME", homeDir)
		t.Setenv("USERPROFILE", homeDir)

		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/widgets.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: the symlinked ~/.gitconfig insteadOf rule is applied
		testastic.NoError(t, getErr)
		testastic.Equal(t, "git@github.com:acme/widgets.git", remoteURL)
	})

	t.Run("reads both XDG git config and ~/.gitconfig in precedence order", func(t *testing.T) {
		// given: unset GIT_CONFIG_GLOBAL with both XDG config and ~/.gitconfig present
		unsetEnvForTest(t, "GIT_CONFIG_GLOBAL")

		homeDir := t.TempDir()
		xdgDir := t.TempDir()
		testastic.NoError(t, os.MkdirAll(filepath.Join(xdgDir, "git"), 0o750))
		testastic.NoError(t, os.WriteFile(
			filepath.Join(xdgDir, "git", "config"),
			[]byte(
				"[url \"https://xdg.example/org/\"]\n\tinsteadOf = xdg:org/\n"+
					"[url \"https://xdg-tie.example/\"]\n\tinsteadOf = tie:\n",
			),
			0o600,
		))
		testastic.NoError(t, os.WriteFile(
			filepath.Join(homeDir, ".gitconfig"),
			[]byte(
				"[url \"https://home.example/\"]\n\tinsteadOf = tie:\n"+
					"[url \"https://home-short.example/\"]\n\tinsteadOf = xdg:\n",
			),
			0o600,
		))
		t.Setenv("HOME", homeDir)
		t.Setenv("USERPROFILE", homeDir)
		t.Setenv("XDG_CONFIG_HOME", xdgDir)

		repositoryPath := t.TempDir()
		repository := initializeRepositoryWithRemote(t, repositoryPath, "origin", "xdg:org/repo.git")
		_, err := repository.CreateRemote(&gitconfig.RemoteConfig{
			Name: "tie",
			URLs: []string{"tie:repo.git"},
		})
		testastic.NoError(t, err)
		t.Chdir(repositoryPath)

		// when: reading remotes matching longer XDG prefix and equal-length tie
		longerURL, longerErr := gitRemoteURL(t.Context(), "origin")
		tieURL, tieErr := gitRemoteURL(t.Context(), "tie")

		// then: longer XDG prefix beats ~/.gitconfig, and first matching rule (XDG) wins equal-length ties
		testastic.NoError(t, longerErr)
		testastic.Equal(t, "https://xdg.example/org/repo.git", longerURL)
		testastic.NoError(t, tieErr)
		testastic.Equal(t, "https://xdg-tie.example/repo.git", tieURL)
	})

	t.Run("ignores non-matching padded insteadOf without clobbering earlier match", func(t *testing.T) {
		// given: a global rule with an exact match and a quoted space-padded non-matching value
		globalConfig := filepath.Join(t.TempDir(), "gitconfig")
		err := os.WriteFile(
			globalConfig,
			[]byte(
				"[url \"git@github.com:\"]\n\tinsteadOf = gh:\n"+
					"[url \"https://wrong.example/\"]\n\tinsteadOf = \"gh: \"\n",
			),
			0o600,
		)
		testastic.NoError(t, err)
		t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)

		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/widgets.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: the exact match is preserved without being overwritten
		testastic.NoError(t, getErr)
		testastic.Equal(t, "git@github.com:acme/widgets.git", remoteURL)
	})

	t.Run("skips unreadable and malformed system or global git config files", func(t *testing.T) {
		// given: a malformed system git config and an unreadable directory configured as global git config
		systemConfig := filepath.Join(t.TempDir(), "broken-system-gitconfig")
		testastic.NoError(t, os.WriteFile(systemConfig, []byte("[unclosed section\n"), 0o600))
		t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
		t.Setenv("GIT_CONFIG_SYSTEM", systemConfig)
		t.Setenv("GIT_CONFIG_GLOBAL", t.TempDir())

		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "https://github.com/acme/widgets.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: bad system/global config files are skipped and remote detection still succeeds
		testastic.NoError(t, getErr)
		testastic.Equal(t, "https://github.com/acme/widgets.git", remoteURL)
	})

	t.Run("follows include.path directives in global git config", func(t *testing.T) {
		// given: a global git config including a relative file and a missing file
		configDir := t.TempDir()
		includedConfig := filepath.Join(configDir, "extra.gitconfig")
		testastic.NoError(t, os.WriteFile(
			includedConfig,
			[]byte("[url \"git@github.com:\"]\n\tinsteadOf = gh:\n"),
			0o600,
		))

		globalConfig := filepath.Join(configDir, "gitconfig")
		testastic.NoError(t, os.WriteFile(
			globalConfig,
			[]byte("[include]\n\tpath = missing.gitconfig\n\tpath = extra.gitconfig\n"),
			0o600,
		))
		t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)

		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/widgets.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: insteadOf rules from the included file are applied
		testastic.NoError(t, getErr)
		testastic.Equal(t, "git@github.com:acme/widgets.git", remoteURL)
	})

	t.Run("preserves global insteadOf rules alongside valid git options rejected by go-git", func(t *testing.T) {
		// given: a global git config containing rebase = merges, negative refspec, and an insteadOf rule
		globalConfig := filepath.Join(t.TempDir(), "gitconfig")
		testastic.NoError(t, os.WriteFile(
			globalConfig,
			[]byte(
				"[branch \"main\"]\n\trebase = merges\n"+
					"[remote \"upstream\"]\n\tfetch = ^refs/heads/ignored\n"+
					"[url \"git@github.com:\"]\n\tinsteadOf = gh:\n",
			),
			0o600,
		))
		t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)

		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/widgets.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: unrelated git sections do not discard the insteadOf rule
		testastic.NoError(t, getErr)
		testastic.Equal(t, "git@github.com:acme/widgets.git", remoteURL)
	})

	t.Run("expands include.path in-place for equal-length insteadOf ties", func(t *testing.T) {
		// given: a parent config with an include placed before a competing equal-length url rule
		// and a second competing rule placed before another include
		configDir := t.TempDir()
		earlyInclude := filepath.Join(configDir, "early.gitconfig")
		lateInclude := filepath.Join(configDir, "late.gitconfig")

		testastic.NoError(t, os.WriteFile(
			earlyInclude,
			[]byte("[url \"https://from-early-include.example/\"]\n\tinsteadOf = early:\n"),
			0o600,
		))
		testastic.NoError(t, os.WriteFile(
			lateInclude,
			[]byte("[url \"https://from-late-include.example/\"]\n\tinsteadOf = late:\n"),
			0o600,
		))

		globalConfig := filepath.Join(configDir, "gitconfig")
		testastic.NoError(t, os.WriteFile(
			globalConfig,
			[]byte(
				"[include]\n\tpath = early.gitconfig\n"+
					"[url \"https://from-parent.example/\"]\n\tinsteadOf = early:\n\tinsteadOf = late:\n"+
					"[include]\n\tpath = late.gitconfig\n",
			),
			0o600,
		))
		t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)

		repositoryPath := t.TempDir()
		repository := initializeRepositoryWithRemote(t, repositoryPath, "origin", "early:acme/widgets.git")
		_, err := repository.CreateRemote(&gitconfig.RemoteConfig{
			Name: "late",
			URLs: []string{"late:acme/widgets.git"},
		})
		testastic.NoError(t, err)
		t.Chdir(repositoryPath)

		// when: reading both remotes
		earlyURL, earlyErr := gitRemoteURL(t.Context(), "origin")
		lateURL, lateErr := gitRemoteURL(t.Context(), "late")

		// then: earlier include beats parent, while earlier parent beats later include
		testastic.NoError(t, earlyErr)
		testastic.Equal(t, "https://from-early-include.example/acme/widgets.git", earlyURL)
		testastic.NoError(t, lateErr)
		testastic.Equal(t, "https://from-parent.example/acme/widgets.git", lateURL)
	})

	t.Run("follows includeIf gitdir rules and skips non-matching ones", func(t *testing.T) {
		// given: a global git config with matching and non-matching includeIf gitdir rules
		homeDir := t.TempDir()
		workDir := filepath.Join(homeDir, "work")
		otherDir := filepath.Join(homeDir, "personal")

		testastic.NoError(t, os.MkdirAll(workDir, 0o750))
		testastic.NoError(t, os.MkdirAll(otherDir, 0o750))

		workInclude := filepath.Join(homeDir, "work.gitconfig")
		otherInclude := filepath.Join(homeDir, "personal.gitconfig")

		testastic.NoError(t, os.WriteFile(
			workInclude,
			[]byte("[url \"https://work.example/\"]\n\tinsteadOf = gh:\n"),
			0o600,
		))
		testastic.NoError(t, os.WriteFile(
			otherInclude,
			[]byte("[url \"https://personal.example/\"]\n\tinsteadOf = gh:\n"),
			0o600,
		))

		globalConfig := filepath.Join(homeDir, ".gitconfig")
		testastic.NoError(t, os.WriteFile(
			globalConfig,
			[]byte(
				"[includeIf \"gitdir:~/personal/\"]\n\tpath = personal.gitconfig\n"+
					"[includeIf \"gitdir/i:~/WORK/\"]\n\tpath = work.gitconfig\n",
			),
			0o600,
		))
		t.Setenv("HOME", homeDir)
		t.Setenv("USERPROFILE", homeDir)
		t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)

		repositoryPath := filepath.Join(workDir, "widgets")
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/widgets.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: only the matching includeIf rule is applied
		testastic.NoError(t, getErr)
		testastic.Equal(t, "https://work.example/acme/widgets.git", remoteURL)
	})

	t.Run("follows include.path in repository local git config", func(t *testing.T) {
		// given: a repository whose .git/config includes an external file with insteadOf
		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/widgets.git")

		included := filepath.Join(repositoryPath, ".git", "extra.gitconfig")
		testastic.NoError(t, os.WriteFile(
			included,
			[]byte("[url \"https://github.com/\"]\n\tinsteadOf = gh:\n"),
			0o600,
		))

		localConfigPath := filepath.Join(repositoryPath, ".git", "config")
		existing, err := os.ReadFile(localConfigPath)
		testastic.NoError(t, err)
		testastic.NoError(t, os.WriteFile(
			localConfigPath,
			append(existing, []byte("\n[include]\n\tpath = extra.gitconfig\n")...),
			0o600,
		))
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: the local include's insteadOf rule is applied
		testastic.NoError(t, getErr)
		testastic.Equal(t, "https://github.com/acme/widgets.git", remoteURL)
	})

	t.Run("applies GIT_CONFIG_COUNT environment insteadOf rules", func(t *testing.T) {
		// given: insteadOf rules provided via GIT_CONFIG_COUNT/KEY/VALUE environment variables
		t.Setenv("GIT_CONFIG_COUNT", "1")
		t.Setenv("GIT_CONFIG_KEY_0", "url.https://github.com/.insteadOf")
		t.Setenv("GIT_CONFIG_VALUE_0", "gh:")

		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/widgets.git")
		t.Chdir(repositoryPath)

		// when: reading the remote URL
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: the environment insteadOf rule is applied
		testastic.NoError(t, getErr)
		testastic.Equal(t, "https://github.com/acme/widgets.git", remoteURL)
	})

	t.Run("xdgGitConfigPath falls back to home .config/git/config", func(t *testing.T) {
		// given: unset XDG_CONFIG_HOME and a non-empty APPDATA environment variable
		unsetEnvForTest(t, "XDG_CONFIG_HOME")
		t.Setenv("APPDATA", filepath.Join(t.TempDir(), "AppData", "Roaming"))

		homeDir := t.TempDir()

		// when: resolving the XDG git config path
		got := xdgGitConfigPath(homeDir)

		// then: git's ~/.config/git/config fallback is used instead of APPDATA
		testastic.Equal(t, filepath.Join(homeDir, ".config", "git", "config"), got)
	})

	t.Run("follows commondir config in a linked git worktree", func(t *testing.T) {
		// given: a linked git worktree whose shared commondir config includes an insteadOf rewrite
		repositoryPath := t.TempDir()
		initializeRepositoryWithRemote(t, repositoryPath, "origin", "gh:acme/widgets.git")

		included := filepath.Join(repositoryPath, ".git", "extra.gitconfig")
		testastic.NoError(t, os.WriteFile(
			included,
			[]byte("[url \"git@github.com:\"]\n\tinsteadOf = gh:\n"),
			0o600,
		))

		localConfigPath := filepath.Join(repositoryPath, ".git", "config")
		existing, err := os.ReadFile(localConfigPath)
		testastic.NoError(t, err)
		testastic.NoError(t, os.WriteFile(
			localConfigPath,
			append(existing, []byte("\n[include]\n\tpath = extra.gitconfig\n")...),
			0o600,
		))

		metadataDir := filepath.Join(repositoryPath, ".git", "worktrees", "wt")
		linkedDir := filepath.Join(t.TempDir(), "wt")
		testastic.NoError(t, os.MkdirAll(metadataDir, 0o750))
		testastic.NoError(t, os.MkdirAll(linkedDir, 0o750))
		testastic.NoError(t, os.WriteFile(
			filepath.Join(linkedDir, ".git"),
			[]byte("gitdir: "+metadataDir+"\n"),
			0o600,
		))
		testastic.NoError(t, os.WriteFile(filepath.Join(metadataDir, "commondir"), []byte("../..\n"), 0o600))
		testastic.NoError(t, os.WriteFile(
			filepath.Join(metadataDir, "gitdir"),
			[]byte(filepath.Join(linkedDir, ".git")+"\n"),
			0o600,
		))
		testastic.NoError(t, os.WriteFile(filepath.Join(metadataDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600))
		t.Chdir(linkedDir)

		// when: reading the remote URL from the linked worktree
		remoteURL, getErr := gitRemoteURL(t.Context(), "origin")

		// then: commondir config and relative include rules are applied
		testastic.NoError(t, getErr)
		testastic.Equal(t, "git@github.com:acme/widgets.git", remoteURL)
	})
}

func setLocalInsteadOfRules(t *testing.T, repository *git.Repository, base string, insteadOfs ...string) {
	t.Helper()

	repositoryConfig, err := repository.Config()
	testastic.NoError(t, err)

	repositoryConfig.URLs = []*gitconfig.URL{{Name: base, InsteadOfs: insteadOfs}}
	testastic.NoError(t, repository.SetConfig(repositoryConfig))
}

func unsetEnvForTest(t *testing.T, key string) {
	t.Helper()

	t.Setenv(key, "")
	testastic.NoError(t, os.Unsetenv(key))
}

func initializeRepositoryWithRemote(t *testing.T, path, remoteName, remoteURL string) *git.Repository {
	t.Helper()

	repository, err := git.PlainInit(path, false)
	testastic.NoError(t, err)

	_, err = repository.CreateRemote(&gitconfig.RemoteConfig{
		Name: remoteName,
		URLs: []string{remoteURL},
	})
	testastic.NoError(t, err)

	return repository
}
