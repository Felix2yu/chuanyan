package server

import (
	"fmt"
	"net/http"
	"testing"
)

// 已读是消费侧动作：持 subscribe 且主题在令牌范围内就该能写；钉住等管理动作仍要管理员。
func TestSubscriberCanMarkReadButNotManageState(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	reader := createTokenFor(t, handler, cookie, "reader", []string{"publish", "subscribe"}, []string{"alerts"})
	outsider := createTokenFor(t, handler, cookie, "outsider", []string{"publish", "subscribe"}, []string{"other"})

	published := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost,
		"/api/v1/hub/topics/alerts/messages", reader, `{"message":"x"}`, nil))
	id, _ := published["id"].(string)
	if id == "" {
		t.Fatalf("发布响应缺少消息 id: %+v", published)
	}

	for _, read := range []bool{true, false} {
		body := fmt.Sprintf(`{"read":%t}`, read)
		recorder := hubRequest(t, handler, http.MethodPut, "/api/v1/messages/"+id+"/read", reader, body, nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("订阅者写已读 read=%t 应成功，实际 %d：%s", read, recorder.Code, recorder.Body.String())
		}
	}

	denied := hubRequest(t, handler, http.MethodPut, "/api/v1/messages/"+id+"/read", outsider, `{"read":true}`, nil)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("越权主题写已读应 403，实际 %d：%s", denied.Code, denied.Body.String())
	}

	batchRead := hubRequest(t, handler, http.MethodPost, "/api/v1/messages/batch", reader,
		fmt.Sprintf(`{"ids":[%q],"action":"read"}`, id), nil)
	if batchRead.Code != http.StatusOK {
		t.Fatalf("订阅者批量已读应成功，实际 %d：%s", batchRead.Code, batchRead.Body.String())
	}

	batchPin := hubRequest(t, handler, http.MethodPost, "/api/v1/messages/batch", reader,
		fmt.Sprintf(`{"ids":[%q],"action":"pin"}`, id), nil)
	if batchPin.Code != http.StatusForbidden {
		t.Fatalf("订阅者批量钉住应 403，实际 %d：%s", batchPin.Code, batchPin.Body.String())
	}

	batchDenied := hubRequest(t, handler, http.MethodPost, "/api/v1/messages/batch", outsider,
		fmt.Sprintf(`{"ids":[%q],"action":"read"}`, id), nil)
	if batchDenied.Code != http.StatusForbidden {
		t.Fatalf("整批越权应 403（而不是 200 updated=0），实际 %d：%s", batchDenied.Code, batchDenied.Body.String())
	}
}
