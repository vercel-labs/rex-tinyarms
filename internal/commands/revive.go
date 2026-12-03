package commands

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/agents"
	"github.com/vercel-labs/rex-tinyarms/internal/epoch"
	"github.com/vercel-labs/rex-tinyarms/internal/records"
	"github.com/vercel-labs/rex-tinyarms/internal/repos"
	"github.com/vercel-labs/rex-tinyarms/internal/rex"
	"github.com/vercel-labs/rex-tinyarms/internal/run"
	"github.com/vercel-labs/rex-tinyarms/internal/view"
)

// ---------- resuming agents after a restart ----------
// Rex restores sessions, tabs and panes across a server restart (same IDs,
// same folders), but each pane comes back as a fresh shell. tinyarms
// remembers which panes were running an agent and, after a restart, offers
// to resume each one in its pane.

var (
	snapshotFile string // panes running an agent on this server
	reviveFile   string // the same, from before a restart, awaiting an answer
	declinedFile string // what was declined, for `tinyarms revive` later
)

// A saved list of panes: snapshot.json, revive.json, revive.declined.json.
type paneList struct {
	Instance string            `json:"instance"`
	SavedAt  string            `json:"saved_at"`
	Panes    []json.RawMessage `json:"panes"`
}

type pane struct {
	SessionID    string  `json:"session_id"`
	BlockID      string  `json:"block_id"`
	Where        string  `json:"where"`
	Cwd          string  `json:"cwd"`
	Agent        string  `json:"agent"`
	Conversation *string `json:"conversation"`
}

func readPanes(file string) (paneList, bool) {
	b, err := os.ReadFile(file)
	if err != nil {
		return paneList{}, false
	}
	var l paneList
	return l, json.Unmarshal(b, &l) == nil
}

// reviveCheck sets the saved list aside for the prompt if it came from
// another server instance: the server restarted, and the new server's saves
// mustn't replace it.
func reviveCheck() {
	// A newer restart replaces a list still waiting from an older one: what
	// ran just before this restart is what matters.
	if !exists(snapshotFile) {
		return
	}
	now := rex.InstanceID()
	if now == "" {
		return
	}
	saved, _ := readPanes(snapshotFile)
	if saved.Instance == now {
		return
	}
	if len(saved.Panes) > 0 {
		os.Rename(snapshotFile, reviveFile)
	} else {
		os.Remove(snapshotFile)
	}
}

// sessionSaved says which sessions to save. Tests restrict this with
// TINYARMS_ONLY_SESSIONS=<prefix>; otherwise test sessions (tinyarms-test-*)
// are skipped.
func sessionSaved(label string) bool {
	if only := os.Getenv("TINYARMS_ONLY_SESSIONS"); only != "" {
		return strings.HasPrefix(label, only)
	}
	return !strings.HasPrefix(label, "tinyarms-test-")
}

func childPIDs(pid string) []string {
	out, _ := run.Output("pgrep", "-P", pid)
	return run.Lines(out)
}

func processArgs(pid string) []string {
	out, _ := run.Output("ps", "-o", "args=", "-p", pid)
	return agents.Words(run.Trim(out))
}

// agentInPane finds the configured agent running in a pane: the pane's
// process or one or two levels below it (workspace tabs run the agent under
// a small wrapper).
func agentInPane(list []agents.Agent, pid string) (agentPID, name string, ok bool) {
	programs := agents.Programs(list)
	pids := []string{pid}
	children := childPIDs(pid)
	pids = append(pids, children...)
	for _, c := range children {
		pids = append(pids, childPIDs(c)...)
	}
	for _, p := range pids {
		if name, ok := agents.InPane(programs, processArgs(p)); ok {
			return p, name, true
		}
	}
	return "", "", false
}

// Snapshot saves which panes run an agent.
func Snapshot() { withLock("snapshot", snapshotOnce) }

func snapshotOnce() {
	inst := rex.InstanceID()
	if inst == "" {
		return
	}
	if old, _ := readPanes(snapshotFile); exists(snapshotFile) && old.Instance != inst {
		reviveCheck()
	}
	sessions, ok := rex.Sessions()
	if !ok {
		return
	}
	list := loadAgents()
	prev, _ := readPanes(snapshotFile)
	var panes []json.RawMessage
	for _, s := range sessions {
		if !sessionSaved(s.Label) {
			continue
		}
		// A session that can't be read aborts the save: a partial list is
		// worse than the last one. A pane that can't answer keeps its last entry.
		view, ok := rex.SessionView(s.ID)
		if !ok {
			return
		}
		for _, w := range view.Windows {
			for _, l := range w.Layers {
				if l.Kind != "tiled" {
					continue
				}
				for _, b := range l.Blocks {
					p, ok := rex.PaneProcess(s.ID, b.ID)
					if !ok {
						for _, old := range prev.Panes {
							var o struct {
								BlockID string `json:"block_id"`
							}
							if json.Unmarshal(old, &o) == nil && o.BlockID == b.ID {
								panes = append(panes, old)
							}
						}
						continue
					}
					if p.Foreground == nil || p.Foreground.PID.String() == "" {
						continue
					}
					apid, name, ok := agentInPane(list, p.Foreground.PID.String())
					if !ok {
						continue
					}
					var conv *string
					a, _ := agents.Find(list, name)
					if c := a.SessionFromArgs(processArgs(apid)); c != "" {
						conv = &c
					}
					tab, _, _ := strings.Cut(w.Label, " · ")
					tab = strings.TrimPrefix(tab, tabMark+" ")
					panes = append(panes, json.RawMessage(rex.Compact(pane{s.ID, b.ID, s.Label + " / " + tab, p.Cwd(), name, conv})))
				}
			}
		}
	}
	if panes == nil {
		panes = []json.RawMessage{}
	}
	b := records.Indent([]byte(rex.Compact(paneList{inst, epoch.Now(), panes})))
	if os.WriteFile(snapshotFile+".tmp", b, 0o644) == nil {
		os.Rename(snapshotFile+".tmp", snapshotFile)
	}
}

// Revive resumes the agent in each pane that ran it before the restart. A
// pane is used only if Rex brought it back in the same folder and it's
// sitting at a shell, so nothing is typed into a pane that's busy or now
// holds something else.
func Revive(args []string) error {
	file := ""
	if len(args) > 0 {
		file = args[0]
	}
	if file == "" {
		file = declinedFile
		if exists(reviveFile) {
			file = reviveFile
		}
	}
	if !exists(file) {
		return die("no saved panes to resume")
	}
	saved, _ := readPanes(file)
	list := loadAgents()
	resumed := 0
	done := map[string]string{}
	for _, raw := range saved.Panes {
		var p map[string]any
		json.Unmarshal(raw, &p)
		str := func(k string) string {
			v := p[k]
			if v == nil || v == false {
				return ""
			}
			return fmt.Sprint(v)
		}
		sid, bid, where, conv, cwd, name := str("session_id"), str("block_id"), str("where"), str("conversation"), str("cwd"), str("agent")
		if p["where"] == nil {
			where = "null"
		}
		if p["cwd"] == nil {
			cwd = "null"
		}
		if name == "" {
			name = "Claude Code"
		}
		if name == "claude" {
			name = "Claude Code" // saved before agents were configurable
		}
		// A known session is resumed in one pane only. Without an id, each
		// pane continues its folder's latest session, rather than one pane
		// going without.
		key := name + " " + conv
		if conv != "" && done[key] != "" {
			infof("Skipped %s: that session is resumed in %s.", where, done[key])
			continue
		}
		proc, ok := rex.PaneProcess(sid, bid)
		if !ok {
			infof("Skipped %s: the pane is gone.", where)
			continue
		}
		if repos.Resolve(proc.Cwd()) != repos.Resolve(cwd) {
			infof("Skipped %s: it's in a different folder now.", where)
			continue
		}
		argv0 := ""
		if proc.Foreground != nil {
			argv0 = strings.TrimPrefix(lastPart(proc.Foreground.Argv0), "-")
		}
		switch argv0 {
		case "zsh", "bash", "fish", "sh":
		default:
			infof("Skipped %s: something is running there.", where)
			continue
		}
		a, _ := agents.Find(list, name)
		line := a.ResumeCommand(conv)
		if line == "" {
			infof("Skipped %s: %s has no resume command.", where, name)
			continue
		}
		rex.Quiet("send", "-s", sid, "-b", bid, "--", line+"\r")
		infof("Resumed %s in %s", name, where)
		resumed++
		done[key] = where
	}
	infof("Resumed %d of %d.", resumed, len(saved.Panes))
	if file == reviveFile || file == declinedFile {
		os.Remove(file)
	}
	return nil
}

// RevivePrompt waits, after a restart, for the app to show a session, then
// asks there.
func RevivePrompt() error {
	if _, ok := onlyOne("revive-prompt"); !ok {
		return nil
	}
	for i := 0; i < 120; i++ {
		if !exists(reviveFile) {
			return nil
		}
		sid := os.Getenv("TINYARMS_PROMPT_SESSION")
		if sid == "" {
			if sessions, _ := rex.Sessions(); len(sessions) > 0 {
				sid = sessions[len(sessions)-1].ID
			}
		}
		if sid != "" {
			if view, _ := rex.SessionView(sid); view.ActiveWindowID != "" {
				// Popups start with Rex's environment; carry tinyarms's own settings over.
				cmd := []string{"env"}
				for _, e := range os.Environ() {
					if strings.HasPrefix(e, "TINYARMS_") && !strings.HasPrefix(e, "TINYARMS_PROMPT_SESSION=") {
						cmd = append(cmd, e)
					}
				}
				cmd = append(cmd, "TINYARMS_HOME="+wsHome, self, "ui", "revive")
				var b layerBlock
				b.Block.Flavor = "com.superlogical.terminal.shell"
				b.Block.Label = "tinyarms revive"
				b.Block.Options.Cwd = home
				b.Block.Options.Command = cmd
				if rex.QuietOut("api", "call", "-s", sid, "session.new_layer", rex.Compact(struct {
					WindowID string     `json:"window_id"`
					Bounds   []float64  `json:"bounds"`
					Focus    bool       `json:"focus"`
					Layout   layerBlock `json:"layout"`
				}{view.ActiveWindowID, []float64{0.15, 0.15, 0.7, 0.6}, true, b})) {
					return nil
				}
			}
		}
		time.Sleep(2 * time.Second)
	}
	return nil
}

// ReviveUI asks whether to resume the agents that ran before the restart.
func ReviveUI() error {
	if !exists(reviveFile) {
		info("Nothing to resume.")
		return nil
	}
	saved, _ := readPanes(reviveFile)
	n := len(saved.Panes)
	// Flag this pane as waiting on you (Rex's program status), so the
	// question shows in the Activity sidebar and as a notification, wherever
	// it opened.
	msg := base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("Resume %d coding agents after the restart?", n)))
	fmt.Printf("\x1b]7501;state=blocked:kind=question:app=tinyarms:msg=%s\x1b\\", msg)
	at := strings.Replace(strings.Replace(saved.SavedAt, "T", " ", 1), "Z", " UTC", 1)
	fmt.Printf("Rex restarted. Coding agents were running in these panes (saved %s):\n\n", at)
	for _, raw := range saved.Panes {
		var p struct {
			Where any `json:"where"`
			Agent any `json:"agent"`
		}
		json.Unmarshal(raw, &p)
		name := p.Agent
		if name == nil || name == false {
			name = "Claude Code"
		}
		fmt.Printf("  %s  (%s)\n", view.Text(p.Where), view.Text(name))
	}
	fmt.Printf("\nResume them in all %d? [Y/n] ", n)
	reply, ok := readLine()
	if !ok {
		return failed
	}
	if strings.HasPrefix(reply, "n") || strings.HasPrefix(reply, "N") {
		os.Rename(reviveFile, declinedFile)
		info("Not resumed. Run 'tinyarms revive' to resume them later.")
		return nil
	}
	return Revive([]string{reviveFile})
}
