package provider

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

const (
	maxDNSNameLength  = 253
	maxDNSLabelLength = 63
	decimalBase       = 10
	portBitSize       = 16
)

var (
	ErrInvalidHost   = errors.New("invalid provider host")
	ErrUntrustedHost = errors.New("provider host is not trusted")
)

var publicSSHHostProviders = map[string]string{
	"ssh.github.com":    providerNameGitHub,
	"altssh.gitlab.com": providerNameGitLab,
}

type untrustedHostError struct {
	host   string
	remote string
	cause  error
}

func (e *untrustedHostError) Error() string {
	return fmt.Sprintf(
		"%s: %q could not be verified against git remote %q: %s",
		ErrUntrustedHost, e.host, e.remote, e.cause,
	)
}

func (e *untrustedHostError) Unwrap() []error {
	return []error{ErrUntrustedHost, e.cause}
}

func validateProviderHostTrust(
	ctx context.Context,
	repository *repositoryDescriptor,
	getRemoteURL gitRemoteURLGetter,
) error {
	host := repository.Host

	err := validateHostFormat(host)
	if err != nil {
		return &SetupError{
			Host:     host,
			Provider: repository.Provider,
			Remote:   repository.Remote,
			Problem:  "provider host is invalid",
			Err:      err,
		}
	}

	if spec, known := forgeSpecs[repository.Provider]; known && spec.endpointOverride() == "" {
		apiHost, apiErr := validateConfiguredAPIHost(repository.APIURL, host)
		if apiErr != nil {
			setup := hostTrustError(repository, apiErr)

			setup.APIHost = apiHost
			setup.Problem = "configured provider api host does not match repository host"
			setup.Hint = "use an api_url on the repository host"

			return setup
		}
	}

	if matchesProviderURLEnvHost(repository.Provider, host) {
		return nil
	}

	detectedProvider, err := detectType(host)
	if err == nil && detectedProvider == repository.Provider {
		return nil
	}

	return validateRemoteHostTrust(ctx, repository, getRemoteURL)
}

func validateRemoteHostTrust(
	ctx context.Context,
	repository *repositoryDescriptor,
	getRemoteURL gitRemoteURLGetter,
) error {
	host := repository.Host

	remoteURL, err := getRemoteURL(ctx, repository.Remote)
	if err != nil {
		setup := repositoryLookupSetupError(repository, host, err)
		if setup != nil {
			return setup
		}

		diagnosis := setupProblem(err)
		setup = hostTrustError(
			repository,
			&untrustedHostError{host: host, remote: repository.Remote, cause: err},
		)
		setup.Problem = "git remote could not be read"
		setup.Hint = "check that the local repository has the configured git remote"

		if diagnosis.hint != "" {
			setup.Problem, setup.Hint = diagnosis.problem, diagnosis.hint
		}

		return setup
	}

	detected, err := parseRemote(remoteURL)
	if err != nil {
		setup := hostTrustError(
			repository,
			&untrustedHostError{host: host, remote: repository.Remote, cause: err},
		)
		setup.Problem = "git remote url is invalid"
		setup.Hint = "check the configured git remote url"

		return setup
	}

	if lowerASCII(strings.TrimSpace(detected.Host)) != lowerASCII(host) {
		setup := hostTrustError(
			repository,
			fmt.Errorf("%w: %q does not match git remote host %q", ErrUntrustedHost, host, detected.Host),
		)
		setup.RemoteHost = detected.Host
		setup.Problem = "provider host does not match git remote host"

		return setup
	}

	return nil
}

func validateDefaultedHostRemote(
	ctx context.Context,
	repository *repositoryDescriptor,
	getRemoteURL gitRemoteURLGetter,
) error {
	if spec, known := forgeSpecs[repository.Provider]; !known || spec.endpointOverride() != "" {
		return nil
	}

	remoteURL, err := getRemoteURL(ctx, repository.Remote)
	if err != nil {
		return nil //nolint:nilerr // without a readable remote nothing contradicts the default host
	}

	detected, err := parseRemote(remoteURL)
	if err != nil {
		return nil //nolint:nilerr // an unparseable remote names no host to contradict the default
	}

	if publicRemoteHostProvider(detected.Host) == repository.Provider {
		return nil
	}

	setup := hostTrustError(
		repository,
		fmt.Errorf(
			"%w: default host %q does not match git remote host %q",
			ErrUntrustedHost, repository.Host, detected.Host,
		),
	)
	setup.RemoteHost = detected.Host
	setup.Problem = "provider host does not match git remote host"
	setup.Hint = "set the provider host explicitly to the forge serving this repository"

	return setup
}

func publicRemoteHostProvider(remoteHost string) string {
	hostname := strings.ToLower(hostnameOf(remoteHost))
	if provider, known := publicSSHHostProviders[hostname]; known {
		return provider
	}

	provider, err := detectType(hostname)
	if err != nil {
		return ""
	}

	return provider
}

func hostnameOf(host string) string {
	parsed, err := url.Parse("https://" + host)
	if err != nil {
		return host
	}

	return parsed.Hostname()
}

func repositoryLookupSetupError(repository *repositoryDescriptor, host string, err error) *SetupError {
	diagnosis := setupProblem(err)
	if !diagnosis.repositoryFailure {
		return nil
	}

	return &SetupError{
		Host:     host,
		Remote:   repository.Remote,
		Provider: repository.Provider,
		Problem:  diagnosis.problem,
		Hint:     diagnosis.hint,
		Err:      err,
	}
}

func hostTrustError(repository *repositoryDescriptor, err error) *SetupError {
	return &SetupError{
		Host:     strings.TrimSpace(repository.Host),
		Remote:   repository.Remote,
		Provider: repository.Provider,
		Err:      err,
	}
}

func validateConfiguredAPIHost(apiURL, repositoryHost string) (string, error) {
	if apiURL == "" {
		return "", nil
	}

	parsed, err := url.Parse(apiURL)
	if err != nil || parsed.Hostname() == "" {
		return "", fmt.Errorf("%w: configured api_url is invalid", ErrUntrustedHost)
	}

	repositoryHostname := hostnameOf(repositoryHost)

	if lowerASCII(parsed.Hostname()) != lowerASCII(repositoryHostname) {
		return parsed.Hostname(), fmt.Errorf(
			"%w: configured api_url host %q does not match repository host %q",
			ErrUntrustedHost,
			parsed.Hostname(),
			repositoryHostname,
		)
	}

	return parsed.Hostname(), nil
}

func validateHostFormat(host string) error {
	if host == "" {
		return fmt.Errorf("%w: host must not be empty", ErrInvalidHost)
	}

	if !isValidHostPort(host) {
		return fmt.Errorf("%w: %q must be a hostname or hostname:port", ErrInvalidHost, host)
	}

	return nil
}

func isValidHostPort(host string) bool {
	parsed, err := url.Parse("https://" + host)
	if err != nil ||
		parsed.Host != host ||
		parsed.User != nil ||
		parsed.Opaque != "" ||
		parsed.Path != "" ||
		parsed.RawPath != "" ||
		parsed.RawQuery != "" ||
		parsed.ForceQuery ||
		parsed.Fragment != "" ||
		parsed.RawFragment != "" {
		return false
	}

	if strings.HasPrefix(host, "[") {
		return isValidBracketedIPv6HostPort(host)
	}

	if strings.ContainsAny(host, "[]") {
		return false
	}

	hostname, port, hasPort := strings.Cut(host, ":")
	if hasPort && !isValidPort(port) {
		return false
	}

	return isValidIPv4(hostname) || isValidDNSName(hostname)
}

func isValidBracketedIPv6HostPort(host string) bool {
	literal, rest, found := strings.Cut(host[1:], "]")
	if !found {
		return false
	}

	addr, err := netip.ParseAddr(literal)
	if err != nil || !addr.Is6() || addr.Zone() != "" {
		return false
	}

	if rest == "" {
		return true
	}

	port, hasColon := strings.CutPrefix(rest, ":")
	if !hasColon {
		return false
	}

	return isValidPort(port)
}

func isValidIPv4(hostname string) bool {
	addr, err := netip.ParseAddr(hostname)

	return err == nil && addr.Is4()
}

func isValidDNSName(hostname string) bool {
	if hostname == "" || len(hostname) > maxDNSNameLength {
		return false
	}

	var lastLabel string

	for label := range strings.SplitSeq(hostname, ".") {
		if !isValidDNSLabel(label) {
			return false
		}

		lastLabel = label
	}

	return hasASCIILetter(lastLabel)
}

func isValidDNSLabel(label string) bool {
	if label == "" || len(label) > maxDNSLabelLength {
		return false
	}

	if !isASCIIAlnum(label[0]) || !isASCIIAlnum(label[len(label)-1]) {
		return false
	}

	for i := range len(label) {
		ch := label[i]
		if !isASCIIAlnum(ch) && ch != '-' {
			return false
		}
	}

	return true
}

func isValidPort(port string) bool {
	if port == "" || port[0] == '0' {
		return false
	}

	for i := range len(port) {
		if !isASCIIDigit(port[i]) {
			return false
		}
	}

	value, err := strconv.ParseUint(port, decimalBase, portBitSize)

	return err == nil && value > 0
}

func isASCIIAlnum(ch byte) bool {
	return isASCIILetter(ch) || isASCIIDigit(ch)
}

func isASCIILetter(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
}

func isASCIIDigit(ch byte) bool {
	return ch >= '0' && ch <= '9'
}

func hasASCIILetter(value string) bool {
	for i := range len(value) {
		if isASCIILetter(value[i]) {
			return true
		}
	}

	return false
}

func matchesProviderURLEnvHost(providerType, host string) bool {
	spec, known := forgeSpecs[providerType]
	if !known {
		return false
	}

	override := spec.endpointOverride()
	if override == "" {
		return false
	}

	parsed, err := url.Parse(override)
	if err != nil || parsed.Host == "" {
		return false
	}

	if lowerASCII(parsed.Host) == lowerASCII(host) {
		return true
	}

	return !hostHasPort(host) && lowerASCII(parsed.Hostname()) == lowerASCII(hostnameOf(host))
}

func hostHasPort(host string) bool {
	if strings.HasPrefix(host, "[") {
		_, rest, found := strings.Cut(host[1:], "]")

		return found && strings.HasPrefix(rest, ":")
	}

	return strings.Contains(host, ":")
}
