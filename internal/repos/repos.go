// Package repos names repos and workspaces: repo keys, workspace slugs,
// pull request URLs, and the picker's list of repo folders.
package repos

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Key names a repo's records, ready checkout, session and workspace
// folders. It comes from the full path, so two repos with the same folder
// name (say ~/src/vercel and ~/Vercel/vercel) never share anything:
// ~/Vercel/vercel -> Vercel-vercel.
func Key(home, repo string) string {
	p := strings.TrimPrefix(repo, home+"/")
	p = strings.TrimPrefix(p, "/")
	return strings.ReplaceAll(p, "/", "-")
}

// Slugify makes a workspace name: lower case, every run of characters that
// aren't letters, digits, '.', '_' or '/' becomes one '-', and there's no
// '-' at either end.
func Slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(s) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("._/", c) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(c)
			dash = false
		} else {
			dash = true
		}
	}
	return b.String()
}

var prURL = regexp.MustCompile(`^https://github\.com/[^/]+/[^/]+/pull/[0-9]+/?$`)

// IsPRURL is true for https://github.com/OWNER/REPO/pull/N, with or without
// a final slash.
func IsPRURL(s string) bool { return prURL.MatchString(s) }

// PRParts splits a PR URL into owner, repo and number.
func PRParts(url string) (owner, repo, number string) {
	var parts []string
	for _, p := range strings.Split(strings.TrimPrefix(url, "https://github.com/"), "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	for len(parts) < 4 {
		parts = append(parts, "")
	}
	return parts[0], parts[1], parts[3]
}

// IsGitHubOrigin is true if a remote URL, as configured, is
// github.com/<owner>/<repo> over HTTPS or SSH.
func IsGitHubOrigin(url, owner, repo string) bool {
	url = strings.ToLower(strings.TrimSuffix(url, ".git"))
	want := strings.ToLower(owner + "/" + repo)
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if url == prefix+want {
			return true
		}
	}
	return false
}

// Tilde shows a path under home as ~/...
func Tilde(home, p string) string {
	if strings.HasPrefix(p, home) {
		return "~" + p[len(home):]
	}
	return p
}

// Expand makes "~/x" or "./x" an absolute path with symlinks resolved.
func Expand(home, p string) string {
	if strings.HasPrefix(p, "~") {
		p = home + p[1:]
	}
	return Resolve(p)
}

// Resolve makes a path absolute and resolves its symlinks, as far as the
// path exists.
func Resolve(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	rest := ""
	for d := abs; ; d = filepath.Dir(d) {
		if r, err := filepath.EvalSymlinks(d); err == nil {
			return filepath.Join(r, rest)
		}
		if d == "/" {
			return abs
		}
		rest = filepath.Join(filepath.Base(d), rest)
	}
}

// List is the picker's repos that still exist, from the repos file: one
// folder per line.
func List(reposFile string) []string {
	b, err := os.ReadFile(reposFile)
	if err != nil {
		return nil
	}
	var repos []string
	for _, d := range strings.Split(string(b), "\n") {
		if st, err := os.Stat(d); d != "" && err == nil && st.IsDir() {
			repos = append(repos, d)
		}
	}
	return repos
}
