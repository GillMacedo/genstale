package tests

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestReadmeExamples runs every "$ " line in README.md from the repository
// root and compares its output with the lines under it.
func TestReadmeExamples(t *testing.T) {
	b, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	n := 0
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "    $ ") {
			continue
		}
		cmdline := strings.TrimPrefix(lines[i], "    $ ")
		var want []string
		for j := i + 1; j < len(lines); j++ {
			l := lines[j]
			if strings.HasPrefix(l, "    $ ") || (l != "" && !strings.HasPrefix(l, "    ")) {
				break
			}
			want = append(want, strings.TrimPrefix(l, "    "))
		}
		n++
		t.Run(cmdline, func(t *testing.T) {
			cmd := exec.Command("sh", "-c", cmdline)
			cmd.Dir = ".."
			out, _ := cmd.CombinedOutput()
			got := strings.TrimRight(string(out), "\n")
			w := strings.TrimRight(strings.Join(want, "\n"), "\n")
			if got != w {
				t.Errorf("README output differs.\ngot:\n%s\nwant:\n%s", got, w)
			}
		})
	}
	if n < 5 {
		t.Errorf("found %d commands in README.md", n)
	}
}
