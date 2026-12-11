package server

import (
	"encoding/base64"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/model"
)

func TestParsePriorityNTFYValues(t *testing.T) {
	valid := map[string]int{
		"": 3, "1": 1, "2": 2, "3": 3, "4": 4, "5": 5,
		"min": 1, "low": 2, "default": 3, "high": 4, "max": 5, "urgent": 5,
	}
	for in, want := range valid {
		got, err := parsePriority(in)
		if err != nil || got != want {
			t.Fatalf("parsePriority(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"0", "6", "-1", "normal", "emergency", "aa"} {
		if _, err := parsePriority(in); err == nil {
			t.Fatalf("parsePriority(%q) should fail", in)
		}
	}
}

func TestParseActionHeaderQuoted(t *testing.T) {
	actions, err := parseActionHeader(`view, "Open, the app", https://example.com/x; copy, 'Copy; value', abc`)
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) != 2 {
		t.Fatalf("got %d actions", len(actions))
	}
	if actions[0].Action != "view" || actions[0].Label != "Open, the app" || actions[0].URL != "https://example.com/x" {
		t.Fatalf("unexpected view action: %+v", actions[0])
	}
	if actions[1].Action != "copy" || actions[1].Label != "Copy; value" || actions[1].Value != "abc" || actions[1].URL != "" {
		t.Fatalf("unexpected copy action: %+v", actions[1])
	}
}

func TestDecodeHeaderValue(t *testing.T) {
	encoded := "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte("中文标题")) + "?="
	if got := decodeHeaderValue("x-title", encoded); got != "中文标题" {
		t.Fatalf("decodeHeaderValue = %q", got)
	}
	for _, v := range []string{"u=*, i", "u=3, i", "u=1"} {
		if got := decodeHeaderValue("priority", v); got != "" {
			t.Fatalf("proxy Priority %q should be ignored, got %q", v, got)
		}
	}
	if got := decodeHeaderValue("priority", "4"); got != "4" {
		t.Fatalf("legacy Priority header should be kept, got %q", got)
	}
}

func TestSubscribeFilterSemantics(t *testing.T) {
	msg := &model.Message{ID: "abc123456789", Topic: "t", Title: "Filter Target", Message: "hello exact", Priority: 4, Tags: []string{"alpha", "beta"}}
	f := subscribeFilter{
		message:    "hello exact",
		title:      "Filter Target",
		tags:       []string{"alpha", "beta"},
		priorities: map[int]bool{4: true},
	}
	if !f.Pass(msg) {
		t.Fatal("exact title/message + all tags should pass")
	}
	f.tags = []string{"alpha", "gamma"}
	if f.Pass(msg) {
		t.Fatal("tags filter must require every tag (AND)")
	}
	f.tags = []string{"alpha"}
	f.title = "Filter"
	if f.Pass(msg) {
		t.Fatal("title filter must be exact")
	}
	f.title = "Filter Target"
	f.message = "hello"
	if f.Pass(msg) {
		t.Fatal("message filter must be exact")
	}
	f.message = "hello exact"
	f.priorities = map[int]bool{5: true}
	if f.Pass(msg) {
		t.Fatal("priority filter must not match")
	}
}
