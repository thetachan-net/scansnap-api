# scansnap-api

PFU ScanSnap iX1300（USB / `sane-fujitsu`）を REST API で制御する **Go（外部依存ゼロ・標準ライブラリのみ）** 製サーバーです。
`libsane` への CGo バインディングを使わず `scanimage` を直接呼び出すため、`CGO_ENABLED=0` の単一バイナリ＋`debian:trixie-slim` の軽量イメージで動作します。

## 特徴

- 上部 ADF（U ターン給紙）と手前スロット（リターン給紙 / `Card`）の両方に対応
- `source: "auto"` 時はセンサー（`cover-open` → `card-loaded` → `page-loaded`）で自動判定
- `--swdeskew` / `--swcrop` / `--swskip` / `--bgcolor` などの `sane-fujitsu` 拡張オプションに対応
- 発見したデバイス名をメモリにキャッシュ（`404` 発生時のみ自動再探索）＋コンテナ内 `dll.conf` を `fujitsu` のみに限定し、ネットワークスキャナー探索待ちを解消
- 外部バイナリ不要（純 Go で PDF / PNG / JPEG / ZIP 生成。`Lineart`・可逆時は `FlateDecode`、`Color`/`Gray` 既定は JPEG `DCTDecode`）
- 送信元 IP の CIDR 許可リスト（IPv4-mapped IPv6 を正規化して判定、範囲外は `403 Forbidden`）
- `sync.Mutex.TryLock()` による排他制御（競合時は即 `409 Conflict`）
- リクエストごとの一時ディレクトリを `defer os.RemoveAll` で必ず削除

## エンドポイント

| メソッド | パス | 内容 |
| --- | --- | --- |
| `GET` | `/health` | 死活確認（USB にはアクセスしません） |
| `GET` | `/openapi.yaml` | OpenAPI 3.1 定義（バイナリに埋め込み済み） |
| `GET` | `/status` | 接続状態、`busy` フラグ、センサー値一覧（スキャン実行中は USB に触れず `busy: true` を返却） |
| `GET` | `/options` | `scanimage -A` で取得した対応オプション・センサー一覧 |
| `POST` | `/scan` | 同期スキャン実行（PDF / PNG / JPEG / ZIP をバイナリ返却） |

### `POST /scan` リクエスト例

```json
{
  "source": "auto",
  "duplex": false,
  "mode": "Color",
  "resolution": 300,
  "format": "pdf",
  "paper_size": "A4",
  "jpeg_quality": 85,
  "pdf_lossless": false,
  "swdeskew": true,
  "swcrop": false,
  "swskip": 0,
  "brightness": 0,
  "contrast": 0,
  "max_pages": null
}
```

- 空ボディ（`POST /scan` のみ）でも既定値（`auto` / `Color` / `300dpi` / `A4` / `pdf`）で動作します。
- `source`: `"auto"` / `"ADF"` / `"Card"` / `"ADF Front"` / `"ADF Back"` / `"ADF Duplex"` / `"Card Front"` / `"Card Back"` / `"Card Duplex"`
  - `auto` で `card-loaded` と `page-loaded` が同時に `true` の場合は `Card` を優先します。
- `paper_size`: `"A4"` / `"A5"` / `"B5"`（JIS B5: 182×257 mm） / `"Letter"` / `null`
  - 省略時は `A4`（カスタム `page_width_mm` / `page_height_mm` を指定した場合はカスタム優先）。
  - 明示的に `null` を指定すると `--page-width` / `--page-height` を省略します。
- `format`: `"pdf"`（既定） / `"png"` / `"jpeg"` / `"zip"`
  - `png` / `jpeg` で複数ページになった場合は自動で `application/zip`（`attachment`）を返します。
- `pdf_lossless`: `true` にすると `Color` / `Gray` も PDF に `FlateDecode` で可逆埋め込みします（`Lineart` / `Halftone` は常に 1-bit `FlateDecode`）。
- レスポンスヘッダー: `X-Scan-Source`, `X-Scan-Pages`, `X-Scan-Duration-Ms`

### 傾き補正・後段処理について

- まずは `sane-fujitsu` 標準の `swdeskew: true`（＋`swcrop: true`, `bgcolor: "White"`）を試せます。
- 高精度な傾き補正・90°/180° 回転・台形補正・OCR などは API を軽量に保つため後段ワーカーで行う想定です。後段で処理する場合は `format: "zip"`（PNG）または `pdf_lossless: true` での取得が向いています。

### HTTP ステータスコード

| コード | 意味 |
| --- | --- |
| `400` | パラメータ不正 / 不明な JSON フィールド / 末尾ゴミデータ / `duplex` 矛盾 |
| `403` | `ALLOWED_CIDRS` 外からのアクセス |
| `404` | スキャナー未検出 |
| `409` | 実行中ロック / 紙なし / カバー開き / 紙詰まり / 重送 |
| `504` | `scanimage` タイムアウト |
| `500` | その他 `scanimage` / 変換エラー |

## 環境変数

| 変数 | 既定値 | 説明 |
| --- | --- | --- |
| `LISTEN_ADDR` | `[::]:8090` | 待ち受けアドレス（デュアルスタック） |
| `ALLOWED_CIDRS` | `127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fd7a:115c:a1e0::/48` | 許可 CIDR（カンマ区切り） |
| `SCANIMAGE_BIN` | `scanimage` | `scanimage` 実行ファイルパス |
| `DEVICE_NAME` | （未設定） | 固定デバイス名（未設定時は `scanimage -f "%d\n"` で動的解決＋キャッシュ） |
| `DEVICE_PREFIX` | `fujitsu:` | 動的解決時に一致させるプレフィックス（空文字で全バックエンド許可） |
| `SCAN_TIMEOUT_SECS` | `120` | スキャン実行タイムアウト（秒） |
| `STATUS_TIMEOUT_SECS` | `15` | デバイス検出・オプション取得タイムアウト（秒） |
| `MAX_PAGES_LIMIT` | `500` | `max_pages` の上限 |
| `LOG_LEVEL` | `info` | ログレベル（`debug` / `info` / `warn` / `error`） |

## 開発・テスト

```bash
go test -race -v ./...
go vet ./...
```

Linux サーバー向けの静的バイナリ作成（x86_64 の例、ARM64 なら `GOARCH=arm64`）:

```bash
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o scansnap-api .
```

## Docker で起動

### ローカルビルド

```bash
docker compose up -d --build
curl http://127.0.0.1:8090/health
curl http://127.0.0.1:8090/status
curl -X POST http://127.0.0.1:8090/scan \
  -H 'Content-Type: application/json' \
  -d '{"source":"auto","paper_size":"A4","format":"pdf"}' \
  -o scan.pdf
```

### GHCR イメージでデプロイ

`main` ブランチへの push または `v*` タグの push で、[.github/workflows/docker-publish.yml](.github/workflows/docker-publish.yml) がテスト実行後にマルチアーキテクチャ（`linux/amd64`, `linux/arm64`）イメージを GHCR へ push します。

```bash
# 例: タグ v0.1.0 を push した場合（semver タグ 0.1.0 が付与されます）
SCANNER_API_IMAGE=ghcr.io/<owner>/<repo>:0.1.0 docker compose pull
SCANNER_API_IMAGE=ghcr.io/<owner>/<repo>:0.1.0 docker compose up -d --no-build
```

- イメージが Private の場合は、サーバー側で `read:packages` 権限のトークンを使って事前に `docker login ghcr.io` してください（Package Settings で Public に変更すれば認証不要で pull できます）。
- Ansible 連携時は、サーバー上に `compose.yml`（と `.env`）だけを配置して `pull` → `up -d --no-build` するだけでデプロイできます（ソースの clone やサーバー上のビルドは不要）。

> コンテナ内の `/etc/sane.d/dll.conf` は `fujitsu` のみに設定しています（他のバックエンドを使いたい場合は `/etc/sane.d/dll.conf` をボリュームマウントして上書きしてください）。また `compose.yml` の `healthcheck` ポートは既定の `8090` 固定のため、`LISTEN_ADDR` のポートを変更する場合は合わせて更新してください。
