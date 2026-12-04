# 微信表情包导出工具

支持 macOS 与 Windows，把微信本地保存的自定义表情导出为可直接查看的图片文件。

## 原理

### macOS

微信（Mac App Store版）会生成一个plist：`~/Library/Containers/com.tencent.xinWeChat/Data/Library/Application Support/com.tencent.xinWeChat/<version>/<hex_id>/Stickers/fav.archive`，其中`<version>`如`2.0b4.0.9`，`<hex_id>`应该是对应微信账户的一个32位hex字符串。这是一个binary plist，用plutil转换为xml后包含了所有保存的表情包的ID和下载URL。

注意微信本身将下载的表情包存在同文件夹下的`Persistence`（保存的）和`NonPersistence`（未保存临时的）目录下，但全部加密了，没什么用。唯一的作用是`Persistence`目录下文件的mtime可以告诉我们每个表情包是什么时候下载的，这个信息`fav.archive`里没有。

综上，macOS 版读取表情包ID和URL后进行下载，并尽量把文件mtime改成相应加密文件的mtime，以便查找最新表情。

### Windows

微信 3.x 把自定义表情以原始 GIF/PNG/JPEG 格式存放在：

```
%USERPROFILE%\Documents\WeChat Files\<微信ID>\FileStorage\CustomEmotion
```

Windows 版直接扫描这些目录，通过文件头识别图片格式并复制到 `data` 目录，同时保留源文件的修改时间。

> 注意：微信 4.x 的收藏表情使用加密的 `.dat`/`wxgf` 格式，密钥需要从微信进程内存中获取，本工具无法直接识别，会跳过这些文件。

## 使用

```
go build
./wechat-sticker-exporter          # Windows 上为 wechat-sticker-exporter.exe
```

下载/导出的图片保存在可执行文件同级的 `data` 目录下，可以用 `ls -lt data`（Windows PowerShell: `Get-ChildItem data | Sort-Object LastWriteTime -Descending`）按修改时间倒序排列。

### Windows 自定义路径

如果微信数据目录不在默认的 `Documents\WeChat Files`，可以用环境变量指定：

```powershell
$env:WECHAT_FILES_DIR = "D:\WeChat Files"
.\wechat-sticker-exporter.exe
```

也可以直接指定到某个 `CustomEmotion` 目录：

```powershell
$env:WECHAT_FILES_DIR = "D:\WeChat Files\wxid_xxx\FileStorage\CustomEmotion"
.\wechat-sticker-exporter.exe
```

## 构建

项目需要 Go 1.18 或更高版本。macOS 版含平台专属代码，在 Windows 上构建时只会编译 Windows 实现；如需交叉编译 macOS 版本：

```
GOOS=darwin GOARCH=amd64 go build -o wechat-sticker-exporter-darwin-amd64
```
