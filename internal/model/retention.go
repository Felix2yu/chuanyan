package model

// 主题保留模式，与 topics.retention_mode 的约束一致。
const (
	// RetentionInherit 表示继承全局保留策略。
	RetentionInherit = "inherit"
	// RetentionForever 表示永久保留，不受全局策略影响。
	RetentionForever = "forever"
	// RetentionDuration 表示自定义保留秒数。
	RetentionDuration = "duration"
)

// ValidRetentionMode 判断主题保留模式是否合法。
func ValidRetentionMode(mode string) bool {
	return mode == RetentionInherit || mode == RetentionForever || mode == RetentionDuration
}

// ResolveRetention 计算生效的保留秒数；0 表示永久保留。
// 主题为继承时使用全局值，永久模式忽略全局值，自定义模式使用主题自身的秒数。
func ResolveRetention(mode string, topicSeconds, globalSeconds int64) int64 {
	switch mode {
	case RetentionForever:
		return 0
	case RetentionDuration:
		if topicSeconds > 0 {
			return topicSeconds
		}
		return 0
	default:
		if globalSeconds > 0 {
			return globalSeconds
		}
		return 0
	}
}

// ExpiresAt 计算到期时间；retention 为 0 时返回 nil，表示永久保留。
func ExpiresAt(now, retention int64) *int64 {
	if retention <= 0 {
		return nil
	}
	value := now + retention
	return &value
}
