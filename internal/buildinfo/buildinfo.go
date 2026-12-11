// Package buildinfo 提供构建时通过 ldflags 注入的版本信息。
package buildinfo

import "fmt"

var (
	// Version 是发布版本，未注入时为 dev。
	Version = "dev"
	// Commit 是构建对应的提交号，未注入时为 unknown。
	Commit = "unknown"
	// BuildTime 是构建时间，未注入时为空。
	BuildTime = ""
)

// String 返回单行版本描述，供 --version 与启动日志使用。
func String() string {
	value := fmt.Sprintf("chuanyan %s (%s)", Version, Commit)
	if BuildTime != "" {
		value += " built " + BuildTime
	}
	return value
}
