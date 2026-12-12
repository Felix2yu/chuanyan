#!/usr/bin/env python3
"""断言 Apprise 发出的消息字段与附件哈希均已通过管理 API 落库。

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


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--admin-token", required=True)
    parser.add_argument("--manifest", action="append", required=True)
    args = parser.parse_args()

    entries: list[dict] = []
    for path in args.manifest:
        with open(path, encoding="utf-8") as handle:
            entries.extend(json.load(handle)["entries"])

    checker = Checker()
    check_entries(checker, args.base_url, args.admin_token, entries)

    if checker.failures:
        print(f"\n共 {len(checker.failures)} 项断言失败：")
        for failure in checker.failures:
            print(f"  - {failure}")
        return 1
    print(f"\n全部 {len(entries)} 条消息与附件断言通过")
    return 0


if __name__ == "__main__":
    sys.exit(main())
