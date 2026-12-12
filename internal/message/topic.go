package message

import (
	"context"
	"fmt"
	"strings"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// CreateTopic 创建一个空主题；已存在时返回 store.ErrExists。
func (s *Service) CreateTopic(ctx context.Context, name, displayName, description string) error {
	if !model.ValidTopicName(name) {
		return fmt.Errorf("%w: invalid topic", ErrInvalid)
	}
	return s.store.CreateTopic(ctx, name, strings.TrimSpace(displayName), strings.TrimSpace(description), s.now().Unix())
}

// DeleteTopic 删除主题及其全部消息、投递记录与附件文件，返回删除的消息行数。
func (s *Service) DeleteTopic(ctx context.Context, name string) (int64, error) {
	if !model.ValidTopicName(name) {
		return 0, fmt.Errorf("%w: invalid topic", ErrInvalid)
	}
	keys, count, err := s.store.DeleteTopic(ctx, name)
	if err != nil {
		return 0, err
	}
	s.removeFiles(keys)
	return count, nil
}
