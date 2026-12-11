#!/usr/bin/env python3
"""用固定版本 Apprise 向传言实例发送消息，并输出期望值清单供断言脚本使用。

只依赖 Apprise 与 Python 标准库；令牌、地址都从命令行传入，不读取用户真实配置。
"""

import argparse
import hashlib
import json
import os
import sys
from urllib.parse import urlencode

import apprise


def build_url(base_url: str, token: str, topic: str, extra: dict[str, str]) -> str:
    # base_url 只用于确定主机与端口；Apprise 需要 ntfy/ntfys 协议前缀。
    scheme = "ntfys" if base_url.startswith("https://") else "ntfy"
    rest = base_url.split("://", 1)[1]
    params = {"auth": "token"}
    params.update(extra)
    return f"{scheme}://{token}@{rest}/{topic}?{urlencode(params)}"


def notify(url: str, body: str, title: str, notify_format: str | None, attach: list[str] | None) -> None:
    client = apprise.Apprise()
    if not client.add(url):
        raise SystemExit(f"Apprise 无法解析 URL：{url}")
    kwargs = {"body": body, "title": title, "attach": attach}
    if notify_format:
        kwargs["body_format"] = notify_format
    if not client.notify(**kwargs):
        raise SystemExit(f"Apprise 发送失败：{url}")


def sha256_file(path: str) -> str:
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for chunk in iter(lambda: handle.read(65536), b""):
            digest.update(chunk)
    return digest.hexdigest()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--token", required=True)
    parser.add_argument("--manifest", required=True)
    parser.add_argument("--attachment", required=True)
    parser.add_argument("--topic-prefix", default="t12")
    parser.add_argument("--only", choices=["http", "tls"], default="http")
    args = parser.parse_args()

    prefix = args.topic_prefix
    entries: list[dict] = []

    if args.only == "http":
        text_topic = f"{prefix}-apprise"
        text = "T12 文本：构建 #42 已通过"
        notify(
            build_url(
                args.base_url,
                args.token,
                text_topic,
                {
                    "priority": "high",
                    "tags": "alpha,beta",
                    "click": "https://example.com/builds/42",
                    "avatar_url": "https://example.com/icon.png",
                },
            ),
            body=text,
            title="T12 文本",
            notify_format=None,
            attach=None,
        )
        entries.append(
            {
                "kind": "text",
                "topic": text_topic,
                "title": "T12 文本",
                "message": text,
                "priority": 4,
                "tags": ["alpha", "beta"],
                "click": "https://example.com/builds/42",
                "icon": "https://example.com/icon.png",
            }
        )

        markdown = "## T12 Markdown\n\n- **粗体**\n- `code`"
        notify(
            build_url(
                args.base_url,
                args.token,
                text_topic,
                {
                    "format": "markdown",
                    "priority": "default",
                    "tags": "markdown",
                },
            ),
            body=markdown,
            title="T12 Markdown",
            notify_format=apprise.NotifyFormat.MARKDOWN,
            attach=None,
        )
        entries.append(
            {
                "kind": "markdown",
                "topic": text_topic,
                "title": "T12 Markdown",
                "message": markdown,
                "priority": 3,
                "tags": ["markdown"],
                "content_type": "text/markdown",
            }
        )

        attach_topic = f"{prefix}-attach"
        attach_body = "T12 附件正文"
        notify(
            build_url(
                args.base_url,
                args.token,
                attach_topic,
                {"priority": "low", "tags": "attachment"},
            ),
            body=attach_body,
            title="T12 附件",
            notify_format=None,
            attach=[args.attachment],
        )
        entries.append(
            {
                "kind": "attachment",
                "topic": attach_topic,
                "title": "T12 附件",
                "message": attach_body,
                "priority": 2,
                "tags": ["attachment"],
                "attachment": {
                    "name": os.path.basename(args.attachment),
                    "size": os.path.getsize(args.attachment),
                    "sha256": sha256_file(args.attachment),
                },
            }
        )

        remote_topic = f"{prefix}-remote"
        remote_url = "https://example.com/files/report.pdf"
        notify(
            build_url(
                args.base_url,
                args.token,
                remote_topic,
                {
                    "attach": remote_url,
                    "filename": "report.pdf",
                    "priority": "default",
                },
            ),
            body="T12 远程附件",
            title="T12 远程附件",
            notify_format=None,
            attach=None,
        )
        entries.append(
            {
                "kind": "remote",
                "topic": remote_topic,
                "title": "T12 远程附件",
                "message": "T12 远程附件",
                "priority": 3,
                "attachment": {"name": "report.pdf", "url": remote_url},
            }
        )
    else:
        tls_topic = f"{prefix}-tls"
        tls_body = "T12 通过 https 发送"
        notify(
            build_url(
                args.base_url,
                args.token,
                tls_topic,
                {"priority": "high"},
            ),
            body=tls_body,
            title="T12 TLS",
            notify_format=None,
            attach=None,
        )
        entries.append(
            {
                "kind": "tls",
                "topic": tls_topic,
                "title": "T12 TLS",
                "message": tls_body,
                "priority": 4,
            }
        )

    with open(args.manifest, "w", encoding="utf-8") as handle:
        json.dump({"apprise_version": apprise.__version__, "entries": entries}, handle, ensure_ascii=False)
    print(f"Apprise {apprise.__version__} 已发送 {len(entries)} 条消息")
    return 0


if __name__ == "__main__":
    sys.exit(main())
