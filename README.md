# VoiceBridge

把手机上编辑好的文字，发送并粘贴到 Windows 当前输入框。

手机使用豆包等输入法完成语音转文字，VoiceBridge 只负责文字传输和粘贴。手机无需安装 App，电脑运行一个 Go 编写的 EXE；两端通过 HTTP 中继连接，可以处于不同网络。

```mermaid
flowchart LR
    A[手机输入法] --> B[手机网页：编辑、发送]
    B --> C[HTTP 中继]
    C --> D[Windows EXE]
    D --> E[当前输入框 / 剪贴板]
```

## 快速开始

1. 在 [Releases](https://github.com/FengQiZihang/VoiceBridge/releases/latest) 下载 Windows 程序。普通 Intel / AMD 电脑选择 `VoiceBridge-windows-amd64.exe`，Windows ARM 电脑选择 arm64 版本。
2. 双击运行，用手机浏览器扫描电脑连接页的二维码。
3. 手机申请连接，电脑点击“允许连接”。
4. 在电脑上点中目标输入框，再从手机发送文字。

连接页可选择自动粘贴、仅写入剪贴板或暂停接收。关闭连接页后程序继续在系统托盘运行；从托盘退出后解除绑定。不需要安装 .NET、Node.js 或 Tailscale。

## 使用边界

- 不额外按回车；文字本身含换行时，粘贴到终端仍可能触发命令执行。
- 会替换电脑剪贴板。执行确认表示剪贴板已写入或系统已接收粘贴事件，需要在目标软件中核对实际效果。
- 断网时保留手机原文，不自动重复发送。结果未知时，先查看电脑再决定是否重发。
- 不建立数据库，不保存服务器文字历史。手机草稿暂存在当前浏览器标签页，关闭标签页或清理数据可能丢失。
- 当前使用 HTTP，不提供传输加密；链路上的文字和临时凭据可能被读取或篡改。
- 不支持向更高权限窗口输入；特殊控件和终端的兼容性取决于目标软件。Windows ARM64 已构建，尚无实机验证。

## 自托管中继

发布的 EXE 默认连接作者的中继。也可以在自己的服务器下载 Release 中的 Linux 中继。以下以 `/opt/voicebridge/voicebridge-relay-linux-amd64` 为示例安装位置，请替换为自己保存文件的绝对路径：

```sh
chmod +x /opt/voicebridge/voicebridge-relay-linux-amd64
/opt/voicebridge/voicebridge-relay-linux-amd64 -listen 0.0.0.0:18765
```

放行对应的服务器端口。启动 Windows 客户端时指定自己的地址。下例使用 D 盘示例安装路径，请替换为自己的绝对路径：

```powershell
& 'D:\Apps\VoiceBridge\VoiceBridge-windows-amd64.exe' --relay http://YOUR_SERVER:18765
```

访问 `http://YOUR_SERVER:18765/api/health` 可检查服务状态。手机页面与中继接口由同一个程序提供，不需要单独部署前端。中继重启后需要重新配对。

生产环境可使用进程管理器和反向代理；仓库中的 [部署配置](https://github.com/FengQiZihang/VoiceBridge/tree/main/deploy) 提供参考，使用前请按自己的环境调整。

## 从源码构建

安装 Go 1.25 或更新版本，克隆仓库并在仓库根目录运行：

```sh
go test github.com/FengQiZihang/VoiceBridge/...
```

在 Windows PowerShell 中构建客户端：

```powershell
go build -trimpath -ldflags "-s -w -H windowsgui" github.com/FengQiZihang/VoiceBridge/cmd/voicebridge
```

在 Linux 上构建中继：

```sh
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' github.com/FengQiZihang/VoiceBridge/cmd/relay
```

Windows 客户端支持 amd64 和 arm64，不支持 32 位系统。网页资源内嵌在二进制中，运行时不依赖源码目录。推送 `main` 触发自动检查，推送 `v*` 版本标签后由 GitHub Actions 构建并发布程序及 SHA-256 校验文件。
