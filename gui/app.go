package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"AWS_PING_TEST/internal/probe"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type Settings struct {
	Family     string `json:"family"`
	Region     string `json:"region"`
	Count      int    `json:"count"`
	TimeoutMS  int    `json:"timeout_ms"`
	IntervalMS int    `json:"interval_ms"`
	Parallel   int    `json:"parallel"`
	Privileged bool   `json:"privileged"`
}

type App struct {
	ctx    context.Context
	mu     sync.Mutex
	cancel context.CancelFunc
	last   *probe.Report
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

// Ready records that the WebView loaded the interface and enabled its controls.
func (a *App) Ready() {
	log.Print("Wails GUI ready")
}

func (a *App) Defaults() Settings {
	cfg := probe.DefaultConfig()
	return Settings{
		Family: cfg.Family, Count: cfg.Count, TimeoutMS: int(cfg.Timeout.Milliseconds()),
		IntervalMS: int(cfg.Interval.Milliseconds()), Parallel: cfg.Parallel, Privileged: cfg.Privileged,
	}
}

func (a *App) ListRegions(family string) ([]string, error) {
	targets, err := probe.Discover(a.ctx, family, nil)
	if err != nil {
		return nil, err
	}
	return probe.Regions(targets), nil
}

func (s Settings) config() (probe.Config, error) {
	switch {
	case s.Count < 1 || s.Count > 20:
		return probe.Config{}, errors.New("发包次数必须介于 1 和 20")
	case s.TimeoutMS < 100 || s.TimeoutMS > 30000:
		return probe.Config{}, errors.New("目标超时必须介于 100 和 30000 毫秒")
	case s.IntervalMS < 50 || s.IntervalMS > 5000:
		return probe.Config{}, errors.New("发包间隔必须介于 50 和 5000 毫秒")
	case s.Parallel < 1 || s.Parallel > 32:
		return probe.Config{}, errors.New("并发目标数必须介于 1 和 32")
	}
	cfg := probe.Config{
		Family: s.Family, Regions: probe.ParseRegions(s.Region), Count: s.Count,
		Timeout: time.Duration(s.TimeoutMS) * time.Millisecond, Interval: time.Duration(s.IntervalMS) * time.Millisecond,
		Parallel: s.Parallel, Privileged: s.Privileged,
	}
	return cfg, cfg.Validate()
}

func (a *App) Run(s Settings) (*probe.Report, error) {
	cfg, err := s.config()
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	if a.cancel != nil {
		a.mu.Unlock()
		return nil, errors.New("已有探测正在运行")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancel = cancel
	a.last = nil
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		a.cancel = nil
		a.mu.Unlock()
	}()

	targets, err := probe.Discover(ctx, cfg.Family, cfg.Regions)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil
		}
		return nil, err
	}
	results, err := probe.Run(ctx, targets, cfg, func(done, total int) {
		runtime.EventsEmit(a.ctx, "probe:progress", done, total)
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil
		}
		return nil, err
	}

	reachable, failed := probe.SplitResults(results)
	report := probe.NewReport(reachable, failed, len(reachable))
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		return nil, nil
	}
	a.last = &report
	return &report, nil
}

func (a *App) Cancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}

func (a *App) Export() (string, error) {
	a.mu.Lock()
	report := a.last
	a.mu.Unlock()
	if report == nil {
		return "", errors.New("请先完成一次探测")
	}

	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出探测报告",
		DefaultFilename: "aws-ping-results.json",
		Filters:         []runtime.FileFilter{{DisplayName: "JSON (*.json)", Pattern: "*.json"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0600); err != nil {
		return "", err
	}
	return path, nil
}
