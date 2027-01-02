// Package githubtest is an in-memory fake of the GitHub REST endpoints
// okf-operator calls, for tests.
package githubtest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TokenRequest is one recorded POST /app/installations/{id}/access_tokens.
type TokenRequest struct {
	InstallationID string
	Auth           string
	Body           map[string]any
}

// Fake serves the GitHub endpoints. Configure the exported maps before use.
type Fake struct {
	*httptest.Server

	// InstallationToken is returned by every access_tokens request.
	InstallationToken string

	// AppSlug is returned by GET /app.
	AppSlug string

	// FailStatus makes requests to a URL path answer with that status.
	// A key "METHOD /path" matches only that method.
	FailStatus map[string]int

	// EchoAuth makes FailStatus answers quote the request's Authorization
	// header, like a misbehaving proxy, to test redaction.
	EchoAuth bool

	// TruncateTrees makes tree responses report truncated: true.
	TruncateTrees bool

	// HoldUpdateBranch makes update-branch answer 202 without moving the
	// branch, like a background task that never finishes.
	HoldUpdateBranch bool

	mu            sync.Mutex
	hook          func(r *http.Request)
	tokenRequests []TokenRequest
	auths         []string
	requests      []string
	git           map[string]*gitRepo // "owner/name" -> objects, refs, pulls
	pullSeq       int
	repos         map[string][2]string  // "owner/name" -> default branch, head SHA
	compares      map[string][]byte     // "owner/name base...head" -> body
	commitPulls   map[string][]byte     // "owner/name sha" -> body
	commits       map[string]bool       // "owner/name@sha" -> exists
	pulls         map[string]Pull       // "owner/name#n" -> pull request
	pullFiles     map[string][]PullFile // "owner/name#n" -> changed files
	reviews       map[string][]Review   // "owner/name#n" -> posted reviews
	listed        map[string][]StoredReview

	updateBranches []UpdateBranch
	inst           Installation
}

// Installation is the App's installation on one account and the repositories
// GET /installation/repositories lists.
type Installation struct {
	Owner string
	// User makes the account a user: the organization lookup answers 404.
	User  bool
	Repos []InstallationRepo
	// PageSize caps the page size a request asks for; zero does not.
	PageSize int
	// TotalCount overrides total_count; nil is the number of Repos.
	TotalCount *int
	// FailPage is the page that answers 502; zero is none.
	FailPage int
}

// InstallationRepo is one listed repository.
type InstallationRepo struct {
	ID         int64          `json:"id"`
	FullName   string         `json:"full_name"`
	Topics     []string       `json:"topics"`
	Properties map[string]any `json:"custom_properties"`
	Archived   bool           `json:"archived"`
	Disabled   bool           `json:"disabled"`
}

// SetInstallation sets the App's installation. A repository without an ID gets
// its position.
func (f *Fake) SetInstallation(in Installation) {
	in.Repos = append([]InstallationRepo(nil), in.Repos...)
	for i := range in.Repos {
		if in.Repos[i].ID == 0 {
			in.Repos[i].ID = int64(i + 1)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inst = in
}

// accountInstallation answers the installation lookup of an organization or a
// user.
func (f *Fake) accountInstallation(user bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		in := f.inst
		f.mu.Unlock()
		if in.Owner == "" || in.User != user || !strings.EqualFold(in.Owner, r.PathValue("owner")) {
			NotFound(w)
			return
		}
		f.installation(w, r)
	}
}

func (f *Fake) installationRepos(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	in := f.inst
	f.mu.Unlock()
	if n, _ := strconv.Atoi(r.URL.Query().Get("page")); in.FailPage > 0 && max(n, 1) == in.FailPage {
		WriteJSON(w, http.StatusBadGateway, map[string]string{"message": "Bad Gateway"})
		return
	}
	total := len(in.Repos)
	if in.TotalCount != nil {
		total = *in.TotalCount
	}
	WriteJSON(w, http.StatusOK, map[string]any{"total_count": total, "repositories": page(f, w, r, in.Repos, in.PageSize)})
}

// Review is one recorded POST /repos/{repo}/pulls/{n}/reviews.
type Review struct {
	CommitID string `json:"commit_id"`
	Body     string `json:"body"`
	Event    string `json:"event"`
	Auth     string `json:"-"`
}

// StoredReview is a review of a pull request as GET .../reviews lists it.
type StoredReview struct {
	ID       int64
	State    string // APPROVED, DISMISSED, ...
	CommitID string
	User     string
}

// AddReview stores a review of pull request n of repo for the list endpoint.
func (f *Fake) AddReview(repo string, n int, r StoredReview) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := repo + "#" + strconv.Itoa(n)
	f.listed[k] = append(f.listed[k], r)
}

// ListedReviews returns the reviews stored with AddReview, with their current state.
func (f *Fake) ListedReviews(repo string, n int) []StoredReview {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]StoredReview(nil), f.listed[repo+"#"+strconv.Itoa(n)]...)
}

func (f *Fake) listReviews(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	out := []map[string]any{}
	for _, rv := range f.listed[pullKey(r)] {
		out = append(out, map[string]any{"id": rv.ID, "state": rv.State, "commit_id": rv.CommitID, "user": map[string]any{"login": rv.User}})
	}
	f.mu.Unlock()
	WriteJSON(w, http.StatusOK, out)
}

// dismissReview marks a stored review DISMISSED, as PUT .../dismissals does.
func (f *Fake) dismissReview(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f.mu.Lock()
	defer f.mu.Unlock()
	rvs := f.listed[pullKey(r)]
	for i := range rvs {
		if rvs[i].ID == id {
			rvs[i].State = "DISMISSED"
			WriteJSON(w, http.StatusOK, map[string]any{"id": id, "state": "DISMISSED"})
			return
		}
	}
	NotFound(w)
}

// Reviews returns the reviews posted on pull request number n of repo.
func (f *Fake) Reviews(repo string, n int) []Review {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Review(nil), f.reviews[repo+"#"+strconv.Itoa(n)]...)
}

// Pull is the part of a pull request the fake serves.
type Pull struct {
	Head    string // head commit SHA
	BaseRef string // base branch name
	// ChangedFiles is the PR's changed_files count. Zero means the number of
	// files set with SetPullFiles.
	ChangedFiles int
	// MergeStates are the mergeable_state values successive reads of the pull
	// request answer; the last one repeats. Empty answers no state.
	MergeStates []string
}

// PullFile is one entry of GET /repos/{repo}/pulls/{n}/files.
type PullFile struct {
	Filename         string `json:"filename"`
	Status           string `json:"status"`
	Additions        int    `json:"additions"`
	Deletions        int    `json:"deletions"`
	PreviousFilename string `json:"previous_filename,omitempty"`
}

// SetCommit declares that sha exists in repo, so the SHA media type commit
// endpoint answers it.
func (f *Fake) SetCommit(repo, sha string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commits[repo+"@"+sha] = true
}

// SetPull stores pull request number n of repo.
func (f *Fake) SetPull(repo string, n int, p Pull) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls[repo+"#"+strconv.Itoa(n)] = p
}

// SetPullFiles stores the changed files of pull request number n of repo.
func (f *Fake) SetPullFiles(repo string, n int, files []PullFile) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pullFiles[repo+"#"+strconv.Itoa(n)] = files
}

// SetRepo declares a repo with its default branch and the SHA at its head.
func (f *Fake) SetRepo(repo, defaultBranch, head string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repos[repo] = [2]string{defaultBranch, head}
}

// SetCompare stores the response body of GET /repos/{repo}/compare/{base}...{head}.
func (f *Fake) SetCompare(repo, base, head string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.compares[repo+" "+base+"..."+head] = body
}

// SetCommitPulls stores the response body of GET /repos/{repo}/commits/{sha}/pulls.
// A commit without one answers an empty list.
func (f *Fake) SetCommitPulls(repo, sha string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commitPulls[repo+" "+sha] = body
}

// New starts a fake and closes it when the test ends. Its URL ends in "/",
// ready for GITHUB_API_URL.
func New(t testing.TB) *Fake {
	t.Helper()
	f := &Fake{
		InstallationToken: "ghs_fakeInstallationToken0123456789",
		AppSlug:           "okf-writer",
		FailStatus:        map[string]int{},
		git:               map[string]*gitRepo{},
		repos:             map[string][2]string{},
		compares:          map[string][]byte{},
		commitPulls:       map[string][]byte{},
		commits:           map[string]bool{},
		pulls:             map[string]Pull{},
		pullFiles:         map[string][]PullFile{},
		reviews:           map[string][]Review{},
		listed:            map[string][]StoredReview{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/{owner}/{repo}/installation", f.installation)
	mux.HandleFunc("GET /orgs/{owner}/installation", f.accountInstallation(false))
	mux.HandleFunc("GET /users/{owner}/installation", f.accountInstallation(true))
	mux.HandleFunc("GET /installation/repositories", f.installationRepos)
	mux.HandleFunc("GET /app", f.app)
	mux.HandleFunc("POST /app/installations/{id}/access_tokens", f.accessToken)
	mux.HandleFunc("GET /repos/{owner}/{repo}/contents/{path...}", f.contents)
	mux.HandleFunc("PUT /repos/{owner}/{repo}/contents/{path...}", f.putContents)
	mux.HandleFunc("POST /repos/{owner}/{repo}/git/blobs", f.createBlob)
	mux.HandleFunc("POST /repos/{owner}/{repo}/git/trees", f.createTree)
	mux.HandleFunc("GET /repos/{owner}/{repo}/git/trees/{sha}", f.getTree)
	mux.HandleFunc("POST /repos/{owner}/{repo}/git/commits", f.createCommit)
	mux.HandleFunc("GET /repos/{owner}/{repo}/git/commits/{sha}", f.getCommit)
	mux.HandleFunc("GET /repos/{owner}/{repo}/git/ref/{ref...}", f.getRef)
	mux.HandleFunc("POST /repos/{owner}/{repo}/git/refs", f.createRef)
	mux.HandleFunc("PATCH /repos/{owner}/{repo}/git/refs/{ref...}", f.updateRef)
	mux.HandleFunc("GET /repos/{owner}/{repo}/pulls", f.listPulls)
	mux.HandleFunc("POST /repos/{owner}/{repo}/pulls", f.createPull)
	mux.HandleFunc("PATCH /repos/{owner}/{repo}/pulls/{number}", f.editPull)
	mux.HandleFunc("GET /repos/{owner}/{repo}", f.repo)
	mux.HandleFunc("GET /repos/{owner}/{repo}/commits/{ref}", f.commit)
	mux.HandleFunc("GET /repos/{owner}/{repo}/compare/{basehead}", f.compare)
	mux.HandleFunc("GET /repos/{owner}/{repo}/commits/{sha}/pulls", f.commitPullRequests)
	mux.HandleFunc("GET /repos/{owner}/{repo}/pulls/{n}", f.pull)
	mux.HandleFunc("PUT /repos/{owner}/{repo}/pulls/{n}/update-branch", f.updateBranch)
	mux.HandleFunc("GET /repos/{owner}/{repo}/pulls/{n}/files", f.listPullFiles)
	mux.HandleFunc("POST /repos/{owner}/{repo}/pulls/{n}/reviews", f.createReview)
	mux.HandleFunc("GET /repos/{owner}/{repo}/pulls/{n}/reviews", f.listReviews)
	mux.HandleFunc("PUT /repos/{owner}/{repo}/pulls/{n}/reviews/{id}/dismissals", f.dismissReview)
	f.Server = httptest.NewServer(f.record(mux))
	t.Cleanup(f.Close)
	return f
}

// APIURL is the base URL to pass as GITHUB_API_URL.
func (f *Fake) APIURL() string { return f.URL + "/" }

// TokenRequests returns the recorded installation token requests.
func (f *Fake) TokenRequests() []TokenRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]TokenRequest(nil), f.tokenRequests...)
}

// Auths returns the Authorization header of every request, in order.
func (f *Fake) Auths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auths...)
}

// SetHook makes hook run before each request is served, outside the lock,
// so it may call the fake's setters.
func (f *Fake) SetHook(hook func(r *http.Request)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hook = hook
}

// Requests returns "METHOD /path" of every request, in order.
func (f *Fake) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

// Writes returns the requests that are not GET, in order.
func (f *Fake) Writes() []string {
	var out []string
	for _, r := range f.Requests() {
		if !strings.HasPrefix(r, "GET ") {
			out = append(out, r)
		}
	}
	return out
}

func (f *Fake) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		hook := f.hook
		f.mu.Unlock()
		if hook != nil {
			hook(r)
		}
		f.mu.Lock()
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		status := f.FailStatus[r.Method+" "+r.URL.Path]
		if status == 0 {
			status = f.FailStatus[r.URL.Path]
		}
		f.mu.Unlock()
		if status != 0 {
			msg := http.StatusText(status)
			if f.EchoAuth {
				msg += " (auth: " + r.Header.Get("Authorization") + ")"
			}
			WriteJSON(w, status, map[string]string{"message": msg})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (f *Fake) installation(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey") {
		NotFound(w)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"id": 42})
}

func (f *Fake) app(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey") {
		WriteJSON(w, http.StatusUnauthorized, map[string]string{"message": "A JSON web token could not be decoded"})
		return
	}
	f.mu.Lock()
	slug := f.AppSlug
	f.mu.Unlock()
	WriteJSON(w, http.StatusOK, map[string]any{"id": 1, "slug": slug})
}

func (f *Fake) accessToken(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	data, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(data, &body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.tokenRequests = append(f.tokenRequests, TokenRequest{
		InstallationID: r.PathValue("id"),
		Auth:           r.Header.Get("Authorization"),
		Body:           body,
	})
	f.mu.Unlock()
	WriteJSON(w, http.StatusCreated, map[string]any{
		"token":      f.InstallationToken,
		"expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	})
}

func (f *Fake) lookupRepo(r *http.Request) ([2]string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	repo, ok := f.repos[r.PathValue("owner")+"/"+r.PathValue("repo")]
	return repo, ok
}

func (f *Fake) repo(w http.ResponseWriter, r *http.Request) {
	repo, ok := f.lookupRepo(r)
	if !ok {
		NotFound(w)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"full_name":      r.PathValue("owner") + "/" + r.PathValue("repo"),
		"default_branch": repo[0],
	})
}

// commit answers the SHA media type that GetCommitSHA1 requests, for the
// default branch, the head SHA or a SHA declared with SetCommit.
func (f *Fake) commit(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("owner") + "/" + r.PathValue("repo")
	ref := r.PathValue("ref")
	f.mu.Lock()
	declared := f.commits[name+"@"+ref]
	f.mu.Unlock()
	if !strings.Contains(r.Header.Get("Accept"), "sha") {
		NotFound(w)
		return
	}
	if declared {
		_, _ = io.WriteString(w, ref)
		return
	}
	repo, ok := f.lookupRepo(r)
	if !ok || (ref != repo[0] && ref != repo[1]) {
		NotFound(w)
		return
	}
	_, _ = io.WriteString(w, repo[1])
}

func pullKey(r *http.Request) string {
	return r.PathValue("owner") + "/" + r.PathValue("repo") + "#" + r.PathValue("n")
}

// nextState pops the next mergeable_state of a sequence: the last one stays.
func nextState(states *[]string) string {
	if len(*states) == 0 {
		return ""
	}
	s := (*states)[0]
	if len(*states) > 1 {
		*states = (*states)[1:]
	}
	return s
}

// pull answers GET /pulls/{n} for a pull request set with SetPull or, failing
// that, one added with AddPullRequest. One that is both has the body and the
// state of the latter.
func (f *Fake) pull(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	p, ok := f.pulls[pullKey(r)]
	files := len(f.pullFiles[pullKey(r)])
	state := nextState(&p.MergeStates)
	if ok {
		f.pulls[pullKey(r)] = p
	}
	n, _ := strconv.Atoi(r.PathValue("n"))
	var added map[string]any
	repo := repoKey(r)
	g := f.gitRepo(repo)
	for _, gp := range g.pulls {
		if gp.Number == n {
			added = f.pullJSON(repo, g, gp)
			if !ok {
				added["mergeable_state"] = nextState(&gp.MergeStates)
			}
		}
	}
	f.mu.Unlock()
	if added != nil && !ok {
		WriteJSON(w, http.StatusOK, added)
		return
	}
	if !ok {
		NotFound(w)
		return
	}
	if p.ChangedFiles == 0 {
		p.ChangedFiles = files
	}
	out := map[string]any{
		"number":          n,
		"changed_files":   p.ChangedFiles,
		"head":            map[string]any{"sha": p.Head},
		"base":            map[string]any{"ref": p.BaseRef},
		"mergeable_state": state,
	}
	if added != nil {
		out["body"], out["state"] = added["body"], added["state"]
	}
	WriteJSON(w, http.StatusOK, out)
}

// listPullFiles serves one page of a pull request's files.
func (f *Fake) listPullFiles(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	_, ok := f.pulls[pullKey(r)]
	all := f.pullFiles[pullKey(r)]
	f.mu.Unlock()
	if !ok {
		NotFound(w)
		return
	}
	WriteJSON(w, http.StatusOK, page(f, w, r, all, 0))
}

// page returns the page of all that r asks for, of at most limit items unless
// limit is zero, and sets a Link header to the next one, as GitHub paginates.
func page[T any](f *Fake, w http.ResponseWriter, r *http.Request, all []T, limit int) []T {
	per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if per <= 0 {
		per = 30
	}
	if limit > 0 {
		per = min(per, limit)
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	n = max(n, 1)
	start := min((n-1)*per, len(all))
	end := min(start+per, len(all))
	if end < len(all) {
		next := *r.URL
		q := next.Query()
		q.Set("page", strconv.Itoa(n+1))
		q.Set("per_page", strconv.Itoa(per))
		next.RawQuery = q.Encode()
		w.Header().Set("Link", `<`+f.URL+next.RequestURI()+`>; rel="next"`)
	}
	return append([]T{}, all[start:end]...)
}

// createReview records a review on a pull request set with SetPull.
func (f *Fake) createReview(w http.ResponseWriter, r *http.Request) {
	var rv Review
	data, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(data, &rv); err != nil {
		WriteJSON(w, http.StatusBadRequest, map[string]string{"message": "Problems parsing JSON"})
		return
	}
	rv.Auth = r.Header.Get("Authorization")
	f.mu.Lock()
	_, ok := f.pulls[pullKey(r)]
	if ok {
		f.reviews[pullKey(r)] = append(f.reviews[pullKey(r)], rv)
	}
	f.mu.Unlock()
	if !ok {
		NotFound(w)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"id": 1, "state": "APPROVED", "commit_id": rv.CommitID})
}

func (f *Fake) compare(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	body, ok := f.compares[r.PathValue("owner")+"/"+r.PathValue("repo")+" "+r.PathValue("basehead")]
	if !ok {
		body, ok = f.gitRepo(repoKey(r)).compare(r.PathValue("basehead"))
	}
	f.mu.Unlock()
	if !ok {
		NotFound(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (f *Fake) commitPullRequests(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	body, ok := f.commitPulls[r.PathValue("owner")+"/"+r.PathValue("repo")+" "+r.PathValue("sha")]
	f.mu.Unlock()
	if !ok {
		body = []byte("[]")
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// WriteJSON writes v as a JSON response.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// NotFound writes GitHub's 404 body.
func NotFound(w http.ResponseWriter) {
	WriteJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}
