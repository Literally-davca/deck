package widgets

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"deck/internal/config"
)

func TestReposMergeNewestFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/a/one/commits":
			w.Write([]byte(`[{"sha":"aaaaaaaaaa","commit":{"message":"new\n\nbody","committer":{"date":"2026-03-01T00:00:00Z"}}},
				{"sha":"bbbbbbbbbb","commit":{"message":"old","committer":{"date":"2026-01-01T00:00:00Z"}}}]`))
		case "/repos/a/two/commits":
			w.Write([]byte(`[{"sha":"cccccccccc","commit":{"message":"middle","committer":{"date":"2026-02-01T00:00:00Z"}}}]`))
		case "/repos/a/one/contents":
			w.Write([]byte(`[{"name":"Dockerfile"},{"name":"go.mod"}]`))
		case "/repos/a/one/releases/latest":
			w.Write([]byte(`{"tag_name":"v1.2"}`))
		case "/repos/a/two/contents":
			w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := githubAPI
	githubAPI = srv.URL
	defer func() { githubAPI = old }()

	s := &Service{cache: NewEngineCache(8)}
	got, err := s.fetchReleases(context.Background(), &config.WidgetConfig{Options: map[string]any{
		"repos":     []any{"https://github.com/a/one.git", "a/two", "a/gone"},
		"max_items": 2,
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data := got.(map[string]any)
	commits := data["commits"].([]ghCommit)
	if len(commits) != 2 || commits[0].SHA != "aaaaaaa" || commits[0].Message != "new" || commits[1].Repo != "a/two" {
		t.Fatalf("commits: %+v", commits)
	}
	one := data["repos"].([]ghRepo)[0]
	if !reflect.DeepEqual(one.Kinds, []string{"container", "go"}) || one.Release != "v1.2" {
		t.Fatalf("repo: %+v", one)
	}
	if f := data["failed"].([]string); len(f) != 1 || f[0] != "a/gone: GitHub HTTP 404" {
		t.Fatalf("failed: %v", f)
	}
}

func TestParseRepoRejectsPathTricks(t *testing.T) {
	for _, bad := range []string{"", "owner", "a/..", "../x", "a/b?c=1", "https://gitlab.com/a/b"} {
		if got, ok := parseRepo(bad); ok {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}

func TestOldSingleRepoConfigStillWorks(t *testing.T) {
	got, err := repoList(&config.WidgetConfig{Options: map[string]any{"repo": "https://github.com/a/one/"}})
	if err != nil || !reflect.DeepEqual(got, []string{"a/one"}) {
		t.Fatalf("%v %v", got, err)
	}
}
