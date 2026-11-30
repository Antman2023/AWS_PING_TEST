package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"text/tabwriter"

	"AWS_PING_TEST/internal/probe"
)

const (
	defaultTop     = 20
	failurePreview = 10
)

type Config struct {
	probe.Config
	Top          int
	MinReachable int
	Format       string
	ListRegions  bool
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
	ctx := context.Background()
	targets, err := probe.Discover(ctx, cfg.Family, cfg.Regions)
	if err != nil {
		return err
	}
	if cfg.ListRegions {
		return printRegions(stdout, probe.Regions(targets), cfg.Format)
	}

	results, err := probe.Run(ctx, targets, cfg.Config, nil)
	if err != nil {
		return err
	}
	return printResults(stdout, results, cfg)
}

func parseConfig(name string, args []string, helpOut io.Writer) (Config, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	defaults := probe.DefaultConfig()
	family := flags.String("family", "ipv4", "地址族，可选 ipv4 或 ipv6")
	region := flags.String("region", "", "按区域过滤，多个区域使用逗号分隔")
	count := flags.Int("count", defaults.Count, "每个目标最多发送的 ping 次数")
	timeout := flags.Duration("timeout", defaults.Timeout, "单个目标的总超时时间，例如 3s")
	interval := flags.Duration("interval", defaults.Interval, "单个目标的发包间隔，例如 200ms")
	parallel := flags.Int("parallel", defaults.Parallel, "并发测试的目标数")
	top := flags.Int("top", defaultTop, "仅展示延迟最低的前 N 个可达节点，0 表示全部展示")
	minReachable := flags.Int("min-reachable", 0, "可达目标少于此数量时退出码为 1")
	privileged := flags.Bool("privileged", defaults.Privileged, "是否使用原始套接字模式，Windows 建议保持默认值")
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
		Config: probe.Config{
			Family:     strings.ToLower(strings.TrimSpace(*family)),
			Regions:    probe.ParseRegions(*region),
			Count:      *count,
			Timeout:    *timeout,
			Interval:   *interval,
			Parallel:   *parallel,
			Privileged: *privileged,
		},
		Top:          *top,
		MinReachable: *minReachable,
		Format:       strings.ToLower(strings.TrimSpace(*format)),
		ListRegions:  *listRegions,
	}
	if err := cfg.Config.Validate(); err != nil {
		return Config{}, err
	}

	switch {
	case cfg.Format != "table" && cfg.Format != "json":
		return Config{}, fmt.Errorf("不支持的输出格式 %q，仅支持 table 或 json", cfg.Format)
	case strings.TrimSpace(*region) != "" && len(cfg.Regions) == 0:
		return Config{}, errors.New("-region 至少需要一个有效的区域名称")
	case cfg.Top < 0:
		return Config{}, errors.New("-top 不能小于 0")
	case cfg.MinReachable < 0:
		return Config{}, errors.New("-min-reachable 不能小于 0")
	case cfg.ListRegions && cfg.MinReachable > 0:
		return Config{}, errors.New("-min-reachable 需要执行探测，不能与 -list-regions 同时使用")
	}

	return cfg, nil
}

func printRegions(out io.Writer, regions []string, format string) error {
	if format == "json" {
		return json.NewEncoder(out).Encode(regions)
	}
	_, err := fmt.Fprintln(out, strings.Join(regions, "\n"))
	return err
}

func printResults(out io.Writer, results []probe.Result, cfg Config) error {
	reachable, failed := probe.SplitResults(results)
	display := reachable
	if cfg.Top > 0 && len(display) > cfg.Top {
		display = display[:cfg.Top]
	}
	var err error
	if cfg.Format == "json" {
		err = json.NewEncoder(out).Encode(probe.NewReport(display, failed, len(reachable)))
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

func printTable(out io.Writer, display, failed []probe.Result, reachableCount int) {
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
			result.Reason(),
		)
	}
	_ = tw.Flush()
}
