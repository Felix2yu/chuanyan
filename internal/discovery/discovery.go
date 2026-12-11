package discovery

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Felix2yu/chuanyan/internal/util"
)

type App struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Path           string   `json:"path"`
	Signals        []string `json:"signals"`
	SuggestedTopic string   `json:"suggested_topic"`
	Registered     bool     `json:"registered"`
}

type candidate struct {
	id      string
	name    string
	path    string
	signals map[string]bool
}

// Scan inspects a development root without modifying it. It deliberately
// reads only small metadata/config files near each repository root.
func Scan(root string, registered map[string]bool) ([]App, error) {
	if root == "" {
		return []App{}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	out := make([]App, 0)
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		name := entry.Name()
		if name == "chuanyan" {
			continue
		}
		dir := filepath.Join(root, name)
		signals := inspectRepo(dir)
		if len(signals) == 0 {
			continue
		}
		id := util.Slug(name)
		topic := "app-" + id
		if len(topic) > 64 {
			topic = topic[:64]
		}
		app := App{
			ID:             id,
			Name:           name,
			Path:           dir,
			Signals:        signals,
			SuggestedTopic: topic,
			Registered:     registered[id],
		}
		out = append(out, app)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	if len(out) > 120 {
		out = out[:120]
	}
	return out, nil
}

func inspectRepo(dir string) []string {
	signals := map[string]bool{}
	files := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if rel == "." {
			return nil
		}
		depth := strings.Count(rel, string(filepath.Separator))
		if d.IsDir() {
			base := d.Name()
			if depth >= 2 || base == "node_modules" || base == "vendor" || base == ".git" || base == "data" || base == "dist" || base == "build" || strings.HasPrefix(base, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if depth > 2 || files >= 60 {
			return nil
		}
		base := filepath.Base(path)
		lower := strings.ToLower(base)
		interesting := lower == "readme.md" || lower == "go.mod" || lower == "package.json" ||
			lower == "docker-compose.yml" || lower == "docker-compose.yaml" || lower == "compose.yml" ||
			lower == "compose.yaml" || lower == "config.yaml" || lower == "config.yml" ||
			lower == "config.json" || lower == "makefile" || lower == ".env.example" ||
			strings.HasSuffix(lower, ".env") || strings.HasSuffix(lower, ".toml")
		if !interesting {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 256*1024 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		files++
		text := strings.ToLower(string(data))
		if strings.Contains(text, "apprise") {
			signals["apprise"] = true
		}
		if strings.Contains(text, "ntfy") {
			signals["ntfy"] = true
		}
		if strings.Contains(text, "webhook") {
			signals["webhook"] = true
		}
		if strings.Contains(text, "notify") || strings.Contains(text, "notification") || strings.Contains(text, "通知") || strings.Contains(text, "告警") {
			signals["notify"] = true
		}
		return nil
	})
	out := make([]string, 0, len(signals))
	for s := range signals {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
