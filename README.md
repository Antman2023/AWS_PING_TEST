# AWS_PING_TEST

通过 HTTPS 从 AWS 官方 EC2 Reachability 清单获取目标，使用 ICMP 测量当前网络到这些目标的延迟和丢包率。

## 桌面 GUI

从 [最新发布](https://github.com/Antman2023/AWS_PING_TEST/releases/latest) 下载带 `GUI` 的文件。打开后选择 IPv4 或 IPv6、AWS 区域和探测参数，再点击「开始探测」。运行中可以停止，结束后可筛选可达或失败目标，并导出完整 JSON 报告。

- **Windows x64** 使用 `AWS_PING_TEST_GUI_windows_x64.exe`，需要 Microsoft Edge WebView2 Runtime。
- **Linux x64** 使用 `AWS_PING_TEST_GUI_linux_x64`。发布版在 Ubuntu 24.04 构建，需要 GTK 3 和 WebKitGTK 4.1。Ubuntu 24.04 可安装 `libgtk-3-0t64` 和 `libwebkit2gtk-4.1-0`，再用 `chmod +x AWS_PING_TEST_GUI_linux_x64` 赋予执行权限。

GUI 与 CLI 共用探测逻辑和系统 ICMP 权限要求。Linux 的原始套接字模式需要相应权限。

发布前，GitHub Actions 会分别在 Windows 和 Linux 上构建并启动桌面应用。Windows 的启动检查还会确认地址族选择框已启用。

## 用法

```bash
go run . -region ap-northeast-1,ap-southeast-1
```

常用参数：

- `-family`: 地址族，`ipv4` 或 `ipv6`，默认 `ipv4`
- `-region`: 仅测试指定区域，多个区域使用逗号分隔。指定的区域都必须存在于所选地址族的清单中
- `-list-regions`: 列出所选地址族的可用区域，不发送 ICMP 探测包
- `-count`: 每个目标最多发送的 ping 次数，默认 `3`
- `-timeout`: 单个目标总超时时间，默认 `5s`
- `-interval`: 发包间隔，默认 `200ms`
- `-parallel`: 并发测试目标数，默认 `12`
- `-top`: 只展示延迟最低的前 N 个可达节点，默认 `20`，设为 `0` 表示全部展示
- `-min-reachable`: 要求至少有 N 个目标可达，默认 `0`。实际可达数低于阈值时，命令仍输出报告，并以状态码 `1` 退出
- `-privileged`: 是否使用原始套接字模式，Windows 默认启用
- `-format`: 输出格式，默认 `table`，也可选 `json`

示例：

```bash
go run . -region ap-northeast-1 -count 2 -timeout 3s -top 10
go run . -family ipv6 -region us-east-1,us-west-2 -parallel 6
go run . -family ipv6 -list-regions
go run . -region ap-northeast-1 -format json -top 0 > results.json
go run . -region ap-northeast-1 -format json -min-reachable 1 > healthcheck.json
```

可达目标按平均往返延迟排序，延迟相同时按丢包率排序。`-timeout` 到期后会停止该目标的探测，因此实际发包数可能少于 `-count`。丢包率按实际发出的包计算。

`-min-reachable` 根据本次探测的全部可达目标判断，独立于 `-top`。例如，`-min-reachable 1` 适合在脚本中检查至少一个目标是否响应。未达标时，诊断写入标准错误，标准输出保留表格或 JSON 报告。

JSON 报告包含 `tested_targets`、`reachable_targets`、`unreachable_targets` 和 `results`。汇总数字基于全部测试目标，`-top` 只限制 `results` 中的可达条目。JSON 会列出全部失败条目，终端表格显示前 10 个。每个目标的 `stats` 包含实际收发包数，发包后提供 `packet_loss_pct`，收到回复后提供以纳秒为单位的 `rtt_ns`。使用 `-list-regions -format json` 会得到一个区域名称数组。

如果出现套接字权限错误，请检查系统是否允许当前用户发送 ICMP。Linux 默认模式依赖 `net.ipv4.ping_group_range` 允许当前用户组使用 ICMP 套接字。使用 `-privileged` 时，需要让可执行文件具备原始套接字权限。IPv6 探测还需要可用的 IPv6 网络。

## 构建

需要 Go 1.17 或更新版本。

```bash
go test ./...
go build .
./build.sh
```

`build.sh` 会将 Windows 和 Linux 的多架构二进制写到 `release/`，Linux 产物无需目标机器安装与构建环境相同版本的 glibc。GitHub Actions 会对 PR 和 `main` 执行测试、静态检查及交叉编译。`main` 构建通过后会创建带有 `build-<编号>` 标签的新 Release，记录当次发布日期。固定的 `release` 下载地址也会同步更新。

GUI 使用独立的 Wails v2 模块，需要 Go 1.26 或更新版本。前端资源直接嵌入应用。

```bash
cd gui

# Linux，先安装 libgtk-3-dev 和 libwebkit2gtk-4.1-dev
CGO_ENABLED=1 go build -tags desktop,production,webkit2_41 -o AWS_PING_TEST_GUI .

# Windows x64，使用 Bash 或兼容 shell
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags desktop,production -ldflags="-H windowsgui" -o AWS_PING_TEST_GUI.exe .
```
