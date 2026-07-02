# Agent 外部认证（Bearer Token / AK/SK HMAC）

> 适用于通过 gateway（`api.pheromoneai.example.com`，端口 8081）调用 `/api/v1/agents/{id}/runs/*` 的外部客户端。B 端管理（签发/重置/吊销凭证）走 admin 的 JWT 域，见 [agent-lifecycle.md](./agent-lifecycle.md)。

pheromoneai 支持两种外部认证方式，按场景选用：

| 场景 | 推荐 |
|------|------|
| 内部脚本 / 测试 / 短期使用 | **Bearer Token**（简单） |
| 生产集成 / 长期使用 / 高安全 | **AK/SK HMAC**（防重放、防泄露） |

两种方式互斥：若请求同时携带 Bearer 与 HMAC 头，仅校验 Bearer，HMAC 头被忽略。

## 1. Bearer Token

格式 `agt-{base62}`（约 47 字符）。**明文仅在创建时返回一次**，服务端只存 SHA-256 哈希，遗失后无法找回（需重新签发）。

### 创建

在 admin B 端为已发布的 Agent 创建 Token（需 Agent Admin 角色）：

```bash
curl -X POST https://pheromoneai.example.com/api/agents/{agent_name}/tokens \
  -H "Authorization: Bearer <你的 JWT>" \
  -H "Content-Type: application/json" \
  -d '{"name":"ci-pipeline","scopes":["runs:create","runs:read"]}'
```

响应（`display_once: true`，token 明文仅此一次）：

```json
{
  "id": "tok-...",
  "token": "agt-3xK9mQ2pN8vR1wYb...",
  "name": "ci-pipeline",
  "token_prefix": "agt-3xK9",
  "scopes": ["runs:create", "runs:read"],
  "expires_at": "",
  "display_once": true,
  "warning": "This secret is shown only once. Store it securely now; ..."
}
```

### 调用

```bash
curl -X POST https://api.pheromoneai.example.com/api/v1/agents/{agent_id}/runs/wait \
  -H "Authorization: Bearer agt-3xK9mQ2pN8vR1wYb..." \
  -H "Content-Type: application/json" \
  -d '{"input":"你好"}'
```

### 吊销

Bearer Token 吊销是软删除（保留审计），吊销后该 token 立即失效：

```bash
curl -X DELETE https://pheromoneai.example.com/api/agents/{agent_name}/tokens/{token_id} \
  -H "Authorization: Bearer <你的 JWT>"
```

## 2. AK/SK HMAC

Agent 首次 publish 自动生成一对 AK/SK（`AK-{16hex}` + base62 SK），SK 明文仅 publish 响应返回一次。SK AES-256-GCM 加密落库，HMAC-SHA256 签名验证。含 **timestamp ±5 分钟** + **nonce 一次性** 双重防重放。

### 签名规则

```
canonical = body || timestamp || nonce
signature = base64( HMAC-SHA256(canonical, SK) )
```

- `body`：HTTP 请求体原始字节（无 GET 请求则空字节）
- `timestamp`：Unix 秒字符串，放 `X-Timestamp` 头
- `nonce`：随机字符串（UUID 推荐），放 `X-Nonce` 头
- `SK`：base62 字符串作为 HMAC key

> 注意：拼接是 `body || timestamp || nonce`（无分隔符），与 `crypto.SignRequest` 契约一致。

### 请求头

| 头 | 说明 |
|----|------|
| `X-Agent-Id` | Access Key（`AK-...`） |
| `X-Timestamp` | Unix 秒字符串（与服务端时差 ≤ 300s） |
| `X-Nonce` | 一次性随机串（5 分钟内不可复用） |
| `X-Signature` | base64(HMAC-SHA256) |

### curl 示例

```bash
AK="AK-0011223344556677"
SK="<你的 Secret Key>"
BODY='{"input":"你好"}'
TS=$(date +%s)
NONCE=$(uuidgen | tr -d '-')
SIG=$(printf '%s' "$BODY$TS$NONCE" | openssl dgst -sha256 -hmac "$SK" -binary | base64)

curl -X POST https://api.pheromoneai.example.com/api/v1/agents/{agent_id}/runs/wait \
  -H "Content-Type: application/json" \
  -H "X-Agent-Id: $AK" \
  -H "X-Timestamp: $TS" \
  -H "X-Nonce: $NONCE" \
  -H "X-Signature: $SIG" \
  -d "$BODY"
```

### Python 示例

```python
import time, uuid, hmac, hashlib, base64, requests

AK = "AK-0011223344556677"
SK = "<你的 Secret Key>"
AGENT_ID = "agent-xxxxxx"

body = b'{"input":"你好"}'
timestamp = str(int(time.time()))
nonce = uuid.uuid4().hex

canonical = body + timestamp.encode() + nonce.encode()
signature = base64.b64encode(
    hmac.new(SK.encode(), canonical, hashlib.sha256).digest()
).decode()

resp = requests.post(
    f"https://api.pheromoneai.example.com/api/v1/agents/{AGENT_ID}/runs/wait",
    data=body,
    headers={
        "Content-Type": "application/json",
        "X-Agent-Id": AK,
        "X-Timestamp": timestamp,
        "X-Nonce": nonce,
        "X-Signature": signature,
    },
)
print(resp.status_code, resp.text)
```

### Go 示例

```go
package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
)

func main() {
	ak := "AK-0011223344556677"
	sk := "<你的 Secret Key>"
	agentID := "agent-xxxxxx"

	body := []byte(`{"input":"你好"}`)
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := uuid.NewString()

	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write(body)
	mac.Write([]byte(timestamp))
	mac.Write([]byte(nonce))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	req, _ := http.NewRequest("POST",
		"https://api.pheromoneai.example.com/api/v1/agents/"+agentID+"/runs/wait",
		bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-Id", ak)
	req.Header.Set("X-Timestamp", timestamp)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Signature", sig)

	resp, _ := http.DefaultClient.Do(req)
	b, _ := io.ReadAll(resp.Body)
	fmt.Println(resp.StatusCode, string(b))
}
```

## 3. 重置 AK/SK

SK 遗失或怀疑泄露时，Agent Admin 可重置（生成全新 AK/SK，旧 SK 立即失效）：

```bash
curl -X POST https://pheromoneai.example.com/api/agents/{agent_name}/access-key/reset \
  -H "Authorization: Bearer <你的 JWT>"
```

响应一次性返回新 SK。重置后旧 SK 签名的请求立即 401。

## 4. 查看 SK（reveal 二次验证）

SK 平时不返回明文。需要查看时需二次验证（AWS "recently authenticated" 模式）：

1. 前端引导用户重新走 OIDC 登录（`prompt=login`），获得**最近 5 分钟内签发**的 JWT。
2. 用该 JWT 换取短期 `verification_token`：

```bash
curl -X POST https://pheromoneai.example.com/api/auth/verification-token \
  -H "Authorization: Bearer <最近重签的 JWT>" \
  -d '{}'
# → {"verification_token":"...","expires_in":300}
```

3. 用 `verification_token` reveal SK（一次性，用后即焚）：

```bash
curl -X POST https://pheromoneai.example.com/api/agents/{agent_name}/access-key/reveal \
  -H "Authorization: Bearer <你的 JWT>" \
  -H "Content-Type: application/json" \
  -d '{"verification_token":"..."}'
```

## 5. 错误码

外部认证失败统一返回 401/403，body 含 `error` / `message` / `trace_id` 三字段，**不暴露具体校验失败原因**（避免攻击者试错推断）：

| 错误码 | HTTP | 说明 |
|--------|:----:|------|
| `unauthorized` | 401 | 通用未认证（无凭证 / 凭证无效） |
| `signature_invalid` | 401 | HMAC 签名不匹配 |
| `nonce_reused` | 401 | nonce 在 5 分钟窗口内重复（重放） |
| `timestamp_drift` | 401 | X-Timestamp 与服务端时差 > 300s |
| `verification_required` | 401 | reveal 缺少有效 verification_token |
| `reauthentication_required` | 401 | verification-token 签发时 JWT 不够新鲜 |
| `agent_mismatch` | 403 | URL 中 agent_id 与凭证关联的 agent_id 不一致 |
| `agent_disabled` | 403 | Agent 非 published 状态或已软删 |
| `token_not_found` | 404 | Bearer token id 不存在 |
