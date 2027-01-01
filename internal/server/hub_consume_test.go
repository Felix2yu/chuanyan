package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func publishHubMessage(t *testing.T, handler http.Handler, token, topic, body string) map[string]any {
	t.Helper()
	return decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/"+topic+"/messages", token, body, nil))
}

func TestHubTopicsScopedToToken(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	hubToken := createTokenFor(t, handler, cookie, "hub-app", []string{"publish", "subscribe"}, []string{"hub"})
	otherToken := createTokenFor(t, handler, cookie, "other-app", []string{"publish", "subscribe"}, []string{"other"})
	publishOnly := createTokenFor(t, handler, cookie, "pub-only", []string{"publish"}, []string{"hub"})

	publishHubMessage(t, handler, hubToken, "hub", `{"message":"hi"}`)
	publishHubMessage(t, handler, otherToken, "other", `{"message":"hi"}`)

	recorder := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics", hubToken, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("主题列表状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	var scoped struct {
		Data struct {
			Topics []struct {
				Name string `json:"name"`
			} `json:"topics"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &scoped); err != nil {
		t.Fatal(err)
	}
	if len(scoped.Data.Topics) != 1 || scoped.Data.Topics[0].Name != "hub" {
		t.Fatalf("限定令牌应只看到 hub 主题: %+v", scoped.Data.Topics)
	}

	adminRecorder, env := doJSON(t, handler, http.MethodGet, "/api/v1/hub/topics", "", cookie, "")
	if adminRecorder.Code != http.StatusOK {
		t.Fatalf("管理员主题列表状态 = %d；body=%s", adminRecorder.Code, adminRecorder.Body.String())
	}
	var all struct {
		Topics []struct {
			Name string `json:"name"`
		} `json:"topics"`
	}
	decodeData(t, adminRecorder, env, &all)
	if len(all.Topics) != 2 {
		t.Fatalf("管理员应看到全部主题: %+v", all.Topics)
	}

	if code := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics", publishOnly, "", nil).Code; code != http.StatusForbidden {
		t.Fatalf("缺 subscribe 权限状态 = %d，期望 403", code)
	}
	if code := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics", "", "", nil).Code; code != http.StatusUnauthorized {
		t.Fatalf("无令牌状态 = %d，期望 401", code)
	}
}

func TestHubMessagesSinceTimeFilter(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "hub-app", []string{"publish", "subscribe"}, []string{"hub"})

	first := publishHubMessage(t, handler, token, "hub", `{"message":"first"}`)
	firstTime := int64(first["time"].(float64))
	time.Sleep(1100 * time.Millisecond)
	publishHubMessage(t, handler, token, "hub", `{"message":"second"}`)

	read := func(query string) []map[string]any {
		t.Helper()
		recorder := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/hub/messages"+query, token, "", nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("拉取消息状态 = %d；body=%s", recorder.Code, recorder.Body.String())
		}
		var page struct {
			Data struct {
				Messages []map[string]any `json:"messages"`
			} `json:"data"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page.Data.Messages
	}

	if items := read(""); len(items) != 2 {
		t.Fatalf("全量拉取 = %d 条，期望 2", len(items))
	}
	if items := read("?since_time=" + strconv.FormatInt(firstTime, 10)); len(items) != 2 {
		t.Fatalf("since_time 等于首条时间应包含首条: %d 条", len(items))
	}
	if items := read("?since_time=" + strconv.FormatInt(firstTime+1, 10)); len(items) != 1 || items[0]["message"] != "second" {
		t.Fatalf("since_time 过滤后应只剩第二条: %+v", items)
	}
	if code := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/hub/messages?since_time=-1", token, "", nil).Code; code != http.StatusBadRequest {
		t.Fatalf("负数 since_time 状态 = %d，期望 400", code)
	}
}

func TestHubSearchScopedAndFiltered(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	hubToken := createTokenFor(t, handler, cookie, "hub-app", []string{"publish", "subscribe"}, []string{"hub"})
	otherToken := createTokenFor(t, handler, cookie, "other-app", []string{"publish", "subscribe"}, []string{"other"})

	publishHubMessage(t, handler, hubToken, "hub", `{"title":"磁盘告警","message":"使用率 91%"}`)
	publishHubMessage(t, handler, otherToken, "other", `{"title":"磁盘告警","message":"另一个主题"}`)

	search := func(token, query string) (int, []map[string]any) {
		t.Helper()
		recorder := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/messages"+query, token, "", nil)
		if recorder.Code != http.StatusOK {
			return recorder.Code, nil
		}
		var page struct {
			Data struct {
				Messages []map[string]any `json:"messages"`
			} `json:"data"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return recorder.Code, page.Data.Messages
	}

	code, items := search(hubToken, "?q=%E7%A3%81%E7%9B%98")
	if code != http.StatusOK || len(items) != 1 || items[0]["topic"] != "hub" {
		t.Fatalf("限定令牌搜索应只返回 hub 主题命中: code=%d items=%+v", code, items)
	}
	if code, _ := search(hubToken, "?topic=other"); code != http.StatusForbidden {
		t.Fatalf("越权指定主题状态 = %d，期望 403", code)
	}
	if code, _ := search(hubToken, "?limit=500"); code != http.StatusBadRequest {
		t.Fatalf("limit 越界状态 = %d，期望 400", code)
	}
	if code, _ := search("", "?q=abc"); code != http.StatusUnauthorized {
		t.Fatalf("无令牌搜索状态 = %d，期望 401", code)
	}
}

func TestHubDeleteMessageScoped(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	hubToken := createTokenFor(t, handler, cookie, "hub-app", []string{"publish", "subscribe"}, []string{"hub"})
	otherToken := createTokenFor(t, handler, cookie, "other-app", []string{"publish", "subscribe"}, []string{"other"})

	hubMessage := publishHubMessage(t, handler, hubToken, "hub", `{"message":"to-delete"}`)
	otherMessage := publishHubMessage(t, handler, otherToken, "other", `{"message":"keep"}`)
	hubID, _ := hubMessage["id"].(string)
	otherID, _ := otherMessage["id"].(string)
	if hubID == "" || otherID == "" {
		t.Fatalf("发布响应缺少 id: %v / %v", hubMessage, otherMessage)
	}

	// 拿 hub 令牌删 other 主题的消息：路径主题就无权访问。
	if code := hubRequest(t, handler, http.MethodDelete, "/api/v1/hub/topics/other/messages/"+otherID, hubToken, "", nil).Code; code != http.StatusForbidden {
		t.Fatalf("跨主题删除状态 = %d，期望 403", code)
	}
	// 路径写 hub 但 id 属于 other：按不存在处理，不能越权删。
	if code := hubRequest(t, handler, http.MethodDelete, "/api/v1/hub/topics/hub/messages/"+otherID, hubToken, "", nil).Code; code != http.StatusNotFound {
		t.Fatalf("错配主题的 id 状态 = %d，期望 404", code)
	}
	// 删除自己的消息成功。
	recorder := hubRequest(t, handler, http.MethodDelete, "/api/v1/hub/topics/hub/messages/"+hubID, hubToken, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("删除状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	// 删除接口幂等：重复删除仍返回 200。
	if code := hubRequest(t, handler, http.MethodDelete, "/api/v1/hub/topics/hub/messages/"+hubID, hubToken, "", nil).Code; code != http.StatusOK {
		t.Fatalf("重复删除状态 = %d，期望 200", code)
	}
	// 删除后主题消息列表不再包含它。
	recorder = hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/hub/messages", hubToken, "", nil)
	var page struct {
		Data struct {
			Messages []map[string]any `json:"messages"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Data.Messages) != 0 {
		t.Fatalf("删除后仍能拉到消息: %+v", page.Data.Messages)
	}
	// 另一个主题的消息未受影响。
	if code := hubRequest(t, handler, http.MethodDelete, "/api/v1/hub/topics/other/messages/"+otherID, otherToken, "", nil).Code; code != http.StatusOK {
		t.Fatalf("other 令牌删除自身消息状态 = %d，期望 200", code)
	}
}
