package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/go-ping/ping"
)

const (
	ipv4SourceURL       = "https://ec2-reachability.amazonaws.com/prefixes-ipv4.json"
	ipv6SourceURL       = "https://ipv6.ec2-reachability.amazonaws.com/prefixes-ipv6.json"
	defaultCount        = 3
	defaultPacketSize   = 56
	defaultTimeout      = 5 * time.Second
	defaultInterval     = 200 * time.Millisecond
	defaultParallel     = 12
	defaultTop          = 20
	defaultFetchTimeout = 10 * time.Second
	maxFeedSize         = 1 << 20
	failurePreview      = 10
)

type Config struct {
	Family       string
	Regions      []string
	Count        int
	Timeout      time.Duration
	Interval     time.Duration
	Parallel     int
	Top          int
	MinReachable int
	Privileged   bool
	Format       string
	ListRegions  bool
}

type Target struct {
	Region  string
	Prefix  string
	Address string
}

type Result struct {
	Target Target
	Stats  *ping.Statistics
	Err    error
}

func main() {
	log.SetFlags(0)

	cfg, err := parseConfig(os.Args[0], os.Args[1:], os.Stdout)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := run(cfg, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(cfg Config, stdout io.Writer) error {
	sourceURL, err := sourceURLForFamily(cfg.Family)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: defaultFetchTimeout}
	targets, err := fetchTargets(client, sourceURL, cfg.Family)
	if err != nil {
		return err
	}

	targets, err = filterTargets(targets, cfg.Regions)
	if err != nil {
		return err
	}
	if cfg.ListRegions {
		return printRegions(stdout, targets, cfg.Format)
	}

	results := pingTargets(targets, cfg)
	sortResults(results)
	return printResults(stdout, results, cfg)
}

func parseConfig(name string, args []string, helpOut io.Writer) (Config, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	family := flags.String("family", "ipv4", "地址族，可选 ipv4 或 ipv6")
	region := flags.String("region", "", "按区域过滤，多个区域使用逗号分隔")
	count := flags.Int("count", defaultCount, "每个目标最多发送的 ping 次数")
	timeout := flags.Duration("timeout", defaultTimeout, "单个目标的总超时时间，例如 3s")
	interval := flags.Duration("interval", defaultInterval, "单个目标的发包间隔，例如 200ms")
	parallel := flags.Int("parallel", defaultParallel, "并发测试的目标数")
	top := flags.Int("top", defaultTop, "仅展示延迟最低的前 N 个可达节点，0 表示全部展示")
	minReachable := flags.Int("min-reachable", 0, "可达目标少于此数量时退出码为 1")
	privileged := flags.Bool("privileged", runtime.GOOS == "windows", "是否使用原始套接字模式，Windows 建议保持默认值")
	format := flags.String("format", "table", "输出格式，可选 table 或 json")
	listRegions := flags.Bool("list-regions", false, "列出测试清单中的区域，不发送 ping")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(helpOut)
			fmt.Fprintf(helpOut, "用法: %s [选项]\n\n", name)
			flags.PrintDefaults()
		}
		return Config{}, err
	}
	if flags.NArg() != 0 {
		return Config{}, fmt.Errorf("不支持的位置参数 %q，请用 -h 查看用法", flags.Arg(0))
	}

	cfg := Config{
		Family:       strings.ToLower(strings.TrimSpace(*family)),
		Regions:      parseRegions(*region),
		Count:        *count,
		Timeout:      *timeout,
		Interval:     *interval,
		Parallel:     *parallel,
		Top:          *top,
		MinReachable: *minReachable,
		Privileged:   *privileged,
		Format:       strings.ToLower(strings.TrimSpace(*format)),
		ListRegions:  *listRegions,
	}

	switch {
	case cfg.Family != "ipv4" && cfg.Family != "ipv6":
		return Config{}, fmt.Errorf("不支持的地址族 %q，仅支持 ipv4 或 ipv6", cfg.Family)
	case cfg.Format != "table" && cfg.Format != "json":
		return Config{}, fmt.Errorf("不支持的输出格式 %q，仅支持 table 或 json", cfg.Format)
	case strings.TrimSpace(*region) != "" && len(cfg.Regions) == 0:
		return Config{}, errors.New("-region 至少需要一个有效的区域名称")
	case cfg.Count < 1:
		return Config{}, errors.New("-count 必须大于 0")
	case cfg.Timeout <= 0:
		return Config{}, errors.New("-timeout 必须大于 0")
	case cfg.Interval <= 0:
		return Config{}, errors.New("-interval 必须大于 0")
	case cfg.Parallel < 1:
		return Config{}, errors.New("-parallel 必须大于 0")
	case cfg.Top < 0:
		return Config{}, errors.New("-top 不能小于 0")
	case cfg.MinReachable < 0:
		return Config{}, errors.New("-min-reachable 不能小于 0")
	case cfg.ListRegions && cfg.MinReachable > 0:
		return Config{}, errors.New("-min-reachable 需要执行探测，不能与 -list-regions 同时使用")
	}

	return cfg, nil
}

func parseRegions(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	regions := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))

	for _, part := range parts {
		region := strings.ToLower(strings.TrimSpace(part))
		if region == "" {
			continue
		}
		if _, ok := seen[region]; ok {
			continue
		}
		seen[region] = struct{}{}
		regions = append(regions, region)
	}

	return regions
}

func sourceURLForFamily(family string) (string, error) {
	switch family {
	case "ipv4":
		return ipv4SourceURL, nil
	case "ipv6":
		return ipv6SourceURL, nil
	default:
		return "", fmt.Errorf("不支持的地址族 %q，仅支持 ipv4 或 ipv6", family)
	}
}

func fetchTargets(client *http.Client, url, family string) ([]Target, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("拉取 AWS 测试目标失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("AWS 返回异常状态码: %s", resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedSize+1))
	if err != nil {
		return nil, fmt.Errorf("读取 AWS JSON 失败: %w", err)
	}
	if len(body) > maxFeedSize {
		return nil, fmt.Errorf("AWS JSON 超过 %d 字节", maxFeedSize)
	}

	var payload []map[string]map[string]string
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("解析 AWS JSON 失败: %w", err)
	}

	return flattenTargets(payload, family)
}

var regionPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)+$`)

func flattenTargets(payload []map[string]map[string]string, family string) ([]Target, error) {
	targets := make([]Target, 0)
	seen := make(map[Target]struct{})

	for _, regionEntry := range payload {
		for region, prefixes := range regionEntry {
			if !regionPattern.MatchString(region) {
				return nil, fmt.Errorf("AWS JSON 包含无效的区域 %q", region)
			}
			for prefix, address := range prefixes {
				_, network, err := net.ParseCIDR(prefix)
				ip := net.ParseIP(address)
				if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || !network.Contains(ip) ||
					(ip.To4() != nil) != (family == "ipv4") || (family == "ipv4" && strings.Contains(address, ":")) {
					return nil, fmt.Errorf("AWS JSON 包含无效的 %s 测试目标（区域 %q，网段 %q，地址 %q）", family, region, prefix, address)
				}
				target := Target{
					Region:  region,
					Prefix:  network.String(),
					Address: ip.String(),
				}
				if _, ok := seen[target]; !ok {
					seen[target] = struct{}{}
					targets = append(targets, target)
				}
			}
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("AWS 测试清单没有可用目标")
	}

	sort.Slice(targets, func(i, j int) bool {
		if targets[i].Region != targets[j].Region {
			return targets[i].Region < targets[j].Region
		}
		if targets[i].Prefix != targets[j].Prefix {
			return targets[i].Prefix < targets[j].Prefix
		}
		return targets[i].Address < targets[j].Address
	})

	return targets, nil
}

func filterTargets(targets []Target, regions []string) ([]Target, error) {
	if len(regions) == 0 {
		return targets, nil
	}

	found := make(map[string]bool, len(regions))
	for _, region := range regions {
		found[region] = false
	}

	filtered := make([]Target, 0, len(targets))
	for _, target := range targets {
		region := strings.ToLower(target.Region)
		if _, ok := found[region]; ok {
			filtered = append(filtered, target)
			found[region] = true
		}
	}

	var missing []string
	for _, region := range regions {
		if !found[region] {
			missing = append(missing, region)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("AWS 测试清单未包含区域 %s，请用 -list-regions 查看可用区域", strings.Join(missing, ", "))
	}

	return filtered, nil
}

func pingTargets(targets []Target, cfg Config) []Result {
	results := make([]Result, len(targets))
	workers := cfg.Parallel
	if workers > len(targets) {
		workers = len(targets)
	}
	jobs := make(chan int)
	var wg sync.WaitGroup

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for index := range jobs {
				results[index] = pingTarget(targets[index], cfg)
			}
		}()
	}

	for i := range targets {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results
}

func pingTarget(target Target, cfg Config) Result {
	pinger, err := ping.NewPinger(target.Address)
	if err != nil {
		return Result{Target: target, Err: fmt.Errorf("创建 pinger 失败: %w", err)}
	}

	pinger.SetPrivileged(cfg.Privileged)
	pinger.Count = cfg.Count
	pinger.Size = defaultPacketSize
	pinger.RecordRtts = false
	pinger.Timeout = cfg.Timeout
	pinger.Interval = cfg.Interval

	if err := pinger.Run(); err != nil {
		return Result{Target: target, Err: fmt.Errorf("ping 执行失败: %w", err)}
	}

	return Result{Target: target, Stats: pinger.Statistics()}
}

func sortResults(results []Result) {
	sort.Slice(results, func(i, j int) bool {
		leftReachable := results[i].reachable()
		rightReachable := results[j].reachable()

		if leftReachable != rightReachable {
			return leftReachable
		}

		if leftReachable {
			if results[i].Stats.AvgRtt != results[j].Stats.AvgRtt {
				return results[i].Stats.AvgRtt < results[j].Stats.AvgRtt
			}
			if results[i].Stats.PacketLoss != results[j].Stats.PacketLoss {
				return results[i].Stats.PacketLoss < results[j].Stats.PacketLoss
			}
		}

		if results[i].Target.Region != results[j].Target.Region {
			return results[i].Target.Region < results[j].Target.Region
		}
		if results[i].Target.Address != results[j].Target.Address {
			return results[i].Target.Address < results[j].Target.Address
		}
		return results[i].Target.Prefix < results[j].Target.Prefix
	})
}

func printRegions(out io.Writer, targets []Target, format string) error {
	seen := make(map[string]struct{})
	regions := make([]string, 0)
	for _, target := range targets {
		if _, ok := seen[target.Region]; !ok {
			seen[target.Region] = struct{}{}
			regions = append(regions, target.Region)
		}
	}
	sort.Strings(regions)
	if format == "json" {
		return json.NewEncoder(out).Encode(regions)
	}
	_, err := fmt.Fprintln(out, strings.Join(regions, "\n"))
	return err
}

func printResults(out io.Writer, results []Result, cfg Config) error {
	reachable, failed := splitResults(results)
	display := reachable
	if cfg.Top > 0 && len(display) > cfg.Top {
		display = display[:cfg.Top]
	}
	var err error
	if cfg.Format == "json" {
		err = printJSONResults(out, display, failed, len(reachable))
	} else {
		buffered := bufio.NewWriter(out)
		printTable(buffered, display, failed, len(reachable))
		err = buffered.Flush()
	}
	if err != nil {
		return err
	}
	if len(reachable) < cfg.MinReachable {
		return fmt.Errorf("仅 %d 个目标可达，未达到 -min-reachable=%d", len(reachable), cfg.MinReachable)
	}
	return nil
}

func printTable(out io.Writer, display, failed []Result, reachableCount int) {
	fmt.Fprintf(out, "已测试 %d 个目标，可达 %d，不可达 %d\n", reachableCount+len(failed), reachableCount, len(failed))

	if reachableCount == 0 {
		fmt.Fprintln(out, "没有可达节点。")
	} else {
		if len(display) < reachableCount {
			fmt.Fprintf(out, "展示延迟最低的前 %d 个可达节点:\n", len(display))
		} else {
			fmt.Fprintln(out, "可达节点列表:")
		}

		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "Region\tEndpoint\tPrefix\tAvg\tMin\tMax\tLoss")
		for _, result := range display {
			fmt.Fprintf(
				tw,
				"%s\t%s\t%s\t%s\t%s\t%s\t%.0f%%\n",
				result.Target.Region,
				result.Target.Address,
				result.Target.Prefix,
				result.Stats.AvgRtt,
				result.Stats.MinRtt,
				result.Stats.MaxRtt,
				result.Stats.PacketLoss,
			)
		}
		_ = tw.Flush()
	}

	if len(failed) == 0 {
		return
	}

	fmt.Fprintln(out)
	fmt.Fprintf(out, "失败节点预览（共 %d 个）:\n", len(failed))

	preview := failed
	if len(preview) > failurePreview {
		preview = preview[:failurePreview]
		fmt.Fprintf(out, "仅展示前 %d 个失败节点，按区域和地址排序。\n", len(preview))
	}

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Region\tEndpoint\tPrefix\tReason")
	for _, result := range preview {
		fmt.Fprintf(
			tw,
			"%s\t%s\t%s\t%s\n",
			result.Target.Region,
			result.Target.Address,
			result.Target.Prefix,
			result.reason(),
		)
	}
	_ = tw.Flush()
}

type jsonRTT struct {
	Avg time.Duration `json:"avg"`
	Min time.Duration `json:"min"`
	Max time.Duration `json:"max"`
}

type jsonStats struct {
	Sent       int      `json:"packets_sent"`
	Received   int      `json:"packets_received"`
	PacketLoss *float64 `json:"packet_loss_pct,omitempty"`
	RTT        *jsonRTT `json:"rtt_ns,omitempty"`
}

type jsonResult struct {
	Region    string     `json:"region"`
	Prefix    string     `json:"prefix"`
	Address   string     `json:"address"`
	Reachable bool       `json:"reachable"`
	Stats     *jsonStats `json:"stats,omitempty"`
	Reason    string     `json:"reason,omitempty"`
}

func printJSONResults(out io.Writer, display, failed []Result, reachableCount int) error {
	report := struct {
		Tested      int          `json:"tested_targets"`
		Reachable   int          `json:"reachable_targets"`
		Unreachable int          `json:"unreachable_targets"`
		Results     []jsonResult `json:"results"`
	}{
		Tested:      reachableCount + len(failed),
		Reachable:   reachableCount,
		Unreachable: len(failed),
		Results:     make([]jsonResult, 0, len(display)+len(failed)),
	}
	for _, group := range [][]Result{display, failed} {
		for _, result := range group {
			entry := jsonResult{
				Region:    result.Target.Region,
				Prefix:    result.Target.Prefix,
				Address:   result.Target.Address,
				Reachable: result.reachable(),
				Reason:    result.reason(),
			}
			if stats := result.Stats; stats != nil {
				entry.Stats = &jsonStats{Sent: stats.PacketsSent, Received: stats.PacketsRecv}
				if stats.PacketsSent > 0 {
					entry.Stats.PacketLoss = &stats.PacketLoss
				}
				if stats.PacketsRecv > 0 {
					entry.Stats.RTT = &jsonRTT{Avg: stats.AvgRtt, Min: stats.MinRtt, Max: stats.MaxRtt}
				}
			}
			report.Results = append(report.Results, entry)
		}
	}
	return json.NewEncoder(out).Encode(report)
}

func splitResults(results []Result) ([]Result, []Result) {
	reachable := make([]Result, 0, len(results))
	failed := make([]Result, 0, len(results))

	for _, result := range results {
		if result.reachable() {
			reachable = append(reachable, result)
			continue
		}
		failed = append(failed, result)
	}

	return reachable, failed
}

func (r Result) reachable() bool {
	return r.Err == nil && r.Stats != nil && r.Stats.PacketsRecv > 0
}

func (r Result) reason() string {
	if r.Err != nil {
		return r.Err.Error()
	}
	if r.Stats == nil {
		return "没有统计信息"
	}
	if r.Stats.PacketsSent == 0 && r.Stats.PacketsRecv == 0 {
		return "未发送探测包"
	}
	if r.Stats.PacketsRecv == 0 {
		return "100% 丢包"
	}
	return ""
}
