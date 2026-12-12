# Table

## sessions

| 欄位 | 型別 | 備註 |
|---|---|---|
| `id` | UUID | PK，等於 app 於本地生成的 session uuid |
| `user_id` | UUID | FK → `users.id`，index，擁有者 |
| `title` | string(255) | 預設 `''`，由 app 的 `gen_title` 以 LLM 生成（prompt 限 8 words） |
| `source` | string(32) | 預設 `''`，表示由哪個應用程式上傳 |
| `project_id` | UUID | FK → `projects.id`，`ON DELETE SET NULL`，index，nullable；`NULL` 表示在 volume 根目錄工作 |
| `provider_name` | string(255) | 預設 `''`，session 最後一次對話所用的 provider 標籤，亦即 resume 時的 model；soft reference，寫入時按名解析，無 FK；`''` 表示未指明 |
| `plan_items` | jsonb | 預設 `'[]'`，`[{ "id": str, "content": str, "status": str }]` |
| `created_at` | datetime (UTC) | |
| `updated_at` | datetime (UTC) | |

`plan_items[].status` ∈ `pending` / `in_progress` / `completed` / `cancelled`。

`source` 的取值：

| 值 | 寫入方 |
|---|---|
| `TUI` | rqark-tui |
| `AGENT_CLOUD` | rqark-agent-cloud 的 chat（web UI 使用） |
| `WEB_EXTENSION` | rqark-browser-extension（瀏覽器側邊欄） |
| `TASK` | data-cloud 自行建立，一個 task run 的 transcript |
| `''` | 未指明來源（舊版 client） |

`DESKTOP` 不在此表內。桌面版沿用 `AGENT_CLOUD` 建立 session；`DESKTOP` 僅作為用量統計的來源標籤（`POST /api/chat` 的 `source` 欄位），不會寫入 `sessions`。

`GET /api/sessions?source=` 只取一個來源。client 應只列出自身的來源：chat sidebar 使用 `AGENT_CLOUD`，瀏覽器擴充功能使用 `WEB_EXTENSION`，因此 `source='TASK'` 的 run session 不會出現在 chat 清單中。

`source` 由建立 session 的一方決定，其後的寫入不會覆寫該值。agent-cloud 儲存 session 時沿用資料列本身的值，僅在資料列未指明來源時補上 `AGENT_CLOUD`。

## session_messages

| 欄位 | 型別 | 備註 |
|---|---|---|
| `session_id` | UUID | FK → `sessions.id`，PK，`ON DELETE CASCADE` |
| `seq` | integer | PK，0-based，於 session 內由 0 起連續 |
| `role` | string(16) | `user` / `assistant` / `tool` / `system` / `summary` |
| `data` | jsonb | 完整的一條 message，與 app 的 `to_dict()` 一致 |
| `created_at` | datetime (UTC) | nullable，由 `data.created_at` 抽出；`summary` 沒有 `created_at`，存 `null` |

PK 為 `(session_id, seq)`。僅 `role` 與 `created_at` 抽出為 column（便於統計與過濾），`data` 內仍保留完整內容，其餘欄位一律歸入 `data`。

`data` 依 `role` 的形狀（與 rqark-app `rqark_app/types/session.py` 一致）：

```jsonc
// user：content 恆為 parts array，純文字亦然
{ "role": "user", "content": [ { "type": "text", "text": "..." }, { "type": "image_url", "image_url": { "url": "..." } } ], "created_at": "..." }
// assistant
{ "role": "assistant", "content": "...", "tool_calls": [ { "id": "...", "type": "function", "function": { "name": "...", "arguments": "..." } } ], "reasoning_content": "...", "created_at": "..." }
// tool
{ "role": "tool", "tool_call_id": "...", "content": "...", "created_at": "..." }
// system
{ "role": "system", "content": "...", "created_at": "..." }
// summary：壓縮產生的摘要，僅作為 chunk 界線插入 history，不會刪除先前的 message
{ "role": "summary", "content": "..." }
```

`tool_calls` / `reasoning_content` 不存在時不輸出。

# API

| Method | Path | Request body | 說明 |
|---|---|---|---|
| GET | `/api/sessions` | — | 列出自身的 session metadata（**不含** messages），回傳 array，`updated_at` 由新至舊；`?source=` 只取一個來源，`?project_id=` 只取一個 project |
| POST | `/api/sessions` | `{ "uuid"?: str, "title"?: str, "source"?: str, "project_id"?: str, "provider_name"?: str, "plan_items"?: [...] }` | 建立 session，回傳 `201` 與 `Location`；`project_id` 必須為自身的 project |
| GET | `/api/sessions/{uuid}` | — | 取得 session metadata（**不含** messages） |
| PUT | `/api/sessions/{uuid}` | `{ "title"?: str, "source"?: str, "project_id"?: str\|null, "provider_name"?: str, "plan_items"?: [...], "history"?: [message] }`，未帶入的欄位不變更 | 更新 session；帶 `history` 則整批覆寫 messages；`project_id` 帶 `null` 則解除綁定 |
| DELETE | `/api/sessions/{uuid}` | — | 連同 messages 一併刪除，回傳 `204` |
| GET | `/api/sessions/{uuid}/messages` | — | 回傳 array，`seq` 升序 |

全部需要 `Authorization: Bearer <access_token>`，亦接受 `rqark-` API key（與 `/api/agents`、`/api/providers` 一致：app 即以 key 同步 session 數據）。

`sessions` 系列的回應為 row 去掉 `user_id`（`id`、`title`、`source`、`project_id`、`agent_id`、`provider_name`、`plan_items`、`created_at`、`updated_at`），不含 `history`；`/messages` 每項為 `{ "seq": int, "role": str, "data": object, "created_at": str|null }`。

兩個 list 均**不分頁**，直接回傳 array（與 `/api/agents`、`/api/providers` 一致）。理由與 agents 相同：此類資料供 app 作為「雲端版本地檔」同步使用，`JSONLStorage.load()` 本身即一次讀取所有 session 與整條 history，分頁對 app 無用；管理向清單（`api-keys` / `users` / `groups`）才使用 `Page` envelope。

## 規則

- **`role` 與 `created_at` 是僅有的兩個抽出欄位** —— cloud 只讀 `data.role` 存入 column，並讀 `data.created_at`（RFC 3339）複製一份；`role` 不屬於五個值之一、或 `created_at` 不是合法時間則回傳 `400`。`data` 其餘內容一律不檢視。
- **`id` 由 client 決定** —— app 自行生成 session uuid，以其作為本地檔名（`{session_id}.jsonl`）與 dir cache value，因此 POST 接受 client 帶入的 `uuid`（未帶時由 server 生成）。同一 user 使用已存在的 `uuid` 再次 POST 回傳 `409`、`code: "CONFLICT"`。
- **DirCache 不上傳 cloud** —— app 以 `dir_hash → session_id` 記錄「該目錄上次開啟哪個 session」，屬裝置本地狀態，cloud 不儲存 dir 資訊；如需跨裝置續談，由 client 自行選擇 session。
- **`history` 整批覆寫** —— app 每次 save 都重寫整個 session（`JSONLStorage._write_file`），因此 PUT 帶 `history` 即以該 array 完全取代 messages：於一個 transaction 內 delete 後重新 insert，`seq` 由 0 重新編號。未帶 `history` 則不動 messages（例如 `gen_title` 僅修改 `title`）。
- **messages 沒有獨立 id** —— app 的 message 沒有 id，次序即為 identity，因此 PK 使用 `(session_id, seq)`。此設計配合「整批覆寫」正好：app 出錯重試或續寫時會重寫最後一個 chunk（`Session.update_history_to_last_chunk`），整批 PUT 自然覆蓋，無須逐條 diff。
- **`data` 原樣儲存** —— cloud 不拆解 message 內部結構。rqark-core 日後新增 message 欄位（例如 app 現時 `to_dict()` 未寫入的 `usage`）無須修改 cloud schema，直接 round-trip。
- **`created_at` / `updated_at` 由 server 管理** —— request 帶入亦忽略。session 內每條 message 自身的 `created_at` 照常儲存（`data` 與 column 兩邊皆有，column 版本是為了無須拆解 JSON 即可查詢時間）。
- **`sessions` 為 metadata-only 讀取** —— `GET /api/sessions` 與 `GET /api/sessions/{uuid}` 均不回傳 `history`，需要 message 時另行拉取 `/messages`，避免 list 時 payload 過大。
- **`project_id` 不會被靜默修改** —— POST／PUT 帶 `project_id` 時必須為自身的 project，否則回傳 `400`（而非 `404`：呼叫方已明確提出該 id，須區分「已刪除」與「不屬於你」）。PUT 未帶入則不動，明確帶 `null` 則解除綁定。刪除 project 不會刪除 session，只會清空此欄位。
- **跨用戶** —— session 屬於 token 對應的用戶，任何 query 均帶 `user_id = <token 用戶>`；使用其他用戶的 `uuid` 一律回傳 `404`。
