package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// Statuses of a checked file.
const (
	statusFresh     = "fresh"
	statusStale     = "stale"
	statusUnchecked = "unchecked"
)

type fileResult struct {
	Path      string   `json:"path"`
	Generator string   `json:"generator"`
	Versions  string   `json:"versions,omitempty"`
	Source    string   `json:"source,omitempty"`
	Status    string   `json:"status"`
	Findings  []string `json:"findings,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

func (r *fileResult) stale(msg string) {
	if r.Status != statusUnchecked {
		r.Status = statusStale
	}
	r.Findings = append(r.Findings, msg)
}

func (r *fileResult) unchecked(reason string) {
	r.Status = statusUnchecked
	if r.Reason == "" {
		r.Reason = reason
	}
}

type report struct {
	Files   []*fileResult  `json:"files"`
	Other   map[string]int `json:"otherGenerators"`
	Skipped []string       `json:"skipped,omitempty"`
	Stale   int            `json:"stale"`
	Checked int            `json:"fresh"`
	Refused int            `json:"unchecked"`
	// Trusted is false when any file genstale should check couldn't be
	// checked, or nothing was checked at all.
	Trusted bool   `json:"trusted"`
	Problem string `json:"problem,omitempty"`
}

func (r *report) finish() {
	r.Stale, r.Checked, r.Refused = 0, 0, 0
	for _, f := range r.Files {
		switch f.Status {
		case statusStale:
			r.Stale++
		case statusFresh:
			r.Checked++
		default:
			r.Refused++
		}
	}
	r.Trusted = r.Refused == 0 && len(r.Files) > 0
	switch {
	case len(r.Files) == 0 && len(r.Other) == 0:
		r.Problem = "no generated Go files found, so nothing was checked"
	case len(r.Files) == 0:
		r.Problem = "no generated files from a generator genstale checks (protoc-gen-go, protoc-gen-go-grpc, protoc-gen-gogo, stringer, controller-gen, deepcopy-gen), so nothing was checked"
	case r.Refused > 0:
		r.Problem = fmt.Sprintf("%d of %d generated files couldn't be checked, so this result is incomplete", r.Refused, len(r.Files))
	}
}

func writeJSON(w io.Writer, r *report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

func writeText(w io.Writer, r *report) {
	counts := map[string]int{}
	for _, f := range r.Files {
		counts[f.Generator]++
	}
	fmt.Fprintf(w, "genstale: %s found: %s.\n", plural2(len(r.Files), "generated file"), countList(counts))
	switch {
	case r.Stale == 0 && r.Refused == 0 && len(r.Files) > 0:
		fmt.Fprintln(w, "All match their sources.")
	default:
		var parts []string
		if r.Stale > 0 {
			parts = append(parts, fmt.Sprintf("%d stale", r.Stale))
		}
		if r.Checked > 0 {
			parts = append(parts, fmt.Sprintf("%d up to date", r.Checked))
		}
		if r.Refused > 0 {
			parts = append(parts, fmt.Sprintf("%d could not be checked", r.Refused))
		}
		if len(parts) > 0 {
			fmt.Fprintln(w, strings.Join(parts, ", ")+".")
		}
	}
	if len(r.Other) > 0 {
		fmt.Fprintf(w, "Not checked, no check for these generators: %s.\n", countList(r.Other))
	}
	if len(r.Skipped) > 0 {
		fmt.Fprintf(w, "Skipped with -skip: %s.\n", strings.Join(r.Skipped, ", "))
	}
	for _, f := range r.Files {
		if f.Status != statusStale {
			continue
		}
		fmt.Fprintf(w, "\nSTALE      %s", f.Path)
		if f.Source != "" {
			fmt.Fprintf(w, "  (from %s)", f.Source)
		}
		fmt.Fprintln(w)
		for _, m := range f.Findings {
			fmt.Fprintln(w, wrap("  "+m, "    ", 80))
		}
		fmt.Fprintln(w, wrap("  Regenerate it"+regenHint(f)+".", "    ", 80))
	}
	for _, f := range r.Files {
		if f.Status != statusUnchecked {
			continue
		}
		fmt.Fprintf(w, "\nUNCHECKED  %s\n", f.Path)
		fmt.Fprintln(w, wrap("  "+f.Reason, "    ", 80))
	}
	if r.Problem != "" {
		fmt.Fprintf(w, "\ngenstale: %s.\n", r.Problem)
	}
}

// writeMarkdown prints the same result as a GitHub comment: one heading per
// stale or unchecked file, its findings or reason underneath, and a
// regenerate hint.
func writeMarkdown(w io.Writer, r *report) {
	fmt.Fprintf(w, "## genstale: %d stale, %d up to date, %d unchecked\n", r.Stale, r.Checked, r.Refused)
	if r.Stale == 0 && r.Refused == 0 && len(r.Files) > 0 {
		fmt.Fprintln(w, "All match their sources.")
	}
	for _, f := range r.Files {
		if f.Status != statusStale && f.Status != statusUnchecked {
			continue
		}
		fmt.Fprintf(w, "\n### `%s` (%s)\n", filepath.ToSlash(f.Path), f.Status)
		if f.Status == statusStale {
			for _, m := range f.Findings {
				fmt.Fprintf(w, "- %s\n", m)
			}
			fmt.Fprintf(w, "\nRegenerate it%s.\n", regenHint(f))
		} else {
			fmt.Fprintf(w, "- %s\n", f.Reason)
		}
	}
	if len(r.Other) > 0 {
		fmt.Fprintf(w, "\nNot checked, no check for these generators: %s.\n", countList(r.Other))
	}
	if len(r.Skipped) > 0 {
		fmt.Fprintf(w, "Skipped with -skip: %s.\n", strings.Join(r.Skipped, ", "))
	}
	if r.Problem != "" {
		fmt.Fprintf(w, "\n> genstale: %s.\n", r.Problem)
	}
}

func regenHint(f *fileResult) string {
	if f.Versions != "" {
		return " (it was made with " + f.Versions + ")"
	}
	if strings.HasPrefix(f.Generator, `"stringer`) {
		return " with " + strings.Trim(f.Generator, `"`)
	}
	return " with " + f.Generator
}

func countList(m map[string]int) string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		name := k
		if strings.HasPrefix(k, `"stringer`) {
			name = "stringer"
		}
		parts = append(parts, fmt.Sprintf("%d %s", m[k], name))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(mergeCounts(parts), ", ")
}

// mergeCounts adds up entries that ended with the same name, such as two
// stringer headers with different arguments.
func mergeCounts(parts []string) []string {
	total := map[string]int{}
	var order []string
	for _, p := range parts {
		var n int
		var name string
		fmt.Sscanf(p, "%d", &n)
		name = strings.TrimSpace(strings.TrimPrefix(p, fmt.Sprint(n)))
		if _, ok := total[name]; !ok {
			order = append(order, name)
		}
		total[name] += n
	}
	var out []string
	for _, name := range order {
		out = append(out, fmt.Sprintf("%d %s", total[name], name))
	}
	return out
}

func plural2(n int, s string) string {
	if n == 1 {
		return "1 " + s
	}
	return fmt.Sprintf("%d %ss", n, s)
}

// wrap breaks long lines at spaces; continuation lines get indent.
func wrap(s, indent string, width int) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		for len(line) > width {
			cut := strings.LastIndex(line[:width], " ")
			if cut <= len(indent) {
				break
			}
			out = append(out, line[:cut])
			line = indent + strings.TrimLeft(line[cut:], " ")
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
