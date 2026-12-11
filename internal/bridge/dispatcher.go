package bridge

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/realtime"
	"github.com/Felix2yu/chuanyan/internal/store"
)

type Dispatcher struct {
	store  *store.Store
	hub    *realtime.Hub
	log    *slog.Logger
	client *http.Client
	wake   chan struct{}
}

func NewDispatcher(st *store.Store, hub *realtime.Hub, log *slog.Logger) *Dispatcher {
	return &Dispatcher{
		store: st,
		hub:   hub,
		log:   log,
		client: &http.Client{
			Timeout: 12 * time.Second,
		},
		wake: make(chan struct{}, 1),
	}
}

func (d *Dispatcher) Enqueue(m *model.AdminMessage) {
	routes, err := d.store.MatchingRoutes(m)
	if err != nil {
		d.log.Warn("bridge: match routes", "error", err)
		return
	}
	if len(routes) == 0 {
		return
	}
	if err := d.store.AddDeliveries(m, routes); err != nil {
		d.log.Warn("bridge: queue deliveries", "error", err)
		return
	}
	d.Kick()
}

func (d *Dispatcher) Kick() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *Dispatcher) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-d.wake:
		}
		for {
			n, err := d.dispatchBatch(ctx)
			if err != nil {
				d.log.Warn("bridge: dispatch batch", "error", err)
				break
			}
			if n == 0 {
				break
			}
		}
	}
}

func (d *Dispatcher) dispatchBatch(ctx context.Context) (int, error) {
	due, err := d.store.DueDeliveries(20)
	if err != nil {
		return 0, err
	}
	for _, delivery := range due {
		d.deliver(ctx, delivery)
	}
	return len(due), nil
}

func (d *Dispatcher) deliver(ctx context.Context, dl model.Delivery) {
	msg, err := d.store.GetMessage(dl.MessageID)
	if err != nil {
		_ = d.store.MarkDelivery(dl.ID, "failed", dl.Attempts+1, 0, "source message no longer exists", 0)
		d.broadcastStatus(dl.ID)
		return
	}
	route, err := d.store.GetRoute(dl.RouteID)
	if err != nil || !route.Enabled {
		_ = d.store.MarkDelivery(dl.ID, "failed", dl.Attempts+1, 0, "route no longer exists or is disabled", 0)
		d.broadcastStatus(dl.ID)
		return
	}
	code, body, err := d.send(ctx, route, msg, dl)
	attempts := dl.Attempts + 1
	if err == nil {
		_ = d.store.MarkDelivery(dl.ID, "sent", attempts, 0, "", code)
		d.broadcastStatus(dl.ID)
		return
	}
	errText := err.Error()
	if body != "" {
		errText += ": " + truncate(body, 300)
	}
	retryable := code == 0 || code == 408 || code == 429 || code >= 500
	status := "pending"
	next := int64(0)
	if retryable && attempts < 6 {
		backoff := time.Duration(10*(1<<uint(attempts-1))) * time.Second
		if backoff > time.Hour {
			backoff = time.Hour
		}
		next = time.Now().Add(backoff).Unix()
	} else {
		status = "failed"
	}
	_ = d.store.MarkDelivery(dl.ID, status, attempts, next, errText, code)
	d.log.Warn("bridge delivery failed", "delivery", dl.ID, "route", route.Name, "attempt", attempts, "code", code, "error", errText)
	d.broadcastStatus(dl.ID)
}

func (d *Dispatcher) send(ctx context.Context, route *model.Route, msg *model.AdminMessage, dl model.Delivery) (int, string, error) {
	switch route.TargetType {
	case "ntfy":
		return d.sendNtfy(ctx, route, msg)
	case "webhook":
		return d.sendWebhook(ctx, route, msg, dl)
	default:
		return 0, "", fmt.Errorf("unknown target type %q", route.TargetType)
	}
}

func (d *Dispatcher) sendWebhook(ctx context.Context, route *model.Route, msg *model.AdminMessage, dl model.Delivery) (int, string, error) {
	payload := map[string]any{
		"event":       model.EventMessage,
		"delivery_id": dl.ID,
		"route_id":    route.ID,
		"route_name":  route.Name,
		"source":      msg.Source,
		"topic":       msg.Topic,
		"title":       msg.Title,
		"text":        msg.Message.Message,
		"priority":    msg.Priority,
		"tags":        msg.Tags,
		"click":       msg.Click,
		"time":        msg.Time,
		"created_at":  msg.CreatedAt,
		"ntfy":        msg.Message,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, route.TargetURL, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "chuanyan/0.1")
	req.Header.Set("X-Chuanyan-Event", model.EventMessage)
	req.Header.Set("X-Chuanyan-Delivery", strconv.FormatInt(dl.ID, 10))
	req.Header.Set("X-Chuanyan-Topic", msg.Topic)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("X-Chuanyan-Timestamp", ts)
	if route.Secret != "" {
		mac := hmac.New(sha256.New, []byte(route.Secret))
		mac.Write([]byte(ts + "."))
		mac.Write(body)
		req.Header.Set("X-Chuanyan-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	return d.do(req)
}

func (d *Dispatcher) sendNtfy(ctx context.Context, route *model.Route, msg *model.AdminMessage) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, route.TargetURL, strings.NewReader(msg.Message.Message))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("User-Agent", "chuanyan/0.1")
	if msg.Title != "" {
		req.Header.Set("X-Title", msg.Title)
	}
	if msg.Priority > 0 {
		req.Header.Set("X-Priority", strconv.Itoa(msg.Priority))
	}
	if len(msg.Tags) > 0 {
		req.Header.Set("X-Tags", strings.Join(msg.Tags, ","))
	}
	if msg.Click != "" {
		req.Header.Set("X-Click", msg.Click)
	}
	if msg.ContentType == "text/markdown" {
		req.Header.Set("X-Markdown", "yes")
	}
	if strings.HasPrefix(route.Secret, "tk_") {
		req.Header.Set("Authorization", "Bearer "+route.Secret)
	}
	return d.do(req)
}

func (d *Dispatcher) do(req *http.Request) (int, string, error) {
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, strings.TrimSpace(string(body)), fmt.Errorf("target returned HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, "", nil
}

func (d *Dispatcher) broadcastStatus(id int64) {
	list, err := d.store.ListDeliveries(1)
	if err != nil {
		return
	}
	for _, dl := range list {
		if dl.ID == id {
			d.hub.Broadcast(realtime.Event{Event: model.EventDelivery, Delivery: &dl, Time: time.Now().Unix(), AdminOnly: true})
			return
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
