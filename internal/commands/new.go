package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/vercel-labs/rex-tinyarms/internal/agents"
	"github.com/vercel-labs/rex-tinyarms/internal/epoch"
	"github.com/vercel-labs/rex-tinyarms/internal/git"
	"github.com/vercel-labs/rex-tinyarms/internal/records"
	"github.com/vercel-labs/rex-tinyarms/internal/repos"
	"github.com/vercel-labs/rex-tinyarms/internal/run"
)

// New is `tinyarms new [REPO] [NAME|BRANCH|PR-URL] [--agent NAME] [--prompt TEXT]`.
func New(args []string) error {
	agentChoice, prompt := "", ""
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--agent" || a == "--prompt":
			v := ""
			if i+1 < len(args) {
				v = args[i+1]
			}
			i++
			if a == "--agent" {
				agentChoice = v
			} else {
				prompt = v
			}
		case strings.HasPrefix(a, "--agent="):
			agentChoice = strings.TrimPrefix(a, "--agent=")
		case strings.HasPrefix(a, "--prompt="):
			prompt = strings.TrimPrefix(a, "--prompt=")
		default:
			pos = append(pos, a)
		}
	}
	pos = append(pos, "", "")
	repo, name := pos[0], pos[1]
	if repos.IsPRURL(repo) {
		return newFromPR(repo, agentChoice, prompt)
	}
	var err error
	switch {
	case repo == "":
		if repo, err = pickRepo(); err != nil {
			return err
		}
		if url, ok := strings.CutPrefix(repo, "pr:"); ok {
			return newFromPR(url, agentChoice, prompt)
		}
	case isPath(repo) || isDir(repo):
		if repo, err = addRepo(repo); err != nil {
			return err
		}
	default:
		if repo, err = findRepo(repo); err != nil {
			return err
		}
	}
	if name == "" {
		fmt.Printf("Workspace name, branch or PR URL for %s: ", filepath.Base(repo))
		var ok bool
		if name, ok = readLine(); !ok {
			return failed
		}
	}
	if name == "" {
		return die("a name is required")
	}
	// A PR URL opens that PR's workspace, if it's in the repo picked.
	if repos.IsPRURL(name) {
		owner, ghRepo, _ := repos.PRParts(name)
		if r, _ := repoForGitHub(owner, ghRepo); r != repo {
			return die("that PR is in github.com/%s/%s, not %s; paste it at the repo picker instead", owner, ghRepo, filepath.Base(repo))
		}
		return newFromPR(name, agentChoice, prompt)
	}
	base, ok := git.DefaultBranch(repo)
	if !ok {
		return die("can't tell the default branch of %s", filepath.Base(repo))
	}
	// An existing branch, here or on origin, is opened as is; anything else
	// becomes a new branch.
	if git.HasBranch(repo, name) || git.OnOrigin(repo, name) {
		return openBranchWorkspace(repo, name, base, agentChoice, "", prompt)
	}
	name = repos.Slugify(name)
	if name == "" {
		return die("a name is required")
	}
	if !run.Quiet("git", "check-ref-format", "--branch", name) {
		return die("'%s' isn't a valid branch name", name)
	}
	return openBranchWorkspace(repo, name, base, agentChoice, "", prompt)
}

// newFromPR opens a workspace on a pull request's branch. Pushing from it
// updates the PR.
func newFromPR(url, agentChoice, prompt string) error {
	url = strings.TrimSuffix(url, "/")
	owner, ghRepo, number := repos.PRParts(url)
	repo, ok := repoForGitHub(owner, ghRepo)
	if !ok {
		return die("no repo in the picker has origin github.com/%s/%s; add its folder with: tinyarms repo add PATH", owner, ghRepo)
	}
	out, ok := run.OutputIn(repo, env("TINYARMS_GH", "gh"), "pr", "view", number, "--repo", owner+"/"+ghRepo,
		"--json", "number,title,state,headRefName,baseRefName,isCrossRepository")
	var pr struct {
		Title, HeadRefName, BaseRefName string
		IsCrossRepository               any
	}
	if !ok || json.Unmarshal(out, &pr) != nil {
		return die("couldn't look up %s with gh", url)
	}
	if pr.IsCrossRepository != false {
		return die("PR #%s comes from a fork, which tinyarms doesn't check out; use gh pr checkout %s in a workspace", number, number)
	}
	infof("PR #%s: %s (%s)", number, pr.Title, pr.HeadRefName)
	return openBranchWorkspace(repo, pr.HeadRefName, pr.BaseRefName, agentChoice, number, prompt)
}

// pickAgent chooses an agent: by name, or with the picker when there are several.
func pickAgent(name string) (string, error) {
	names := agents.Names(loadAgents())
	if len(names) == 0 {
		return "", die("no agents in %s", agentsFile)
	}
	if name != "" {
		for _, n := range names {
			if n == name {
				return name, nil
			}
		}
		return "", die("no agent named '%s' in %s", name, agentsFile)
	}
	if len(names) == 1 {
		return names[0], nil
	}
	var in strings.Builder
	for _, n := range names {
		in.WriteString(n + "\t" + n + "\n")
	}
	_, chosen, ok := fzfPick("Agent for this workspace: ↑↓ or click, Enter to pick.", in.String())
	if !ok {
		return "", die("cancelled")
	}
	if chosen == "" {
		return "", die("no agent chosen")
	}
	return chosen, nil
}

// openBranchWorkspace opens a workspace on a branch: one that exists
// locally or on origin, or a new one made from origin/<base>. A workspace
// already on the branch is shown, or restored if archived. The workspace is
// named after the branch. A prompt is the new agent's first message.
func openBranchWorkspace(repo, branch, base, agentChoice, pr, prompt string) error {
	for _, f := range allRecords() {
		r := record(f)
		if r.Str("repo") != repo || r.Str("branch") != branch {
			continue
		}
		ws := r.Str("name")
		// Its agent is already running, or resumes its own conversation.
		if prompt != "" {
			return die("branch %s already has the workspace '%s', so the prompt wasn't sent", branch, ws)
		}
		if r.Str("status") == "active" {
			infof("It's already open as '%s'.", ws)
			selectSession(r.Str("session_id"), r.Str("window_id"), ws)
			return nil
		}
		infof("It was a workspace before; restoring '%s'.", ws)
		return Restore([]string{ws})
	}
	if holder := git.Holder(repo, branch); holder != "" {
		return die("branch %s is checked out at %s", branch, tilde(holder))
	}

	name := repos.Slugify(strings.ReplaceAll(branch, "/", "-"))
	dir := wsHome + "/" + repoKey(repo) + "/" + name
	sf := stateFile(repo, name)
	if exists(dir) {
		return die("%s already exists", dir)
	}
	if exists(sf) {
		return die("a workspace named '%s' already exists for %s (archived? try 'tinyarms restore %s')", name, filepath.Base(repo), name)
	}

	agentName, err := pickAgent(agentChoice)
	if err != nil {
		return err
	}
	start := agents.Words(agent(agentName).Start)
	if prompt != "" {
		if len(start) == 0 {
			return die("%s has no agent to send the prompt to", agentName)
		}
		start = append(start, prompt) // one argument, never parsed by a shell
	}
	how := ""
	switch {
	case git.HasBranch(repo, branch):
		how = "on " + branch
	case git.OnOrigin(repo, branch):
		info("Fetching " + branch + "…")
		if !git.Shown(repo, "fetch", "--quiet", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch) {
			return die("couldn't fetch %s from origin", branch)
		}
		how = "on " + branch
	default:
		infof("Fetching origin/%s for %s…", base, filepath.Base(repo))
		if errText, ok := git.FetchBase(repo, base); !ok {
			warnf("%s", errText)
			return die("git fetch of origin/%s failed", base)
		}
		how = "from origin/" + base
	}
	os.MkdirAll(filepath.Dir(dir), 0o755)
	madeBranch := !git.HasBranch(repo, branch)

	// If any step below fails or is interrupted, undo what's done so far, so a
	// retry starts clean instead of tripping over a half-made workspace.
	var interrupted atomic.Bool
	restore := onSignals(func() { interrupted.Store(true) })
	sid, wid, opened := "", "", false
	err = func() error {
		var err error
		switch {
		case !madeBranch:
			err = placeWorktree(repo, dir, branch, []string{branch}, []string{branch})
		case strings.HasPrefix(how, "on"):
			err = placeWorktree(repo, dir, branch, []string{"-c", branch, "--track", "origin/" + branch}, []string{"--track", "-b", branch, "DIR", "origin/" + branch})
		default:
			err = placeWorktree(repo, dir, "origin/"+base, []string{"--no-track", "-c", branch, "origin/" + base}, []string{"--no-track", "-b", branch, "DIR", "origin/" + base})
		}
		if err != nil {
			return err
		}
		if interrupted.Load() {
			return &Exit{Code: 130}
		}
		startSpare(repo)
		if sid, wid, opened = openWorkspace(repo, name, dir, start); !opened {
			return die("couldn't open a Rex tab")
		}
		if interrupted.Load() {
			return &Exit{Code: 130}
		}
		r := records.New(sf)
		var prNum any
		if pr != "" {
			n, _ := strconv.Atoi(pr)
			prNum = n
		}
		for _, kv := range [][2]any{{"name", name}, {"repo", repo}, {"path", dir}, {"branch", branch}, {"base", base},
			{"pr", prNum}, {"agent", agentName}, {"session_id", sid}, {"window_id", wid}, {"status", "active"},
			{"created_at", epoch.Now()}, {"archived_at", nil}} {
			r.Set(kv[0].(string), kv[1])
		}
		return r.Write()
	}()
	restore()
	if err != nil {
		if interrupted.Load() {
			err = &Exit{Code: 130}
		}
		code := Report(err)
		if opened {
			closeWorkspace(sid, wid)
		}
		git.Quiet(repo, "worktree", "remove", "--force", dir)
		if madeBranch {
			git.Quiet(repo, "branch", "-D", branch)
		}
		run.Quiet("git", "-C", repo, "worktree", "prune")
		warnf("tinyarms: undid the unfinished workspace '%s'", name)
		return &Exit{Code: code}
	}
	prNote := ""
	if pr != "" {
		prNote = " (PR #" + pr + ")"
	}
	info("Created " + name + " " + how + prNote)
	selectSession(sid, wid, name)
	return nil
}
