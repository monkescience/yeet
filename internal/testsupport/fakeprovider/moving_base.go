package fakeprovider

import (
	"encoding/json/v2"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	movingBasePushedSHA  = "7075736865647368610000000000000000000000"
	movingBaseReleaseSHA = "6e6577636f6d6d69747368610000000000000000"
	movingBaseTreeSHA    = "7472656573686100000000000000000000000000"
)

type MovingBase struct {
	mu          sync.Mutex
	commits     map[string]movingBaseCommit
	head        string
	releaseTip  string
	pendingTree map[string]string
}

type movingBaseCommit struct {
	parent string
	files  map[string]string
}

func NewMovingBase(plannedSHA string, planned, pushed map[string]string) *MovingBase {
	return &MovingBase{
		commits: map[string]movingBaseCommit{
			plannedSHA:          {files: planned},
			movingBasePushedSHA: {parent: plannedSHA, files: pushed},
		},
		head:       plannedSHA,
		releaseTip: fakeHeadSHA,
	}
}

func (b *MovingBase) ReleaseParent() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.commits[movingBaseReleaseSHA].parent
}

func (b *MovingBase) MergedFile(t *testing.T, path string) string {
	t.Helper()

	b.mu.Lock()
	defer b.mu.Unlock()

	release, exists := b.commits[movingBaseReleaseSHA]
	if !exists || b.head != movingBasePushedSHA {
		t.Errorf("fakeprovider/moving base: release commit written: %t, base head: %s", exists, b.head)

		return ""
	}

	base := strings.Split(b.commits[release.parent].files[path], "\n")
	ours := strings.Split(b.commits[b.head].files[path], "\n")
	theirs := strings.Split(release.files[path], "\n")

	if len(base) != len(ours) || len(base) != len(theirs) {
		t.Errorf("fakeprovider/moving base: %s changed its line count", path)

		return ""
	}

	merged := slices.Clone(ours)

	for index, line := range theirs {
		if line == base[index] {
			continue
		}

		if ours[index] != base[index] && ours[index] != line {
			t.Errorf("fakeprovider/moving base: %s conflicts on line %d", path, index+1)
		}

		merged[index] = line
	}

	return strings.Join(merged, "\n")
}

func (b *MovingBase) GitHub(t *testing.T, next http.Handler) http.Handler {
	t.Helper()

	return b.handler(next, func(w http.ResponseWriter, r *http.Request) bool {
		path := r.URL.Path

		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/commits/heads/"+fakeBaseBranch):
			writeJSON(w, map[string]any{githubKeySHA: b.readHead()})
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/git/ref/heads/"+fakeBaseBranch):
			writeGitHubContentRef(w, fakeBaseBranch, b.readHead())
		case r.Method == http.MethodGet && strings.Contains(path, "/git/commits/"):
			sha := path[strings.LastIndex(path, "/")+1:]
			writeJSON(w, map[string]any{githubKeySHA: sha, contentKeyTree: map[string]any{githubKeySHA: sha}})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/git/trees"):
			b.createGitHubTree(t, w, r)
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/git/commits"):
			b.createGitHubCommit(t, w, r)
		default:
			return false
		}

		return true
	})
}

func (b *MovingBase) GitLab(t *testing.T, next http.Handler) http.Handler {
	t.Helper()

	return b.handler(next, func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/repository/branches/"+fakeBaseBranch):
			writeJSON(w, map[string]any{
				gitlabKeyName:   fakeBaseBranch,
				gitlabKeyCommit: map[string]any{gitlabKeyID: b.readHead()},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/repository/commits"):
			b.createGitLabCommit(t, w, r)
		default:
			return false
		}

		return true
	})
}

func (b *MovingBase) Azure(t *testing.T, next http.Handler) http.Handler {
	t.Helper()

	return b.handler(next, func(w http.ResponseWriter, r *http.Request) bool {
		filter := r.URL.Query().Get("filter")

		switch {
		case r.Method == http.MethodGet && filter == "heads/"+fakeBaseBranch:
			writeMovingBaseAzureRef(w, fakeBaseBranch, b.readHead())
		case r.Method == http.MethodGet && filter == "heads/"+fakeReleaseBranch:
			writeMovingBaseAzureRef(w, fakeReleaseBranch, b.releaseTip)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/refs"):
			b.updateAzureRef(t, w, r)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pushes"):
			b.pushAzureCommit(t, w, r)
		default:
			return false
		}

		return true
	})
}

func (b *MovingBase) handler(
	next http.Handler,
	handle func(w http.ResponseWriter, r *http.Request) bool,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !b.handleLocked(w, r, handle) {
			next.ServeHTTP(w, r)
		}
	})
}

func (b *MovingBase) handleLocked(
	w http.ResponseWriter,
	r *http.Request,
	handle func(w http.ResponseWriter, r *http.Request) bool,
) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	return handle(w, r)
}

func (b *MovingBase) readHead() string {
	head := b.head
	b.head = movingBasePushedSHA

	return head
}

func (b *MovingBase) commitRelease(parent string, changes map[string]string) {
	files := maps.Clone(b.commits[parent].files)
	maps.Copy(files, changes)
	b.commits[movingBaseReleaseSHA] = movingBaseCommit{parent: parent, files: files}
}

func (b *MovingBase) createGitHubTree(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	var request struct {
		BaseTree string `json:"base_tree"`
		Tree     []struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"tree"`
	}

	if !decodeMovingBaseRequest(t, w, r, &request) {
		return
	}

	b.pendingTree = maps.Clone(b.commits[request.BaseTree].files)
	for _, entry := range request.Tree {
		b.pendingTree[entry.Path] = entry.Content
	}

	writeJSON(w, map[string]any{githubKeySHA: movingBaseTreeSHA})
}

func (b *MovingBase) createGitHubCommit(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	var request struct {
		Parents []string `json:"parents"`
	}

	if !decodeMovingBaseRequest(t, w, r, &request) {
		return
	}

	if len(request.Parents) != 1 {
		http.Error(w, "the release commit has one parent", http.StatusUnprocessableEntity)

		return
	}

	b.commitRelease(request.Parents[0], b.pendingTree)
	writeJSON(w, map[string]any{githubKeySHA: movingBaseReleaseSHA})
}

func (b *MovingBase) createGitLabCommit(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	var request struct {
		StartBranch string `json:"start_branch"`
		StartSHA    string `json:"start_sha"`
		Actions     []struct {
			FilePath string `json:"file_path"`
			Content  string `json:"content"`
		} `json:"actions"`
	}

	if !decodeMovingBaseRequest(t, w, r, &request) {
		return
	}

	parent := request.StartSHA
	if request.StartBranch == fakeBaseBranch {
		parent = b.head
	}

	if (request.StartBranch == "") == (request.StartSHA == "") {
		http.Error(w, "start_branch and start_sha are mutually exclusive", http.StatusBadRequest)

		return
	}

	changes := make(map[string]string, len(request.Actions))
	for _, action := range request.Actions {
		changes[action.FilePath] = action.Content
	}

	b.commitRelease(parent, changes)
	writeJSON(w, map[string]any{gitlabKeyID: movingBaseReleaseSHA})
}

func (b *MovingBase) updateAzureRef(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	var request []struct {
		Name        string `json:"name"`
		OldObjectID string `json:"oldObjectId"`
		NewObjectID string `json:"newObjectId"`
	}

	if !decodeMovingBaseRequest(t, w, r, &request) {
		return
	}

	if len(request) != 1 || request[0].OldObjectID != b.releaseTip {
		http.Error(w, "stale ref update", http.StatusConflict)

		return
	}

	b.releaseTip = request[0].NewObjectID

	writeJSON(w, map[string]any{
		azureKeyCount: 1,
		azureKeyValue: []map[string]any{{
			gitlabKeyName:    request[0].Name,
			azureKeyObjectID: b.releaseTip,
			azureKeySuccess:  true,
		}},
	})
}

func (b *MovingBase) pushAzureCommit(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	var push azurePushRequest

	if !decodeMovingBaseRequest(t, w, r, &push) {
		return
	}

	if len(push.RefUpdates) != 1 || len(push.Commits) != 1 || push.RefUpdates[0].OldObjectID != b.releaseTip {
		http.Error(w, "stale push", http.StatusConflict)

		return
	}

	changes := make(map[string]string, len(push.Commits[0].Changes))
	for _, change := range push.Commits[0].Changes {
		changes[strings.TrimPrefix(change.Item.Path, "/")] = change.NewContent.Content
	}

	b.commitRelease(b.releaseTip, changes)
	b.releaseTip = movingBaseReleaseSHA

	writeJSON(w, map[string]any{azureKeyPushID: 1, keyCommits: []any{}})
}

func writeMovingBaseAzureRef(w http.ResponseWriter, branch, sha string) {
	writeJSON(w, map[string]any{
		azureKeyCount: 1,
		azureKeyValue: []map[string]any{{gitlabKeyName: "refs/heads/" + branch, azureKeyObjectID: sha}},
	})
}

func decodeMovingBaseRequest(t *testing.T, w http.ResponseWriter, r *http.Request, value any) bool {
	t.Helper()

	err := json.UnmarshalRead(r.Body, value)
	if err != nil {
		t.Errorf("fakeprovider/moving base: decode %s %s: %v", r.Method, r.URL.Path, err)
		http.Error(w, "invalid request", http.StatusBadRequest)

		return false
	}

	return true
}
