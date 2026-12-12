// Package message 提供发布消息的领域用例：校验、分配 ID、计算保留期并持久化。
package message

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// ErrInvalid 表示发布参数不合法。
var ErrInvalid = errors.New("invalid publish")

// observerTimeout 限制提交后观察者的执行时间，避免规则查询异常拖住发布响应。
const observerTimeout = 5 * time.Second

// Publisher 接收已提交的消息用于实时分发。
type Publisher interface {
	Publish(model.Message)
}

// AttachmentRemover 删除本地附件文件，供手动删除消息时立即回收。
type AttachmentRemover interface {
	Delete(key string) error
}

// Observer 在消息提交并广播后收到通知，用于异步规则匹配与投递。
type Observer interface {
	Published(ctx context.Context, input PublishInput, message model.Message)
}

// Option 定制消息服务的可选依赖。
type Option func(*Service)

// WithAttachmentRemover 注入附件文件删除能力。
func WithAttachmentRemover(remover AttachmentRemover) Option {
	return func(s *Service) {
		if remover != nil {
			s.attachments = remover
		}
	}
}

// WithObserver 注入消息提交后的异步观察者。
func WithObserver(observer Observer) Option {
	return func(s *Service) {
		if observer != nil {
			s.observer = observer
		}
	}
}

// Service 是消息领域服务。
type Service struct {
	store            *store.Store
	retentionSeconds int64
	publisher        Publisher
	attachments      AttachmentRemover
	observer         Observer
	now              func() time.Time
}

// New 创建消息服务；retentionSeconds 为全局保留秒数回退值，0 表示默认永久保留。
func New(st *store.Store, retentionSeconds int64, publisher Publisher, options ...Option) *Service {
	service := &Service{store: st, retentionSeconds: retentionSeconds, publisher: publisher, now: time.Now}
	for _, option := range options {
		option(service)
	}
	return service
}

// SetObserver 在装配阶段注入异步观察者，便于与服务形成双向引用。
func (s *Service) SetObserver(observer Observer) {
	if observer != nil {
		s.observer = observer
	}
}

// PublishAttachment 是调用方已落盘的本地附件元数据。
type PublishAttachment struct {
	StorageKey string
	Name       string
	MIMEType   string
	Size       int64
	SHA256     string
}

// PublishInput 是已经过协议层解析的发布参数。
type PublishInput struct {
	ID             string
	Topic          string
	Title          string
	Message        string
	Priority       int
	Tags           []string
	Click          string
	Icon           string
	Actions        []*model.Action
	Attachment     *model.Attachment
	AttachmentText string
	AttachmentFile *PublishAttachment
	ContentType    string
	Kind           string
	// Key 是 state 消息的状态槽位；同一 topic+key 后写覆盖前写。
	Key            string
	CorrelationID  string
	IdempotencyKey string
	Cacheable      bool
	SequenceID     string
	OriginTokenID  int64
	BridgeDepth    int
	BridgePath     []int64
	RootMessageID  string
}

// Publish 校验并发布一条消息；cache=no 时只返回可实时投递的线协议消息，不写数据库。
func (s *Service) Publish(ctx context.Context, input PublishInput) (model.Message, error) {
	if !model.ValidTopicName(input.Topic) {
		return model.Message{}, fmt.Errorf("%w: invalid topic", ErrInvalid)
	}
	priority, err := model.NormalizePriority(input.Priority)
	if err != nil {
		return model.Message{}, fmt.Errorf("%w: invalid priority", ErrInvalid)
	}
	if err := model.ValidateTitle(input.Title); err != nil {
		return model.Message{}, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	if err := model.ValidateTags(input.Tags); err != nil {
		return model.Message{}, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	if err := model.ValidateActions(input.Actions); err != nil {
		return model.Message{}, fmt.Errorf("%w: %s", ErrInvalid, err)
	}

	kind := strings.TrimSpace(input.Kind)
	if kind == "" {
		kind = model.KindEvent
	}
	if !model.ValidKind(kind) {
		return model.Message{}, fmt.Errorf("%w: invalid kind", ErrInvalid)
	}
	correlationID := strings.TrimSpace(input.CorrelationID)
	if len(correlationID) > 128 || !utf8.ValidString(correlationID) {
		return model.Message{}, fmt.Errorf("%w: invalid correlation ID", ErrInvalid)
	}
	idempotencyKey := strings.TrimSpace(input.IdempotencyKey)
	if len(idempotencyKey) > 128 || !utf8.ValidString(idempotencyKey) {
		return model.Message{}, fmt.Errorf("%w: invalid idempotency key", ErrInvalid)
	}

	now := s.now().Unix()
	retention, err := s.effectiveRetention(ctx, input.Topic)
	if err != nil {
		return model.Message{}, err
	}
	id := strings.TrimSpace(input.ID)
	if id == "" {
		id = model.NewID()
	}
	if !model.ValidMessageID(id) {
		return model.Message{}, fmt.Errorf("%w: invalid message ID", ErrInvalid)
	}
	sequenceID := input.SequenceID
	if kind == model.KindState {
		key := strings.TrimSpace(input.Key)
		if key == "" {
			key = sequenceID
		}
		if key == "" || !model.ValidSequenceID(key) {
			return model.Message{}, fmt.Errorf("%w: invalid state key", ErrInvalid)
		}
		sequenceID = key
	}
	if sequenceID == "" {
		sequenceID = id
	}
	if !model.ValidSequenceID(sequenceID) {
		return model.Message{}, fmt.Errorf("%w: invalid sequence ID", ErrInvalid)
	}
	if input.Message == "" {
		input.Message = "triggered"
	}
	contentType := input.ContentType
	expiresAt := model.ExpiresAt(now, retention)
	var expirePreviousAt *int64
	if kind == model.KindState {
		// 状态的最新值常驻，被覆盖的历史按主题保留策略回收。
		expiresAt = nil
		if retention > 0 {
			previous := now + retention
			expirePreviousAt = &previous
		}
	}
	var fileRecord *store.AttachmentRecord
	if input.AttachmentFile != nil {
		if !input.Cacheable {
			return model.Message{}, fmt.Errorf("%w: local attachments require cache", ErrInvalid)
		}
		file := input.AttachmentFile
		fileRecord = &store.AttachmentRecord{
			MessageID:  id,
			StorageKey: file.StorageKey,
			Name:       file.Name,
			MIMEType:   file.MIMEType,
			Size:       file.Size,
			SHA256:     file.SHA256,
			CreatedAt:  now,
		}
	}

	result := model.Message{
		ID:            id,
		SequenceID:    sequenceID,
		Time:          now,
		Event:         model.EventMessage,
		Topic:         input.Topic,
		Title:         input.Title,
		Message:       input.Message,
		Priority:      priority,
		Tags:          input.Tags,
		Click:         input.Click,
		Icon:          input.Icon,
		Actions:       input.Actions,
		Attachment:    input.Attachment,
		ContentType:   contentType,
		Kind:          kind,
		CorrelationID: correlationID,
	}
	if expiresAt != nil {
		result.Expires = *expiresAt
	}
	if !input.Cacheable {
		wire := result.ForJSON()
		s.broadcast(wire)
		s.notify(ctx, input, wire)
		return wire, nil
	}
	record := store.MessageRecord{
		ID:               id,
		Topic:            input.Topic,
		SequenceID:       sequenceID,
		Event:            model.EventMessage,
		Time:             now,
		ExpiresAt:        expiresAt,
		Title:            input.Title,
		Body:             input.Message,
		Priority:         priority,
		Tags:             input.Tags,
		Click:            input.Click,
		Icon:             input.Icon,
		Actions:          input.Actions,
		ContentType:      contentType,
		Attachment:       input.Attachment,
		AttachmentText:   input.AttachmentText,
		File:             fileRecord,
		Kind:             kind,
		CorrelationID:    correlationID,
		IdempotencyKey:   idempotencyKey,
		ExpirePreviousAt: expirePreviousAt,
		OriginTokenID:    input.OriginTokenID,
		BridgeDepth:      input.BridgeDepth,
		BridgePath:       input.BridgePath,
		RootMessageID:    input.RootMessageID,
	}
	if err := s.store.PublishMessage(ctx, record); err != nil {
		var duplicate *store.DuplicateMessageError
		if errors.As(err, &duplicate) {
			// 幂等重放：返回已落库的消息，不再广播或触发规则。
			detail, lookupErr := s.store.MessageDetailByID(ctx, duplicate.ID, s.retentionSeconds)
			if lookupErr != nil {
				return model.Message{}, lookupErr
			}
			wire := detail.Message.ForJSON()
			wire.Seq = detail.Seq
			return wire, nil
		}
		return model.Message{}, err
	}
	if seq, seqErr := s.store.MessageSeqByID(ctx, id); seqErr == nil {
		result.Seq = seq
	}
	wire := result.ForJSON()
	s.broadcast(wire)
	s.notify(ctx, input, wire)
	return wire, nil
}

// broadcast 只在事务提交后向实时枢纽分发。
func (s *Service) broadcast(msg model.Message) {
	if s.publisher != nil {
		s.publisher.Publish(msg)
	}
}

// notify 在消息提交后通知观察者。
// 观察者做的是规则匹配与投递记录入队，属于提交后的本地工作：客户端断开
// （Apprise 超时、反向代理关闭连接）不应连带取消它，否则转发会被静默丢失。
func (s *Service) notify(ctx context.Context, input PublishInput, msg model.Message) {
	if s.observer == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), observerTimeout)
	defer cancel()
	s.observer.Published(ctx, input, msg)
}

// effectiveRetention 按主题策略与全局设置计算生效的保留秒数。
func (s *Service) effectiveRetention(ctx context.Context, topic string) (int64, error) {
	retention, err := s.store.EffectiveRetention(ctx, topic, s.retentionSeconds)
	if err != nil {
		return 0, fmt.Errorf("计算保留策略失败: %w", err)
	}
	return retention, nil
}
