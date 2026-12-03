package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vercel-labs/rex-tinyarms/internal/git"
	"github.com/vercel-labs/rex-tinyarms/internal/repos"
)

func listRepos() []string { return repos.List(reposFile) }

// repoLabel is what a repo is called in Rex and the picker: its folder
// name, or its key when another repo in the picker has the same folder name.
func repoLabel(repo string) string {
	n := 0
	for _, r := range listRepos() {
		if filepath.Base(r) == filepath.Base(repo) {
			n++
		}
	}
	if n > 1 {
		return repoKey(repo)
	}
	return filepath.Base(repo)
}

func expandPath(p string) string { return repos.Expand(home, p) }

// isPath is true for what the user typed as a folder rather than a name.
func isPath(s string) bool {
	return strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~") || strings.HasPrefix(s, ".")
}

// findRepo is the picker's repo with this path, key, or folder name (if
// only one has it).
func findRepo(want string) (string, error) {
	orig := want
	if strings.Contains(want, "/") || strings.HasPrefix(want, "~") {
		want = expandPath(want)
	}
	var named []string
	for _, r := range listRepos() {
		if r == want || repoKey(r) == want {
			return r, nil
		}
		if filepath.Base(r) == want {
			named = append(named, r)
		}
	}
	switch {
	case len(named) == 1:
		return named[0], nil
	case len(named) > 1:
		var keys []string
		for _, r := range named {
			keys = append(keys, repoKey(r))
		}
		return "", die("more than one repo is named '%s'; use its key: %s", orig, strings.Join(keys, ", "))
	}
	return "", die("no repo '%s' in the picker (see 'tinyarms repo ls'); add it with: tinyarms repo add PATH", orig)
}

// addRepo adds a folder's repo to the picker and returns the repo's main
// checkout.
func addRepo(folder string) (string, error) {
	dir := expandPath(folder)
	if !isDir(dir) {
		return "", die("%s isn't a folder", folder)
	}
	repo, ok := git.RepoOf(dir)
	if !ok {
		return "", die("%s isn't inside a git repo", folder)
	}
	if !git.Quiet(repo, "remote", "get-url", "origin") {
		warnf("tinyarms: warning: %s has no 'origin' remote, so New Workspace can't fetch it", filepath.Base(repo))
	}
	known := false
	for _, r := range listRepos() {
		if r == repo {
			known = true
		}
	}
	if !known {
		appendLine(reposFile, repo)
		warnf("Added %s to the picker.", tilde(repo))
		startSpare(repo)
	}
	return repo, nil
}

// Repo is `tinyarms repo add|rm|ls`.
func Repo(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "add":
		if len(args) == 0 {
			return die("usage: tinyarms repo add PATH...")
		}
		for _, p := range args {
			if _, err := addRepo(p); err != nil {
				return err
			}
		}
	case "rm", "remove":
		if len(args) != 1 {
			return die("usage: tinyarms repo rm KEY|NAME|PATH")
		}
		target, err := findRepo(args[0])
		if err != nil {
			return err
		}
		removeSpare(target)
		var keep strings.Builder
		for _, r := range listRepos() {
			if r != target {
				keep.WriteString(r + "\n")
			}
		}
		if keep.Len() == 0 {
			keep.WriteString("\n")
		}
		tmp := fmt.Sprintf("%s.tmp.%d", reposFile, os.Getpid())
		if err := os.WriteFile(tmp, []byte(keep.String()), 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, reposFile); err != nil {
			return err
		}
		infof("Removed %s from the picker.", args[0])
	case "ls", "list":
		for _, r := range listRepos() {
			fmt.Printf("%-32s %s\n", repoKey(r), tilde(r))
		}
	default:
		return die("unknown repo command '%s' (add, rm, ls)", sub)
	}
	return nil
}

// pickRepo asks for a repo: from the picker, or a folder typed or pasted
// into it. A pasted PR URL comes back as "pr:URL".
func pickRepo() (string, error) {
	list := listRepos()
	cwd := env("WS_CWD", "")
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if here, ok := git.RepoOf(cwd); ok {
		for i, r := range list {
			if r == here {
				list = append([]string{here}, append(list[:i:i], list[i+1:]...)...)
				break
			}
		}
	}
	if len(list) == 0 {
		warnf("No repos in the picker yet.")
		fmt.Fprint(os.Stderr, "Folder path of a repo to add: ")
		choice, ok := readLine()
		if !ok {
			return "", failed
		}
		if choice == "" {
			return "", die("no repo chosen")
		}
		return addRepo(choice)
	}
	msg := ""
	for {
		var in strings.Builder
		for _, r := range list {
			fmt.Fprintf(&in, "%-24s %s\t%s\n", repoLabel(r), tilde(r), r)
		}
		header := "New workspace: pick a repo, type a folder to add one, or paste a PR URL"
		if msg != "" {
			header = msg + "\n" + header
		}
		query, chosen, ok := fzfPick(header, in.String())
		if !ok {
			return "", die("cancelled")
		}
		// A pasted PR URL means "workspace from this PR"; New takes it from here.
		if repos.IsPRURL(query) {
			return "pr:" + query, nil
		}
		// A typed path always means "add this", even if it fuzzy-matches a repo.
		if isPath(query) {
			return addRepo(query)
		}
		if chosen != "" {
			return chosen, nil
		}
		msg = fmt.Sprintf("Nothing matches '%s'.", query)
	}
}

// AddRepoUI asks for a folder to add, defaulting to the focused pane's repo.
func AddRepoUI() error {
	cwd := env("WS_CWD", "")
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	here, _ := git.RepoOf(cwd)
	if here != "" {
		fmt.Printf("Folder path of a repo to add (Enter = %s): ", tilde(here))
	} else {
		fmt.Print("Folder path of a repo to add: ")
	}
	choice, ok := readLine()
	if !ok {
		return failed
	}
	if choice == "" {
		choice = here
	}
	if choice == "" {
		return die("no folder given")
	}
	if _, err := addRepo(choice); err != nil {
		return err
	}
	fmt.Println("\nRepos in the picker:")
	return Repo([]string{"ls"})
}

// repoForGitHub is the picker's repo whose origin is github.com/<owner>/<repo>.
func repoForGitHub(owner, name string) (string, bool) {
	for _, r := range listRepos() {
		url, ok := git.Output(r, "config", "--get", "remote.origin.url") // as configured, before url rewrites
		if ok && repos.IsGitHubOrigin(url, owner, name) {
			return r, true
		}
	}
	return "", false
}
