# Devices

每個帳戶自己嘅裝置清單。一部裝置 = 一個 client 自己 gen 嘅 `device_id`（UUID），
記住喺 client 本機 `cloud.yml` 嘅 `device`。

`rqark-agent-cloud` 例外：佢用 `user_id` 做 `device_id`，因此 `user_id` 保留畀 agent cloud。
`POST /api/devices` 收到 `device_id == user_id` 回 `400`；嗰個 id 永遠唔會有一行 row，
所以冇 user 可以冒充佢。

# Table

## devices

| 欄位 | 型別 | 備註 |
|---|---|---|
| `id` | UUID | PK |
| `user_id` | UUID | FK → `users.id`，擁有者 |
| `device_id` | UUID | client 提供嘅裝置 UUID |
| `name` | string(255) | 顯示名，預設 `''`，可由 user 改 |
| `last_seen_at` | datetime (UTC) null | 由 header middleware 更新，5 分鐘內唔重覆寫 |
| `created_at` | datetime (UTC) | |
| `updated_at` | datetime (UTC) | |

Index：`UNIQUE (user_id, device_id)`。同一 user 不可重覆 devices；不同 user 可以有同一個 `device_id`。

冇 soft delete：`DELETE` 係 hard delete。

# API

| Method | Path | Request body | 說明 |
|---|---|---|---|
| GET | `/api/devices` | — | 回當前用戶全部 device，array（唔分頁） |
| POST | `/api/devices` | `{ device_id?, name? }` | 新增；同一 `(user_id, device_id)` 重覆 POST 回 `200` + 現有 row；新 device 回 `201` + `Location` |
| GET | `/api/devices/{uuid}` | — | 單一 device，`{uuid}` 係 `device_id` |
| PATCH | `/api/devices/{uuid}` | `{ name }` | 改顯示名，回 `200` |
| DELETE | `/api/devices/{uuid}` | — | 刪除，回 `204` |

全部需要 `Authorization: Bearer <access_token>`，亦收 `rqark-` API key。

# Header

每個請求可以帶 `X-Rqark-Device: <device_id>`。

缺失、或者唔係 UUID（包括 `00000000-0000-0000-0000-000000000000`）一律當「未指明裝置」，
middleware 唔會報錯，亦唔影響認證。

指明咗裝置嘅請求，middleware 會喺認證成功之後更新該 device 嘅 `last_seen_at`
（5 分鐘內唔會重覆寫，避免每個請求都 UPDATE）。device 未註冊都唔會擋請求。

當 header 嘅 `device_id` 等於認證用戶嘅 `user_id`，`middlewares.IsAgentCloud(c)` 回 `true`，
即係嚟自 `rqark-agent-cloud`。其他 client 唔可能帶呢個 id 而又過到 `POST /api/devices`。
