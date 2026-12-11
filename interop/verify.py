#!/usr/bin/env python3
"""断言 Apprise 发出的消息字段、附件哈希，并用真实 HTTP/SSE 客户端验证订阅与 since 恢复。

只使用 Python 标准库；地址、令牌与期望清单一律来自命令行。
"""

import argparse
import hashlib
import http.client
import json
import sys
import urllib.parse
import urllib.request


class Checker:
    def __init__(self) -> None:
        self.failures: list[str] = []

    def check(self, condition: bool, message: str) -> None:
        if condition:
            print(f"  ok  {message}")
            return
        self.failures.append(message)
        print(f"  FAIL {message}")


def request(url: str, token: str, timeout: float = 10.0) -> http.client.HTTPResponse:
    req = urllib.request.Request(url, headers={"Authorization": f"Bearer {token}"})
    return urllib.request.urlopen(req, timeout=timeout)


def api_get(base_url: str, admin_token: str, path: str) -> dict:
    with request(base_url + path, admin_token) as response:
        return json.loads(response.read().decode("utf-8"))["data"]


def fetch_messages(base_url: str, admin_token: str, topic: str) -> list[dict]:
    query = urllib.parse.urlencode({"topic": topic, "limit": 100})
    return api_get(base_url, admin_token, f"/api/v1/messages?{query}")["items"]


def download(base_url: str, admin_token: str, url: str) -> bytes:
    with request(url, admin_token) as response:
        return response.read()


def check_entries(checker: Checker, base_url: str, admin_token: str, entries: list[dict]) -> None:
    for entry in entries:
        kind = entry["kind"]
        topic = entry["topic"]
        checker.check(True, f"{kind}: 主题 {topic}")
        items = fetch_messages(base_url, admin_token, topic)
        matched = [item for item in items if item.get("title") == entry["title"]]
        checker.check(len(matched) == 1, f"{kind}: 标题 {entry['title']!r} 恰好一条（实际 {len(matched)}）")
        if len(matched) != 1:
            continue
        item = matched[0]
        checker.check(item.get("message") == entry["message"], f"{kind}: 正文一致")
        checker.check(item.get("priority") == entry["priority"], f"{kind}: 优先级 = {entry['priority']}")
        expected_tags = entry.get("tags")
        if expected_tags is not None:
            checker.check(item.get("tags") == expected_tags, f"{kind}: 标签 = {expected_tags}")
        for field in ("click", "icon"):
            if field in entry:
                checker.check(item.get(field) == entry[field], f"{kind}: {field} = {entry[field]}")
        if "content_type" in entry:
            checker.check(item.get("content_type") == entry["content_type"], f"{kind}: content_type = {entry['content_type']}")

        attachment = entry.get("attachment")
        if not attachment:
            continue
        got = item.get("attachment") or {}
        checker.check(got.get("name") == attachment["name"], f"{kind}: 附件名 = {attachment['name']}")
        if "url" in attachment:
            checker.check(got.get("url") == attachment["url"], f"{kind}: 远程附件 URL 保留")
            continue
        checker.check(got.get("size") == attachment["size"], f"{kind}: 附件大小 = {attachment['size']}")
        if not got.get("url"):
            checker.check(False, f"{kind}: 缺少附件下载 URL")
            continue
        body = download(base_url, admin_token, got["url"])
        checker.check(len(body) == attachment["size"], f"{kind}: 下载字节数一致")
        checker.check(hashlib.sha256(body).hexdigest() == attachment["sha256"], f"{kind}: 下载内容 SHA-256 一致")


def read_sse(url: str, expected: int, timeout: float = 10.0) -> list[dict]:
    messages: list[dict] = []
    with urllib.request.urlopen(url, timeout=timeout) as response:
        for raw in response:
            line = raw.decode("utf-8").strip()
            if not line.startswith("data:"):
                continue
            payload = line[len("data:"):].strip()
            try:
                decoded = json.loads(payload)
            except json.JSONDecodeError:
                continue
            if decoded.get("event") == "message":
                messages.append(decoded)
                if len(messages) >= expected:
                    break
    return messages


def check_subscriptions(checker: Checker, base_url: str, admin_token: str, token: str, topic: str) -> None:
    items = sorted(fetch_messages(base_url, admin_token, topic), key=lambda item: item["cursor"])
    checker.check(len(items) == 2, f"订阅: 主题 {topic} 有 2 条消息（实际 {len(items)}）")
    if len(items) != 2:
        return

    # JSON 订阅（真实 HTTP 客户端，poll=1 立即返回）。
    query = urllib.parse.urlencode({"poll": 1, "since": "all", "auth": token})
    with urllib.request.urlopen(f"{base_url}/{topic}/json?{query}", timeout=10) as response:
        lines = [line for line in response.read().decode("utf-8").splitlines() if line.strip()]
    events = [json.loads(line) for line in lines]
    replayed = [event for event in events if event.get("event") == "message"]
    checker.check(len(replayed) == 2, f"JSON 订阅: since=all 回放 2 条（实际 {len(replayed)}）")
    checker.check(events and events[0].get("event") == "open", "JSON 订阅: 首行是 open 事件")
    checker.check(
        [event["id"] for event in replayed] == [item["id"] for item in items],
        "JSON 订阅: 回放顺序与发布顺序一致",
    )

    # SSE 订阅：since=all。
    sse_url = f"{base_url}/{topic}/sse?{urllib.parse.urlencode({'since': 'all', 'auth': token})}"
    events = read_sse(sse_url, expected=2)
    checker.check([event["id"] for event in events] == [item["id"] for item in items], "SSE 订阅: since=all 返回两条")

    # since=消息 ID 恢复：只返回该消息之后的消息。
    first_id = items[0]["id"]
    sse_url = f"{base_url}/{topic}/sse?{urllib.parse.urlencode({'since': first_id, 'auth': token})}"
    events = read_sse(sse_url, expected=1)
    checker.check([event["id"] for event in events] == [items[1]["id"]], "SSE 订阅: since=消息 ID 只返回后续消息")

    # since=Unix 时间戳：取两条消息中较晚的时间，至少包含第二条。
    since_time = items[-1]["time"]
    query = urllib.parse.urlencode({"poll": 1, "since": str(since_time), "auth": token})
    with urllib.request.urlopen(f"{base_url}/{topic}/json?{query}", timeout=10) as response:
        replayed = [
            json.loads(line)
            for line in response.read().decode("utf-8").splitlines()
            if line.strip()
        ]
    replayed = [event for event in replayed if event.get("event") == "message"]
    checker.check(
        any(event["id"] == items[-1]["id"] for event in replayed),
        "JSON 订阅: since=Unix 时间戳包含边界消息",
    )


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--admin-token", required=True)
    parser.add_argument("--token", required=True)
    parser.add_argument("--manifest", action="append", required=True)
    parser.add_argument("--subscription-topic", default="t12-apprise")
    args = parser.parse_args()

    entries: list[dict] = []
    for path in args.manifest:
        with open(path, encoding="utf-8") as handle:
            entries.extend(json.load(handle)["entries"])

    checker = Checker()
    check_entries(checker, args.base_url, args.admin_token, entries)
    check_subscriptions(checker, args.base_url, args.admin_token, args.token, args.subscription_topic)

    if checker.failures:
        print(f"\n共 {len(checker.failures)} 项断言失败：")
        for failure in checker.failures:
            print(f"  - {failure}")
        return 1
    print(f"\n全部 {len(entries)} 条消息与订阅断言通过")
    return 0


if __name__ == "__main__":
    sys.exit(main())
