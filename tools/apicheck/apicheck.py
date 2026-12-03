#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""独立检测任意 OpenAI 兼容接口的鉴权是否有效（不经过机器人）。

用法:
    python apicheck.py <API_KEY> [MODEL] [BASE_URL]

示例:
    python apicheck.py sk-xxxxxxxx deepseek-v4.1-flash-1017
    python apicheck.py sk-xxxxxxxx deepseek-chat https://api.deepseek.com/v1

默认 BASE_URL = https://discovery-api.intern-ai.org.cn/v1

脚本只做两件事:
  1. GET  {BASE_URL}/models          -> 200 说明这把 key 被网关认可
  2. POST {BASE_URL}/chat/completions -> 看具体模型能不能用

密钥只用于本次请求，不写盘、不打印（只打印首尾）。
"""
import json
import sys
import urllib.error
import urllib.request

DEFAULT_BASE = "https://discovery-api.intern-ai.org.cn/v1"
DEFAULT_MODEL = "deepseek-v4.1-flash-1017"
TIMEOUT = 30


def mask(k: str) -> str:
    if len(k) <= 6:
        return "****"
    return k[:3] + "*" * (len(k) - 6) + k[-3:]


def call(method: str, url: str, key: str, body=None):
    data = json.dumps(body, ensure_ascii=False).encode("utf-8") if body is not None else None
    req = urllib.request.Request(url, data=data, method=method)
    req.add_header("Authorization", "Bearer " + key)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=TIMEOUT) as resp:
            return resp.status, resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")
    except Exception as e:  # 网络层错误
        return -1, "%s: %s" % (type(e).__name__, e)


def main() -> int:
    if len(sys.argv) < 2:
        print(__doc__)
        return 2
    key = sys.argv[1].strip()
    model = sys.argv[2] if len(sys.argv) > 2 else DEFAULT_MODEL
    base = (sys.argv[3] if len(sys.argv) > 3 else DEFAULT_BASE).rstrip("/")

    print("BASE_URL : %s" % base)
    print("MODEL    : %s" % model)
    print("KEY      : %s (len=%d)" % (mask(key), len(key)))
    print("-" * 60)

    # 1) 鉴权自检
    st, txt = call("GET", base + "/models", key)
    print("[1] GET %s/models -> %s" % (base, st))
    if st == 200:
        try:
            ids = [d.get("id", "") for d in json.loads(txt).get("data", [])]
            print("    这把 key 有效，共 %d 个模型:" % len(ids))
            for i in ids[:30]:
                print("      - %s" % i)
        except Exception as e:
            print("    返回解析失败: %s" % e)
            print("    " + txt[:500])
    else:
        print("    " + txt[:500])

    # 2) 真正的对话请求
    st2, txt2 = call(
        "POST",
        base + "/chat/completions",
        key,
        {"model": model, "messages": [{"role": "user", "content": "你好，请用一句话自我介绍"}], "stream": False},
    )
    print("[2] POST %s/chat/completions -> %s" % (base, st2))
    print("    " + txt2[:800])
    print("-" * 60)

    if st == 200 and st2 == 200:
        print("结论：key 和模型都能用，可以直接填进机器人。")
        return 0
    if st != 200:
        print("结论：网关不认这把 key（鉴权层就失败）。问题在 key，不在机器人/地址。")
        return 1
    print("结论：key 有效，但模型 \"%s\" 用不了（多半是模型 ID 不对，见上面 [1] 的列表）。" % model)
    return 3


if __name__ == "__main__":
    sys.exit(main())
