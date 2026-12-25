package provider

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const (
	maxRedirects = 10
	schemeHTTPS  = "https"
)

var errTooManyRedirects = fmt.Errorf("stopped after %d redirects", maxRedirects)

type RefusedEndpointError struct {
	Provider string
	Endpoint string
	Problem  string
	Hint     string
}

func (e *RefusedEndpointError) Error() string {
	if e.Endpoint == "" {
		return e.Provider + ": " + e.Problem
	}

	return fmt.Sprintf("%s: %s: %s", e.Provider, e.Problem, e.Endpoint)
}

func refuseUnsafeRedirects(providerName string) func(*http.Request, []*http.Request) error {
	return func(request *http.Request, via []*http.Request) error {
		target := endpointOrigin(request.URL)
		if target != endpointOrigin(via[0].URL) {
			return &RefusedEndpointError{
				Provider: providerName,
				Endpoint: target,
				Problem:  "provider redirected to another origin",
				Hint:     "set " + forgeSpecs[providerName].urlEnvVar + " to the final https url",
			}
		}

		if len(via) >= maxRedirects {
			return errTooManyRedirects
		}

		return nil
	}
}

func validateAzureDevOpsServiceLocation(baseURL, location string) error {
	base, err := url.Parse(baseURL)
	if err != nil {
		return fmt.Errorf("parse azure devops base url: %w", err)
	}

	if base.Scheme != schemeHTTPS {
		return nil
	}

	refused := &RefusedEndpointError{
		Provider: providerNameAzureDevOps,
		Problem:  "provider returned a service location that is not https",
		Hint:     "configure the azure devops server to advertise https urls",
	}

	service, err := url.Parse(location)
	if err != nil {
		return refused
	}

	if service.Scheme != schemeHTTPS || service.Host == "" {
		refused.Endpoint = endpointOrigin(service)

		return refused
	}

	return nil
}

func endpointOrigin(endpoint *url.URL) string {
	if endpoint.Host == "" {
		return ""
	}

	defaultPort := ":80"
	if endpoint.Scheme == schemeHTTPS {
		defaultPort = ":443"
	}

	host := strings.TrimSuffix(lowerASCII(endpoint.Host), ":")

	return endpoint.Scheme + "://" + strings.TrimSuffix(host, defaultPort)
}

// strings.ToLower maps some non-ASCII letters to ASCII, which would equate hosts that resolve differently.
func lowerASCII(value string) string {
	return strings.Map(func(char rune) rune {
		if char >= 'A' && char <= 'Z' {
			return char + ('a' - 'A')
		}

		return char
	}, value)
}
