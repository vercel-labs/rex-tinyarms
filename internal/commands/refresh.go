package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/claude"
	"github.com/vercel-labs/rex-tinyarms/internal/epoch"
	"github.com/vercel-labs/rex-tinyarms/internal/git"
	"github.com/vercel-labs/rex-tinyarms/internal/lines"
	"github.com/vercel-labs/rex-tinyarms/internal/lock"
	"github.com/vercel-labs/rex-tinyarms/internal/records"
	"github.com/vercel-labs/rex-tinyarms/internal/rex"
	"github.com/vercel-labs/rex-tinyarms/internal/run"
)

// agentActive is when an agent in these panes last reported a state to Rex
// other than idle, in epoch seconds. A resumed agent reports "idle" just by
// starting. Done counts because a short turn can start and finish between
// two checks, leaving only done.
func agentActive(sid string, blocks []string) int64 {
	var newest int64
	for _, b := range blocks {
		out, ok := rex.Output("block", "call", "-s", sid, "-b", b, "program_status", "{}")
		if !ok {
			continue
		}
		var v struct {
			Records []struct {
				State     string `json:"state"`
				UpdatedAt string `json:"updated_at"`
			} `json:"records"`
		}
		if json.Unmarshal(out, &v) != nil {
			continue
		}
		var t int64
		for _, r := range v.Records {
			if r.State == "idle" {
				continue
			}
			e, ok := epoch.Parse(r.UpdatedAt)
			if !ok {
				t = 0
				break
			}
			t = max(t, e)
		}
		newest = max(newest, t)
	}
	return newest
}

// lastActivity is when anything last happened in a workspace, in epoch
// seconds: the newest of its agent last working, finishing or asking for
// something (kept in the record, since Rex forgets them on restart), its
// last commit, its changed files, and its creation or restore.
func lastActivity(f, sid, wid string) int64 {
	r := record(f)
	dir := r.Str("path")
	var blocks []string
	if windows, ok := rex.Windows(sid); ok {
		if w, ok := rex.FindWindow(windows, wid); ok {
			blocks = w.Blocks()
		}
	}
	agent := agentActive(sid, blocks)
	var saved int64
	for _, k := range []string{"last_active", "created_at"} {
		if r.Has(k) {
			if t, ok := epoch.Parse(r.Str(k)); ok {
				saved = max(saved, t)
			}
		}
	}
	if agent > saved {
		records.Update(f, "last_active", epoch.Format(agent))
		saved = agent
	}
	newest := saved
	// Not every agent reports to Rex every time, so also: the last message
	// in Claude Code's newest session transcript.
	if tr, ok := claude.NewestTranscript(claudeDir, dir); ok {
		if t, ok := claude.LastMessage(lines.Tail(tr, 200)); ok {
			newest = max(newest, t)
		}
	}
	if out, ok := git.Output(dir, "log", "-1", "--format=%ct"); ok {
		if t, err := strconv.ParseInt(out, 10, 64); err == nil {
			newest = max(newest, t)
		}
	}
	if out, ok := run.Output("git", "-C", dir, "ls-files", "-z", "-m", "-o", "--exclude-standard"); ok {
		changed := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
		if len(changed) > 200 {
			changed = changed[:200]
		}
		for _, c := range changed {
			if c == "" {
				continue
			}
			if st, err := os.Stat(filepath.Join(dir, c)); err == nil {
				newest = max(newest, st.ModTime().Unix())
			}
		}
	}
	return newest
}

// prBadge is "PR#123 open" for the branch's pull request, or "".
func prBadge(dir, branch string) string {
	out, ok := run.OutputIn(dir, env("TINYARMS_GH", "gh"), "pr", "view", branch, "--json", "number,state,isDraft")
	if !ok {
		return ""
	}
	var v struct {
		Number  json.Number `json:"number"`
		State   string      `json:"state"`
		IsDraft bool        `json:"isDraft"`
	}
	_ = json.Unmarshal(out, &v)
	state := strings.ToLower(v.State)
	if v.IsDraft && state == "open" {
		state = "draft"
	}
	return "PR#" + v.Number.String() + " " + state
}

// Refresh keeps repo sessions labeled with the repo name, and workspace
// tabs with "name · PR#123 open".
func Refresh() error {
	migrate()
	sessions, ok := rex.Sessions()
	if !ok {
		return nil
	}
	for _, r := range listRepos() {
		f := stateDir + "/sessions/" + repoKey(r)
		if !exists(f) {
			continue
		}
		sid, label := readTrim(f), repoLabel(r)
		for _, s := range sessions {
			if s.ID == sid && s.Label != "" && s.Label != label {
				rex.Quiet("session", "rename", sid, label)
			}
		}
	}
	staleDays, err := strconv.ParseFloat(os.Getenv("TINYARMS_STALE_DAYS"), 64)
	if err != nil {
		staleDays = 3
	}
	for _, f := range allRecords() {
		r := record(f)
		if r.Str("status") != "active" || r.Str("window_id") == "" {
			continue
		}
		sid, wid := r.Str("session_id"), r.Str("window_id")
		windows, _ := rex.Windows(sid)
		w, _ := rex.FindWindow(windows, wid)
		current := w.Label
		if current == "" {
			continue // tab was closed outside tinyarms
		}
		dir := r.Str("path")
		branch := git.CurrentBranch(dir)
		if branch == "" {
			branch = r.Str("branch")
		}
		badge := prBadge(dir, branch)
		// A tab renamed in Rex keeps its new name as the workspace's display
		// name; tinyarms only adds the mark and the PR state around it.
		display := r.Or("display", "name")
		typed := strings.TrimSuffix(strings.TrimPrefix(current, tabMark+" "), " "+staleMark)
		typed, _, _ = strings.Cut(typed, " · ")
		if typed != "" && typed != display {
			display = typed
			records.Update(f, "display", display)
		}
		want := tabMark + " " + display
		if badge != "" {
			want += " · " + badge
		}
		if float64(time.Now().Unix()-lastActivity(f, sid, wid)) > staleDays*86400 {
			want += " " + staleMark
		}
		if current != want {
			rex.Quiet("window", "rename", "-s", sid, wid, want)
		}
	}
	return nil
}

// ---------- migrations ----------

// migrateKeys renames records, sessions and ready checkouts, which used to
// be named after the repo's folder alone, to the repo's key, once.
// Workspace folders stay where they are: each record holds its folder's path.
func migrateKeys() {
	done := stateDir + "/keys.migrated"
	if exists(done) {
		return
	}
	l, ok, _ := lock.Wait(stateDir+"/migrate.lock", 60*time.Second)
	if !ok {
		return
	}
	defer l.Release()
	if !exists(done) {
		migrateKeysOnce()
	}
}

func migrateKeysOnce() {
	for _, f := range allRecords() {
		r := record(f)
		if want := stateFile(r.Str("repo"), r.Str("name")); f != want && !exists(want) {
			os.Rename(f, want)
		}
	}
	for _, r := range listRepos() {
		if repoKey(r) == filepath.Base(r) {
			continue
		}
		// The old session file is this repo's, unless two repos shared the
		// name; then the repo's session is the one its open workspaces are in.
		if !exists(stateDir + "/sessions/" + repoKey(r)) {
			old := stateDir + "/sessions/" + filepath.Base(r)
			if repoLabel(r) == filepath.Base(r) {
				if exists(old) {
					setRepoSession(r, readTrim(old))
				}
			} else {
				for _, f := range allRecords() {
					rec := record(f)
					if rec.Str("repo") == r && rec.Str("status") == "active" {
						setRepoSession(r, rec.Str("session_id"))
						break
					}
				}
			}
		}
		// The old ready checkout is rebuilt under the new name on the next New.
		if old := spares + "/" + filepath.Base(r); exists(old) && git.IsWorktree(r, old) {
			git.Quiet(r, "worktree", "remove", "--force", old)
		}
	}
	keys := map[string]bool{}
	for _, r := range listRepos() {
		keys[repoKey(r)] = true
	}
	ents, _ := os.ReadDir(stateDir + "/sessions")
	for _, e := range ents {
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") && !keys[e.Name()] {
			os.Remove(stateDir + "/sessions/" + e.Name())
		}
	}
	touch(stateDir + "/keys.migrated")
}

// Migrate brings old records up to date, and forgets archived workspaces
// whose branch is gone, before a command that works on workspaces.
func Migrate() {
	migrate()
	pruneDeadRecords()
}

// migrate adopts the sessions of workspaces made before repo grouping, which
// had a session each: one becomes the repo's session if the repo has none
// yet; either way, its tab is recorded.
func migrate() {
	migrateKeys()
	for _, f := range allRecords() {
		r := record(f)
		if r.Str("status") != "active" || r.Str("window_id") != "" {
			continue
		}
		sid, repo, name := r.Str("session_id"), r.Str("repo"), r.Str("name")
		if !rex.SessionExists(sid) {
			continue
		}
		windows, _ := rex.Windows(sid)
		if len(windows) == 0 || windows[0].ID == "" {
			continue
		}
		wid := windows[0].ID
		if repoSession(repo) == "" {
			setRepoSession(repo, sid)
			rex.Quiet("session", "rename", sid, repoLabel(repo))
		}
		rex.Quiet("window", "rename", "-s", sid, wid, tabMark+" "+name)
		records.Update(f, "window_id", wid)
	}
}
