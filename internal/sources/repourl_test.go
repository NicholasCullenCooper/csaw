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

func TestValidNameRefusesWhatWouldLeaveTheSourcesFolderOrReadAsAnOption(t *testing.T) {
	for _, name := range []string{"team", "ai-team", "team.v2", "my_notes"} {
		if err := ValidName(name); err != nil {
			t.Errorf("ValidName(%q) = %v, want nil", name, err)
		}
	}
	for _, name := range []string{"", ".", "..", "../outside", `..\outside`, "a/b", "has space", "-rf", "--upload-pack=x", "tab\tname", "line\nbreak"} {
		if err := ValidName(name); err == nil {
			t.Errorf("ValidName(%q) = nil, want an error", name)
		}
	}
}

func TestNewSourceRefusesAnOptionLikeNameOrLocation(t *testing.T) {
	if _, err := NewSource("..", "git@example.com:org/repo.git"); err == nil {
		t.Error(`NewSource("..") should be refused: it names the folder above the sources`)
	}
	if _, err := NewSource("team", "--upload-pack=touch x"); err == nil {
		t.Error("NewSource() should refuse a location git would read as an option")
	}
}

func TestIsCommitID(t *testing.T) {
	cases := map[string]bool{
		"0123456789abcdef0123456789abcdef01234567":                         true,
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef": true,
		"":                       false,
		"abc":                    false,
		"main":                   false,
		"--upload-pack=touch x;": false,
		"0123456789ABCDEF0123456789abcdef01234567":  false,
		"0123456789abcdef0123456789abcdef0123456g":  false,
		"0123456789abcdef0123456789abcdef01234567 ": false,
	}
	for value, want := range cases {
		if got := IsCommitID(value); got != want {
			t.Errorf("IsCommitID(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestValidRefAndCloneURL(t *testing.T) {
	for _, ref := range []string{"", "main", "v1.2.0", "release/2026-12", "feature_x", "main~2", "0123456789abcdef0123456789abcdef01234567"} {
		if err := ValidRef(ref); err != nil {
			t.Errorf("ValidRef(%q) = %v, want nil", ref, err)
		}
	}
	for _, ref := range []string{"-x", "--upload-pack=x", "two words", "new\nline", "main:refs/heads/evil", "+refs/heads/*:refs/heads/*"} {
		if err := ValidRef(ref); err == nil {
			t.Errorf("ValidRef(%q) = nil, want an error", ref)
		}
	}
	for _, url := range []string{"git@example.com:org/repo.git", "https://example.com/org/repo", "ssh://git@example.com:22/org/repo.git", "file:///srv/git/repo.git", "ssh://git@[::1]/org/repo.git", "/srv/git/repo.git", `C:\git\repo`, "codecommit::us-east-1://ai-team"} {
		if err := ValidCloneURL(url); err != nil {
			t.Errorf("ValidCloneURL(%q) = %v, want nil", url, err)
		}
	}
	for _, url := range []string{"", "--upload-pack=touch x", "-u", "https://example.com/a b", "https://example.com/a\nb", "ext::sh", "EXT::sh%20-c%20id", "fd::3"} {
		if err := ValidCloneURL(url); err == nil {
			t.Errorf("ValidCloneURL(%q) = nil, want an error", url)
		}
	}
}

func TestShareableURLDropsCredentials(t *testing.T) {
	cases := map[string]string{
		// A token in an HTTPS URL, as a password or as the user.
		"https://alice:s3cret@example.com/org/repo.git":     "https://example.com/org/repo.git",
		"https://x-access-token:tok@example.com/org/repo":   "https://example.com/org/repo",
		"https://tok123@example.com/org/repo.git":           "https://example.com/org/repo.git",
		"http://alice:s3cret@example.com:8080/org/repo.git": "http://example.com:8080/org/repo.git",
		"https://org@dev.example.com/org/project/_git/repo": "https://dev.example.com/org/project/_git/repo",
		// SSH needs its user; only a password goes.
		"ssh://git@example.com/org/repo.git":       "ssh://git@example.com/org/repo.git",
		"ssh://git:pw@example.com:22/org/repo.git": "ssh://git@example.com:22/org/repo.git",
		// Nothing to remove.
		"https://example.com/org/repo.git": "https://example.com/org/repo.git",
		"git@example.com:org/repo.git":     "git@example.com:org/repo.git",
		"file:///srv/git/repo.git":         "file:///srv/git/repo.git",
		"https://example.com":              "https://example.com",
		"":                                 "",
	}
	for raw, want := range cases {
		if got := ShareableURL(raw); got != want {
			t.Errorf("ShareableURL(%q) = %q, want %q", raw, got, want)
		}
		if SameRepo(raw, want) != (raw != "") {
			t.Errorf("ShareableURL(%q) should still name the same repository", raw)
		}
	}
}

func TestURLHasPassword(t *testing.T) {
	cases := map[string]bool{
		"https://alice:s3cret@example.com/org/repo.git": true,
		"ssh://git:pw@example.com/org/repo.git":         true,
		"https://alice@example.com/org/repo.git":        false,
		"https://example.com:8443/org/repo.git":         false,
		"git@example.com:org/repo.git":                  false,
		"":                                              false,
	}
	for raw, want := range cases {
		if got := URLHasPassword(raw); got != want {
			t.Errorf("URLHasPassword(%q) = %v, want %v", raw, got, want)
		}
	}
}
