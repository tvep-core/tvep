"""TVEP 审计接口最小接入示例。

依赖：requests（pip install requests）
用法：
    1) 先启动服务：go run ./cmd/apiserver -keys .\\data\\api-keys.json
    2) 运行本脚本：python examples/client_demo.py

说明：/api/v1/health 为公开接口，不需要 API Key；需要鉴权的接口见 README「运行 HTTP 接口」。
"""

import requests

# 演示如何用 Python 接入 TVEP 审计接口
resp = requests.get("http://127.0.0.1:8080/api/v1/health")
print("服务端返回状态码:", resp.status_code)
print("响应内容:", resp.json())
