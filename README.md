# VoiceBridge

**手机语音输入文字，快捷发送到 Windows 输入框。**

这是我为自己的日常语音输入需求写的小工具。我更习惯在手机上用输入法说话，检查好文字后，再把它送到电脑的输入框里。

尤其适合 **自习室、办公室等对音量控制要求较高的环境**，以及 **不便在电脑前直接说话、需要顾及个人隐私的场合**。可以在合适的位置先用手机输入，检查和修改后，再发送到电脑，尽量减少对周围人的打扰。

VoiceBridge 做的就是这一步文字接力：**手机网页 → 你自己的中继服务器 → Windows 输入框**。语音识别仍由手机输入法完成，不需要安装手机客户端或 Tailscale。

如果你也有类似需求，欢迎参考和自行部署。项目提供源码和程序下载，**需要自备中继服务器，不提供公共中继服务**。

## 使用

1. 在自己的服务器部署中继，设置随机接入密钥，公网入口使用 HTTPS。[部署配置参考](https://github.com/FengQiZihang/VoiceBridge/tree/main/deploy)。
2. 从 [Releases](https://github.com/FengQiZihang/VoiceBridge/releases/latest) 下载 Windows 程序，准备一份自己的客户端配置：

```json
{
  "relay": "https://your-domain.example/voicebridge",
  "access_key": "替换为自己的随机接入密钥，至少32个字符"
}
```

3. 指定配置文件启动。下例是 D 盘示例位置，请替换为自己的绝对路径：

```powershell
& 'D:\Apps\VoiceBridge\VoiceBridge-windows-amd64.exe' --config 'D:\Apps\VoiceBridge\client.json'
```

4. 手机扫码、申请连接，在电脑允许后即可发送。记得先点中电脑上需要输入文字的位置。

普通 Intel / AMD 电脑下载 amd64 版本，Windows ARM 电脑下载 arm64 版本。接入密钥只保存在自己的设备上，请勿提交到公开仓库。

## 几点说明

- 支持自动粘贴、仅写入剪贴板和暂停接收；不额外按回车。
- 发送后保留手机原文；连接中断时不自动重复发送，结果不明时请先查看电脑。
- 会替换电脑剪贴板。向终端粘贴含换行的文字时，请留意目标软件的行为。
- 不建立数据库，也不保存服务器文字历史；手机草稿只在当前浏览器标签页暂存。

服务器程序从环境变量 `VOICEBRIDGE_ACCESS_KEY` 读取接入密钥，至少32个字符；建议使用随机生成的64个十六进制字符。Windows 与服务器填写相同密钥即可。使用 systemd 示例时，将密钥写入 `/etc/voicebridge/relay.env`，可参考 [配置格式](https://github.com/FengQiZihang/VoiceBridge/blob/main/deploy/relay.env.example)。服务端默认只监听本机，由反向代理提供 HTTPS。

这是一个以个人使用体验为出发点的小项目，希望也能对有相同需求的人有所帮助。
