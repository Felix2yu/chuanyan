package discovery

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanDiscoversOnlyNearbyMetadata(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "alpha", "README.md"), "uses ntfy and apprise webhook notifications\n")
	writeFixture(t, filepath.Join(root, "beta", "package.json"), `{"name":"beta","description":"ntfy client"}`)
	writeFixture(t, filepath.Join(root, ".hidden", "README.md"), "ntfy webhook\n")
	writeFixture(t, filepath.Join(root, "chuanyan", "README.md"), "ntfy\n")
	writeFixture(t, filepath.Join(root, "deep", "a", "b", "c", "README.md"), "ntfy webhook\n")
	writeFixture(t, filepath.Join(root, "ignored", "node_modules", "pkg", "README.md"), "ntfy webhook\n")
	writeFixture(t, filepath.Join(root, "bigfile", "README.md"), strings.Repeat("x", 256*1024+1)+" ntfy webhook")

	apps, err := Scan(root, map[string]bool{"alpha": true})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(apps) != 2 {
		t.Fatalf("期望 2 个应用，实际 %d: %+v", len(apps), apps)
	}
	if apps[0].ID != "alpha" || apps[0].Name != "alpha" || apps[0].SuggestedTopic != "app-alpha" || !apps[0].Registered {
		t.Errorf("alpha 记录不符: %+v", apps[0])
	}
	wantSignals := []string{"apprise", "notify", "ntfy", "webhook"}
	if !reflect.DeepEqual(apps[0].Signals, wantSignals) {
		t.Errorf("alpha signals = %v, 期望 %v", apps[0].Signals, wantSignals)
	}
	if apps[1].ID != "beta" || apps[1].Registered {
		t.Errorf("beta 记录不符: %+v", apps[1])
	}
	if !reflect.DeepEqual(apps[1].Signals, []string{"ntfy"}) {
		t.Errorf("beta signals = %v", apps[1].Signals)
	}
}

func TestScanEmptyAndMissingRoot(t *testing.T) {
	apps, err := Scan("", nil)
	if err != nil || len(apps) != 0 {
		t.Fatalf("空 root 应返回空列表，实际 apps=%v err=%v", apps, err)
	}
	if _, err := Scan(filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Fatal("不存在的 root 应返回错误")
	}
}

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"My App":                "my-app",
		"a__b":                  "a-b",
		"我的应用":                  "app",
		"  -  ":                 "app",
		strings.Repeat("a", 60): strings.Repeat("a", 50),
	}
	for input, want := range cases {
		if got := slug(input); got != want {
			t.Errorf("slug(%q) = %q, 期望 %q", input, got, want)
		}
	}
}
