package event_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	eventConstant = regexp.MustCompile(`(?m)^\t(Type\w+)\s+= "([^"]+)"`)
	published     = regexp.MustCompile(`devent\.New\(\s*[^,]+,\s*([^,]+),`)
	vocabulary    = regexp.MustCompile("(?s)## Event vocabulary.*?```\n(.*?)```")
)

// Every event type is published somewhere, every published event has a
// constant, and the documentation lists exactly these names.
func TestEventVocabularyIsPublishedAndDocumented(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	models, err := os.ReadFile("models.go")
	if err != nil {
		t.Fatal(err)
	}
	// The second block of constants is not published.
	block, _, _ := strings.Cut(string(models), "\n)\n\n// Names the due date scan")
	names := map[string]string{} // constant: event name
	var want []string
	for _, m := range eventConstant.FindAllStringSubmatch(block, -1) {
		names["devent."+m[1]] = m[2]
		want = append(want, m[2])
	}
	if len(want) == 0 {
		t.Fatal("no event types found in models.go")
	}

	used := map[string]bool{}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			source, err := os.ReadFile(path)
			for _, m := range published.FindAllStringSubmatch(string(source), -1) {
				if names[m[1]] == "" {
					t.Errorf("%s publishes %s, which is not an event type of models.go", path, m[1])
				}
				used[m[1]] = true
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for constant, name := range names {
		if !used[constant] {
			t.Errorf("nothing publishes %s (%s)", name, constant)
		}
	}

	doc, err := os.ReadFile(filepath.Join(root, "docs", "architecture", "event-architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	list := vocabulary.FindSubmatch(doc)
	if list == nil {
		t.Fatal("no event vocabulary in event-architecture.md")
	}
	documented := strings.Fields(string(list[1]))
	slices.Sort(documented)
	slices.Sort(want)
	if !slices.Equal(documented, want) {
		t.Errorf("event-architecture.md lists\n%v\nmodels.go has\n%v", documented, want)
	}
}
