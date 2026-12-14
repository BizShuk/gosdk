# App config 目錄內部結構 (App Config Directory Layout)

狀態: 提案 (Proposal). Phase 1 定義結構, Phase 2 以 symbolic link 依類型聚合.

## 背景 (Background)

gosdk 已定義 `GetAppConfigDir()` (`~/.config/<app>`), `GetAppDataDir()` (`data/`),
`GetAppLogsDir()` (`logs/`), 但沒有規定其餘檔案放哪裡. 2026-12-14 盤點
`~/.config/*/*` (只看檔名與副檔名, `不讀內容`) 的結果:

| 項目 | 數量 | 說明 |
| --- | --- | --- |
| `logs/` 目錄 | 58 | 已是主流 |
| `data/` 目錄 | 46 | 已是主流 |
| `*.json` 檔 | 53 | 大多是 `settings.json` |
| `*.bak` 檔 | 25 | 散落在根目錄, 含帶時間戳的多份 |
| `*.env` 檔 | 22 | `.env` / `.env.local` |
| `*.lock` / socket | 6 | `pm2`, `inf`, `colab-cli` 的執行期檔案放在根目錄 |
| `log/` 目錄 | 2 | `disk-analyzer`, `dux` 同時有 `log/` 與 `logs/` |
| 憑證類檔案 | 5 | `*.pem`, `*_client_secret.json`, `*_token.json`, `*.cookies.txt`, service account json 放在根目錄 |
| 資料庫在根目錄 | 1 | `vidnote/default.db`, 與 `db` 套件的 `data/default.db` 慣例不一致 |

## Phase 1: 目錄結構 (Layout)

```tree
~/.config/<app>/
├── settings.json            # 設定: 根目錄只放 gosdk 會載入的 8 個設定檔
├── settings.local.json
├── config.yaml
├── config.local.yaml
├── .env
├── .env.local
├── .env.vault
├── .env.local.vault
├── secrets/                 # 憑證: 非 viper 來源的金鑰, OAuth token, cookie, service account (0700)
├── assets/                  # 圖片與靜態媒體: 使用者提供或程式產生的 png / webp / svg / 字型
├── data/                    # 資料: app 擁有的持久狀態 (default.db, *.jsonl, state json)
├── logs/                    # 日誌
├── run/                     # 執行期: lock, socket, pid; 行程結束即失效
├── tmp/                     # 暫存: 隨時可刪, app 不得依賴其存在
└── backup/                  # 備份: <file>.<YYYYMMDD-HHMMSS>, 不留在根目錄
```

### 規則 (Rules)

- 根目錄`只放設定檔`: 就是 `config.Sources()` 列出的 8 個檔名. 其他任何檔案都歸入某個子目錄.
- 每個子目錄一種生命週期, 判斷順序如下 (第一個符合者勝):

| 問題 | 是 → 放進 |
| --- | --- |
| 洩漏會造成帳號或資料外洩? | `secrets/` |
| 行程結束後就無意義? | `run/` |
| 刪掉 app 也能自己重建? | `tmp/` |
| 是另一個檔案的舊版本? | `backup/` |
| 是圖片, 音訊, 字型等媒體? | `assets/` |
| 是日誌? | `logs/` |
| 其餘 app 持久狀態 | `data/` |

- 目錄名一律複數或固定字 (`logs` 不是 `log`), 不另造同義目錄.
- `secrets/` 的命名是刻意的: 本機 Claude Code 的 auto mode 已拒絕 `Read(**/secrets/**)`,
  放進這個目錄的憑證自動得到 agent 不可讀的保護.
- gosdk 為每個子目錄提供一個 getter, 與既有 `GetAppDataDir()` 同形:
  `GetAppSecretsDir()`, `GetAppAssetsDir()`, `GetAppRunDir()`, `GetAppTmpDir()`, `GetAppBackupDir()`.
  `WithConfigDir()` 覆寫時全部跟隨.

### 範圍 (Scope)

- 適用: 以 gosdk `config.Default(WithAppName(...))` 載入設定的 app, 以及自己寫的非 Go 工具.
- 不適用: 第三方工具的目錄 (`gcloud`, `gh`, `fish`, `Code`, `karabiner`, `uv`, `mysql`,
  `nginx`, `opencode`, `gws`, `macnotesapp`, `colab-cli`, `browser-harness`, `litellm`).
  它們的結構由上游擁有, 不搬動.

## Phase 2: 依類型聚合 (Aggregate by Type)

真實檔案`永遠留在` app 目錄 (app 從那裡載入); 聚合目錄只是一組指向它的 symbolic link,
讓同類型的檔案可以在一個地方瀏覽.

```tree
~/.config/
├── settings/
│   ├── stock.json        -> ../stock/settings.json
│   └── vidnote.json      -> ../vidnote/settings.json
├── assets/
│   └── outfit            -> ../outfit/assets
└── logs/
    └── stock             -> ../stock/logs
```

### 對應規則 (Mapping)

| 來源 | 聚合位置 | 形狀 |
| --- | --- | --- |
| `<app>/settings.json` | `settings/<app>.json` | 單檔 → `<type>/<app>.<ext>` |
| `<app>/assets/` | `assets/<app>` | 目錄 → `<type>/<app>` |
| `<app>/logs/` | `logs/<app>` | 目錄 → `<type>/<app>` |

- `不聚合`: `.env*`, `secrets/`, `run/`, `tmp/`, `backup/`. 把所有 app 的祕密集中到一個資料夾,
  一次 `cat` 或 `grep -R` (會跟隨 symlink) 就能取得全部, 與分散存放的目的相反.
- 聚合目錄名 (`settings`, `assets`, `logs`) 成為`保留名稱`: 不得作為 app name.
  掃描 `~/.config/*/` 的工具 (含聚合工具本身) 必須跳過這些名稱.
- 只在來源存在時建立 link; 來源消失時刪除 link (dangling link 不保留).
- link 使用相對路徑 (`../<app>/settings.json`), `XDG_CONFIG_HOME` 或整個目錄搬移後仍有效.
- 既有的反向 link (例如 `ccstatusline/settings.json -> <repo 內的檔案>`) 不受影響:
  聚合 link 指向 app 內的 link, 串成兩段仍可解析.

### 待決 (Open)

- 聚合由誰維護: 獨立的冪等掃描命令 (建立缺少的, 刪除 dangling 的) 或 app 啟動時自行登記.
  建議前者: 能同時處理 app 已被刪除的情況, 且不讓 `config.Default()` 帶有寫入檔案系統的副作用.
  命令放在哪個 repo 尚未決定.

## 現況偏差 (Drift, from names only)

以下分類只依檔名推論, 未讀內容. 2026-12-14 處理結果:

| app | 現況 | 目標 | 狀態 |
| --- | --- | --- | --- |
| `disk-analyzer`, `dux` | 空的 `log/` 與 `logs/` 並存 | 併入 `logs/` | 已刪除空目錄 |
| 25 個 `*.bak` | 根目錄 | `backup/` | 已刪除 |
| `vidnote` | 0 byte `default.db` 在根目錄 | `data/default.db` | 已刪除 (資料庫走 `DB_DSN`) |
| `pm2` | `daemon.lock`, `pm2.sock` | `run/` | 已搬移 |
| `inf` | `deploy-<env>.lock` | `run/` | 已搬移 |
| `identity` | `signing_key.pem` (本機與 liva) | `secrets/` | 已搬移 |
| `seo` | `gsc-sa.json` | `secrets/` | 已搬移 |
| `vdl` | `youtube_client_secret.json`, `youtube_token.json` | `secrets/` | 已搬移 |
| `vidnote` | `instagram.cookies.txt` | `secrets/` | 已搬移 |
| `ptt-agent` | `watcher-state.json` | `data/` | 已搬移 |
| `vidnote` | `sources.yaml` | `data/` | 已搬移 |
| `stock` | `.DS_Store` | 刪除 | 已刪除 |
| `gameboy-rpg` | `gameboy-rpg.yaml` | 改名 `config.yaml` 或移入 `data/` | 待定: 無程式碼引用 |
