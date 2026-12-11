package message

import (
	"context"
	"fmt"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// SetRead 标记单条消息为已读或未读；从未读变为已读时返回 message_clear 控制事件。
func (s *Service) SetRead(ctx context.Context, topic, sequenceID string, read bool) (*model.Message, error) {
	if err := validateStateTarget(topic, sequenceID); err != nil {
		return nil, err
	}
	retention, err := s.effectiveRetention(ctx, topic)
	if err != nil {
		return nil, err
	}
	record, err := s.store.ReadMessage(ctx, topic, sequenceID, read, s.now().Unix(), retention)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, nil
	}
	wire := record.Message().ForJSON()
	s.broadcast(wire)
	return &wire, nil
}

// MarkTopicRead 把主题内全部未删除消息标记为已读，返回受影响条数。
func (s *Service) MarkTopicRead(ctx context.Context, topic string) (int, error) {
	if !model.ValidTopicName(topic) {
		return 0, fmt.Errorf("%w: invalid topic", ErrInvalid)
	}
	retention, err := s.effectiveRetention(ctx, topic)
	if err != nil {
		return 0, err
	}
	records, err := s.store.MarkTopicRead(ctx, topic, s.now().Unix(), retention)
	if err != nil {
		return 0, err
	}
	for _, record := range records {
		s.broadcast(record.Message().ForJSON())
	}
	return len(records), nil
}

// SetPinned 设置钉住状态；取消钉住后按当前策略重新计算到期时间。
func (s *Service) SetPinned(ctx context.Context, topic, sequenceID string, pinned bool) error {
	if err := validateStateTarget(topic, sequenceID); err != nil {
		return err
	}
	global, err := s.store.GlobalRetention(ctx, s.retentionSeconds)
	if err != nil {
		return fmt.Errorf("读取全局保留设置失败: %w", err)
	}
	return s.store.SetPinned(ctx, topic, sequenceID, pinned, s.now().Unix(), global)
}

// DeleteMessage 删除单条消息，回收附件并返回 message_delete 控制事件。
func (s *Service) DeleteMessage(ctx context.Context, topic, sequenceID string) (*model.Message, error) {
	return s.removeMessage(ctx, topic, sequenceID, false)
}

// DismissMessage 清除单条消息（保留附件），返回 message_clear 控制事件。
func (s *Service) DismissMessage(ctx context.Context, topic, sequenceID string) (*model.Message, error) {
	return s.removeMessage(ctx, topic, sequenceID, true)
}

// ClearTopic 清空主题内全部当前消息，返回受影响条数。
func (s *Service) ClearTopic(ctx context.Context, topic string) (int, error) {
	if !model.ValidTopicName(topic) {
		return 0, fmt.Errorf("%w: invalid topic", ErrInvalid)
	}
	retention, err := s.effectiveRetention(ctx, topic)
	if err != nil {
		return 0, err
	}
	records, keys, err := s.store.ClearTopic(ctx, topic, s.now().Unix(), retention)
	if err != nil {
		return 0, err
	}
	s.removeFiles(keys)
	for _, record := range records {
		s.broadcast(record.Message().ForJSON())
	}
	return len(records), nil
}

func (s *Service) removeMessage(ctx context.Context, topic, sequenceID string, dismiss bool) (*model.Message, error) {
	if err := validateStateTarget(topic, sequenceID); err != nil {
		return nil, err
	}
	retention, err := s.effectiveRetention(ctx, topic)
	if err != nil {
		return nil, err
	}
	change, err := s.store.DeleteMessage(ctx, topic, sequenceID, s.now().Unix(), retention, dismiss)
	if err != nil {
		return nil, err
	}
	s.removeFiles(change.StorageKeys)
	wire := change.Control.Message().ForJSON()
	s.broadcast(wire)
	return &wire, nil
}

// removeFiles 立即删除附件文件；失败的文件会在下一次清理时按孤立记录重试。
func (s *Service) removeFiles(keys []string) {
	if s.attachments == nil {
		return
	}
	for _, key := range keys {
		_ = s.attachments.Delete(key)
	}
}

func validateStateTarget(topic, sequenceID string) error {
	if !model.ValidTopicName(topic) {
		return fmt.Errorf("%w: invalid topic", ErrInvalid)
	}
	if !model.ValidSequenceID(sequenceID) {
		return fmt.Errorf("%w: invalid sequence ID", ErrInvalid)
	}
	return nil
}
