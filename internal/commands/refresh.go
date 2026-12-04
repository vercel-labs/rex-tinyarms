package commands

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/git"
	"github.com/vercel-labs/rex-tinyarms/internal/lock"
	"github.com/vercel-labs/rex-tinyarms/internal/records"
	"github.com/vercel-labs/rex-tinyarms/internal/rex"
	"github.com/vercel-labs/rex-tinyarms/internal/run"
)

// prBadge is "PR#123 open" for the branch's pull request, or "".
func (a *App) prBadge(dir, branch string) string {
	cmd := exec.Command(a.gh, "pr", "view", branch, "--json", "number,state,isDraft")
	cmd.Dir = dir
	out, ok := run.Output(cmd)
	var v struct {
		Number  int    `json:"number"`
		State   string `json:"state"`
		IsDraft bool   `json:"isDraft"`
	}
	if !ok || json.Unmarshal(out, &v) != nil || v.Number == 0 {
		return ""
	}
	state := strings.ToLower(v.State)
	if v.IsDraft && state == "open" {
		state = "draft"
	}
	return "PR#" + strconv.Itoa(v.Number) + " " + state
}

// badgeEvery is how often a workspace's PR badge is looked up again when
// its branch and commit haven't changed: often enough to catch a PR opened,
// merged, closed or marked ready on GitHub within a few minutes, without a
// gh call per workspace every minute.
const badgeEvery = 5 * time.Minute

// badges remembers each workspace's PR badge between the watcher's rounds.
type badges map[string]badge // by folder

type badge struct {
	branch, commit, text string
	at                   time.Time
}

// get is the badge for a folder at this branch and commit. It's looked up
// again when either changed, or after badgeEvery; a merged PR stays merged.
func (b badges) get(a *App, dir, branch, commit string) string {
	c, seen := b[dir]
	if seen && c.branch == branch && c.commit == commit && commit != "" &&
		(strings.HasSuffix(c.text, " merged") || time.Since(c.at) < badgeEvery) {
		return c.text
	}
	text := a.prBadge(dir, branch)
	b[dir] = badge{branch, commit, text, time.Now()}
	return text
}

// ---------- migrations ----------

// migrateKeys renames records, sessions and ready checkouts, which used to
// be named after the repo's folder alone, to the repo's key, once.
// Workspace folders stay where they are: each record holds its folder's path.
func (a *App) migrateKeys() {
	done := a.state + "/keys.migrated"
	if exists(done) {
		return
	}
	l, ok, err := lock.Wait(a.state+"/migrate.lock", 60*time.Second)
	if err != nil || !ok {
		return // another process is migrating; the next command tries again
	}
	defer l.Release()
	if exists(done) {
		return
	}
	if err := a.migrateKeysOnce(); err != nil {
		a.logf("migrating to repo keys: %v; trying again next time", err)
		return
	}
	if err := touch(done); err != nil {
		a.logf("can't note the migration to repo keys: %v", err)
	}
}

func (a *App) migrateKeysOnce() error {
	var errs []error
	for _, r := range a.workspaces() {
		repo, name := r.Str("repo"), r.Str("name")
		if repo == "" || name == "" {
			continue
		}
		if want := a.stateFile(repo, name); r.File != want && !exists(want) {
			errs = append(errs, os.Rename(r.File, want))
		}
	}
	for _, repo := range a.listRepos() {
		if a.repoKey(repo) == filepath.Base(repo) {
			continue
		}
		// The old session file is this repo's, unless two repos shared the
		// name; then the repo's session is the one its open workspaces are in.
		if !exists(a.sessionFile(repo)) {
			old := a.sessions() + "/" + filepath.Base(repo)
			if a.repoLabel(repo) == filepath.Base(repo) {
				if sid := readTrim(old); sid != "" {
					errs = append(errs, a.setRepoSession(repo, sid))
				}
			} else {
				for _, r := range a.active() {
					if r.Str("repo") == repo {
						errs = append(errs, a.setRepoSession(repo, r.Str("session_id")))
						break
					}
				}
			}
		}
		// The old ready checkout is rebuilt under the new name on the next New.
		if old := a.spares + "/" + filepath.Base(repo); exists(old) && git.IsWorktree(repo, old) && !git.RemoveWorktree(repo, old) {
			errs = append(errs, errors.New("can't remove the old ready checkout "+old))
		}
	}
	keys := map[string]bool{}
	for _, r := range a.listRepos() {
		keys[a.repoKey(r)] = true
	}
	ents, err := os.ReadDir(a.sessions())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, e := range ents {
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") && !keys[e.Name()] {
			errs = append(errs, os.Remove(a.sessions()+"/"+e.Name()))
		}
	}
	return errors.Join(errs...)
}

// Migrate brings old records up to date, and forgets archived workspaces
// whose branch is gone, before a command that works on workspaces.
func (a *App) Migrate() {
	a.migrate()
	a.pruneDeadRecords()
}

// migrate adopts the sessions of workspaces made before repo grouping, which
// had a session each: one becomes the repo's session if the repo has none
// yet; either way, its tab is recorded.
func (a *App) migrate() {
	a.migrateKeys()
	var old []*records.Record
	for _, r := range a.workspaces() {
		if r.Str("status") == "active" && r.Str("window_id") == "" && r.Str("session_id") != "" {
			old = append(old, r)
		}
	}
	if len(old) == 0 {
		return
	}
	t := a.readTabs()
	sessions, _ := t.list()
	for _, r := range old {
		sid, repo, name := r.Str("session_id"), r.Str("repo"), r.Str("name")
		if !rex.Listed(sessions, sid) {
			continue
		}
		windows, _ := t.of(sid)
		if len(windows) == 0 || windows[0].ID == "" {
			continue
		}
		wid := windows[0].ID
		if a.repoSession(repo) == "" {
			if err := a.setRepoSession(repo, sid); err != nil {
				a.logf("%s: can't adopt its session for the repo: %v", name, err)
				continue
			}
			a.rex.RenameSession(sid, a.repoLabel(repo))
		}
		a.rex.RenameWindow(sid, wid, tabMark+" "+name)
		if err := records.Update(r.File, func(r *records.Record) { r.SetString("window_id", wid) }); err != nil {
			a.logf("%s: can't note its tab: %v", name, err)
		}
	}
}
