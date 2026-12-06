# AWS_PING_TEST

从 AWS 官方 EC2 Reachability 清单获取测试目标，用 ICMP 测量当前网络到各目标的往返延迟和丢包率。桌面版和命令行版共用同一套探测逻辑，支持 IPv4 和 IPv6。

## 下载

| 平台 | 桌面版 | 命令行版 |
| --- | --- | --- |
| Windows | [x64](https://github.com/Antman2023/AWS_PING_TEST/releases/latest/download/AWS_PING_TEST_GUI_windows_x64.exe) | [x64](https://github.com/Antman2023/AWS_PING_TEST/releases/latest/download/AWS_PING_TEST_windows_x64.exe) · [x86](https://github.com/Antman2023/AWS_PING_TEST/releases/latest/download/AWS_PING_TEST_windows_x86.exe) |
| Linux | [x64](https://github.com/Antman2023/AWS_PING_TEST/releases/latest/download/AWS_PING_TEST_GUI_linux_x64) | [x64](https://github.com/Antman2023/AWS_PING_TEST/releases/latest/download/AWS_PING_TEST_linux_x64) · [x86](https://github.com/Antman2023/AWS_PING_TEST/releases/latest/download/AWS_PING_TEST_linux_x86) · [ARM64](https://github.com/Antman2023/AWS_PING_TEST/releases/latest/download/AWS_PING_TEST_linux_arm64) · [ARM](https://github.com/Antman2023/AWS_PING_TEST/releases/latest/download/AWS_PING_TEST_linux_arm) |

查看发布日期、对应提交和全部文件，请打开 [最新发布](https://github.com/Antman2023/AWS_PING_TEST/releases/latest)。

## 桌面 GUI

1. 在 Windows 上，确认已安装 Microsoft Edge WebView2 Runtime，再双击下载的桌面版。在 Linux 上，先安装 GTK 3 和 WebKitGTK 4.1，再启动程序。Ubuntu 24.04 可在下载目录运行以下命令。

   ```bash
   sudo apt install libgtk-3-0t64 libwebkit2gtk-4.1-0
   chmod +x AWS_PING_TEST_GUI_linux_x64
   ./AWS_PING_TEST_GUI_linux_x64
   ```

2. 选择地址族和 AWS 区域，设置发包次数和超时，点击「开始探测」。可以查看进度，也可以点击「停止探测」结束本轮。
3. 探测完成后可筛选可达或失败目标。点击「导出 JSON」会保存本轮完整报告。

Linux 桌面发布版在 Ubuntu 24.04 构建。

## 命令行

在 Linux x64 上，先赋予下载文件执行权限，再选择区域开始探测。

```bash
chmod +x AWS_PING_TEST_linux_x64
./AWS_PING_TEST_linux_x64 -region ap-northeast-1,ap-southeast-1
```

在 Windows x64 上，从下载目录打开 PowerShell。

```powershell
.\AWS_PING_TEST_windows_x64.exe -region ap-northeast-1,ap-southeast-1
```

### 常用参数

| 参数 | 默认值 | 用途 |
| --- | --- | --- |
| `-family` | `ipv4` | 选择 `ipv4` 或 `ipv6`。 |
| `-region` | 所有区域 | 区域名称用逗号分隔，每个区域都必须存在于所选地址族的清单。 |
| `-list-regions` | 关闭 | 列出可用区域，无需发送 ICMP 探测包。 |
| `-count` | `3` | 每个目标最多发送的探测包数。 |
| `-timeout` | `5s` | 每个目标的总超时。 |
| `-interval` | `200ms` | 同一目标的发包间隔。 |
| `-parallel` | `12` | 并发探测的目标数。 |
| `-top` | `20` | 仅展示延迟最低的前 N 个可达目标，`0` 表示全部。 |
| `-min-reachable` | `0` | 要求至少有 N 个目标可达，适用于健康检查。设置正数时须执行探测。 |
| `-privileged` | Windows 开启，其他平台关闭 | 使用原始 ICMP 套接字。 |
| `-format` | `table` | 选择表格 `table` 或 `json`。 |

运行 `-h` 可查看参数帮助。以下命令以 Linux x64 为例，依次列出 IPv6 区域、探测两个区域并只展示最快的 10 个可达目标，以及导出带可达阈值的 JSON 报告。

```bash
./AWS_PING_TEST_linux_x64 -family ipv6 -list-regions
./AWS_PING_TEST_linux_x64 -region ap-northeast-1,us-west-2 -count 2 -timeout 3s -top 10
./AWS_PING_TEST_linux_x64 -region ap-northeast-1 -format json -top 0 -min-reachable 1 > results.json
```

### 结果与退出码

- 可达目标按平均往返延迟排序，延迟相同时按丢包率排序。达到超时后，实际发包数可能少于 `-count`。丢包率按实际发出的包计算。
- JSON 汇总包含 `tested_targets`、`reachable_targets`、`unreachable_targets` 和 `results`。每个目标有收发包统计时会附上 `stats`，发包后提供丢包百分比 `packet_loss_pct`，收到回复后提供以纳秒计的 `rtt_ns`。
- `-top` 只限制报告里的可达条目。JSON 包含全部失败条目，表格显示前 10 个。使用 `-list-regions -format json` 会返回区域名称数组。
- 命令行可执行文件正常结束时返回 `0`，参数错误返回 `2`，运行错误或可达数未达阈值时返回 `1`。阈值基于本轮全部可达目标，未达标时报告仍写入标准输出，诊断写入标准错误。

## 常见问题

- **提示套接字权限错误**。Linux 默认模式需要 `net.ipv4.ping_group_range` 允许当前用户组使用 ICMP 套接字。CLI 的 `-privileged` 和 GUI 的「使用原始 ICMP 套接字」都需要原始套接字权限。
- **IPv6 目标全部失败**。可先用 `-family ipv6 -list-regions` 确认区域存在，再检查本机是否有可用的 IPv6 路由。此命令仅查询 AWS 清单。
- **旧的 Release 页面日期较早**。固定的 `release` 条目保留首次发布日期，下载文件会随成功构建更新。每次正式发布的日期可在 [最新发布](https://github.com/Antman2023/AWS_PING_TEST/releases/latest) 查看。

## 从源码构建

### CLI

需要 Go 1.17 或更新版本。在仓库根目录执行以下命令。

```bash
go test ./...
go run . -region ap-northeast-1
go build .
./build.sh
```

`build.sh` 将 Windows 和 Linux 的多架构 CLI 二进制写到 `release/`。其中 Linux CLI 使用静态链接。

### GUI

桌面版使用独立的 Wails v2 模块，需要 Go 1.26 或更新版本，前端资源直接嵌入可执行文件。Linux 构建需要 `libgtk-3-dev` 和 `libwebkit2gtk-4.1-dev`。在 Bash 或兼容 shell 中运行以下命令。

```bash
cd gui

# Linux x64
CGO_ENABLED=1 go build -tags desktop,production,webkit2_41 -o AWS_PING_TEST_GUI .

# Windows x64
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags desktop,production -ldflags="-H windowsgui" -o AWS_PING_TEST_GUI.exe .
```

## CI 与发布

GitHub Actions 运行 Go 测试和静态检查，构建 CLI，并分别在 Linux 和 Windows 上启动桌面版做验证。Windows 检查还会确认 WebView 前端已通过 Go 后端启用探测控件。成功的 `main` 构建会创建带 `build-<编号>` 标签的正式发布，并同步更新固定的 `release` 下载地址。[查看构建记录](https://github.com/Antman2023/AWS_PING_TEST/actions/workflows/go.yml)
