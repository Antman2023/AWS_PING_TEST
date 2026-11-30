package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-ping/ping"
)

const (
	ipv4SourceURL       = "https://ec2-reachability.amazonaws.com/prefixes-ipv4.json"
	ipv6SourceURL       = "https://ipv6.ec2-reachability.amazonaws.com/prefixes-ipv6.json"
	defaultPacketSize   = 56
	defaultFetchTimeout = 10 * time.Second
	maxFeedSize         = 1 << 20
)

// Config controls discovery and ICMP probing.
type Config struct {
	Family     string
	Regions    []string
	Count      int
	Timeout    time.Duration
	Interval   time.Duration
	Parallel   int
	Privileged bool
}

func DefaultConfig() Config {
	return Config{
		Family:     "ipv4",
		Count:      3,
		Timeout:    5 * time.Second,
		Interval:   200 * time.Millisecond,
		Parallel:   12,
		Privileged: runtime.GOOS == "windows",
	}
}

func (c Config) Validate() error {
	if _, err := sourceURLForFamily(c.Family); err != nil {
		return err
	}
	switch {
	case c.Count < 1:
		return errors.New("-count 必须大于 0")
	case c.Timeout <= 0:
		return errors.New("-timeout 必须大于 0")
	case c.Interval <= 0:
		return errors.New("-interval 必须大于 0")
	case c.Parallel < 1:
		return errors.New("-parallel 必须大于 0")
	}
	return nil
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

// Discover retrieves AWS test endpoints and applies any region filter.
func Discover(ctx context.Context, family string, regions []string) ([]Target, error) {
	sourceURL, err := sourceURLForFamily(family)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: defaultFetchTimeout}
	targets, err := fetchTargets(ctx, client, sourceURL, family)
	if err != nil {
		return nil, err
	}
	return filterTargets(targets, regions)
}

func ParseRegions(raw string) []string {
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

func fetchTargets(ctx context.Context, client *http.Client, url, family string) ([]Target, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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
		return nil, fmt.Errorf("AWS 测试清单未包含区域 %s", strings.Join(missing, ", "))
	}

	return filtered, nil
}

func Regions(targets []Target) []string {
	seen := make(map[string]struct{})
	regions := make([]string, 0)
	for _, target := range targets {
		if _, ok := seen[target.Region]; !ok {
			seen[target.Region] = struct{}{}
			regions = append(regions, target.Region)
		}
	}
	sort.Strings(regions)
	return regions
}

// Run tests the selected targets. Progress callbacks, when provided, run serially.
func Run(ctx context.Context, targets []Target, cfg Config, progress func(completed, total int)) ([]Result, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if progress != nil {
		progress(0, len(targets))
	}

	workers := cfg.Parallel
	if workers > len(targets) {
		workers = len(targets)
	}

	jobs := make(chan Target)
	completed := make(chan Result)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for target := range jobs {
				completed <- pingTarget(ctx, target, cfg)
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, target := range targets {
			select {
			case jobs <- target:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(completed)
	}()

	results := make([]Result, 0, len(targets))
	for result := range completed {
		results = append(results, result)
		if progress != nil && ctx.Err() == nil {
			progress(len(results), len(targets))
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sortResults(results)
	return results, nil
}

func pingTarget(ctx context.Context, target Target, cfg Config) Result {
	if err := ctx.Err(); err != nil {
		return Result{Target: target, Err: err}
	}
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

	if ctx.Done() != nil {
		finished := make(chan struct{})
		defer close(finished)
		go func() {
			select {
			case <-ctx.Done():
				pinger.Stop()
			case <-finished:
			}
		}()
	}

	if err := pinger.Run(); err != nil {
		return Result{Target: target, Err: fmt.Errorf("ping 执行失败: %w", err)}
	}

	return Result{Target: target, Stats: pinger.Statistics()}
}

func sortResults(results []Result) {
	sort.Slice(results, func(i, j int) bool {
		leftReachable := results[i].Reachable()
		rightReachable := results[j].Reachable()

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

func (r Result) Reachable() bool {
	return r.Err == nil && r.Stats != nil && r.Stats.PacketsRecv > 0
}

func (r Result) Reason() string {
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
