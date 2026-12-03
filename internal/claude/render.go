package claude

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/vercel-labs/rex-tinyarms/internal/view"
)

var (
	reminder = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>\s*`)
	notice   = regexp.MustCompile(`<task-notification>|^\[SYSTEM NOTIFICATION`)
)

// Render is what a subagent pane shows for one transcript line: the task,
// what the subagent says, each tool it calls, and failed tool calls. Not the
// reminders and background-task notices Claude injects as user messages.
func Render(line string) []string {
	var r struct {
		Type    string `json:"type"`
		Message struct {
			Content any `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(line), &r) != nil {
		return nil
	}
	var out []string
	parts, _ := r.Message.Content.([]any)
	switch {
	case r.Type == "assistant":
		for _, p := range parts {
			c, _ := p.(map[string]any)
			switch c["type"] {
			case "text":
				if s := view.TrimEnd(view.Text(c["text"])); s != "" {
					out = append(out, s)
				}
			case "tool_use":
				out = append(out, view.Tool(c["name"], c["input"]))
			}
		}
	case r.Type == "user":
		if s, ok := r.Message.Content.(string); ok {
			s = reminder.ReplaceAllString(s, "")
			if s != "" && !notice.MatchString(s) {
				out = append(out, view.Task(s))
			}
			break
		}
		for _, p := range parts {
			c, _ := p.(map[string]any)
			if c["type"] != "tool_result" || c["is_error"] != true {
				continue
			}
			what := c["content"]
			if list, ok := what.([]any); ok {
				var texts []string
				for _, x := range list {
					t := ""
					if m, ok := x.(map[string]any); ok && m["text"] != nil && m["text"] != false {
						t = view.Text(m["text"])
					}
					texts = append(texts, t)
				}
				what = strings.Join(texts, " ")
			}
			out = append(out, view.Failed(what))
		}
	}
	return out
}
