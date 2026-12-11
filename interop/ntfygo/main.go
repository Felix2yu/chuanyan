// 用官方 ntfy Go 客户端（heckel.io/ntfy/v2/client）验证发布、JSON 订阅与 since 恢复。
// 该程序只连接命令行传入的临时实例，不读取任何用户配置。
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"heckel.io/ntfy/v2/client"
)

const messageTimeout = 15 * time.Second

func main() {
	base := flag.String("base", "", "临时实例地址，例如 http://127.0.0.1:18080")
	token := flag.String("token", "", "测试令牌")
	topic := flag.String("topic", "t12-go", "测试主题")
	flag.Parse()

	if err := run(*base, *token, *topic); err != nil {
		fmt.Fprintf(os.Stderr, "FAIL: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("官方 ntfy Go 客户端断言全部通过")
}

func run(base, token, topic string) error {
	if base == "" || token == "" {
		return errors.New("必须提供 -base 与 -token")
	}
	config := client.NewConfig()
	config.DefaultHost = base
	ntfyClient := client.New(config)

	published := make([]*client.Message, 0, 3)
	for index := 1; index <= 3; index++ {
		title := fmt.Sprintf("go-%d", index)
		body := fmt.Sprintf("官方客户端消息 %d", index)
		message, err := ntfyClient.Publish(
			topic,
			body,
			client.WithBearerAuth(token),
			client.WithTitle(title),
			client.WithPriority("max"),
			client.WithTags([]string{"go", "interop"}),
			client.WithClick("https://example.com/go"),
			client.WithMarkdown(),
		)
		if err != nil {
			return fmt.Errorf("发布 %s 失败: %w", title, err)
		}
		if message.ID == "" || message.Topic != topic || message.Message != body {
			return fmt.Errorf("发布响应字段异常: %+v", message)
		}
		if message.Title != title || message.Priority != 5 {
			return fmt.Errorf("发布响应标题/优先级异常: %+v", message)
		}
		if len(message.Tags) != 2 || message.Tags[0] != "go" || message.Tags[1] != "interop" {
			return fmt.Errorf("发布响应标签异常: %+v", message.Tags)
		}
		if message.Click != "https://example.com/go" {
			return fmt.Errorf("发布响应 click 异常: %q", message.Click)
		}
		published = append(published, message)
	}
	fmt.Println("  ok  官方客户端发布 3 条消息，响应字段一致")

	replayed, err := ntfyClient.Poll(topic, client.WithBearerAuth(token), client.WithSinceAll())
	if err != nil {
		return fmt.Errorf("JSON 轮询失败: %w", err)
	}
	if len(replayed) != 3 {
		return fmt.Errorf("since=all 回放 %d 条，期望 3 条", len(replayed))
	}
	for index, message := range replayed {
		if message.ID != published[index].ID {
			return fmt.Errorf("回放顺序异常：第 %d 条是 %s，期望 %s", index, message.ID, published[index].ID)
		}
	}
	fmt.Println("  ok  JSON 轮询 since=all 按发布顺序回放 3 条")

	subscriptionID, err := ntfyClient.Subscribe(topic, client.WithBearerAuth(token), client.WithSinceAll())
	if err != nil {
		return fmt.Errorf("JSON 订阅失败: %w", err)
	}
	defer ntfyClient.Unsubscribe(subscriptionID)
	for index := 0; index < 3; index++ {
		message, err := waitMessage(ntfyClient, func(message *client.Message) bool {
			return message.ID == published[index].ID
		})
		if err != nil {
			return fmt.Errorf("等待回放消息 %s: %w", published[index].Title, err)
		}
		if message.Title != published[index].Title {
			return fmt.Errorf("订阅回放标题异常: %+v", message)
		}
	}
	fmt.Println("  ok  JSON 订阅 since=all 收到 3 条历史消息")

	live, err := ntfyClient.Publish(
		topic,
		"实时消息",
		client.WithBearerAuth(token),
		client.WithTitle("go-live"),
		client.WithPriority("high"),
	)
	if err != nil {
		return fmt.Errorf("实时发布失败: %w", err)
	}
	if _, err := waitMessage(ntfyClient, func(message *client.Message) bool {
		return message.ID == live.ID
	}); err != nil {
		return fmt.Errorf("等待实时消息: %w", err)
	}
	fmt.Println("  ok  JSON 订阅收到实时消息")

	recovered, err := ntfyClient.Poll(topic, client.WithBearerAuth(token), client.WithSince(published[2].ID))
	if err != nil {
		return fmt.Errorf("since=消息 ID 轮询失败: %w", err)
	}
	if len(recovered) != 1 || recovered[0].ID != live.ID {
		return fmt.Errorf("since=消息 ID 应只返回实时消息，实际 %d 条", len(recovered))
	}
	fmt.Println("  ok  since=消息 ID 恢复只返回后续消息")

	// 显式等到下一秒，确保时间戳过滤可区分，避免同秒消息干扰断言。
	time.Sleep(1100 * time.Millisecond)
	since := time.Now().Unix()
	latest, err := ntfyClient.Publish(
		topic,
		"时间戳恢复",
		client.WithBearerAuth(token),
		client.WithTitle("go-since"),
	)
	if err != nil {
		return fmt.Errorf("时间戳恢复发布失败: %w", err)
	}
	recovered, err = ntfyClient.Poll(topic, client.WithBearerAuth(token), client.WithSinceUnixTime(since))
	if err != nil {
		return fmt.Errorf("since=时间戳轮询失败: %w", err)
	}
	if len(recovered) != 1 || recovered[0].ID != latest.ID {
		return fmt.Errorf("since=时间戳应只返回新消息，实际 %d 条", len(recovered))
	}
	fmt.Println("  ok  since=Unix 时间戳恢复只返回新消息")
	return nil
}

func waitMessage(ntfyClient *client.Client, match func(*client.Message) bool) (*client.Message, error) {
	deadline := time.NewTimer(messageTimeout)
	defer deadline.Stop()
	for {
		select {
		case message := <-ntfyClient.Messages:
			if message != nil && match(message) {
				return message, nil
			}
		case <-deadline.C:
			return nil, errors.New("等待消息超时")
		}
	}
}
