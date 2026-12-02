package httptrace

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/monkescience/yeet/internal/logattr"
)

type attemptContextKey struct{}

type Tracer struct {
	provider string
}

func New(provider string) *Tracer {
	return &Tracer{provider: provider}
}

func (t *Tracer) RequestHook(_ retryablehttp.Logger, request *http.Request, retry int) {
	ctx := context.WithValue(request.Context(), attemptContextKey{}, retry+1)
	*request = *request.WithContext(ctx)
}

func (t *Tracer) Interceptor(next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}

	return roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		started := time.Now()
		response, err := next.RoundTrip(request)

		if slog.Default().Enabled(request.Context(), slog.LevelDebug) {
			attempt := requestAttempt(request)
			status := 0

			var responseHeaders http.Header

			if response != nil {
				status = response.StatusCode
				responseHeaders = response.Header
			}

			attrs := []slog.Attr{
				logattr.Provider(t.provider),
				slog.String("method", request.Method),
				slog.String("path", sanitizedPath(request)),
				slog.Int("status", status),
				slog.Int64("duration_ms", time.Since(started).Milliseconds()),
				slog.Int("attempt", attempt),
			}
			attrs = appendPresent(attrs,
				slog.String("page", requestPage(request)),
				slog.String("request_id", firstHeader(responseHeaders,
					"X-GitHub-Request-Id", "X-Request-Id", "X-VSS-E2EID", "X-TFS-Session")),
				slog.String("rate_limit_remaining", firstHeader(responseHeaders,
					"X-RateLimit-Remaining", "RateLimit-Remaining")),
				slog.String("rate_limit_reset", firstHeader(responseHeaders,
					"X-RateLimit-Reset", "RateLimit-Reset")),
				slog.String("retry_after", firstHeader(responseHeaders, "Retry-After")),
				slog.String("transport_error", transportErrorKind(err)),
			)

			slog.LogAttrs(request.Context(), slog.LevelDebug, "http request completed", attrs...)
		}

		return response, err //nolint:wrapcheck // preserve concrete transport error types for retry policy
	})
}

func StandardClient(client *retryablehttp.Client) *http.Client {
	standard := client.StandardClient()
	next := standard.Transport

	standard.Transport = roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		cloned := *request
		response, err := next.RoundTrip(&cloned)

		return response, err //nolint:wrapcheck // preserve concrete transport error types for callers
	})

	return standard
}

func appendPresent(attrs []slog.Attr, values ...slog.Attr) []slog.Attr {
	for _, attr := range values {
		if attr.Value.String() != "" {
			attrs = append(attrs, attr)
		}
	}

	return attrs
}

func requestAttempt(request *http.Request) int {
	attempt, ok := request.Context().Value(attemptContextKey{}).(int)
	if ok && attempt > 0 {
		return attempt
	}

	return 1
}

func sanitizedPath(request *http.Request) string {
	if request == nil || request.URL == nil {
		return ""
	}

	path := request.URL.EscapedPath()
	if path == "" {
		return "/"
	}

	return path
}

func requestPage(request *http.Request) string {
	if request == nil || request.URL == nil {
		return ""
	}

	return request.URL.Query().Get("page")
}

func firstHeader(headers http.Header, names ...string) string {
	for _, name := range names {
		if value := headers.Get(name); value != "" {
			return value
		}
	}

	return ""
}

func transportErrorKind(err error) string {
	if err == nil {
		return ""
	}

	if errors.Is(err, context.Canceled) {
		return "canceled"
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}

	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return "timeout"
	}

	return "network"
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}
