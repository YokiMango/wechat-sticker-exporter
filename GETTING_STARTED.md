# 零基础全流程指南

这份文档假设你**从未用过 GitHub、不懂编程、也没用过命令行**。跟着做即可完成两件事：

1. 把微信里的收藏表情导出成图片；
2. 把改动上传（推送）到 GitHub。

如果你只想导出表情，阅读「第一部分」就够了。所有命令都可以整段复制粘贴。

> 本文中的 `C:\WeChat\xwechat_files`、`wxid_08a2m9d78yfz22_3d1e` 是示例，请换成你自己电脑上的实际路径和账号名。

---

## 0. 先用 30 秒认识几个词

| 词 | 大白话解释 |
| --- | --- |
| GitHub | 一个把代码放在网上的网站，相当于「代码的网盘 + 版本记录」 |
| Git | 电脑上负责记录文件改动的软件，GitHub 是它的网站版 |
| 仓库（repository） | 一个项目的文件夹，里面有代码和历史记录 |
| 克隆（clone） | 把网上的仓库下载到自己电脑 |
| 提交（commit） | 给当前改动拍一张「快照」并记下说明 |
| 推送（push） | 把本地的快照上传到 GitHub |
| db key | 一长串 64 位字符的密码，用来解开微信 4.x 的表情数据库 |

---

# 第一部分：导出表情

## 1.1 判断你的微信是 3.x 还是 4.x

不用看版本号，看**数据目录**就行。按 `Win + X`，选择「Windows PowerShell」，然后执行：

```powershell
Test-Path "$env:USERPROFILE\xwechat_files"
Test-Path "$env:USERPROFILE\Documents\WeChat Files"
```

- 第一行返回 `True` → **微信 4.x**，目录名一般是 `xwechat_files`。
- 第二行返回 `True` → **微信 3.x**，目录名一般是 `WeChat Files`。

如果两个都是 `False`，说明微信装在自定义位置（比如 `C:\WeChat`），到资源管理器里搜一下 `xwechat_files` 或 `CustomEmotion` 文件夹。

本项目的示例数据目录是 `C:\WeChat\xwechat_files`，其中有一个账号：

```
C:\WeChat\xwechat_files\wxid_08a2m9d78yfz22_3d1e\db_storage\emoticon\emoticon.db
```

`wxid_` 开头的这一串就是你的**账号目录名（wxid）**。

## 1.2 准备程序

有两种方式，任选其一：

- **已经有 `wechat-sticker-exporter.exe`**（别人给的，或之前编译过）→ 直接跳到 1.3。
- **没有 exe** → 按本文 [2.3](#23-安装-go) 和 [2.4](#24-克隆仓库并编译) 编译一个，只需要几分钟。

## 1.3 微信 3.x：直接运行

打开 PowerShell，进入程序所在目录并运行：

```powershell
cd C:\桌面\wechat-sticker-exporter
.\wechat-sticker-exporter.exe
```

图片会导出到同目录的 `data` 文件夹。如果微信装在自定义位置：

```powershell
.\wechat-sticker-exporter.exe -data-dir "D:\WeChat Files"
```

## 1.4 微信 4.x：先取 db key，再导出

4.x 的表情信息存在加密数据库里，需要一把 key。本工具不会自己抓 key，要用官方发布的 `wxemoticon` 工具取一次。

### 第 1 步：下载并解压 wxemoticon

```powershell
$dir = "$env:TEMP\wxemoticon"
New-Item -ItemType Directory -Force $dir | Out-Null
Invoke-WebRequest -Uri "https://github.com/liusheng22/export-wechat-emoji/releases/download/v0.3.0/wxemoticon-x86_64-windows.zip" -OutFile "$dir\wxemoticon.zip"
Expand-Archive -Force "$dir\wxemoticon.zip" -DestinationPath $dir
```

> 如果这里提示网络错误，换个网络或开启代理再试。下载的文件很小（约 3.8 MB）。

可以校验文件是否被篡改（可选，结果应为 `ceb10c0b2052716cc493e5446d3cb59d1b3090d2b64014ad6ddc7b3b28a033d0`）：

```powershell
(Get-FileHash "$dir\wxemoticon.zip" -Algorithm SHA256).Hash.ToLower()
```

### 第 2 步：确认微信在运行

抓 key 需要微信**正在运行且已登录**，但**不需要退出微信**。如果没登录，先打开微信登录一次。

### 第 3 步：列出账号

把数据目录换成你自己的：

```powershell
& "$dir\wxemoticon.exe" --wechat-data-dir "C:\WeChat\xwechat_files" urls --list-accounts
```

会显示账号目录名（wxid），记下来。

### 第 4 步：抓取 key

```powershell
& "$dir\wxemoticon.exe" --wechat-data-dir "C:\WeChat\xwechat_files" key --wxid "wxid_08a2m9d78yfz22_3d1e" --json
```

成功后会输出一段 JSON，里面有 `dbKey`（64 位字符）和 key 文件路径。key 会自动缓存到：

```
%LOCALAPPDATA%\wxemoticon\emoticon_dbkey_<你的wxid>.txt
```

> **注意：db key 相当于你微信表情数据库的密码，不要发给别人，也不要提交到 GitHub。** 建议每次从缓存文件读取，而不是把 key 写在脚本里。

### 第 5 步：导出

```powershell
$env:WECHAT_EMOTICON_KEY = (Get-Content "$env:LOCALAPPDATA\wxemoticon\emoticon_dbkey_wxid_08a2m9d78yfz22_3d1e.txt" -Raw).Trim()
cd C:\桌面\wechat-sticker-exporter
.\wechat-sticker-exporter.exe -data-dir "C:\WeChat\xwechat_files" -wxid "wxid_08a2m9d78yfz22_3d1e" -out-dir "C:\桌面\wechat-sticker-exporter\data"
```

`$env:...` 只对当前 PowerShell 窗口有效；关掉窗口后重新打开，把第 5 步第一行再执行一次即可（key 文件还在）。

## 1.5 常用导出选项

```powershell
# 每 50 张分一个子目录（1_50、51_100…），方便导入飞书/企微/钉钉
.\wechat-sticker-exporter.exe -data-dir "C:\WeChat\xwechat_files" -wxid "wxid_xxx" -group-size 50

# 同时保存链接列表，便于以后离线重试
.\wechat-sticker-exporter.exe -data-dir "C:\WeChat\xwechat_files" -wxid "wxid_xxx" -write-urls urls.txt

# 从链接列表离线下载（换电脑、没装微信时也能用）
.\wechat-sticker-exporter.exe -urls-file urls.txt

# 已存在的文件也重新下载
.\wechat-sticker-exporter.exe -data-dir "C:\WeChat\xwechat_files" -wxid "wxid_xxx" -no-skip
```

| 参数 | 作用 |
| --- | --- |
| `-data-dir` | 微信数据目录（4.x 为 `xwechat_files`） |
| `-wxid` | 4.x 账号目录名 |
| `-key` | 4.x 的 64 位 db key（也可用 `WECHAT_EMOTICON_KEY` 环境变量） |
| `-out-dir` | 导出目录，默认是程序同级的 `data` |
| `-group-size` | 每组张数，`50` 适合导入其他聊天软件 |
| `-urls-file` | 从链接文件导入并下载 |
| `-write-urls` | 把提取到的链接写入文件 |
| `-no-skip` | 已存在的文件也重新下载 |
| `-list-accounts` | 列出 4.x 账号后退出 |

## 1.6 出问题怎么办

| 报错 / 现象 | 原因与处理 |
| --- | --- |
| `failed to find WeChat custom emotion directories` | 3.x 数据目录没找到，用 `-data-dir` 指定实际路径 |
| `读取微信数据目录失败` | 4.x 路径写错，注意是 `xwechat_files`（无空格） |
| `第 1 页 HMAC 校验失败` | key 不对，或微信更新后 key 变了；重新执行 1.4 第 4 步 |
| `未在 emoticon.db 中找到可用表情链接` | 该账号没有收藏表情，或 wxid 选错 |
| `no new stickers downloaded` 且没有报错 | 之前已导出过，自动跳过；想重下加 `-no-skip` |
| 少数 `.gif` 文件打不开 | 微信 4.x 的 wxgf 加密表情，目前无法解密，属于已知限制 |
| `vweixinf.tc.qq.com` 证书错误 | 程序已自动换成 `wxapp.tc.qq.com`，一般不会失败；若仍失败请检查网络 |

---

# 第二部分：第一次使用 GitHub

## 2.1 注册账号

打开 https://github.com/signup ，用邮箱注册。官方图文教程：

- [在 GitHub 上创建帐户](https://docs.github.com/zh/account-and-profile/how-tos/account-management/creating-an-account-on-github)

## 2.2 安装并配置 Git

1. 到 https://git-scm.com/downloads 下载 Windows 版，一路点「下一步」安装。
2. 打开 PowerShell，验证安装：

```powershell
git --version
```

3. 告诉 Git 你是谁（把引号里的内容换成你的 GitHub 用户名和注册邮箱）：

```powershell
git config --global user.name "你的GitHub用户名"
git config --global user.email "你的注册邮箱"
```

官方教程：[设置 Git](https://docs.github.com/zh/get-started/git-basics/set-up-git)

## 2.3 安装 Go

本项目的 `go.mod` 要求 Go 1.26 或更高版本。

1. 到 https://go.dev/dl/ 下载 `go1.xx.x.windows-amd64.msi`，双击一路安装。
2. 重新打开 PowerShell，验证：

```powershell
go version
```

> 如果提示「不是内部或外部命令」，说明安装后没刷新环境变量：关掉 PowerShell 重新打开，或重启电脑。

## 2.4 克隆仓库并编译

```powershell
cd C:\
git clone https://github.com/YokiMango/wechat-sticker-exporter.git
cd wechat-sticker-exporter
go build
.\wechat-sticker-exporter.exe -h
```

`go build` 会自动下载依赖，第一次可能需要几分钟。看到 `wechat-sticker-exporter.exe` 就成功了。

官方教程：[克隆仓库](https://docs.github.com/zh/repositories/creating-and-managing-repositories/cloning-a-repository)

## 2.5 改了文件，怎么上传（提交 + 推送）

假设你改了 `README.md`，完整流程是：

```powershell
cd C:\wechat-sticker-exporter

# 1. 看看改了哪些文件
git status

# 2. 把要上传的文件加入暂存区（可以写多个文件名，或用 . 表示全部）
git add README.md

# 3. 拍一张快照，写清楚这次改了什么
git commit -m "更新新手指南"

# 4. 上传到 GitHub（本项目分支名是 master）
git push origin master
```

刷新 https://github.com/YokiMango/wechat-sticker-exporter ，就能看到改动。

常用查看命令：

```powershell
git log --oneline -5      # 看最近 5 次提交
git diff                  # 看还没提交的改动
git status                # 看当前状态
```

> **不要提交的东西**：`data/`（导出的表情）、`urls.txt`（含链接）、`wechat-sticker-exporter.exe`（编译产物）、任何含 db key 的文件。本项目 `.gitignore` 已忽略 `data/` 和 exe，但 `urls.txt` 需要你自己别 `git add`。

## 2.6 推送时要求输入用户名和密码

GitHub 从 2021 年起**不再用登录密码**推送，要用「个人访问令牌（token）」：

1. 在 GitHub 网页右上角点头像 → **Settings** → 左侧最下方 **Developer settings** → **Personal access tokens** → **Tokens (classic)** → **Generate new token (classic)**。
2. 勾选 `repo` 权限，生成后**立刻复制**那串 token（只显示一次）。
3. 推送时：用户名填你的 GitHub 用户名，密码粘贴 token。

也可以让 Git 记住凭据，避免每次输入：

```powershell
git config --global credential.helper manager
```

官方说明见 [设置 Git · 通过 Git 使用 GitHub 进行身份验证](https://docs.github.com/zh/get-started/git-basics/set-up-git#authenticating-with-github-from-git)。

## 2.7 官方新手教程清单

| 想学什么 | 官方教程（中文） |
| --- | --- |
| 从零认识仓库、分支、提交、拉取请求 | [GitHub Hello World](https://docs.github.com/zh/get-started/using-github/hello-world) |
| 交互式动手练习 | [GitHub Skills](https://skills.github.com/) |
| 注册账号 | [在 GitHub 上创建帐户](https://docs.github.com/zh/account-and-profile/how-tos/account-management/creating-an-account-on-github) |
| 安装配置 Git | [设置 Git](https://docs.github.com/zh/get-started/git-basics/set-up-git) |
| 下载仓库到本机 | [克隆仓库](https://docs.github.com/zh/repositories/creating-and-managing-repositories/cloning-a-repository) |
| 写 README 用的 Markdown 语法 | [基本写作和格式语法](https://docs.github.com/zh/get-started/writing-on-github/getting-started-with-writing-and-formatting-on-github/basic-writing-and-formatting-syntax) |

---

## 3. 本项目技术细节

实现原理、全部命令行参数和构建说明见 [README.md](README.md)。项目参考了 [liusheng22/export-wechat-emoji](https://github.com/liusheng22/export-wechat-emoji) 的 4.x 数据库解密与链接处理思路；抓 key 使用的是该项目的官方 `wxemoticon` 工具，本项目自身不读取微信进程内存。
