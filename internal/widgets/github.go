package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"deck/internal/config"
)

// The "releases" widget: newest commits across several GitHub repositories.

var githubAPI = "https://api.github.com" // var so tests can point at a fake

const (
	maxRepos       = 12 // anonymous GitHub allows 60 requests an hour
	defaultCommits = 8
	maxCommits     = 30
)

var repoName = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`)

type ghRepo struct {
	Name       string   `json:"name"`
	URL        string   `json:"url"`
	Kinds      []string `json:"kinds,omitempty"`
	Release    string   `json:"release,omitempty"`
	ReleaseURL string   `json:"release_url,omitempty"`
}

type ghCommit struct {
	Repo    string    `json:"repo"`
	SHA     string    `json:"sha"`
	Message string    `json:"message"`
	Date    time.Time `json:"date"`
	URL     string    `json:"url"`
}

// parseRepo accepts "owner/name" or any github.com link into the repository.
func parseRepo(s string) (string, bool) {
	s = strings.TrimSpace(s)
	for _, p := range []string{"https://", "http://", "git@", "www.", "github.com/", "github.com:"} {
		s = strings.TrimPrefix(s, p)
	}
	parts := strings.Split(strings.Trim(s, "/"), "/")
	if len(parts) < 2 {
		return "", false
	}
	name := strings.TrimSuffix(parts[1], ".git")
	full := parts[0] + "/" + name
	if name == "." || name == ".." || !repoName.MatchString(full) {
		return "", false
	}
	return full, true
}

// repoList reads options.repos (list or one per line), falling back to the older repo / url.
func repoList(w *config.WidgetConfig) ([]string, error) {
	var raw []string
	switch v := w.Options["repos"].(type) {
	case []any:
		for _, e := range v {
			raw = append(raw, fmt.Sprint(e))
		}
	case string:
		raw = strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == ',' || r == ' ' })
	}
	if len(raw) == 0 {
		raw = []string{optStr(w.Options, "repo", w.URL)}
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range raw {
		if strings.TrimSpace(r) == "" {
			continue
		}
		full, ok := parseRepo(r)
		if !ok {
			return nil, fmt.Errorf("releases widget expects repo owner/name, got %q", r)
		}
		if !seen[strings.ToLower(full)] {
			seen[strings.ToLower(full)] = true
			out = append(out, full)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("releases widget expects repo owner/name")
	}
	if len(out) > maxRepos {
		out = out[:maxRepos]
	}
	return out, nil
}

func commitLimit(w *config.WidgetConfig) int {
	n := 0
	switch v := w.Options["max_items"].(type) {
	case int:
		n = v
	case float64:
		n = int(v)
	}
	if n <= 0 {
		return defaultCommits
	}
	return min(n, maxCommits)
}

func (s *Service) githubGet(ctx context.Context, path, token string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPI+path, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Deck/1.0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	body, hdr, status, err := s.cache.FetchLimited(ctx, req, MaxUpstreamBodyBytes)
	if err != nil {
		return status, sanitizeProxyError(err)
	}
	if status == http.StatusTooManyRequests || (status == http.StatusForbidden && hdr.Get("X-RateLimit-Remaining") == "0") {
		return status, errors.New("GitHub rate limit reached")
	}
	if status < 200 || status >= 300 {
		return status, fmt.Errorf("GitHub HTTP %d", status)
	}
	return status, json.Unmarshal(body, out)
}

// rootKinds names what a repository ships, judged by the files in its root.
// shortcut: a Dockerfile in a subfolder is missed; use the git tree API if that matters.
func rootKinds(names []string) []string {
	found := map[string]bool{}
	for _, n := range names {
		low := strings.ToLower(n)
		yml := strings.HasSuffix(low, ".yml") || strings.HasSuffix(low, ".yaml")
		switch {
		case strings.HasPrefix(low, "dockerfile") || strings.HasSuffix(low, ".dockerfile") || low == "containerfile",
			yml && (strings.HasPrefix(low, "compose.") || strings.HasPrefix(low, "docker-compose")):
			found["container"] = true
		case low == "chart.yaml" || low == "charts" || low == "helm":
			found["helm"] = true
		case low == "go.mod":
			found["go"] = true
		case low == "package.json":
			found["node"] = true
		case low == "cargo.toml":
			found["rust"] = true
		case low == "pyproject.toml" || low == "requirements.txt" || low == "setup.py":
			found["python"] = true
		}
	}
	var out []string
	for _, k := range []string{"container", "helm", "go", "node", "rust", "python"} {
		if found[k] {
			out = append(out, k)
		}
	}
	return out
}

// repoInfo changes rarely, so it is kept for a day to spare the rate limit.
func (s *Service) repoInfo(ctx context.Context, repo, token string) ghRepo {
	key := "gh:info:" + repo
	if e, ok := s.cache.peek(key); ok && time.Now().Before(e.expiresAt) {
		return e.data.(ghRepo)
	}
	info := ghRepo{Name: repo, URL: "https://github.com/" + repo}
	var files []struct {
		Name string `json:"name"`
	}
	_, err := s.githubGet(ctx, "/repos/"+repo+"/contents", token, &files)
	if err != nil {
		return info // not cached, so the next refresh tries again
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	info.Kinds = rootKinds(names)
	var rel struct {
		TagName string `json:"tag_name"`
	}
	status, err := s.githubGet(ctx, "/repos/"+repo+"/releases/latest", token, &rel)
	if err != nil && status != http.StatusNotFound {
		return info
	}
	if rel.TagName != "" {
		info.Release = rel.TagName
		info.ReleaseURL = info.URL + "/releases/tag/" + url.PathEscape(rel.TagName)
	}
	s.cache.put(key, info, 24*time.Hour)
	return info
}

func (s *Service) fetchReleases(ctx context.Context, w *config.WidgetConfig, secrets *config.Secrets) (any, error) {
	repos, err := repoList(w)
	if err != nil {
		return nil, err
	}
	token, _ := config.InterpolateString(w.Token, secrets, nil)
	limit := commitLimit(w)

	infos := make([]ghRepo, len(repos))
	lists := make([][]ghCommit, len(repos))
	errs := make([]error, len(repos))
	var wg sync.WaitGroup
	for i, repo := range repos {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var raw []struct {
				SHA    string `json:"sha"`
				Commit struct {
					Message   string `json:"message"`
					Committer struct {
						Date time.Time `json:"date"`
					} `json:"committer"`
				} `json:"commit"`
			}
			if _, errs[i] = s.githubGet(ctx, fmt.Sprintf("/repos/%s/commits?per_page=%d", repo, limit), token, &raw); errs[i] != nil {
				return
			}
			for _, c := range raw {
				title, _, _ := strings.Cut(c.Commit.Message, "\n")
				if r := []rune(title); len(r) > 120 {
					title = string(r[:120]) + "…"
				}
				lists[i] = append(lists[i], ghCommit{
					Repo:    repo,
					SHA:     c.SHA[:min(7, len(c.SHA))],
					Message: strings.TrimSpace(title),
					Date:    c.Commit.Committer.Date,
					URL:     "https://github.com/" + repo + "/commit/" + url.PathEscape(c.SHA),
				})
			}
			infos[i] = s.repoInfo(ctx, repo, token)
		}()
	}
	wg.Wait()

	commits := []ghCommit{}
	shown := []ghRepo{}
	var failed []string
	for i, repo := range repos {
		if errs[i] != nil {
			failed = append(failed, repo+": "+errs[i].Error())
			continue
		}
		commits = append(commits, lists[i]...)
		shown = append(shown, infos[i])
	}
	if len(shown) == 0 {
		return nil, errs[0]
	}
	sort.SliceStable(commits, func(i, j int) bool { return commits[i].Date.After(commits[j].Date) })
	if len(commits) > limit {
		commits = commits[:limit]
	}
	return map[string]any{"repos": shown, "commits": commits, "failed": failed}, nil
}
