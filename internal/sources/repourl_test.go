package sources

import "testing"

func TestNormalizeRepoURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"scp-like ssh", "git@github.com:acme/ai-team.git", "github.com/acme/ai-team"},
		{"https with .git", "https://github.com/acme/ai-team.git", "github.com/acme/ai-team"},
		{"https without .git", "https://github.com/acme/ai-team", "github.com/acme/ai-team"},
		{"https trailing slash", "https://github.com/acme/ai-team/", "github.com/acme/ai-team"},
		{"ssh scheme with user and port", "ssh://git@github.com:22/acme/ai-team.git", "github.com/acme/ai-team"},
		{"https with credentials", "https://user:token@example.com/org/repo.git", "example.com/org/repo"},
		{"host case", "https://GitHub.com/Acme/AI-Team", "github.com/Acme/AI-Team"},
		{"nested groups", "git@gitlab.com:group/sub/repo.git", "gitlab.com/group/sub/repo"},
		{"scp-like without user", "example.com:org/repo", "example.com/org/repo"},
		{"file url keeps .git", "file:///srv/git/team.git", "file:///srv/git/team.git"},
		{"file url trailing slash", "file:///srv/git/team.git/", "file:///srv/git/team.git"},
		{"plain path", "/srv/git/team.git", "/srv/git/team.git"},
		{"relative path with colon later", "./a/b:c", "./a/b:c"},
		{"windows drive path", `C:\git\team`, "C:/git/team"},
		{"whitespace", "  https://github.com/acme/ai-team.git \n", "github.com/acme/ai-team"},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeRepoURL(tc.in); got != tc.want {
				t.Fatalf("NormalizeRepoURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSameRepo(t *testing.T) {
	cases := []struct {
		name  string
		left  string
		right string
		want  bool
	}{
		{"ssh and https", "git@github.com:acme/ai-team.git", "https://github.com/acme/ai-team", true},
		{"identical", "https://example.com/org/repo.git", "https://example.com/org/repo.git", true},
		{"different repo", "git@github.com:acme/ai-team.git", "git@github.com:acme/ai-other.git", false},
		{"different host", "git@github.com:acme/ai-team.git", "git@gitlab.com:acme/ai-team.git", false},
		{"lookalike org", "https://github.com/acme/ai-team", "https://github.com/acme-evil/ai-team", false},
		{"both empty", "", "", false},
		{"one empty", "https://github.com/acme/ai-team", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SameRepo(tc.left, tc.right); got != tc.want {
				t.Fatalf("SameRepo(%q, %q) = %v, want %v", tc.left, tc.right, got, tc.want)
			}
		})
	}
}

func TestIsLocalURL(t *testing.T) {
	cases := map[string]bool{
		"":                                   false,
		"git@github.com:acme/ai-team.git":    false,
		"https://github.com/acme/ai-team":    false,
		"ssh://git@example.com:22/acme/team": false,
		"example.com:acme/team.git":          false,
		"file:///srv/git/team.git":           true,
		"/srv/git/team.git":                  true,
		"./team":                             true,
		"../team":                            true,
		"~/team":                             true,
		"team/sub":                           true,
		`C:\git\team`:                        true,
		"C:/git/team":                        true,
		`\\fileserver\git\team`:              true,
	}
	for url, want := range cases {
		if got := IsLocalURL(url); got != want {
			t.Errorf("IsLocalURL(%q) = %v, want %v", url, got, want)
		}
	}
}
