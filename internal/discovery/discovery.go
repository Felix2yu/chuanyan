// Package discovery 只读扫描本机项目目录，识别可接入的通知来源。
// 不打开数据库、不修改被扫描目录，也不依赖任何运行时配置。
package discovery

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// App 是一个发现到的本地应用。Registered 由调用方传入的注册表决定，
// 扫描本身不查询存储，便于在应用启动前独立运行。
type App struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Path           string   `json:"path"`
	Signals        []string `json:"signals"`
	SuggestedTopic string   `json:"suggested_topic"`
	Registered     bool     `json:"registered"`
}

// Scan 遍历 root 下的一级目录，只读取项目根附近的少量元数据文件。
// 跳过隐藏目录、依赖目录与深层文件；单个文件超过 256 KiB 不读取，
// 每个项目最多读取 60 个候选文件，整体最多返回 120 个应用。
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
		id := slug(name)
		topic := "app-" + id
		if len(topic) > 64 {
			topic = topic[:64]
		}
		out = append(out, App{
			ID:             id,
			Name:           name,
			Path:           dir,
			Signals:        signals,
			SuggestedTopic: topic,
			Registered:     registered[id],
		})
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
			if depth >= 2 || base == "node_modules" || base == "vendor" || base == ".git" ||
				base == "data" || base == "dist" || base == "build" || strings.HasPrefix(base, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if depth > 2 || files >= 60 {
			return nil
		}
		base := strings.ToLower(filepath.Base(path))
		interesting := base == "readme.md" || base == "go.mod" || base == "package.json" ||
			base == "docker-compose.yml" || base == "docker-compose.yaml" ||
			base == "compose.yml" || base == "compose.yaml" ||
			base == "config.yaml" || base == "config.yml" || base == "config.json" ||
			base == "makefile" || base == ".env.example" ||
			strings.HasSuffix(base, ".env") || strings.HasSuffix(base, ".toml")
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
		if strings.Contains(text, "notify") || strings.Contains(text, "notification") ||
			strings.Contains(text, "通知") || strings.Contains(text, "告警") {
			signals["notify"] = true
		}
		return nil
	})
	out := make([]string, 0, len(signals))
	for signal := range signals {
		out = append(out, signal)
	}
	sort.Strings(out)
	return out
}

// slug 把目录名压成 ntfy 兼容的 ASCII 主题段；非 ASCII 名称回退为 app。
func slug(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || unicode.IsSpace(r) || r == '.' || r == '/':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		default:
			if r > unicode.MaxASCII {
				if !lastDash && b.Len() > 0 {
					b.WriteByte('-')
					lastDash = true
				}
			}
		}
	}
	out := strings.Trim(b.String(), "-_")
	if len(out) > 50 {
		out = strings.TrimRight(out[:50], "-_")
	}
	if out == "" {
		out = "app"
	}
	return out
}
