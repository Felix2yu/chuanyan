// Package bridge 实现跨应用规则匹配与异步投递。
package bridge

import (
	"strconv"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// MaxDepth 是桥接转发的最大深度。
const MaxDepth = 8

// Candidate 是参与规则匹配的消息特征。
type Candidate struct {
	Topic       string
	Priority    int
	Tags        []string
	BridgeDepth int
	BridgePath  []int64
}

// Matches 判断一条消息是否应触发规则，并返回未匹配原因。
func Matches(rule store.Rule, candidate Candidate) (bool, string) {
	if !rule.Enabled {
		return false, "规则已停用"
	}
	if !auth.MatchTopic(rule.SourcePattern, candidate.Topic) {
		return false, "来源主题不匹配"
	}
	if candidate.Priority < rule.MinPriority {
		return false, "优先级低于规则阈值"
	}
	for _, tag := range rule.RequiredTags {
		if !containsString(candidate.Tags, tag) {
			return false, "缺少标签 " + tag
		}
	}
	if candidate.BridgeDepth >= MaxDepth {
		return false, "已达到桥接最大深度"
	}
	for _, id := range candidate.BridgePath {
		if id == rule.ID {
			return false, "已执行过该规则"
		}
	}
	return true, ""
}

// SessionKey 返回投递的幂等键。
func SessionKey(ruleID int64, messageID string) string {
	return "chuanyan-" + strconv.FormatInt(ruleID, 10) + "-" + messageID
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func containsInt64(values []int64, target int64) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func appendInt64(values []int64, value int64) []int64 {
	result := make([]int64, 0, len(values)+1)
	result = append(result, values...)
	return append(result, value)
}
