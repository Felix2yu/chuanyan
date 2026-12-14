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
		// 状态没变化也要通知其它标签页，但事件语义要如实：已读发 clear，取消已读发 unread。
		event := model.EventUnread
		if read {
			event = model.EventClear
		}
		s.broadcast(model.Message{
			ID:         model.NewID(),
			Event:      event,
			Topic:      topic,
			SequenceID: sequenceID,
			Time:       s.now().Unix(),
		})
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
	if len(records) > 0 {
		s.broadcast(model.Message{
			ID:    model.NewID(),
			Event: model.EventClear,
			Topic: topic,
			Time:  s.now().Unix(),
		})
	}
	return len(records), nil
}

// MarkAllRead 把所有主题的未读消息标记为已读，跨主题单事务。
func (s *Service) MarkAllRead(ctx context.Context) (int, error) {
	records, err := s.store.MarkAllRead(ctx, s.now().Unix(), s.retentionSeconds)
	if err != nil {
		return 0, err
	}
	if len(records) > 0 {
		// 按主题各发一条：订阅端按主题过滤，全局一条空 topic 的事件到不了它们。
		now := s.now().Unix()
		seen := make(map[string]struct{}, len(records))
		for _, record := range records {
			if _, ok := seen[record.Topic]; ok {
				continue
			}
			seen[record.Topic] = struct{}{}
			s.broadcast(model.Message{
				ID:    model.NewID(),
				Event: model.EventClear,
				Topic: record.Topic,
				Time:  now,
			})
		}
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
	if err := s.store.SetPinned(ctx, topic, sequenceID, pinned, s.now().Unix(), global); err != nil {
		return err
	}
	state := model.StateUnpinned
	if pinned {
		state = model.StatePinned
	}
	s.broadcast(model.Message{
		ID:         model.NewID(),
		Event:      model.EventUpdate,
		State:      state,
		Topic:      topic,
		SequenceID: sequenceID,
		Time:       s.now().Unix(),
	})
	return nil
}

// SetArchived 设置归档状态；归档消息不出现在默认列表，也不计入未读。
func (s *Service) SetArchived(ctx context.Context, topic, sequenceID string, archived bool) error {
	if err := validateStateTarget(topic, sequenceID); err != nil {
		return err
	}
	if err := s.store.SetArchived(ctx, topic, sequenceID, archived, s.now().Unix()); err != nil {
		return err
	}
	state := model.StateUnarchived
	if archived {
		state = model.StateArchived
	}
	s.broadcast(model.Message{
		ID:         model.NewID(),
		Event:      model.EventUpdate,
		State:      state,
		Topic:      topic,
		SequenceID: sequenceID,
		Time:       s.now().Unix(),
	})
	return nil
}

// DeleteMessage 删除单条消息，回收附件并返回 message_delete 控制事件。
// 对已删除的消息重复调用是幂等的，返回 nil, nil。
func (s *Service) DeleteMessage(ctx context.Context, topic, sequenceID string) (*model.Message, error) {
	return s.removeMessage(ctx, topic, sequenceID)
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
	if len(records) > 0 {
		s.broadcast(model.Message{
			ID:    model.NewID(),
			Event: model.EventClear,
			Topic: topic,
			Time:  s.now().Unix(),
		})
	}
	return len(records), nil
}

func (s *Service) removeMessage(ctx context.Context, topic, sequenceID string) (*model.Message, error) {
	if err := validateStateTarget(topic, sequenceID); err != nil {
		return nil, err
	}
	retention, err := s.effectiveRetention(ctx, topic)
	if err != nil {
		return nil, err
	}
	change, err := s.store.DeleteMessage(ctx, topic, sequenceID, s.now().Unix(), retention)
	if err != nil {
		return nil, err
	}
	if change == nil {
		return nil, nil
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
