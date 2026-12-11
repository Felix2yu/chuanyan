package model

import (
	"strings"
	"testing"
)

func TestParsePriority(t *testing.T) {
	cases := []struct {
		value string
		want  int
		ok    bool
	}{
		{"", 0, true},
		{"1", 1, true},
		{"min", 1, true},
		{"low", 2, true},
		{"3", 3, true},
		{"default", 3, true},
		{"high", 4, true},
		{"5", 5, true},
		{"urgent", 5, true},
		{"max", 5, true},
		{" HIGH ", 4, true},
		{"6", 0, false},
		{"critical", 0, false},
	}
	for _, tc := range cases {
		got, err := ParsePriority(tc.value)
		if tc.ok && err != nil {
			t.Fatalf("ParsePriority(%q) 返回错误: %v", tc.value, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("ParsePriority(%q) 期望错误", tc.value)
		}
		if got != tc.want {
			t.Fatalf("ParsePriority(%q) = %d，期望 %d", tc.value, got, tc.want)
		}
	}
}

func TestNormalizePriority(t *testing.T) {
	if got, err := NormalizePriority(0); err != nil || got != 3 {
		t.Fatalf("NormalizePriority(0) = %d, %v，期望 3", got, err)
	}
	if _, err := NormalizePriority(6); err == nil {
		t.Fatal("NormalizePriority(6) 期望错误")
	}
}

func TestParseTags(t *testing.T) {
	tags, err := ParseTags(" a, b ,, c ")
	if err != nil {
		t.Fatalf("ParseTags 返回错误: %v", err)
	}
	if strings.Join(tags, "|") != "a|b|c" {
		t.Fatalf("ParseTags = %v", tags)
	}
	if _, err := ParseTags(strings.Repeat("x", MaxTagsBytes+1)); err == nil {
		t.Fatal("超长标签期望错误")
	}
}

func TestValidateTitle(t *testing.T) {
	if err := ValidateTitle(strings.Repeat("题", MaxTitleBytes/3)); err != nil {
		t.Fatalf("合法标题返回错误: %v", err)
	}
	if err := ValidateTitle(strings.Repeat("x", MaxTitleBytes+1)); err == nil {
		t.Fatal("超长标题期望错误")
	}
}

func TestParseBool(t *testing.T) {
	for _, value := range []string{"1", "yes", "true", "TRUE"} {
		if !ParseBool(value) {
			t.Fatalf("ParseBool(%q) 期望 true", value)
		}
	}
	for _, value := range []string{"", "0", "no", "false", "随便"} {
		if ParseBool(value) {
			t.Fatalf("ParseBool(%q) 期望 false", value)
		}
	}
}

func TestParseActionsSimpleFormat(t *testing.T) {
	actions, err := ParseActions(`view, 打开日志, https://example.com/log; http, 重试, https://example.com/retry, method=post, body={"ok":true}`)
	if err != nil {
		t.Fatalf("ParseActions 返回错误: %v", err)
	}
	if len(actions) != 2 {
		t.Fatalf("动作数量 = %d，期望 2", len(actions))
	}
	if actions[0].Action != "view" || actions[0].Label != "打开日志" || actions[0].URL != "https://example.com/log" {
		t.Fatalf("第一个动作异常: %+v", actions[0])
	}
	if actions[1].Action != "http" || actions[1].Method != "POST" || actions[1].Body != `{"ok":true}` {
		t.Fatalf("第二个动作异常: %+v", actions[1])
	}
	if actions[0].ID == "" || actions[1].ID == "" {
		t.Fatal("动作缺少自动生成的 ID")
	}
}

func TestParseActionsJSONAndCopy(t *testing.T) {
	actions, err := ParseActions(`[{"action":"copy","label":"复制","value":"hello"}]`)
	if err != nil {
		t.Fatalf("ParseActions 返回错误: %v", err)
	}
	if len(actions) != 1 || actions[0].Value != "hello" {
		t.Fatalf("copy 动作异常: %+v", actions[0])
	}
}

func TestParseActionsRejectsInvalid(t *testing.T) {
	cases := []string{
		`broadcast, 广播, intent=x`,
		`view, 没有链接`,
		`view, 非法链接, not-a-url`,
		`copy, 没有内容`,
		`view, a, https://a.example; view, b, https://b.example; view, c, https://c.example; view, d, https://d.example`,
	}
	for _, value := range cases {
		if _, err := ParseActions(value); err == nil {
			t.Fatalf("ParseActions(%q) 期望错误", value)
		}
	}
}

func TestValidTopicAndSequence(t *testing.T) {
	for _, name := range []string{"alerts", "a_b-c", "A1"} {
		if !ValidTopicName(name) {
			t.Fatalf("%q 应为合法主题", name)
		}
	}
	for _, name := range []string{"", "bad topic", "主题", strings.Repeat("a", 65)} {
		if ValidTopicName(name) {
			t.Fatalf("%q 应为非法主题", name)
		}
	}
	if !ValidSequenceID("job-1") {
		t.Fatal("job-1 应为合法 sequence ID")
	}
	if ValidSequenceID(strings.Repeat("a", MaxSequenceIDBytes+1)) {
		t.Fatal("超长 sequence ID 应为非法")
	}
}
