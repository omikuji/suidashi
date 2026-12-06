# suidashi

[English](README.md) | 日本語

USB で接続したカメラ（現在は GoPro）から写真・動画を吸い出し、**コピーを確認できたファイルだけ**をカメラから削除する CLI です。CD・DVD・ブルーレイからも中身をすべてコピーし、終わったらディスクを排出します。

GoPro などのカメラはディスクとしてマウントされず、「ファイル一覧をくれ」「このファイルを送ってくれ」という要求に答える機器として振る舞います。suidashi はこのやり取りを自分で行うので、メーカーのアプリは要りません。

- **GoPro（HERO9 以降）**: [Open GoPro](https://gopro.github.io/OpenGoPro/) の HTTP API を使います。通信は、カメラが USB 接続で用意するネットワーク経由です。設定は不要で、カメラを挿して実行するだけです。
- **その他の PTP/MTP カメラ**: libusb 経由で PTP/MTP を直接話します。Open GoPro に対応していない GoPro も、こちらで扱います。
- **CD・DVD・ブルーレイ**（macOS）: OS がマウントしたディスクなら何でも対象です。音楽 CD は、macOS が見せるとおり1曲1ファイルの AIFF としてコピーします。コピーガード付きディスクの解除はしません。

> 状況: 初期段階です。macOS 上で GoPro HERO13 Black を USB 接続し、一覧・コピー・検証・削除まで一通り動作を確認しています。ディスクは ISO イメージでのみ確認済みで、実物のドライブではまだ試していません。PTP/MTP 経路は単体テストのみで、実機ではまだ確認していません。初めての機器では、削除させる前に `-list` と `-keep` で試してください。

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
suidashi -device volume:disk4 # この機器だけを処理（KEY は -devices で確認）
suidashi -all            # 接続中の機器をすべて順番に処理
```

### 複数の機器をつないでいるとき

機器が2台以上あると、一覧を出してどれを処理するか尋ねます。番号で1台を選ぶか、`a` で全部を順番に処理します。端末以外（スクリプトや cron など）から実行したときは勝手に選ばず、機器の一覧を表示して終了します。その場合は `-device KEY` か `-all` を付けてください。

```
Several devices are connected:
  1) HERO13 Black via USB network 172.23.198.51 (Open GoPro 2.0)
  2) CD-ROM "PHOTOS_2019" at /Volumes/PHOTOS_2019
  a) all of them, one after another
Which one? [1-2, a, q to quit]
```

### macOS と MTP カメラ

PTP/MTP 経路を使うときだけの注意です（Open GoPro で接続する GoPro には関係ありません）。macOS の `ptpcamerad`（写真・イメージキャプチャの裏で動くサービス）は、MTP カメラを接続するとすぐに掴みます。接続口を使えるのは同時に1つのプログラムだけです。`usb interface is in use by another process` と出たら、写真・イメージキャプチャを終了してください。それでも直らない場合は、次のコマンドでサービスを止めてください。止めても、macOS が自動で起動し直します。

```sh
killall -9 ptpcamerad; suidashi
```

### ディスク

```sh
suidashi                 # ~/Downloads/<ディスク名> [id]/ にコピーして排出
suidashi -keep           # コピーのみ（排出しない）
```

ディスク内のフォルダ構成はそのまま保ちます。`[id]` はディスク内のファイル一覧から作る識別子です。同じ名前のディスク（音楽 CD はどれも「Audio CD」）でも別のフォルダに分かれ、同じディスクでもう一度実行すれば同じフォルダで続きから処理します。排出するのは、すべてのファイルのコピーと検証が済んだときだけです。傷などで失敗した場合は、ディスクを拭いてもう一度実行してください。

薄型の USB 光学ドライブは、USB ポート1つ分の電力では足りないことがよくあります（回り始めてから排出されてしまう）。その場合は、ドライブの2本目の USB 端子（Y 字ケーブル）か、電源付きのハブを使ってください。

## 安全性

- `<file>.part` に書き込み、fsync してからサイズを照合し、一致したら本来の名前にリネームします。ファイルの更新日時は撮影日時に合わせます。
- 削除の対象は、サイズの一致を確認できたファイル（コピー済み、または同じサイズのファイルが既に保存先にあるもの）だけです。失敗したファイルやサイズが分からないファイルは削除しません。
- 削除の前に確認します（`-yes` で省略）。
- 同名でサイズの異なるファイルが既にある場合は、`name (1).ext` として保存します。
- 何度実行しても安全です。コピー済みのファイルは飛ばすので、途中で止まっても、もう一度実行するだけで続きから処理されます。
- GoPro: 動画を削除すると、プレビュー用の `.LRV` とサムネイルの `.THM` も一緒に消えます（suidashi はこれらをコピーしません）。バーストやタイムラプスの写真はコピーしますが、自動では削除しません。1枚ごとのサイズをカメラが報告しないため、照合できないからです。

## 構成

```
cmd/suidashi/      CLI
device/            機器の抽象 (Device / Driver / Registry)
ptp/               PTP/MTP プロトコル（トランスポート非依存、テストあり）
internal/usbx/     libusb による USB トランスポート
drivers/ptpusb/    PTP/MTP over USB の汎用ドライバ（Profile で機種ごとに特化）
drivers/gopro/     GoPro: Open GoPro HTTP ドライバと MTP プロファイル (VID 0x2672, DCIM/ 以下)
drivers/volume/    OS がマウントしたメディア（Profile で特化。ディスク用は Optical）
transfer/          コピー・検証エンジン
```

### 新しい機器に対応するには

- **PTP/MTP の機器**（他社カメラなど）: `drivers/gopro` を真似て `ptpusb.Profile` を書きます（ベンダー ID の判定と、対象にするファイルの条件）。
- **マウントされるメディア**（SD カード、USB メモリなど）: `volume.Optical` を真似て `volume.Profile` を書きます。
- **別の方式の機器**（Wi-Fi/HTTP など）: `device.Driver` と `device.Device` を実装します。保存先を自分で決めたいときは `device.Layouter`、取り外し可能なメディアなら `device.Ejecter` も実装します。
- どちらの場合も、最後に `cmd/suidashi/main.go` の `registry()` に追加します。機器はシリアル番号が分かればそれで識別するので、同じカメラが複数の経路から見えても1台として扱います。複数のドライバが該当した場合は、`Priority` が高いものが使われます。

## ライセンス

MIT
