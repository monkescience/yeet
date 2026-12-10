package provider

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

const (
	azureDevOpsSSHHost          = "ssh.dev.azure.com"
	azureDevOpsLegacySSHHost    = "vs-ssh.visualstudio.com"
	azureDevOpsLegacyHostSuffix = ".visualstudio.com"
)

var scpLikeRemotePattern = regexp.MustCompile(`^(?:[^@]+@)?([^:]+):(.+)$`)

const minimumProjectSegments = 2

func parseRemote(remoteURL string) (*repositoryDescriptor, error) {
	remoteURL = strings.TrimSpace(remoteURL)
	if remoteURL == "" {
		return nil, fmt.Errorf("%w: %s", ErrUnknownRemote, remoteURL)
	}

	parsed, err := parseAzureDevOpsRemote(remoteURL)
	if err == nil {
		return parsed, nil
	}

	parsed, err = parseRemoteURL(remoteURL)
	if err == nil {
		return parsed, nil
	}

	parsed, err = parseSCPRemote(remoteURL)
	if err == nil {
		return parsed, nil
	}

	return nil, fmt.Errorf("%w: %s", ErrUnknownRemote, redactRemoteURL(remoteURL))
}

var remoteURLUserinfoPattern = regexp.MustCompile(`://[^/@]+@`)

func redactRemoteURL(remoteURL string) string {
	return remoteURLUserinfoPattern.ReplaceAllString(remoteURL, "://***@")
}

func parseRemoteURL(remoteURL string) (*repositoryDescriptor, error) {
	parsedURL, err := url.Parse(remoteURL)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return nil, ErrUnknownRemote
	}

	host := parsedURL.Host
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		host = strings.TrimSuffix(host, ":"+parsedURL.Port())
	}

	return newRepositoryDescriptor(host, parsedURL.Path)
}

func parseSCPRemote(remoteURL string) (*repositoryDescriptor, error) {
	if strings.Contains(remoteURL, "://") {
		return nil, ErrUnknownRemote
	}

	matches := scpLikeRemotePattern.FindStringSubmatch(remoteURL)
	if matches == nil {
		return nil, ErrUnknownRemote
	}

	return newRepositoryDescriptor(matches[1], matches[2])
}

func newRepositoryDescriptor(host, rawPath string) (*repositoryDescriptor, error) {
	host = strings.TrimSpace(host)

	project := normalizeRemotePath(rawPath)
	if host == "" || project == "" {
		return nil, ErrUnknownRemote
	}

	owner, repo := splitProjectPath(project)
	if owner == "" || repo == "" {
		return nil, ErrUnknownRemote
	}

	return &repositoryDescriptor{
		Host:    host,
		Owner:   owner,
		Repo:    repo,
		Project: project,
	}, nil
}

func normalizeRemotePath(rawPath string) string {
	path := strings.TrimSpace(rawPath)
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.Trim(path, "/")

	return path
}

func splitProjectPath(project string) (string, string) {
	parts := strings.Split(project, "/")
	if len(parts) < minimumProjectSegments {
		return "", ""
	}

	return strings.Join(parts[:len(parts)-1], "/"), parts[len(parts)-1]
}

func parseAzureDevOpsRemote(remoteURL string) (*repositoryDescriptor, error) {
	parsed, err := parseAzureDevOpsHTTPRemote(remoteURL)
	if err == nil {
		return parsed, nil
	}

	parsed, err = parseAzureDevOpsSSHRemote(remoteURL)
	if err == nil {
		return parsed, nil
	}

	return nil, ErrUnknownRemote
}

func parseAzureDevOpsHTTPRemote(remoteURL string) (*repositoryDescriptor, error) {
	parsedURL, err := url.Parse(remoteURL)
	if err != nil || parsedURL.Host == "" {
		return nil, ErrUnknownRemote
	}

	scheme := strings.ToLower(parsedURL.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, ErrUnknownRemote
	}

	host := strings.ToLower(parsedURL.Host)
	if !isAzureDevOpsHost(host) || isAzureDevOpsSSHHost(host) {
		return nil, ErrUnknownRemote
	}

	path := normalizeRemotePath(parsedURL.Path)
	if path == "" {
		return nil, ErrUnknownRemote
	}

	segments := strings.Split(path, "/")

	if strings.HasSuffix(host, azureDevOpsLegacyHostSuffix) {
		return azureDevOpsDescriptorFromLegacySegments(host, segments)
	}

	return azureDevOpsDescriptorFromCloudSegments(host, segments)
}

func azureDevOpsDescriptorFromCloudSegments(host string, segments []string) (*repositoryDescriptor, error) {
	gitIdx := slices.Index(segments, "_git")
	if gitIdx < 1 || gitIdx != len(segments)-2 {
		return nil, ErrUnknownRemote
	}

	repo := strings.TrimSpace(segments[gitIdx+1])

	var org, project string
	if gitIdx == 1 {
		org = strings.TrimSpace(segments[0])
		project = repo
	} else {
		org = strings.TrimSpace(strings.Join(segments[:gitIdx-1], "/"))
		project = strings.TrimSpace(segments[gitIdx-1])
	}

	if org == "" || project == "" || repo == "" {
		return nil, ErrUnknownRemote
	}

	return &repositoryDescriptor{
		Provider:     providerNameAzureDevOps,
		Host:         host,
		Organization: org,
		Project:      project,
		Repo:         repo,
	}, nil
}

func azureDevOpsDescriptorFromLegacySegments(host string, segments []string) (*repositoryDescriptor, error) {
	org := strings.TrimSuffix(host, azureDevOpsLegacyHostSuffix)
	if org == "" {
		return nil, ErrUnknownRemote
	}

	if len(segments) > 0 && strings.EqualFold(segments[0], "DefaultCollection") {
		segments = segments[1:]
	}

	gitIdx := slices.Index(segments, "_git")
	if (gitIdx != 0 && gitIdx != 1) || gitIdx != len(segments)-2 {
		return nil, ErrUnknownRemote
	}

	repo := strings.TrimSpace(segments[gitIdx+1])

	project := repo
	if gitIdx == 1 {
		project = strings.TrimSpace(segments[0])
	}

	if project == "" || repo == "" {
		return nil, ErrUnknownRemote
	}

	return &repositoryDescriptor{
		Provider:     providerNameAzureDevOps,
		Host:         azureDevOpsAPIHost(host),
		Organization: org,
		Project:      project,
		Repo:         repo,
	}, nil
}

func azureDevOpsAPIHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" || strings.HasSuffix(strings.ToLower(host), azureDevOpsLegacyHostSuffix) {
		return DefaultAzureDevOpsHost
	}

	return host
}

type azureDevOpsSSHRemote struct {
	host     string
	rawPath  string
	unescape bool
}

func parseAzureDevOpsSSHRemote(remoteURL string) (*repositoryDescriptor, error) {
	source, ok := azureDevOpsSSHSource(remoteURL)
	if !ok || !isAzureDevOpsSSHHost(source.host) {
		return nil, ErrUnknownRemote
	}

	path := normalizeRemotePath(source.rawPath)
	segments := strings.Split(path, "/")

	const azureDevOpsSSHSegments = 4
	if len(segments) != azureDevOpsSSHSegments || segments[0] != "v3" {
		return nil, ErrUnknownRemote
	}

	decoded := make([]string, 0, len(segments)-1)

	for _, segment := range segments[1:] {
		if !source.unescape {
			decoded = append(decoded, strings.TrimSpace(segment))

			continue
		}

		value, err := url.PathUnescape(segment)
		if err != nil {
			return nil, ErrUnknownRemote
		}

		decoded = append(decoded, strings.TrimSpace(value))
	}

	org, project, repo := decoded[0], decoded[1], decoded[2]

	if org == "" || project == "" || repo == "" {
		return nil, ErrUnknownRemote
	}

	return &repositoryDescriptor{
		Provider:     providerNameAzureDevOps,
		Host:         DefaultAzureDevOpsHost,
		Organization: org,
		Project:      project,
		Repo:         repo,
	}, nil
}

func azureDevOpsSSHSource(remoteURL string) (azureDevOpsSSHRemote, bool) {
	if strings.Contains(remoteURL, "://") {
		parsedURL, err := url.Parse(remoteURL)
		if err != nil || !strings.EqualFold(parsedURL.Scheme, "ssh") || parsedURL.Host == "" {
			return azureDevOpsSSHRemote{}, false
		}

		return azureDevOpsSSHRemote{
			host:    strings.ToLower(parsedURL.Hostname()),
			rawPath: parsedURL.Path,
		}, true
	}

	matches := scpLikeRemotePattern.FindStringSubmatch(remoteURL)
	if matches == nil {
		return azureDevOpsSSHRemote{}, false
	}

	return azureDevOpsSSHRemote{
		host:     strings.ToLower(matches[1]),
		rawPath:  matches[2],
		unescape: true,
	}, true
}

func isAzureDevOpsSSHHost(host string) bool {
	return host == azureDevOpsSSHHost || host == azureDevOpsLegacySSHHost
}
