package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-ping/ping"
)

func TestSourceURLForFamily(t *testing.T) {
	tests := []struct {
		name    string
		family  string
		want    string
		wantErr bool
	}{
		{name: "ipv4", family: "ipv4", want: ipv4SourceURL},
		{name: "ipv6", family: "ipv6", want: ipv6SourceURL},
		{name: "invalid", family: "other", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sourceURLForFamily(tt.family)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("sourceURLForFamily() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("sourceURLForFamily() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFetchTargets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"us-east-1":{"3.80.0.0/12":"3.80.0.0","52.0.0.0/15":"52.1.255.254"}},
			{"ap-northeast-1":{"3.112.0.0/14":"3.112.0.0"}}
		]`))
	}))
	defer server.Close()

	targets, err := fetchTargets(server.Client(), server.URL, "ipv4")
	if err != nil {
		t.Fatalf("fetchTargets() error = %v", err)
	}

	if len(targets) != 3 {
		t.Fatalf("fetchTargets() len = %d, want 3", len(targets))
	}

	if targets[0].Region != "ap-northeast-1" || targets[0].Prefix != "3.112.0.0/14" {
		t.Fatalf("unexpected first target: %+v", targets[0])
	}

	if targets[2].Region != "us-east-1" || targets[2].Prefix != "52.0.0.0/15" {
		t.Fatalf("unexpected last target: %+v", targets[2])
	}
}

func TestFetchTargetsRejectsInvalidFeed(t *testing.T) {
	tests := []struct {
		name, body, wantError string
	}{
		{"empty", `[]`, "没有可用目标"},
		{"trailing JSON", `[]{}`, "解析 AWS JSON 失败"},
		{"oversize", strings.Repeat(" ", maxFeedSize+1), "超过"},
		{"hostname", `[{"us-east-1":{"3.80.0.0/12":"example.com"}}]`, "无效的 ipv4 测试目标"},
		{"outside prefix", `[{"us-east-1":{"3.80.0.0/12":"3.112.0.0"}}]`, "无效的 ipv4 测试目标"},
		{"wrong family", `[{"us-east-1":{"2600:1f18::/33":"2600:1f18:1a39:d800::ec2"}}]`, "无效的 ipv4 测试目标"},
		{"private address", `[{"us-east-1":{"10.0.0.0/8":"10.0.0.1"}}]`, "无效的 ipv4 测试目标"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()

			if _, err := fetchTargets(server.Client(), server.URL, "ipv4"); err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("fetchTargets() error = %v, want %q", err, tt.wantError)
			}
		})
	}
}

func TestFilterTargets(t *testing.T) {
	targets := []Target{
		{Region: "ap-northeast-1", Address: "3.112.0.0"},
		{Region: "us-east-1", Address: "3.80.0.0"},
		{Region: "ap-southeast-1", Address: "3.0.0.9"},
	}

	filtered, err := filterTargets(targets, []string{"ap-northeast-1", "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 2 {
		t.Fatalf("filterTargets() len = %d, want 2", len(filtered))
	}

	if filtered[0].Region != "ap-northeast-1" || filtered[1].Region != "us-east-1" {
		t.Fatalf("unexpected filtered targets: %+v", filtered)
	}

	if _, err := filterTargets(targets, []string{"ap-northeast-1", "unknown-1"}); err == nil || !strings.Contains(err.Error(), "unknown-1") {
		t.Fatalf("expected a partial match to report unknown-1, got %v", err)
	}
}

func TestParseConfig(t *testing.T) {
	cfg, err := parseConfig("aws-ping", []string{"-family", "IPv6", "-list-regions", "-format", "json"}, io.Discard)
	if err != nil || cfg.Family != "ipv6" || !cfg.ListRegions || cfg.Format != "json" {
		t.Fatalf("parseConfig() = %+v, %v", cfg, err)
	}

	cfg, err = parseConfig("aws-ping", []string{"-min-reachable", "2"}, io.Discard)
	if err != nil || cfg.MinReachable != 2 {
		t.Fatalf("parseConfig(-min-reachable 2) = %+v, %v", cfg, err)
	}

	for _, args := range [][]string{
		{"-region", ",,"},
		{"-family", "ipv5"},
		{"-format", "xml"},
		{"us-east-1"},
		{"-min-reachable", "-1"},
		{"-list-regions", "-min-reachable", "1"},
	} {
		if _, err := parseConfig("aws-ping", args, io.Discard); err == nil {
			t.Errorf("parseConfig(%q) accepted invalid arguments", args)
		}
	}

	var help bytes.Buffer
	if _, err := parseConfig("aws-ping", []string{"-h"}, &help); !errors.Is(err, flag.ErrHelp) || !strings.Contains(help.String(), "-list-regions") {
		t.Fatalf("parseConfig(-h) produced %q, %v", help.String(), err)
	}
}

func TestParseRegions(t *testing.T) {
	regions := parseRegions(" ap-northeast-1,us-east-1,ap-northeast-1 ,, ")
	if len(regions) != 2 {
		t.Fatalf("parseRegions() len = %d, want 2", len(regions))
	}

	if regions[0] != "ap-northeast-1" || regions[1] != "us-east-1" {
		t.Fatalf("unexpected regions: %+v", regions)
	}
}

func TestSortResults(t *testing.T) {
	results := []Result{
		{
			Target: Target{Region: "us-east-1", Address: "52.1.255.254"},
			Stats:  &ping.Statistics{PacketsRecv: 1, AvgRtt: 120 * time.Millisecond, PacketLoss: 0},
		},
		{
			Target: Target{Region: "ap-northeast-1", Address: "3.112.0.0"},
			Stats:  &ping.Statistics{PacketsRecv: 1, AvgRtt: 40 * time.Millisecond, PacketLoss: 0},
		},
		{
			Target: Target{Region: "ap-southeast-1", Address: "3.0.0.9"},
			Stats:  &ping.Statistics{PacketsRecv: 0, PacketLoss: 100},
		},
	}

	sortResults(results)

	if results[0].Target.Region != "ap-northeast-1" {
		t.Fatalf("expected fastest reachable target first, got %+v", results[0])
	}

	if results[2].Target.Region != "ap-southeast-1" {
		t.Fatalf("expected unreachable target last, got %+v", results[2])
	}
}

func TestPrintJSONResults(t *testing.T) {
	results := []Result{
		{Target: Target{Address: "3.80.0.0"}, Stats: &ping.Statistics{PacketsSent: 2, PacketsRecv: 1, PacketLoss: 50, AvgRtt: time.Millisecond}},
		{Target: Target{Address: "3.112.0.0"}, Stats: &ping.Statistics{PacketsSent: 1, PacketsRecv: 1, AvgRtt: 2 * time.Millisecond}},
		{Stats: &ping.Statistics{PacketLoss: math.NaN()}},
		{Err: errors.New("permission denied")},
	}
	var out bytes.Buffer
	if err := printResults(&out, results, Config{Format: "json", Top: 1}); err != nil {
		t.Fatal(err)
	}

	var report struct {
		Tested      int          `json:"tested_targets"`
		Reachable   int          `json:"reachable_targets"`
		Unreachable int          `json:"unreachable_targets"`
		Results     []jsonResult `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Tested != 4 || report.Reachable != 2 || report.Unreachable != 2 || len(report.Results) != 3 {
		t.Fatalf("unexpected report: %+v", report)
	}
	first, unsent, failed := report.Results[0], report.Results[1], report.Results[2]
	if !first.Reachable || first.Address != "3.80.0.0" || first.Stats == nil ||
		first.Stats.RTT == nil || first.Stats.RTT.Avg != time.Millisecond ||
		first.Stats.PacketLoss == nil || *first.Stats.PacketLoss != 50 {
		t.Fatalf("unexpected reachable entry: %+v", first)
	}
	if unsent.Reachable || unsent.Stats == nil || unsent.Stats.RTT != nil || unsent.Stats.PacketLoss != nil || unsent.Reason == "" {
		t.Fatalf("unexpected unsent entry: %+v", unsent)
	}
	if failed.Reachable || failed.Stats != nil || failed.Reason != "permission denied" {
		t.Fatalf("unexpected failed entry: %+v", failed)
	}
}

func TestPrintResultsMinReachable(t *testing.T) {
	reachable := Result{Stats: &ping.Statistics{PacketsSent: 1, PacketsRecv: 1}}
	failed := Result{Err: errors.New("socket permission denied")}
	tests := []struct {
		name, format string
		results      []Result
		minReachable int
		wantError    string
		wantOutput   string
	}{
		{"json below minimum", "json", []Result{failed}, 1, "仅 0 个目标可达", `"reachable_targets":0`},
		{"table below minimum", "table", []Result{reachable, failed}, 2, "仅 1 个目标可达", "可达 1"},
		{"display limit does not affect minimum", "json", []Result{reachable, reachable, failed}, 2, "", `"reachable_targets":2`},
		{"zero minimum preserves default", "table", []Result{failed}, 0, "", "可达 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			cfg := Config{Format: tt.format, Top: 1, MinReachable: tt.minReachable}
			err := printResults(&out, tt.results, cfg)
			if tt.wantError == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantError != "" && (err == nil || !strings.Contains(err.Error(), tt.wantError)) {
				t.Fatalf("printResults() error = %v, want %q", err, tt.wantError)
			}
			if !strings.Contains(out.String(), tt.wantOutput) {
				t.Fatalf("printResults() output = %q, want %q", out.String(), tt.wantOutput)
			}
		})
	}
}
