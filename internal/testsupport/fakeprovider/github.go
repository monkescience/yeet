package fakeprovider

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/monkescience/testastic"
)

type GitHubOptions struct {
	Owner                         string
	Repo                          string
	BranchHeadSHA                 string
	ReleaseBranchMissing          bool
	LatestTag                     string
	ExtraTags                     []string
	BoundarySHA                   string
	TagSHAs                       map[string]string
	Commits                       []GitHubCommit
	OffBranchSHAs                 []string
	MergedPendingRelease          bool
	MergedPendingReleaseSHA       string
	UnlabeledMergedRelease        bool
	UnlabeledOpenReleasePR        bool
	MergedPendingReleaseBody      string
	Files                         map[string]string
	MultipleOpenPRs               bool
	MergeBlocked                  bool
	ExistingOpenReleasePRBody     string
	ExistingOpenReleasePRBranch   string
	ExistingRelease               bool
	PaginateCommits               bool
	PaginateTags                  bool
	TruncateRecursiveTree         bool
	FailOnMutation                bool
	Collaborators                 map[string]bool
	ExistingLabels                []string
	ExpectPRTitle                 string
	ExpectPRBodyFile              string
	ExpectCommitSubject           string
	ExpectedUpdatedFiles          map[string]string
	ExpectedUpdatedFileGoldens    map[string]string
	AssertUpdatedFiles            func(t *testing.T, files map[string]string)
	ExpectedCreatedPullRequests   []GitHubPullRequestExpectation
	PendingChecks                 bool
	AutoMergeAlreadyEnabled       bool
	AutoMergeCanceledAfterRefresh bool
	AutoMergeImmediate            bool
	AutoMergeStatusCodes          []int
	ExpectedAutoMergeMethod       string
	ExpectedAutoMergeOperation    string
	MergeQueue                    bool
	MergeQueueMethod              string
	AlreadyQueued                 bool
	AssertAutoMergeRequests       bool
	ExpectedAutoMergeRequests     int
	AssertPublication             bool
	ForbidPublication             bool
	HeadReplacement               HeadReplacement
}

type GitHubPullRequestExpectation struct {
	Title      string
	Head       string
	Base       string
	BodyFile   string
	StatusCode int
}

type githubPullRequestExpectations struct {
	t         *testing.T
	mu        sync.Mutex
	remaining map[string]GitHubPullRequestExpectation
}

type labelRegistry struct {
	mu     sync.Mutex
	labels map[string]struct{}
}

type githubPublicationAssertions struct {
	release atomic.Bool
	tag     atomic.Bool
	tagRef  atomic.Bool
	tagged  atomic.Bool
}

func newLabelRegistry(names []string) *labelRegistry {
	labels := make(map[string]struct{}, len(names))
	for _, name := range names {
		labels[name] = struct{}{}
	}

	return &labelRegistry{labels: labels}
}

func newGitHubPullRequestExpectations(
	t *testing.T,
	expected []GitHubPullRequestExpectation,
) *githubPullRequestExpectations {
	t.Helper()

	if len(expected) == 0 {
		return nil
	}

	expectations := &githubPullRequestExpectations{
		t:         t,
		remaining: make(map[string]GitHubPullRequestExpectation, len(expected)),
	}

	for _, expectation := range expected {
		if _, exists := expectations.remaining[expectation.Head]; exists {
			t.Errorf("fakeprovider/github: duplicate pull request expectation for head %q", expectation.Head)
		}

		expectations.remaining[expectation.Head] = expectation
	}

	t.Cleanup(expectations.assertComplete)

	return expectations
}

func (r *labelRegistry) exists(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	_, exists := r.labels[name]

	return exists
}

func (r *labelRegistry) create(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.labels[name]; exists {
		return false
	}

	r.labels[name] = struct{}{}

	return true
}

func (e *githubPullRequestExpectations) assertComplete() {
	e.mu.Lock()
	defer e.mu.Unlock()

	if len(e.remaining) == 0 {
		return
	}

	heads := make([]string, 0, len(e.remaining))
	for head := range e.remaining {
		heads = append(heads, head)
	}

	slices.Sort(heads)
	e.t.Errorf("fakeprovider/github: expected pull requests were not created for heads %v", heads)
}

func (e *githubPullRequestExpectations) matchCreate(
	r *http.Request,
) (GitHubPullRequestExpectation, bool) {
	var payload struct {
		Title string `json:"title"`
		Head  string `json:"head"`
		Base  string `json:"base"`
		Body  string `json:"body"`
	}

	err := json.UnmarshalRead(r.Body, &payload)
	if err != nil {
		e.t.Errorf("fakeprovider/github: decode %s %s: %v", r.Method, r.URL.Path, err)

		return GitHubPullRequestExpectation{}, false
	}

	e.mu.Lock()

	expectation, exists := e.remaining[payload.Head]
	if exists {
		delete(e.remaining, payload.Head)
	}
	e.mu.Unlock()

	if !exists {
		e.t.Errorf("fakeprovider/github: unexpected pull request for head %q", payload.Head)

		return GitHubPullRequestExpectation{}, false
	}

	testastic.Equal(e.t, expectation.Title, payload.Title)
	testastic.Equal(e.t, expectation.Base, payload.Base)

	if expectation.BodyFile != "" {
		testastic.AssertFile(e.t, expectation.BodyFile, payload.Body)
	}

	return expectation, true
}

type GitHubCommit struct {
	SHA              string
	Message          string
	Files            []string
	AssociatedPRBody string
}

const (
	githubKeySHA       = "sha"
	githubKeyData      = "data"
	githubKeyMessage   = "message"
	githubKeyCommit    = "commit"
	githubKeyRef       = "ref"
	githubKeyObject    = "object"
	githubKeyName      = "name"
	githubKeyType      = "type"
	githubKeyTagName   = "tag_name"
	githubKeyHTMLURL   = "html_url"
	githubKeyNumber    = "number"
	githubKeyTruncated = "truncated"
	githubFakePRID     = 42
	githubChangelog    = "CHANGELOG.md"

	githubComparisonAhead = "ahead"
)

func NewGitHub(t *testing.T, opts GitHubOptions) *httptest.Server {
	t.Helper()

	prefix := "/api/v3/repos/" + opts.Owner + "/" + opts.Repo

	mux := http.NewServeMux()
	merged := &atomic.Bool{}
	refreshCompleted := &atomic.Bool{}
	autoMergeRequests := &atomic.Int64{}
	autoMergeReads := &atomic.Int64{}
	publication := &githubPublicationAssertions{}
	reviewersRequested := &atomic.Bool{}
	pullRequestExpectations := newGitHubPullRequestExpectations(t, opts.ExpectedCreatedPullRequests)

	registerGitHubReleases(mux, prefix, opts, publication)
	registerGitHubHistory(mux, prefix, opts)
	registerGitHubSearch(mux, opts, merged)
	registerGitHubPullsRead(mux, prefix, opts, merged)
	registerGitHubWritePath(
		t, mux, prefix, opts, merged, refreshCompleted, reviewersRequested, autoMergeReads, publication,
		pullRequestExpectations,
	)
	registerGitHubAutoMerge(t, mux, prefix, opts, merged, autoMergeRequests)
	registerGitHubUser(mux)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("fakeprovider/github: unexpected request %s %s", r.Method, r.URL.String())
		http.Error(w, "unhandled", http.StatusNotImplemented)
	})

	var handler http.Handler = mux
	if opts.ForbidPublication {
		handler = forbidGitHubPublication(t, handler, prefix)
	}

	if opts.FailOnMutation {
		next := handler
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
				t.Errorf("fakeprovider/github: unexpected mutation %s %s", r.Method, r.URL.String())
				http.Error(w, "mutation rejected", http.StatusInternalServerError)

				return
			}

			next.ServeHTTP(w, r)
		})
	}

	if opts.AssertAutoMergeRequests {
		t.Cleanup(func() {
			testastic.Equal(t, int64(opts.ExpectedAutoMergeRequests), autoMergeRequests.Load())
		})
	}

	registerGitHubPublicationAssertions(t, opts, publication)

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return server
}

func registerGitHubPublicationAssertions(
	t *testing.T,
	opts GitHubOptions,
	publication *githubPublicationAssertions,
) {
	t.Helper()

	if !opts.AssertPublication {
		return
	}

	t.Cleanup(func() {
		testastic.True(t, publication.tag.Load())
		testastic.True(t, publication.tagRef.Load())
		testastic.True(t, publication.release.Load())
		testastic.True(t, publication.tagged.Load())
	})
}

func forbidGitHubPublication(t *testing.T, next http.Handler, prefix string) http.Handler {
	t.Helper()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isRelease := r.Method == http.MethodPost && r.URL.Path == prefix+"/releases"

		isAnnotatedTag := r.Method == http.MethodPost && r.URL.Path == prefix+"/git/tags"
		if isRelease || isAnnotatedTag {
			t.Errorf("fakeprovider/github: publication forbidden: %s %s", r.Method, r.URL.Path)
			http.Error(w, "publication rejected", http.StatusInternalServerError)

			return
		}

		next.ServeHTTP(w, r)
	})
}

func registerGitHubAutoMerge(
	t *testing.T,
	mux *http.ServeMux,
	prefix string,
	opts GitHubOptions,
	merged *atomic.Bool,
	requests *atomic.Int64,
) {
	t.Helper()

	mux.HandleFunc("GET "+prefix+"/rules/branches/{branch}", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, []any{})
	})

	handler := githubAutoMergeHandler(t, opts, merged, requests)
	mux.HandleFunc("POST /graphql", handler)
	mux.HandleFunc("POST /api/graphql", handler)
}

func githubAutoMergeHandler(
	t *testing.T,
	opts GitHubOptions,
	merged *atomic.Bool,
	requests *atomic.Int64,
) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, r *http.Request) {
		payload, ok := decodeGitHubGraphQLRequest(t, w, r)
		if !ok {
			return
		}

		if strings.Contains(payload.Query, "YeetPullRequestMergeQueue") {
			writeGitHubMergeQueue(w, opts)

			return
		}

		handleGitHubAutoMergeMutation(t, w, payload, opts, merged, requests)
	}
}

type githubGraphQLPayload struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

func decodeGitHubGraphQLRequest(
	t *testing.T,
	w http.ResponseWriter,
	r *http.Request,
) (githubGraphQLPayload, bool) {
	t.Helper()

	var payload githubGraphQLPayload

	err := json.UnmarshalRead(r.Body, &payload)
	if err != nil {
		testastic.NoError(t, err)
		http.Error(w, "invalid request", http.StatusBadRequest)

		return githubGraphQLPayload{}, false
	}

	return payload, true
}

func writeGitHubMergeQueue(w http.ResponseWriter, opts GitHubOptions) {
	method := opts.MergeQueueMethod
	if method == "" {
		method = "SQUASH"
	}

	var entry any
	if opts.AlreadyQueued {
		entry = map[string]any{"id": "MQE_fake42"}
	}

	var queue any
	if opts.MergeQueue {
		queue = map[string]any{"configuration": map[string]any{"mergeMethod": method}}
	}

	writeJSON(w, map[string]any{
		githubKeyData: map[string]any{
			"repository": map[string]any{
				"pullRequest": map[string]any{
					"isMergeQueueEnabled": opts.MergeQueue,
					"mergeQueueEntry":     entry,
				},
				"mergeQueue": queue,
			},
		},
	})
}

func handleGitHubAutoMergeMutation(
	t *testing.T,
	w http.ResponseWriter,
	payload githubGraphQLPayload,
	opts GitHubOptions,
	merged *atomic.Bool,
	requests *atomic.Int64,
) {
	t.Helper()

	testastic.True(t, strings.Contains(payload.Query, "enablePullRequestAutoMerge") ||
		strings.Contains(payload.Query, "enqueuePullRequest"))

	if opts.ExpectedAutoMergeOperation != "" {
		testastic.Contains(t, payload.Query, opts.ExpectedAutoMergeOperation)
	}

	requestNumber := int(requests.Add(1))
	input, _ := payload.Variables["input"].(map[string]any)
	testastic.Equal(t, "PR_fake42", input["pullRequestId"])

	if opts.ExpectedAutoMergeMethod != "" {
		method, _ := input["mergeMethod"].(string)
		testastic.Equal(t, opts.ExpectedAutoMergeMethod, method)
	}

	if requestNumber <= len(opts.AutoMergeStatusCodes) && opts.AutoMergeStatusCodes[requestNumber-1] != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(opts.AutoMergeStatusCodes[requestNumber-1])
		writeJSON(w, map[string]any{githubKeyMessage: "auto-merge refused"})

		return
	}

	if input["expectedHeadOid"] != opts.HeadReplacement.current() {
		writeJSON(w, map[string]any{
			"errors": []map[string]any{{githubKeyMessage: "Head SHA does not match expectedHeadOid"}},
		})

		return
	}

	if opts.AutoMergeImmediate {
		merged.Store(true)
	}

	writeGitHubAutoMergeAccepted(w, payload.Query)
}

func writeGitHubAutoMergeAccepted(w http.ResponseWriter, query string) {
	if strings.Contains(query, "enqueuePullRequest") {
		writeJSON(w, map[string]any{
			githubKeyData: map[string]any{
				"enqueuePullRequest": map[string]any{
					"mergeQueueEntry": map[string]any{"id": "MQE_fake42"},
				},
			},
		})

		return
	}

	writeJSON(w, map[string]any{
		githubKeyData: map[string]any{
			"enablePullRequestAutoMerge": map[string]any{
				"pullRequest": map[string]any{"id": "PR_fake42"},
			},
		},
	})
}

func registerGitHubSearch(mux *http.ServeMux, opts GitHubOptions, merged *atomic.Bool) {
	mux.HandleFunc("GET /api/v3/search/issues", func(w http.ResponseWriter, _ *http.Request) {
		items := []map[string]any{}
		if opts.MergedPendingRelease || merged.Load() {
			items = append(items, map[string]any{githubKeyNumber: githubFakePRID})
		}

		writeJSON(w, map[string]any{
			"total_count":        len(items),
			"incomplete_results": false,
			"items":              items,
		})
	})
}

func registerGitHubReleases(
	mux *http.ServeMux,
	prefix string,
	opts GitHubOptions,
	publication *githubPublicationAssertions,
) {
	mux.HandleFunc("GET "+prefix+"/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no release", http.StatusNotFound)
	})

	mux.HandleFunc("GET "+prefix+"/releases/tags/{tag}", func(w http.ResponseWriter, r *http.Request) {
		if opts.ExistingRelease {
			writeJSON(w, map[string]any{
				"id":             githubFakePRID,
				githubKeyTagName: r.PathValue("tag"),
				"name":           r.PathValue("tag"),
				"body":           "existing release notes",
				githubKeyHTMLURL: "https://example.test/releases/" + r.PathValue("tag"),
			})

			return
		}

		http.Error(w, "no release", http.StatusNotFound)
	})

	mux.HandleFunc("POST "+prefix+"/releases", func(w http.ResponseWriter, _ *http.Request) {
		publication.release.Store(true)
		writeJSON(w, map[string]any{
			"id":               githubFakePRID,
			githubKeyTagName:   fakeNextTag,
			githubKeyHTMLURL:   "https://example.test/releases/v1.1.0",
			"target_commitish": fakeBaseBranch,
		})
	})

	mux.HandleFunc("POST "+prefix+"/git/tags", func(w http.ResponseWriter, _ *http.Request) {
		publication.tag.Store(true)
		writeJSON(w, map[string]any{githubKeySHA: "7461676f626a6563747368610000000000000000", "tag": fakeNextTag})
	})
}

func registerGitHubHistory(mux *http.ServeMux, prefix string, opts GitHubOptions) {
	mux.HandleFunc("GET "+prefix+"/tags", githubTagsHandler(opts))

	mux.HandleFunc("GET "+prefix+"/commits", func(w http.ResponseWriter, r *http.Request) {
		if opts.PaginateCommits && len(opts.Commits) > 1 {
			if r.URL.Query().Get("page") != "2" {
				w.Header().Set("Link", `<https://api.github.com/?page=2>; rel="next"`)
				writeJSON(w, githubCommitsList(opts.Commits[:1]))

				return
			}

			writeJSON(w, githubCommitsList(opts.Commits[1:]))

			return
		}

		writeJSON(w, githubCommitsList(opts.Commits))
	})

	mux.HandleFunc("GET "+prefix+"/compare/{spec...}", githubCompareHandler(opts))

	mux.HandleFunc("GET "+prefix+"/commits/{ref...}", func(w http.ResponseWriter, r *http.Request) {
		ref := r.PathValue("ref")

		if strings.HasPrefix(ref, "heads/") {
			writeJSON(w, map[string]any{githubKeySHA: githubHeadSHA(opts)})

			return
		}

		if strings.HasPrefix(ref, "tags/") {
			if opts.ExistingRelease {
				writeJSON(w, map[string]any{githubKeySHA: opts.BranchHeadSHA})

				return
			}

			http.Error(w, "not found", http.StatusNotFound)

			return
		}

		writeJSON(w, githubCommitDetail(ref, opts))
	})
}

func githubTagsHandler(opts GitHubOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !opts.PaginateTags || len(opts.ExtraTags) == 0 {
			writeJSON(w, githubTagsPayload(opts))

			return
		}

		if r.URL.Query().Get("page") == "2" {
			writeJSON(w, githubTagsPayload(GitHubOptions{
				LatestTag:   opts.LatestTag,
				BoundarySHA: opts.BoundarySHA,
				TagSHAs:     opts.TagSHAs,
			}))

			return
		}

		w.Header().Set("Link", `<https://api.github.com/?page=2>; rel="next"`)
		writeJSON(w, githubTagsPayload(GitHubOptions{
			ExtraTags:   opts.ExtraTags,
			BoundarySHA: opts.BoundarySHA,
			TagSHAs:     opts.TagSHAs,
		}))
	}
}

func githubCompareHandler(opts GitHubOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		base, head, _ := strings.Cut(r.PathValue("spec"), "...")

		baseSHA, baseKnown := githubResolveRefSHA(base, opts)
		headSHA, headKnown := githubResolveRefSHA(head, opts)

		if !baseKnown || !headKnown {
			http.Error(w, "not found", http.StatusNotFound)

			return
		}

		ahead, status := githubComparison(opts.Commits, baseSHA, headSHA)
		if status != githubComparisonAhead {
			writeJSON(w, githubComparisonPayload(nil, 0, status))

			return
		}

		slices.Reverse(ahead)

		if opts.PaginateCommits && r.URL.Query().Get("page") != "2" {
			w.Header().Set("Link", `<https://api.github.com/?page=2>; rel="next"`)
			writeJSON(w, githubComparisonPayload(nil, len(ahead), githubComparisonAhead))

			return
		}

		writeJSON(w, githubComparisonPayload(ahead, len(ahead), githubComparisonAhead))
	}
}

func githubResolveRefSHA(ref string, opts GitHubOptions) (string, bool) {
	if ref == opts.LatestTag || slices.Contains(opts.ExtraTags, ref) {
		return opts.BoundarySHA, true
	}

	if ref == githubHeadSHA(opts) || slices.Contains(opts.OffBranchSHAs, ref) {
		return ref, true
	}

	for _, c := range opts.Commits {
		if c.SHA == ref {
			return c.SHA, true
		}
	}

	return "", false
}

func githubComparison(commits []GitHubCommit, baseSHA, headSHA string) ([]GitHubCommit, string) {
	if baseSHA == headSHA {
		return nil, "identical"
	}

	baseIdx := slices.IndexFunc(commits, func(c GitHubCommit) bool { return c.SHA == baseSHA })
	headIdx := slices.IndexFunc(commits, func(c GitHubCommit) bool { return c.SHA == headSHA })

	switch {
	case baseIdx < 0 || headIdx < 0:
		return nil, "diverged"
	case headIdx < baseIdx:
		return slices.Clone(commits[headIdx:baseIdx]), githubComparisonAhead
	default:
		return nil, "behind"
	}
}

func githubComparisonPayload(commits []GitHubCommit, total int, status string) map[string]any {
	return map[string]any{
		keyStatus:       status,
		"ahead_by":      total,
		"total_commits": total,
		keyCommits:      githubCommitsList(commits),
	}
}

func registerGitHubPullsRead(
	mux *http.ServeMux,
	prefix string,
	opts GitHubOptions,
	merged *atomic.Bool,
) {
	mux.HandleFunc("GET "+prefix+"/commits/{sha}/pulls", func(w http.ResponseWriter, r *http.Request) {
		sha := r.PathValue("sha")
		for _, c := range opts.Commits {
			if c.SHA == sha && c.AssociatedPRBody != "" {
				writeJSON(w, []map[string]any{{
					"number":           fakeAssociatedPRID,
					"merged_at":        fakeMergedAtTimestamp,
					"body":             c.AssociatedPRBody,
					"head":             map[string]any{githubKeySHA: sha},
					"merge_commit_sha": sha,
					fakeStateMerged:    true,
				}})

				return
			}
		}

		writeJSON(w, []any{})
	})

	mux.HandleFunc("GET "+prefix+"/pulls", func(w http.ResponseWriter, r *http.Request) {
		state := r.URL.Query().Get("state")
		if state == "closed" && (opts.MergedPendingRelease || merged.Load()) {
			writeJSON(w, []map[string]any{githubMergedPendingPR(opts)})

			return
		}

		if state == fakeStateOpen && opts.MultipleOpenPRs {
			const (
				firstID  = 43
				secondID = 44
			)

			writeJSON(w, []map[string]any{githubPendingPR(opts, firstID), githubPendingPR(opts, secondID)})

			return
		}

		if state == fakeStateOpen && opts.ExistingOpenReleasePRBody != "" {
			writeJSON(w, githubOpenReleasePRs(opts, r.URL.Query().Get("head")))

			return
		}

		writeJSON(w, []any{})
	})
}

func githubOpenReleasePRBranch(opts GitHubOptions) string {
	if opts.ExistingOpenReleasePRBranch != "" {
		return opts.ExistingOpenReleasePRBranch
	}

	return fakeReleaseBranch
}

func githubOpenReleasePRs(opts GitHubOptions, head string) []map[string]any {
	prBranch := githubOpenReleasePRBranch(opts)
	if head != "" && head != opts.Owner+":"+prBranch && head != prBranch {
		return []map[string]any{}
	}

	pr := githubPendingPR(opts, githubFakePRID)
	pr["body"] = opts.ExistingOpenReleasePRBody

	return []map[string]any{pr}
}

func registerGitHubUser(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v3/user", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"login":       fakeBotLogin,
			githubKeyName: fakeBotLogin,
			"email":       "yeet-bot@example.test",
		})
	})
}

func githubTagsPayload(opts GitHubOptions) any {
	tags := make([]map[string]any, 0, 1+len(opts.ExtraTags))

	if opts.LatestTag != "" {
		tags = append(tags, map[string]any{
			githubKeyName:   opts.LatestTag,
			githubKeyCommit: map[string]any{githubKeySHA: githubTagSHA(opts, opts.LatestTag)},
		})
	}

	for _, tag := range opts.ExtraTags {
		tags = append(tags, map[string]any{
			githubKeyName:   tag,
			githubKeyCommit: map[string]any{githubKeySHA: githubTagSHA(opts, tag)},
		})
	}

	if len(tags) == 0 {
		return []any{}
	}

	return tags
}

func githubTagSHA(opts GitHubOptions, tag string) string {
	if commitHash := opts.TagSHAs[tag]; commitHash != "" {
		return commitHash
	}

	return opts.BoundarySHA
}

func githubHeadSHA(opts GitHubOptions) string {
	if opts.BranchHeadSHA != "" {
		return opts.BranchHeadSHA
	}

	if len(opts.Commits) > 0 {
		return opts.Commits[0].SHA
	}

	return fakeBaseSHA
}

func githubCommitDetail(ref string, opts GitHubOptions) map[string]any {
	if ref == opts.LatestTag {
		return map[string]any{githubKeySHA: opts.BoundarySHA}
	}

	if slices.Contains(opts.ExtraTags, ref) {
		return map[string]any{githubKeySHA: opts.BoundarySHA}
	}

	for _, c := range opts.Commits {
		if c.SHA == ref {
			return map[string]any{
				githubKeySHA:    c.SHA,
				githubKeyCommit: map[string]any{githubKeyMessage: c.Message},
				"files":         githubFilesPayload(c.Files),
			}
		}
	}

	return map[string]any{githubKeySHA: ref}
}

func githubFilesPayload(paths []string) []map[string]any {
	out := make([]map[string]any, 0, len(paths))

	for _, path := range paths {
		out = append(out, map[string]any{"filename": path})
	}

	return out
}

func registerGitHubWritePath(
	t *testing.T,
	mux *http.ServeMux,
	prefix string,
	opts GitHubOptions,
	merged, refreshCompleted, reviewersRequested *atomic.Bool,
	autoMergeReads *atomic.Int64,
	publication *githubPublicationAssertions,
	pullRequestExpectations *githubPullRequestExpectations,
) {
	t.Helper()

	registerGitHubGitData(t, mux, prefix, opts, publication)
	registerGitHubContent(mux, prefix, opts)
	registerGitHubPullsWrite(
		t, mux, prefix, opts, merged, refreshCompleted, reviewersRequested, autoMergeReads, pullRequestExpectations,
	)
	registerGitHubLabels(t, mux, prefix, opts, reviewersRequested, publication)
	registerGitHubCollaborators(mux, prefix, opts)

	mux.HandleFunc("GET "+prefix, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"allow_squash_merge": true,
			"allow_rebase_merge": true,
			"allow_merge_commit": true,
		})
	})
}

func registerGitHubGitData(
	t *testing.T,
	mux *http.ServeMux,
	prefix string,
	opts GitHubOptions,
	publication *githubPublicationAssertions,
) {
	t.Helper()

	const fakeTreeSHA = "7472656573686100000000000000000000000000"

	mux.HandleFunc("GET "+prefix+"/git/ref/heads/{branch...}", githubBranchRefHandler(opts))

	mux.HandleFunc("GET "+prefix+"/git/ref/tags/{name}", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})

	mux.HandleFunc("POST "+prefix+"/git/refs", githubCreateRefHandler(publication))

	mux.HandleFunc("PATCH "+prefix+"/git/refs/heads/{branch...}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			githubKeyRef:    "refs/heads/" + r.PathValue("branch"),
			githubKeyObject: map[string]any{githubKeySHA: PushedSHA, githubKeyType: githubKeyCommit},
		})
	})

	mux.HandleFunc("GET "+prefix+"/git/commits/{sha}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			githubKeySHA:   r.PathValue(githubKeySHA),
			contentKeyTree: map[string]any{githubKeySHA: fakeTreeSHA},
			"parents":      []any{},
		})
	})

	mux.HandleFunc("GET "+prefix+"/git/trees/{sha}", githubTreeHandler(t, opts))

	mux.HandleFunc("POST "+prefix+"/git/trees", func(w http.ResponseWriter, r *http.Request) {
		assertGitHubUpdatedFiles(
			t,
			r,
			opts.ExpectedUpdatedFiles,
			opts.ExpectedUpdatedFileGoldens,
			opts.AssertUpdatedFiles,
		)
		writeJSON(w, map[string]any{githubKeySHA: fakeTreeSHA})
	})

	mux.HandleFunc("POST "+prefix+"/git/commits", func(w http.ResponseWriter, r *http.Request) {
		if !expectGitHubFields(t, r, map[string]string{githubKeyMessage: opts.ExpectCommitSubject}) {
			http.Error(w, "unexpected commit message", http.StatusUnprocessableEntity)

			return
		}

		writeJSON(w, map[string]any{
			githubKeySHA:   PushedSHA,
			contentKeyTree: map[string]any{githubKeySHA: fakeTreeSHA},
		})
	})
}

func githubCreateRefHandler(publication *githubPublicationAssertions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Ref string `json:"ref"`
		}

		err := json.UnmarshalRead(r.Body, &request)
		if err != nil {
			http.Error(w, "invalid ref request", http.StatusBadRequest)

			return
		}

		if strings.HasPrefix(request.Ref, "refs/tags/") {
			publication.tagRef.Store(true)
		}

		writeJSON(w, map[string]any{
			githubKeyRef:    "refs/heads/yeet/release-main",
			githubKeyObject: map[string]any{githubKeySHA: fakeBaseSHA, githubKeyType: githubKeyCommit},
		})
	}
}

func assertGitHubUpdatedFiles(
	t *testing.T,
	r *http.Request,
	expected, goldens map[string]string,
	assertFn func(t *testing.T, files map[string]string),
) {
	t.Helper()

	if len(expected) == 0 && len(goldens) == 0 && assertFn == nil {
		return
	}

	var payload struct {
		Tree []struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"tree"`
	}

	err := json.UnmarshalRead(r.Body, &payload)
	if err != nil {
		t.Errorf("fakeprovider/github: decode updated files: %v", err)

		return
	}

	actual := make(map[string]string, len(payload.Tree))
	for _, entry := range payload.Tree {
		actual[entry.Path] = entry.Content
	}

	for path, content := range expected {
		testastic.Equal(t, content, actual[path])
	}

	for path, golden := range goldens {
		testastic.AssertFile(t, golden, actual[path])
	}

	if assertFn != nil {
		assertFn(t, actual)
	}
}

func githubTreeHandler(t *testing.T, opts GitHubOptions) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, r *http.Request) {
		recursive := r.URL.Query().Get("recursive")
		if opts.TruncateRecursiveTree && recursive == "1" {
			writeJSON(w, map[string]any{
				githubKeySHA:       r.PathValue(githubKeySHA),
				contentKeyTree:     []any{},
				githubKeyTruncated: true,
			})

			return
		}

		if opts.TruncateRecursiveTree {
			testastic.Equal(t, "", recursive)
		} else {
			testastic.Equal(t, "1", recursive)
		}

		paths := []string{githubChangelog}
		for path := range opts.Files {
			if path != githubChangelog {
				paths = append(paths, path)
			}
		}

		slices.Sort(paths)

		entries := make([]map[string]any, 0, len(paths))
		for _, path := range paths {
			entries = append(entries, map[string]any{
				contentKeyPath: path,
				"mode":         "100644",
				githubKeyType:  "blob",
				githubKeySHA:   "626c6f6273686100000000000000000000000000",
			})
		}

		writeJSON(w, map[string]any{
			githubKeySHA:       r.PathValue(githubKeySHA),
			contentKeyTree:     entries,
			githubKeyTruncated: false,
		})
	}
}

func githubBranchRefHandler(opts GitHubOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if opts.ReleaseBranchMissing && r.PathValue("branch") == fakeReleaseBranch {
			http.Error(w, "not found", http.StatusNotFound)

			return
		}

		writeJSON(w, map[string]any{
			githubKeyRef:    "refs/heads/" + r.PathValue("branch"),
			githubKeyObject: map[string]any{githubKeySHA: fakeBaseSHA, githubKeyType: githubKeyCommit},
		})
	}
}

func registerGitHubContent(mux *http.ServeMux, prefix string, opts GitHubOptions) {
	mux.HandleFunc("GET "+prefix+"/contents/{path...}", func(w http.ResponseWriter, r *http.Request) {
		path := r.PathValue(contentKeyPath)

		if content, ok := opts.Files[path]; ok {
			writeJSON(w, githubFileContent(path, content))

			return
		}

		if path == githubChangelog {
			writeJSON(w, githubFileContent(githubChangelog, "## Changelog\n\n## [v1.1.0]\n\n* feat: add a thing\n"))

			return
		}

		http.Error(w, "not found", http.StatusNotFound)
	})
}

func githubFileContent(path, raw string) map[string]any {
	return map[string]any{
		githubKeyName:  path,
		contentKeyPath: path,
		githubKeyType:  "file",
		"encoding":     "base64",
		"content":      base64.StdEncoding.EncodeToString([]byte(raw)),
		githubKeySHA:   "626c6f6273686100000000000000000000000000",
	}
}

func registerGitHubPullsWrite(
	t *testing.T,
	mux *http.ServeMux,
	prefix string,
	opts GitHubOptions,
	merged, refreshCompleted, reviewersRequested *atomic.Bool,
	autoMergeReads *atomic.Int64,
	pullRequestExpectations *githubPullRequestExpectations,
) {
	t.Helper()

	mux.HandleFunc(
		"POST "+prefix+"/pulls",
		githubRejectLongPRBody(githubCreatePullRequestHandler(t, opts, pullRequestExpectations)),
	)

	mux.HandleFunc("PATCH "+prefix+"/pulls/{number}", func(w http.ResponseWriter, r *http.Request) {
		if !expectGitHubPullRequest(t, r, opts) {
			http.Error(w, "unexpected pull request", http.StatusUnprocessableEntity)

			return
		}

		if opts.AutoMergeCanceledAfterRefresh {
			refreshCompleted.Store(true)
		}

		responseOpts := opts
		if refreshCompleted.Load() {
			responseOpts.AutoMergeAlreadyEnabled = false
		}

		writeJSON(w, githubFakePR(responseOpts))
	})

	mux.HandleFunc(
		"GET "+prefix+"/pulls/{number}",
		githubPullRequestHandler(opts, merged, refreshCompleted, autoMergeReads),
	)

	mux.HandleFunc("GET "+prefix+"/pulls/{number}/files", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, []any{})
	})

	mux.HandleFunc("PUT "+prefix+"/pulls/{number}/merge", githubMergeHandler(opts, merged))

	mux.HandleFunc(
		"POST "+prefix+"/pulls/{number}/requested_reviewers",
		githubRequestReviewersHandler(opts, reviewersRequested),
	)
}

func githubMergeHandler(opts GitHubOptions, merged *atomic.Bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			SHA string `json:"sha"`
		}

		err := json.UnmarshalRead(r.Body, &request)
		if err != nil {
			http.Error(w, "invalid merge request", http.StatusBadRequest)

			return
		}

		if request.SHA != opts.HeadReplacement.current() {
			writeContentJSON(w, http.StatusConflict, map[string]any{
				githubKeyMessage: "Head branch was modified. Review and try the merge again.",
			})

			return
		}

		merged.Store(true)
		writeJSON(w, map[string]any{fakeStateMerged: true, githubKeySHA: fakeMergeSHA})
	}
}

// GitHub rejects long bodies only on create. Updates are never rejected and silently keep the old
// body above 262144 UTF-8 bytes, which a body within the character limit cannot reach.
func githubRejectLongPRBody(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "invalid pull request", http.StatusBadRequest)

			return
		}

		var payload struct {
			Body string `json:"body"`
		}

		err = json.Unmarshal(raw, &payload)
		if err != nil {
			http.Error(w, "invalid pull request", http.StatusBadRequest)

			return
		}

		if utf8.RuneCountInString(payload.Body) > githubMaxPRBodyLength {
			message := "body is too long (maximum is " + strconv.Itoa(githubMaxPRBodyLength) + " characters)"
			http.Error(w, message, http.StatusUnprocessableEntity)

			return
		}

		r.Body = io.NopCloser(bytes.NewReader(raw))
		next(w, r)
	}
}

func githubPullRequestHandler(
	opts GitHubOptions,
	merged *atomic.Bool,
	refreshCompleted *atomic.Bool,
	autoMergeReads *atomic.Int64,
) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if opts.MergedPendingRelease || merged.Load() {
			writeJSON(w, githubMergedPendingPR(opts))

			return
		}

		prOpts := opts
		if opts.AutoMergeCanceledAfterRefresh && refreshCompleted.Load() {
			prOpts.AutoMergeAlreadyEnabled = false
		}

		pr := githubFakePR(prOpts)
		readIndex := int(autoMergeReads.Add(1) - 1)

		if readIndex < len(opts.ExpectedCreatedPullRequests) {
			head, ok := pr["head"].(map[string]any)
			if ok {
				head[githubKeyRef] = opts.ExpectedCreatedPullRequests[readIndex].Head
			}
		}

		if opts.MergeBlocked {
			pr["draft"] = true
		}

		writeJSON(w, pr)
	}
}

func githubCreatePullRequestHandler(
	t *testing.T,
	opts GitHubOptions,
	pullRequestExpectations *githubPullRequestExpectations,
) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, r *http.Request) {
		if pullRequestExpectations != nil {
			expectation, matched := pullRequestExpectations.matchCreate(r)
			if !matched {
				http.Error(w, "unexpected pull request", http.StatusUnprocessableEntity)

				return
			}

			if expectation.StatusCode != 0 {
				http.Error(w, "injected pull request failure", expectation.StatusCode)

				return
			}
		} else if !expectGitHubPullRequest(t, r, opts) {
			http.Error(w, "unexpected pull request", http.StatusUnprocessableEntity)

			return
		}

		writeJSON(w, githubFakePR(opts))
	}
}

func githubRequestReviewersHandler(opts GitHubOptions, reviewersRequested *atomic.Bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Reviewers []string `json:"reviewers"`
		}

		err := json.UnmarshalRead(r.Body, &request)
		if err != nil {
			http.Error(w, "invalid reviewer request", http.StatusBadRequest)

			return
		}

		for _, reviewer := range request.Reviewers {
			if !opts.Collaborators[reviewer] {
				http.Error(w, "reviewer is not a collaborator", http.StatusUnprocessableEntity)

				return
			}
		}

		reviewersRequested.Store(true)
		writeJSON(w, githubFakePR(opts))
	}
}

func expectGitHubPullRequest(t *testing.T, r *http.Request, opts GitHubOptions) bool {
	t.Helper()

	if opts.ExpectPRTitle == "" && opts.ExpectPRBodyFile == "" {
		return true
	}

	var payload map[string]any

	err := json.UnmarshalRead(r.Body, &payload)
	if err != nil {
		t.Errorf("fakeprovider/github: decode %s %s: %v", r.Method, r.URL.Path, err)

		return false
	}

	matched := true

	if opts.ExpectPRTitle != "" {
		if title, _ := payload["title"].(string); title != opts.ExpectPRTitle {
			t.Errorf("fakeprovider/github: title = %q, want %q", title, opts.ExpectPRTitle)

			matched = false
		}
	}

	if opts.ExpectPRBodyFile != "" {
		body, _ := payload["body"].(string)
		testastic.AssertFile(t, opts.ExpectPRBodyFile, body)
	}

	return matched
}

func expectGitHubFields(t *testing.T, r *http.Request, expected map[string]string) bool {
	t.Helper()

	wanted := map[string]string{}

	for field, value := range expected {
		if value != "" {
			wanted[field] = value
		}
	}

	if len(wanted) == 0 {
		return true
	}

	var payload map[string]any

	err := json.UnmarshalRead(r.Body, &payload)
	if err != nil {
		t.Errorf("fakeprovider/github: decode %s %s: %v", r.Method, r.URL.Path, err)

		return false
	}

	matched := true

	for field, want := range wanted {
		if actual, _ := payload[field].(string); actual != want {
			t.Errorf("fakeprovider/github: %s = %q, want %q", field, actual, want)

			matched = false
		}
	}

	return matched
}

func registerGitHubCollaborators(mux *http.ServeMux, prefix string, opts GitHubOptions) {
	mux.HandleFunc("GET "+prefix+"/collaborators/{username}", func(w http.ResponseWriter, r *http.Request) {
		if !opts.Collaborators[r.PathValue("username")] {
			http.Error(w, "not found", http.StatusNotFound)

			return
		}

		w.WriteHeader(http.StatusNoContent)
	})
}

func registerGitHubLabels(
	t *testing.T,
	mux *http.ServeMux,
	prefix string,
	opts GitHubOptions,
	reviewersRequested *atomic.Bool,
	publication *githubPublicationAssertions,
) {
	t.Helper()

	labels := newLabelRegistry(opts.ExistingLabels)

	if opts.MergedPendingRelease || opts.ExistingOpenReleasePRBody != "" {
		_ = labels.create(fakePendingReleaseTag)
		_ = labels.create("autorelease: tagged")
	}

	mux.HandleFunc("GET "+prefix+"/labels/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue(githubKeyName)

		if !labels.exists(name) {
			http.Error(w, "not found", http.StatusNotFound)

			return
		}

		writeJSON(w, map[string]any{githubKeyName: name})
	})

	mux.HandleFunc("POST "+prefix+"/labels", func(w http.ResponseWriter, r *http.Request) {
		name := readJSONString(t, r, githubKeyName)
		if !labels.create(name) {
			t.Errorf("fakeprovider/github: recreated existing label %q", name)
			http.Error(w, "label already exists", http.StatusUnprocessableEntity)

			return
		}

		writeJSON(w, map[string]any{githubKeyName: name})
	})

	mux.HandleFunc(
		"POST "+prefix+"/issues/{number}/labels",
		githubAddLabelsHandler(t, opts, reviewersRequested, publication),
	)

	mux.HandleFunc("DELETE "+prefix+"/issues/{number}/labels/{name}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func githubAddLabelsHandler(
	t *testing.T,
	opts GitHubOptions,
	reviewersRequested *atomic.Bool,
	publication *githubPublicationAssertions,
) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, r *http.Request) {
		if len(opts.Collaborators) > 0 && !reviewersRequested.Load() {
			http.Error(w, "reviewers were not requested", http.StatusConflict)

			return
		}

		isTagged := githubLabelsContainTagged(t, r)
		if opts.ForbidPublication && isTagged {
			t.Errorf("fakeprovider/github: tagged lifecycle label forbidden: %s %s", r.Method, r.URL.Path)
			http.Error(w, "publication rejected", http.StatusInternalServerError)

			return
		}

		if opts.AssertPublication && isTagged {
			publication.tagged.Store(true)
		}

		writeJSON(w, []any{})
	}
}

func githubLabelsContainTagged(t *testing.T, r *http.Request) bool {
	t.Helper()

	var labels []string

	err := json.UnmarshalRead(r.Body, &labels)
	testastic.NoError(t, err)

	return slices.Contains(labels, "autorelease: tagged")
}

const githubReleaseManifest = "<!-- yeet-release-manifest\n" +
	`{"base_branch":"main","targets":[{"id":"default","type":"path","tag":"v1.1.0","changelog_file":"CHANGELOG.md"}]}` +
	"\n-->"

func githubMergedPendingPR(opts GitHubOptions) map[string]any {
	pr := githubFakePR(opts)
	pr["state"] = "closed"
	pr["merged"] = true
	pr["merged_at"] = fakeMergedAtTimestamp

	mergeCommitSHA := opts.MergedPendingReleaseSHA
	if mergeCommitSHA == "" {
		mergeCommitSHA = opts.BranchHeadSHA
	}

	pr["merge_commit_sha"] = mergeCommitSHA

	body := opts.MergedPendingReleaseBody
	if body == "" {
		body = "## ٩(^ᴗ^)۶ release created\n\n" + githubReleaseManifest + "\n\n* feat: add a thing\n"
	}

	pr["body"] = body
	if opts.UnlabeledMergedRelease {
		pr["labels"] = []map[string]any{}
	} else {
		pr["labels"] = []map[string]any{
			{githubKeyName: fakePendingReleaseTag},
		}
	}

	return pr
}

func githubFakePR(opts GitHubOptions) map[string]any {
	return githubPendingPR(opts, githubFakePRID)
}

func githubPendingPR(opts GitHubOptions, number int) map[string]any {
	mergeableState := "clean"
	if opts.PendingChecks {
		mergeableState = "blocked"
	}

	pr := map[string]any{
		"number":          number,
		"node_id":         "PR_fake42",
		"state":           fakeStateOpen,
		"draft":           false,
		fakeStateMerged:   false,
		"mergeable_state": mergeableState,
		githubKeyHTMLURL:  "https://example.test/pulls/" + strconv.Itoa(number),
		"head": map[string]any{
			githubKeyRef: githubOpenReleasePRBranch(opts),
			githubKeySHA: opts.HeadReplacement.reported(),
			"repo": map[string]any{
				"full_name": opts.Owner + "/" + opts.Repo,
			},
		},
		"base":   map[string]any{githubKeyRef: fakeBaseBranch},
		"labels": []map[string]any{{githubKeyName: fakePendingReleaseTag}},
	}

	if opts.UnlabeledOpenReleasePR {
		pr["labels"] = []map[string]any{}
	}

	if opts.AutoMergeAlreadyEnabled {
		pr["auto_merge"] = map[string]any{
			"enabled_by":   map[string]any{"login": fakeBotLogin},
			"merge_method": "squash",
		}
	}

	return pr
}

func githubCommitsList(commits []GitHubCommit) []map[string]any {
	out := make([]map[string]any, 0, len(commits))

	for _, c := range commits {
		out = append(out, map[string]any{
			githubKeySHA: c.SHA,
			githubKeyCommit: map[string]any{
				githubKeyMessage: c.Message,
			},
		})
	}

	return out
}
