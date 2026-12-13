// 迁移结果的命令行汇总输出。
package ntfyimport

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// 表格列宽按终端显示宽度计算：中日韩字符占两列。
const (
	topicWidth = 28
	numWidth   = 8
	tableWidth = topicWidth + 1 + numWidth*3 + 2
)

// Summary 返回可直接打印的中文汇总。
func (r Report) Summary() string {
	var b strings.Builder
	mode := "正式导入"
	if r.DryRun {
		mode = "试运行（未写入任何数据）"
	}
	fmt.Fprintf(&b, "模式：%s\n\n", mode)

	if len(r.Topics) > 0 {
		fmt.Fprintf(&b, "%s %s %s %s\n", padRight("主题", topicWidth), padLeft("消息", numWidth),
			padLeft("附件", numWidth), padLeft("缺附件", numWidth))
		fmt.Fprintf(&b, "%s\n", strings.Repeat("-", tableWidth))
		for _, topic := range r.Topics {
			fmt.Fprintf(&b, "%s %s %s %s\n", padRight(topic.Name, topicWidth),
				padLeft(strconv.Itoa(topic.Messages), numWidth),
				padLeft(strconv.Itoa(topic.Attachments), numWidth),
				padLeft(strconv.Itoa(topic.MissingAttachments), numWidth))
		}
		fmt.Fprintf(&b, "%s\n", strings.Repeat("-", tableWidth))
	}

	if r.DryRun {
		fmt.Fprintf(&b, "消息：待导入 %d 条\n", r.Messages)
	} else {
		fmt.Fprintf(&b, "消息：新增 %d 条，重复跳过 %d 条\n", r.Messages, r.Duplicates)
	}
	if r.ControlEvents > 0 {
		fmt.Fprintf(&b, "控制事件：丢弃 %d 条\n", r.ControlEvents)
	}
	if r.Unpublished > 0 {
		fmt.Fprintf(&b, "未发布消息：跳过 %d 条\n", r.Unpublished)
	}
	if r.Invalid > 0 {
		fmt.Fprintf(&b, "非法记录：跳过 %d 条\n", r.Invalid)
	}
	if r.Attachments > 0 || r.MissingAttachments > 0 {
		fmt.Fprintf(&b, "附件：%d 个 / %s", r.Attachments, humanBytes(r.AttachmentBytes))
		if r.MissingAttachments > 0 {
			fmt.Fprintf(&b, "，源文件缺失 %d 个", r.MissingAttachments)
		}
		b.WriteString("\n")
	}
	if r.DroppedActions > 0 {
		fmt.Fprintf(&b, "动作：丢弃 %d 个（broadcast 不受支持或参数不合法）\n", r.DroppedActions)
	}
	if r.Oldest > 0 {
		fmt.Fprintf(&b, "时间范围：%s ~ %s\n", formatTime(r.Oldest), formatTime(r.Newest))
	}
	b.WriteString("提示：导入的消息不带到期时间，长期保留与否取决于各主题的保留策略。\n")
	return b.String()
}

func formatTime(unix int64) string {
	return time.Unix(unix, 0).Format("2006-01-02 15:04")
}

func humanBytes(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	for _, name := range []string{"KB", "MB", "GB", "TB"} {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, name)
		}
	}
	return fmt.Sprintf("%.1f PB", value/unit)
}

func padRight(text string, width int) string {
	if gap := width - displayWidth(text); gap > 0 {
		return text + strings.Repeat(" ", gap)
	}
	return text
}

func padLeft(text string, width int) string {
	if gap := width - displayWidth(text); gap > 0 {
		return strings.Repeat(" ", gap) + text
	}
	return text
}

func displayWidth(text string) int {
	width := 0
	for _, r := range text {
		if isWideRune(r) {
			width += 2
		} else {
			width++
		}
	}
	return width
}

// isWideRune 覆盖 CJK、全角标点与常见 emoji，足够表格对齐使用。
func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115f, r == 0x2329, r == 0x232a:
		return true
	case r >= 0x2e80 && r <= 0xa4cf && r != 0x303f:
		return true
	case r >= 0xac00 && r <= 0xd7a3, r >= 0xf900 && r <= 0xfaff:
		return true
	case r >= 0xfe30 && r <= 0xfe6f, r >= 0xff00 && r <= 0xff60, r >= 0xffe0 && r <= 0xffe6:
		return true
	case r >= 0x1f300 && r <= 0x1f64f, r >= 0x1f900 && r <= 0x1f9ff:
		return true
	}
	return false
}
