package provider //nolint:testpackage // routes factory-built providers through the unexported client seam

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json/v2"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/config"
	"github.com/monkescience/yeet/internal/forge"
)

const (
	redirectTestToken    = "redirect-test-token"
	redirectTestHost     = "example.com"
	redirectTestSubHost  = "api.example.com"
	redirectTestReviewer = "alice"
)

type redirectForge struct {
	name       string
	apiSuffix  string
	repository func() resolvedRepository
}

func redirectForges() []redirectForge {
	return []redirectForge{
		{
			name:      providerNameGitHub,
			apiSuffix: "/api/v3/",
			repository: func() resolvedRepository {
				return &resolvedGitHubRepository{Host: redirectTestHost, Owner: "platform", Repo: "yeet"}
			},
		},
		{
			name:      providerNameGitLab,
			apiSuffix: "/api/v4",
			repository: func() resolvedRepository {
				return &resolvedGitLabRepository{Host: redirectTestHost, Project: "platform/yeet"}
			},
		},
		{
			name:       providerNameAzureDevOps,
			repository: azureServiceRepository,
		},
	}
}

type recordedServer struct {
	*httptest.Server

	mu       sync.Mutex
	requests []*http.Request
}

func (s *recordedServer) received() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]*http.Request(nil), s.requests...)
}

func newRecordedServer(t *testing.T, secure bool, handler http.HandlerFunc) *recordedServer {
	t.Helper()

	recorded := &recordedServer{}
	recorder := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorded.mu.Lock()
		recorded.requests = append(recorded.requests, r.Clone(r.Context()))
		recorded.mu.Unlock()

		handler(w, r)
	})

	if secure {
		recorded.Server = httptest.NewTLSServer(recorder)
	} else {
		recorded.Server = httptest.NewServer(recorder)
	}

	t.Cleanup(recorded.Close)

	return recorded
}

func assertNothingReceived(t *testing.T, target *recordedServer) {
	t.Helper()

	testastic.Len(t, target.received(), 0)
}

// createRoutedProvider builds a provider through the factory and dials the given servers by host and port.
func createRoutedProvider(
	t *testing.T,
	repository resolvedRepository,
	routes map[string]*recordedServer,
) forge.Provider {
	t.Helper()

	t.Setenv("GITHUB_TOKEN", redirectTestToken)
	t.Setenv("GITLAB_TOKEN", redirectTestToken)
	t.Setenv(azureDevOpsSystemAccessTokenEnv, redirectTestToken)

	roots := x509.NewCertPool()

	for _, server := range routes {
		if certificate := server.Certificate(); certificate != nil {
			roots.AddCert(certificate)
		}
	}

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			server, routed := routes[address]
			if !routed {
				return nil, errors.New("unexpected dial to " + address)
			}

			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
	}
	t.Cleanup(transport.CloseIdleConnections)

	created, err := createProviderConfigured(
		repository,
		providerSettings{},
		func(name string) *retryablehttp.Client {
			client := newTracedRetryableClientWithConfig(name, config.Default().Network)
			client.RetryWaitMin = time.Millisecond
			client.RetryWaitMax = time.Millisecond
			client.HTTPClient.Transport = requestMethodTransport{next: transport}

			return client
		},
	)
	testastic.NoError(t, err)

	return created
}

func setRedirectTestURL(t *testing.T, baseURL string) {
	t.Helper()

	for _, target := range redirectForges() {
		t.Setenv(forgeSpecs[target.name].urlEnvVar, baseURL+target.apiSuffix)
	}
}

func TestProvidersRefuseUnsafeRedirects(t *testing.T) {
	for _, redirect := range []struct {
		name          string
		base          string
		baseAddress   string
		target        string
		targetAddress string
		targetSecure  bool
	}{
		{
			name:          "another host",
			base:          "https://example.com",
			baseAddress:   "example.com:443",
			target:        "https://other.example",
			targetAddress: "other.example:443",
			targetSecure:  true,
		},
		{
			name:          "a subdomain",
			base:          "https://example.com",
			baseAddress:   "example.com:443",
			target:        "https://api.example.com",
			targetAddress: "api.example.com:443",
			targetSecure:  true,
		},
		{
			name:          "another port on the same host",
			base:          "https://example.com",
			baseAddress:   "example.com:443",
			target:        "https://example.com:8443",
			targetAddress: "example.com:8443",
			targetSecure:  true,
		},
		{
			name:          "a host that only matches after unicode lowercasing",
			base:          "https://api.example.com",
			baseAddress:   "api.example.com:443",
			target:        "https://ap\u0130.example.com",
			targetAddress: "xn--api-bec.example.com:443",
			targetSecure:  true,
		},
		{
			name:          "plain http on the same host",
			base:          "https://example.com",
			baseAddress:   "example.com:443",
			target:        "http://example.com",
			targetAddress: "example.com:80",
		},
	} {
		for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
			for _, forgeCase := range redirectForges() {
				name := redirect.name + "/" + http.StatusText(status) + "/" + forgeCase.name
				t.Run(name, func(t *testing.T) {
					// given: a provider that redirects every request to an unsafe target
					target := newRecordedServer(t, redirect.targetSecure, func(w http.ResponseWriter, _ *http.Request) {
						w.WriteHeader(http.StatusNotFound)
					})
					origin := newRecordedServer(t, true, func(w http.ResponseWriter, r *http.Request) {
						http.Redirect(w, r, redirect.target+r.URL.RequestURI(), status)
					})
					routes := map[string]*recordedServer{redirect.baseAddress: origin, redirect.targetAddress: target}

					setRedirectTestURL(t, redirect.base)
					created := createRoutedProvider(t, forgeCase.repository(), routes)

					// when: reading from the provider
					_, err := created.ListTagRefs(t.Context())

					// then: the request fails once, names the refused origin, and the target receives nothing
					refused, ok := errors.AsType[*RefusedEndpointError](err)
					testastic.True(t, ok)

					if ok {
						testastic.Equal(t, forgeCase.name, refused.Provider)
						testastic.Equal(t, redirect.target, refused.Endpoint)
					}

					testastic.Len(t, origin.received(), 1)
					assertNothingReceived(t, target)
				})
			}
		}
	}
}

func TestProvidersRefuseUnsafeRedirectsOfMutations(t *testing.T) {
	for _, forgeCase := range redirectForges() {
		if forgeCase.name == providerNameAzureDevOps {
			continue
		}

		t.Run(forgeCase.name, func(t *testing.T) {
			// given: a provider that redirects writes to plain http while preserving method and body
			target := newRecordedServer(t, false, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusCreated)
			})
			origin := newRecordedServer(t, true, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.WriteHeader(http.StatusNotFound)

					return
				}

				http.Redirect(w, r, "http://example.com"+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			})

			setRedirectTestURL(t, "https://example.com")
			created := createRoutedProvider(t, forgeCase.repository(), map[string]*recordedServer{
				"example.com:443": origin,
				"example.com:80":  target,
			})

			// when: creating a release
			_, err := created.CreateRelease(t.Context(), forge.ReleaseOptions{
				TagName: "v1.2.3",
				Ref:     strings.Repeat("a1b2", 10),
				Name:    "v1.2.3",
			})

			// then: the write fails and neither the credential nor the body reaches the target
			_, ok := errors.AsType[*RefusedEndpointError](err)
			testastic.True(t, ok)
			assertNothingReceived(t, target)
		})
	}
}

func TestProvidersFollowSameOriginRedirects(t *testing.T) {
	for _, forgeCase := range redirectForges() {
		t.Run(forgeCase.name, func(t *testing.T) {
			// given: a provider that moves its first request to another path on the same origin
			var moved atomic.Bool

			origin := newRecordedServer(t, true, func(w http.ResponseWriter, r *http.Request) {
				if moved.CompareAndSwap(false, true) {
					http.Redirect(w, r, "https://EXAMPLE.com:443/moved", http.StatusTemporaryRedirect)

					return
				}

				http.Error(w, `{"message":"missing"}`, http.StatusNotFound)
			})

			setRedirectTestURL(t, "https://example.com")
			created := createRoutedProvider(t, forgeCase.repository(), map[string]*recordedServer{
				"example.com:443": origin,
				"EXAMPLE.com:443": origin,
			})

			// when: reading from the provider
			_, err := created.ListTagRefs(t.Context())

			// then: the redirect is followed and only the final response fails the request
			testastic.Error(t, err)

			_, refused := errors.AsType[*RefusedEndpointError](err)
			testastic.False(t, refused)

			received := origin.received()
			testastic.Len(t, received, 2)

			if len(received) == 2 {
				testastic.Equal(t, "/moved", received[1].URL.Path)
			}
		})
	}
}

func TestProvidersStopRedirectLoops(t *testing.T) {
	// given: a provider that redirects to itself forever
	origin := newRecordedServer(t, true, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.RequestURI(), http.StatusFound)
	})

	setRedirectTestURL(t, "https://example.com")
	created := createRoutedProvider(
		t,
		&resolvedGitLabRepository{Host: redirectTestHost, Project: "platform/yeet"},
		map[string]*recordedServer{"example.com:443": origin},
	)

	// when: reading from the provider
	_, err := created.ListTagRefs(t.Context())

	// then: the request fails at the redirect limit without being retried
	testastic.ErrorContains(t, err, "stopped after 10 redirects")
	testastic.Len(t, origin.received(), maxRedirects)
}

type azureServiceArea struct {
	id   string
	read func(ctx context.Context, created forge.Provider) error
}

func azureServiceAreas() map[string]azureServiceArea {
	return map[string]azureServiceArea{
		"git": {
			id: "4e080c62-fa21-4fbc-8fef-2a10a2b38049",
			read: func(ctx context.Context, created forge.Provider) error {
				_, err := created.ListTagRefs(ctx)

				return err
			},
		},
		"identity": {
			id: "8a3d49b8-91f0-46ef-b33d-dda338c25db3",
			read: func(ctx context.Context, created forge.Provider) error {
				azure, ok := created.(*AzureDevOps)
				if !ok {
					return errors.New("provider is not azure devops")
				}

				_, err := azure.resolveReviewers(ctx, []string{redirectTestReviewer})

				return err
			},
		},
	}
}

func azureDiscoveryHandler(t *testing.T, areaID, locationURL string) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.Method == http.MethodOptions {
			_, err := w.Write([]byte(`{
				"count": 3,
				"value": [{
					"id": "e81700f7-3be2-46de-8624-2eb35882fcaa",
					"area": "Location",
					"resourceName": "ResourceAreas",
					"routeTemplate": "_apis/{resource}/{areaId}",
					"resourceVersion": 1,
					"minVersion": "3.2",
					"maxVersion": "7.2",
					"releasedVersion": "0.0"
				}, {
					"id": "2d874a60-a811-4f62-9c9f-963a6ea0a55b",
					"area": "git",
					"resourceName": "refs",
					"routeTemplate": "{project}/_apis/{area}/repositories/{repositoryId}/{resource}/{*filter}",
					"resourceVersion": 2,
					"minVersion": "1.0",
					"maxVersion": "7.2",
					"releasedVersion": "7.1"
				}, {
					"id": "28010c54-d0c0-4c89-a5b0-1c9e188b9fb7",
					"area": "IMS",
					"resourceName": "identities",
					"routeTemplate": "_apis/{resource}/{identityId}",
					"resourceVersion": 1,
					"minVersion": "1.0",
					"maxVersion": "7.2",
					"releasedVersion": "7.1"
				}]
			}`))
			testastic.NoError(t, err)

			return
		}

		if strings.EqualFold(r.URL.Path, "/platform/_apis/ResourceAreas") {
			testastic.NoError(t, json.MarshalWrite(w, map[string]any{
				"count": 1,
				"value": []map[string]any{{"id": areaID, "name": "service", "locationUrl": locationURL}},
			}))

			return
		}

		_, err := w.Write([]byte(`{"count":1,"value":[{
			"name": "refs/tags/v1.0.0",
			"objectId": "a1b2a1b2a1b2a1b2a1b2a1b2a1b2a1b2a1b2a1b2",
			"id": "11111111-1111-1111-1111-111111111111"
		}]}`))
		testastic.NoError(t, err)
	}
}

func azureServiceRepository() resolvedRepository {
	return &resolvedAzureDevOpsRepository{
		Host: redirectTestHost, Organization: "platform", Project: "release-tools", Repo: "yeet",
	}
}

func TestAzureDevOpsRefusesInsecureServiceLocations(t *testing.T) {
	for areaName, area := range azureServiceAreas() {
		for _, location := range []struct {
			name     string
			url      string
			endpoint string
		}{
			{name: "same host", url: "http://example.com/platform", endpoint: "http://example.com"},
			{name: "another host", url: "http://api.example.com/platform", endpoint: "http://api.example.com"},
			{name: "relative", url: "/platform", endpoint: ""},
		} {
			t.Run(areaName+"/"+location.name, func(t *testing.T) {
				// given: an https collection advertising a service location that is not https
				handler := azureDiscoveryHandler(t, area.id, location.url)
				origin := newRecordedServer(t, true, handler)
				target := newRecordedServer(t, false, handler)

				setRedirectTestURL(t, "https://example.com")
				created := createRoutedProvider(t, azureServiceRepository(), map[string]*recordedServer{
					"example.com:443":    origin,
					"example.com:80":     target,
					"api.example.com:80": target,
				})

				// when: using the service behind that location
				err := area.read(t.Context(), created)

				// then: the location is refused and receives nothing
				refused, ok := errors.AsType[*RefusedEndpointError](err)
				testastic.True(t, ok)

				if ok {
					testastic.Equal(t, providerNameAzureDevOps, refused.Provider)
					testastic.Equal(t, location.endpoint, refused.Endpoint)
				}

				assertNothingReceived(t, target)
			})
		}
	}
}

func TestAzureDevOpsUsesPermittedServiceLocations(t *testing.T) {
	for areaName, area := range azureServiceAreas() {
		for _, scenario := range []struct {
			name           string
			base           string
			baseAddress    string
			secure         bool
			location       string
			serviceAddress string
		}{
			{
				name:           "another https host",
				base:           "https://example.com",
				baseAddress:    "example.com:443",
				secure:         true,
				location:       "https://" + redirectTestSubHost + "/" + areaName,
				serviceAddress: redirectTestSubHost + ":443",
			},
			{
				name:           "http when the base url is http",
				base:           "http://example.com",
				baseAddress:    "example.com:80",
				location:       "http://" + redirectTestSubHost + "/" + areaName,
				serviceAddress: redirectTestSubHost + ":80",
			},
		} {
			t.Run(areaName+"/"+scenario.name, func(t *testing.T) {
				// given: a service location that is as secure as the configured base url
				handler := azureDiscoveryHandler(t, area.id, scenario.location)
				origin := newRecordedServer(t, scenario.secure, handler)
				service := newRecordedServer(t, scenario.secure, handler)

				setRedirectTestURL(t, scenario.base)
				created := createRoutedProvider(t, azureServiceRepository(), map[string]*recordedServer{
					scenario.baseAddress:    origin,
					scenario.serviceAddress: service,
				})

				// when: using the service behind that location
				err := area.read(t.Context(), created)

				// then: the authenticated request goes to the advertised location
				testastic.NoError(t, err)

				received := service.received()
				testastic.Greater(t, len(received), 0)

				for _, request := range received {
					testastic.Equal(t, "Bearer "+redirectTestToken, request.Header.Get("Authorization"))
				}
			})
		}
	}
}

func TestAzureDevOpsReviewerLookupRefusesRedirects(t *testing.T) {
	// given: an identity service that redirects lookups to plain http on the same host
	area := azureServiceAreas()["identity"]
	discovery := azureDiscoveryHandler(t, area.id, "https://example.com/platform")
	target := newRecordedServer(t, false, discovery)
	origin := newRecordedServer(t, true, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/identities") {
			http.Redirect(w, r, "http://example.com"+r.URL.RequestURI(), http.StatusFound)

			return
		}

		discovery(w, r)
	})

	setRedirectTestURL(t, "https://example.com")
	created := createRoutedProvider(t, azureServiceRepository(), map[string]*recordedServer{
		"example.com:443": origin,
		"example.com:80":  target,
	})

	// when: resolving a reviewer
	err := area.read(t.Context(), created)

	// then: the lookup fails and the redirect target receives nothing
	_, ok := errors.AsType[*RefusedEndpointError](err)
	testastic.True(t, ok)
	assertNothingReceived(t, target)
}
