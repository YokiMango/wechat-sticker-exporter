# 微信表情包导出工具

导出微信收藏/自定义表情为可直接查看的图片文件，支持 macOS、Windows（微信 3.x 与 4.x）。

> **第一次使用？** 先看 [零基础全流程指南](GETTING_STARTED.md)：从判断微信版本、获取 db key、导出表情，到第一次注册 GitHub、克隆仓库、提交和推送，每一步都有可复制的命令。
>
> **安全提醒**：微信 4.x 的 db key 是敏感信息，不要发给别人，也不要提交到仓库或写进脚本；导出的 `data/`、`urls.txt` 和编译产物同样不应提交。

部分实现参考了 [liusheng22/export-wechat-emoji](https://github.com/liusheng22/export-wechat-emoji)：4.x 的 `xwechat_files` 数据目录、`emoticon.db` 解密与 URL 提取、按 `m` 参数命名、分组导出、`stodownload` 链接回退。

## 原理

### macOS（微信 3.x）

微信会生成 `~/Library/Containers/com.tencent.xinWeChat/Data/Library/Application Support/com.tencent.xinWeChat/<version>/<hex_id>/Stickers/fav.archive`，这是 binary plist，转换后包含表情 ID 和下载 URL。工具下载图片，并用 `Persistence` 下加密文件的 mtime 作为排序依据。

### Windows 微信 3.x

自定义表情以原始 GIF/PNG/JPEG 格式存放在：

```
%USERPROFILE%\Documents\WeChat Files\<微信ID>\FileStorage\CustomEmotion
```

工具扫描这些目录，通过文件头识别格式并复制到导出目录，同时保留源文件修改时间。

### 微信 4.x（macOS / Windows）

4.x 把收藏表情信息放在 `xwechat_files/<wxid>/db_storage/emoticon/emoticon.db`，这是一个 SQLCipher 加密数据库。工具可以：

1. 用提供的 64 位 hex db key 解密数据库（含 WAL 重放）；
2. 从 `kFavEmoticonOrderTable` / `kCustomEmoticonOrderTable` / `kNonStoreEmoticonTable` 提取链接，优先选择 `stodownload`、`wxapp.tc.qq.com` 等可直接下载的 URL；
3. 按链接中的 `m` 参数命名文件，并对 `stodownload` 链接尝试 `.gif/.jpg/.png/.webp` 变体和 `wxapp.tc.qq.com` 备用域名。

> 注意：本工具**不会**从微信进程内存中自动抓取 db key。你需要用其他工具（例如参考项目的 `wxemoticon key` 命令）先取得 key，再通过 `-key` 或 `WECHAT_EMOTICON_KEY` 提供。完整取 key 步骤见 [零基础全流程指南 · 1.4](GETTING_STARTED.md#14-微信-4x先取-db-key再导出)。

## 构建

需要 Go 1.26 或更高版本。

```
go build
GOOS=darwin GOARCH=amd64 go build -o wechat-sticker-exporter-darwin-amd64
```

## 使用

二进制默认导出到可执行文件同级的 `data` 目录。

```powershell
# 微信 3.x：自动扫描默认目录
.\wechat-sticker-exporter.exe

# 指定微信 3.x 数据目录
.\wechat-sticker-exporter.exe -data-dir "D:\WeChat Files"

# 列出微信 4.x 账号
.\wechat-sticker-exporter.exe -list-accounts

# 用 db key 导出微信 4.x 收藏表情
.\wechat-sticker-exporter.exe -key "<64位hex>" -wxid "wxid_xxx"

# 每 50 张分一个子目录，并保存 URL 列表方便离线重试
.\wechat-sticker-exporter.exe -key "<64位hex>" -group-size 50 -write-urls urls.txt

# 从 URL 列表离线导出（文件内容为 id<TAB>url，或每行一个 url）
.\wechat-sticker-exporter.exe -urls-file urls.txt

# 自定义输出目录、跳过已存在文件策略
.\wechat-sticker-exporter.exe -out-dir "D:\export" -no-skip
```

### 参数

| 参数 | 说明 |
| --- | --- |
| `-data-dir` | 微信数据目录；3.x 为 `WeChat Files`，4.x 为 `xwechat_files` |
| `-wxid` | 4.x 账号目录名，多账号时用于指定 |
| `-key` | 4.x `emoticon.db` 的 64 位 hex key |
| `-out-dir` | 导出目录，默认可执行文件同级 `data` |
| `-group-size` | 每组张数，`0` 表示不分组；建议 `50` 便于导入飞书/企微/钉钉 |
| `-urls-file` | 从链接文件导入并下载 |
| `-write-urls` | 把提取到的链接写入 `id<TAB>url` 文件 |
| `-no-skip` | 已存在文件也重新下载 |
| `-list-accounts` | 列出 4.x 数据目录中的账号并退出 |

对应环境变量：`WECHAT_FILES_DIR`、`WECHAT_WXID`、`WECHAT_EMOTICON_KEY`、`WECHAT_EXPORT_OUT_DIR`。

## 测试

```
go test ./...
```
