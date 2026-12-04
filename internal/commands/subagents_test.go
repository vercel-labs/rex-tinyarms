package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A title is text the agent wrote. Its control characters show as characters
// in the pane's label and in the title the pane prints: here an OSC 0 title
// change after each agent's title, in copies of the adapters' fixtures.
func TestSubagentTitleShowsControlCharacters(t *testing.T) {
	const sent, shown = `\u001b]0;x\u0007`, "␛]0;x␇"
	dir := t.TempDir()
	copyWith := func(from, to, old string) string {
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, []byte(strings.Replace(string(b), old+`"`, old+sent+`"`, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		return to
	}
	copyWith("../claude/testdata/agent-a1b2c3d4e5f6a7b8c.meta.json", dir+"/agent-a1.meta.json", "Review the change")
	for log, title := range map[string]string{
		dir + "/agent-a1.jsonl": "Review the change" + shown,
		copyWith("../fx/testdata/log.jsonl", dir+"/fx1/log.jsonl", "Docs audit"): "Docs audit" + shown,
	} {
		if got := subagentTitle(log); got != title {
			t.Errorf("subagentTitle = %q, want %q", got, title)
		}
		in := &standIn{}
		a := testApp(t, in)
		a.newSubagentWatch().show("sid", "window:w1", log, a.shownFile("window:w1", log))
		if label := `"label":"◇ ` + title + `"`; len(in.calls) != 1 || !strings.Contains(in.calls[0], label) {
			t.Errorf("the pane was opened with %q, want %s", in.calls, label)
		}
	}
}

// A plain file per tab, as earlier versions kept, gives way to the tab's
// folder: it no longer fails every pane for that tab.
func TestOldSubagentFilesGo(t *testing.T) {
	a := testApp(t, &standIn{})
	dir := a.state + "/subagents"
	wid := "window:01a241b8-ac1a-7007-9313-70eb002ef1bc"
	old := dir + "/01a241b8-ac1a-7007-9313-70eb002ef1bc"
	if err := os.MkdirAll(dir+"/other-tab", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{old, dir + "/.keep", dir + "/other-tab/agent-a1"} {
		if err := os.WriteFile(f, []byte("/some/agent-a0.jsonl\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.Subagents([]string{"--once"})
	if _, err := os.Stat(old); err == nil {
		t.Error("the old file is still there")
	}
	for _, f := range []string{dir + "/.keep", dir + "/other-tab/agent-a1"} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	shown := a.shownFile(wid, "/c/projects/p/conv1/subagents/agent-a1.jsonl")
	if err := os.MkdirAll(filepath.Dir(shown), 0o755); err != nil {
		t.Errorf("the tab's folder can't be made: %v", err)
	}
}
