package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/microsoft/azure-devops-go-api/azuredevops/v7"
	"github.com/microsoft/azure-devops-go-api/azuredevops/v7/git"
	"github.com/monkescience/yeet/internal/forge"
)

const azureDevOpsZeroObjectID = "0000000000000000000000000000000000000000"

var _ forge.Provider = (*AzureDevOps)(nil)

type AzureDevOps struct {
	logger        *slog.Logger
	conn          *azuredevops.Connection
	httpClient    *http.Client
	baseURL       string
	organization  string
	collection    string
	project       string
	repo          string
	polling       mergePolling
	releaseBranch string

	clientOnce sync.Once
	gitClient  git.Client
	clientErr  error
}

func NewAzureDevOps(logger *slog.Logger,
	httpClient *http.Client,
	baseURL, pat, organization, collection, project, repo string,
	options ...MergePollingOption,
) *AzureDevOps {
	return newAzureDevOps(logger,
		httpClient, baseURL, patConnection, pat, organization, collection, project, repo, options...)
}

func NewAzureDevOpsWithSystemAccessToken(logger *slog.Logger,
	httpClient *http.Client,
	baseURL, token, organization, collection, project, repo string,
	options ...MergePollingOption,
) *AzureDevOps {
	return newAzureDevOps(logger,
		httpClient, baseURL, systemAccessTokenConnection, token, organization, collection, project, repo, options...)
}

func newAzureDevOps(logger *slog.Logger,
	httpClient *http.Client,
	baseURL string,
	connectionFactory func(string, string) *azuredevops.Connection,
	token, organization, collection, project, repo string,
	options ...MergePollingOption,
) *AzureDevOps {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")

	if collection == "" {
		collection = organization
	}

	if httpClient == nil {
		httpClient = &http.Client{CheckRedirect: refuseUnsafeRedirects(providerNameAzureDevOps)}
	}

	connectionURL := fmt.Sprintf("%s/%s", baseURL, collection)
	conn := connectionFactory(connectionURL, token)

	return &AzureDevOps{
		logger:       providerLogger(logger, providerNameAzureDevOps),
		conn:         conn,
		httpClient:   httpClient,
		baseURL:      baseURL,
		organization: organization,
		collection:   collection,
		project:      project,
		repo:         repo,
		polling:      newMergePolling(options...),
	}
}

func patConnection(connectionURL, token string) *azuredevops.Connection {
	return azuredevops.NewPatConnection(connectionURL, token)
}

func systemAccessTokenConnection(connectionURL, token string) *azuredevops.Connection {
	conn := azuredevops.NewAnonymousConnection(connectionURL)
	conn.AuthorizationString = "Bearer " + token

	return conn
}

func (a *AzureDevOps) RepoURL() string {
	collection := strings.Split(a.collection, "/")
	for index, segment := range collection {
		collection[index] = url.PathEscape(segment)
	}

	return fmt.Sprintf("%s/%s/%s/_git/%s",
		a.baseURL, strings.Join(collection, "/"), url.PathEscape(a.project), url.PathEscape(a.repo))
}

func (a *AzureDevOps) PathPrefix() string {
	return ""
}

func (a *AzureDevOps) CompareURL(fromRef, toRef string) string {
	query := url.Values{}
	query.Set("baseVersion", azureDevOpsCompareRef(fromRef))
	query.Set("targetVersion", azureDevOpsCompareRef(toRef))

	return a.RepoURL() + "/branchCompare?" + query.Encode()
}

func azureDevOpsCompareRef(ref string) string {
	if isAzureDevOpsCommitSHA(ref) {
		return "GC" + ref
	}

	return "GT" + ref
}

func (a *AzureDevOps) client(ctx context.Context) (git.Client, error) {
	a.clientOnce.Do(func() {
		gitClient, err := newAzureDevOpsGitClient(ctx, a.conn, a.httpClient)
		if err != nil {
			a.clientErr = fmt.Errorf("initialize azure devops git client: %w", err)

			return
		}

		a.gitClient = gitClient
	})

	if a.clientErr != nil {
		return nil, a.clientErr
	}

	return a.gitClient, nil
}

func newAzureDevOpsGitClient(
	ctx context.Context,
	connection *azuredevops.Connection,
	httpClient *http.Client,
) (git.Client, error) {
	client, err := newAzureDevOpsServiceClient(ctx, connection, httpClient, git.ResourceAreaId)
	if err != nil {
		return nil, err
	}

	return &git.ClientImpl{Client: *client}, nil
}

func newAzureDevOpsServiceClient(
	ctx context.Context,
	connection *azuredevops.Connection,
	httpClient *http.Client,
	resourceAreaID uuid.UUID,
) (*azuredevops.Client, error) {
	discoveryClient := azuredevops.NewClientWithOptions(
		connection,
		connection.BaseUrl,
		azuredevops.WithHTTPClient(httpClient),
	)

	resourceAreas, err := discoveryClient.GetResourceAreas(ctx)
	if err != nil {
		return nil, fmt.Errorf("discover resource areas: %w", err)
	}

	serviceURL := connection.BaseUrl
	if resourceAreas != nil && len(*resourceAreas) > 0 {
		serviceURL = ""

		for _, resourceArea := range *resourceAreas {
			if resourceArea.Id == nil || *resourceArea.Id != resourceAreaID ||
				resourceArea.LocationUrl == nil {
				continue
			}

			serviceURL = strings.TrimRight(*resourceArea.LocationUrl, "/")

			break
		}

		if serviceURL == "" {
			return nil, &azuredevops.ResourceAreaIdNotRegisteredError{
				ResourceAreaId: resourceAreaID,
				Url:            connection.BaseUrl,
			}
		}

		err = validateAzureDevOpsServiceLocation(connection.BaseUrl, serviceURL)
		if err != nil {
			return nil, err
		}
	}

	return azuredevops.NewClientWithOptions(
		connection,
		serviceURL,
		azuredevops.WithHTTPClient(httpClient),
	), nil
}

func azureDevOpsStatusCode(err error) int {
	if err == nil {
		return 0
	}

	var wrapped azuredevops.WrappedError
	if errors.As(err, &wrapped) && wrapped.StatusCode != nil {
		return *wrapped.StatusCode
	}

	var wrappedPtr *azuredevops.WrappedError
	if errors.As(err, &wrappedPtr) && wrappedPtr != nil && wrappedPtr.StatusCode != nil {
		return *wrappedPtr.StatusCode
	}

	return 0
}

func isAzureDevOpsNotFound(err error) bool {
	return azureDevOpsStatusCode(err) == http.StatusNotFound
}
