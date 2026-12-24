package provider

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/google/go-github/v93/github"
	"github.com/hashicorp/go-retryablehttp"
	"github.com/microsoft/azure-devops-go-api/azuredevops/v7"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

type RequestDetails struct {
	Provider  string
	Method    string
	Path      string
	RequestID string
	RateLimit bool
}

type RequestError struct {
	Details  RequestDetails
	Status   int
	Attempts int
	Err      error
}

func (e *RequestError) Error() string {
	problem := fmt.Sprintf("%s %s giving up after %d attempt(s)", e.Details.Method, e.Details.Path, e.Attempts)

	if e.Err == nil {
		return fmt.Sprintf("%s: HTTP status %d", problem, e.Status)
	}

	return problem + ": " + e.Err.Error()
}

func (e *RequestError) Unwrap() error { return e.Err }

func requestErrorHandler(name string) retryablehttp.ErrorHandler {
	return func(response *http.Response, err error, attempts int) (*http.Response, error) {
		failure := &RequestError{Details: RequestDetails{Provider: name}, Attempts: attempts, Err: err}

		if response != nil {
			failure.Details = responseDetails(name, response)
			failure.Status = response.StatusCode
			_ = response.Body.Close()

			return nil, failure
		}

		failure.Details.Method = requestMethod(nil, err)

		if request, ok := errors.AsType[*url.Error](err); ok {
			failure.Details.Path = requestPath(request.URL)
		}

		return nil, failure
	}
}

func rateLimitError(name string, response *http.Response) error {
	details := responseDetails(name, response)
	details.RateLimit = true

	return &RequestError{Details: details, Status: response.StatusCode, Attempts: 1}
}

func requestPath(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}

	return parsed.EscapedPath()
}

func ErrorRequestDetails(err error) RequestDetails {
	if failure, ok := errors.AsType[*RequestError](err); ok {
		return failure.Details
	}

	name, response := errorResponse(err) //nolint:bodyclose // SDK owns the response body

	details := responseDetails(name, response)
	if isGitHubRateLimit(err) {
		details.RateLimit = true
	}

	return details
}

func isGitHubRateLimit(err error) bool {
	_, primary := errors.AsType[*github.RateLimitError](err)
	_, secondary := errors.AsType[*github.AbuseRateLimitError](err)

	return primary || secondary
}

func IsUnavailable(err error) bool {
	if _, ok := errors.AsType[*RequestError](err); ok {
		return true
	}

	return ErrorStatus(err) >= http.StatusInternalServerError || ErrorRequestDetails(err).RateLimit
}

func responseDetails(name string, response *http.Response) RequestDetails {
	details := RequestDetails{Provider: name}
	if response == nil {
		return details
	}

	details.RateLimit = response.StatusCode == http.StatusTooManyRequests ||
		(response.StatusCode == http.StatusForbidden && remainingRequests(response.Header) == "0")

	for _, header := range []string{"X-GitHub-Request-Id", "X-Request-Id"} {
		if value := response.Header.Get(header); value != "" {
			details.RequestID = value

			break
		}
	}

	if response.Request != nil {
		details.Method = response.Request.Method
		if response.Request.URL != nil {
			details.Path = response.Request.URL.EscapedPath()
		}
	}

	return details
}

func remainingRequests(header http.Header) string {
	for _, name := range []string{"X-RateLimit-Remaining", "RateLimit-Remaining"} {
		if value := header.Get(name); value != "" {
			return value
		}
	}

	return ""
}

func errorResponse(err error) (string, *http.Response) {
	if failure, ok := errors.AsType[*github.ErrorResponse](err); ok {
		return providerNameGitHub, failure.Response
	}

	if failure, ok := errors.AsType[*github.RateLimitError](err); ok {
		return providerNameGitHub, failure.Response
	}

	if failure, ok := errors.AsType[*github.AbuseRateLimitError](err); ok {
		return providerNameGitHub, failure.Response
	}

	if failure, ok := errors.AsType[*gitlab.ErrorResponse](err); ok {
		return providerNameGitLab, failure.Response
	}

	if _, ok := errors.AsType[azuredevops.WrappedError](err); ok {
		return providerNameAzureDevOps, nil
	}

	if _, ok := errors.AsType[*azuredevops.WrappedError](err); ok {
		return providerNameAzureDevOps, nil
	}

	return "", nil
}
