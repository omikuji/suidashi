# suidashi

[English](README.md) | 日本語

USB で接続したカメラ（現在は GoPro）から写真・動画を吸い出し、**コピーを確認できたファイルだけ**をカメラから削除する CLI です。

GoPro などの MTP/PTP 機器はディスクとしてマウントされず、「ファイル一覧をくれ」「このファイルを送ってくれ」という要求に答える機器として振る舞います。suidashi はこのプロトコルを libusb 経由で直接話します。

## 必要なもの

- Go 1.24 以上
- libusb (`brew install libusb`)

## ビルド

```sh
go build -o bin/suidashi ./cmd/suidashi
```

## 使い方

```sh
suidashi -devices        # 検出した機器を表示
suidashi -list           # カメラ内のファイル一覧
suidashi -dry-run        # 何がどこにコピーされるかだけ表示
suidashi                 # ~/Downloads/<機種>/<日付>/ にコピー → 確認して削除
suidashi -keep           # コピーのみ（削除しない）
suidashi -yes            # 確認なしで削除
suidashi -dest ~/Videos  # 保存先を変更
```

### macOS の注意

macOS の `ptpcamerad`（イメージキャプチャ／写真）がカメラを先に掴むことがあります。`usb interface is in use` と出たら、写真・イメージキャプチャを終了してから実行してください。

```sh
killall ptpcamerad; suidashi
```

## 安全性

- `<file>.part` に書き込み、fsync してからサイズを照合し、一致したら本来の名前にリネームします。
- 削除の対象は、サイズの一致を確認できたファイル（コピー済み、または同じサイズのファイルが既に保存先にあるもの）だけです。失敗したファイルやサイズが分からないファイルは削除しません。
- 削除の前に確認します（`-yes` で省略）。
- 同名でサイズの異なるファイルが既にある場合は、`name (1).ext` として保存します。

## 構成

```
cmd/suidashi/      CLI
device/            機器の抽象 (Device / Driver / Registry)
ptp/               PTP/MTP プロトコル（トランスポート非依存、テストあり）
internal/usbx/     libusb による USB トランスポート
drivers/ptpusb/    PTP/MTP over USB の汎用ドライバ（Profile で機種ごとに特化）
drivers/gopro/     GoPro プロファイル (VID 0x2672, DCIM/ 以下のみ)
transfer/          コピー・検証エンジン
```

### 新しい機器に対応するには

- **PTP/MTP の機器**（他社カメラなど）: `drivers/gopro` を真似て `ptpusb.Profile` を書きます（ベンダー ID の判定と、対象にするファイルの条件）。
- **別の方式の機器**（Wi-Fi/HTTP、SD カードなど）: `device.Driver` と `device.Device` を実装します。
- どちらの場合も、最後に `cmd/suidashi/main.go` の `registry()` に追加します。同じ機器に複数のドライバが該当した場合は、`Priority` が高いものが使われます。

## ライセンス

MIT
