package apphealth

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Report is what is wrong right now, made to be sent as a message.
type Report struct {
	Errors, Warnings int
	Unread           int // apps that could not be read
	Watched          int

	apps []reportApp
}

type reportApp struct {
	id, name string
	lines    []string
}

// Report sums up the last reading. What was solved or ignored is left out,
// and so is a problem that was not there the last time, also when it can
// come back. What an app said earlier says nothing when it cannot be read.
func (v View) Report(now time.Time) Report {
	var r Report
	names, unread := map[string]string{}, map[string]bool{}
	for _, a := range v.Apps {
		if a.Status == "off" {
			continue
		}
		names[a.ID] = a.Name
		r.Watched++
		if a.Status == "unread" || a.Status == "waiting" {
			unread[a.ID] = true
			r.Unread++
		}
	}
	add := func(id, line string) {
		at := slices.IndexFunc(r.apps, func(a reportApp) bool { return a.id == id })
		if at < 0 {
			at = len(r.apps)
			r.apps = append(r.apps, reportApp{id: id, name: names[id]})
		}
		r.apps[at].lines = append(r.apps[at].lines, line)
	}
	for _, i := range v.Issues {
		if i.SolvedAt != nil || i.Ignored != "" || i.Gone || i.Severity == SevInfo {
			continue
		}
		in := []string{}
		for _, id := range append([]string{i.App}, i.Also...) {
			if !unread[id] {
				in = append(in, id)
			}
		}
		if len(in) == 0 {
			continue
		}
		word := "Warning"
		if i.Severity == SevError {
			word = "Error"
			r.Errors++
		} else {
			r.Warnings++
		}
		line := word + ": " + i.Title + " (" + span(now.Sub(i.Since)) + ")"
		if len(in) > 1 {
			also := []string{}
			for _, id := range in[1:] {
				also = append(also, names[id])
			}
			line += ", also in " + strings.Join(also, ", ")
		}
		add(in[0], line)
	}
	for _, a := range v.Apps {
		if !unread[a.ID] {
			continue
		}
		line := "Not read"
		if a.Error != "" {
			line += ": " + a.Error
		}
		if a.LastRead != nil {
			line += " (last read " + span(now.Sub(*a.LastRead)) + " ago)"
		}
		add(a.ID, line)
	}
	return r
}

// OK tells that every app was read and nothing is wrong.
func (r Report) OK() bool { return r.Errors+r.Warnings+r.Unread == 0 }

func (r Report) Title() string {
	var parts []string
	if r.Errors > 0 {
		parts = append(parts, count(r.Errors, "error"))
	}
	if r.Warnings > 0 {
		parts = append(parts, count(r.Warnings, "warning"))
	}
	if r.Unread > 0 {
		parts = append(parts, count(r.Unread, "app")+" not read")
	}
	switch len(parts) {
	case 0:
		return "App health: nothing to fix"
	case 1:
		return "App health: " + parts[0]
	}
	return "App health: " + strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// Text lists the problems by app, in at most limit bytes. With markdown the
// names are bold, and signs in the texts cannot change how they look.
func (r Report) Text(markdown bool, limit int) string {
	if r.OK() {
		return count(r.Watched, "app") + " read, and nothing to fix."
	}
	plain := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		if markdown {
			s = reMarkdown.Replace(s)
		}
		return s
	}
	const room = 60 // for the line that tells how many are left out
	var b strings.Builder
	left := 0
	for _, a := range r.apps {
		head := plain(a.name)
		if markdown {
			head = "**" + head + "**"
		}
		head += "\n"
		if b.Len() > 0 {
			head = "\n" + head
		}
		for _, l := range a.lines {
			l = "- " + plain(l) + "\n"
			if left > 0 || b.Len()+len(head)+len(l) > limit-room {
				left++
				continue
			}
			b.WriteString(head + l)
			head = ""
		}
	}
	if left > 0 {
		fmt.Fprintf(&b, "\n%d more in App health.", left)
	}
	return strings.TrimSpace(b.String())
}

var reMarkdown = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "`", "\\`", "~", `\~`, "|", `\|`, "[", `\[`, "<", `\<`)

func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// span is the length of time in the same words as on the page.
func span(d time.Duration) string {
	switch m := int(d.Round(time.Minute) / time.Minute); {
	case m < 1:
		return "less than a minute"
	case m < 60:
		return count(m, "minute")
	case m < 48*60:
		return count(m/60, "hour")
	default:
		return count(m/1440, "day")
	}
}
