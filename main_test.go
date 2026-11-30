package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"AWS_PING_TEST/internal/probe"

	"github.com/go-ping/ping"
)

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

func TestPrintJSONResults(t *testing.T) {
	results := []probe.Result{
		{Target: probe.Target{Address: "3.80.0.0"}, Stats: &ping.Statistics{PacketsSent: 2, PacketsRecv: 1, PacketLoss: 50, AvgRtt: time.Millisecond}},
		{Target: probe.Target{Address: "3.112.0.0"}, Stats: &ping.Statistics{PacketsSent: 1, PacketsRecv: 1, AvgRtt: 2 * time.Millisecond}},
		{Stats: &ping.Statistics{PacketLoss: math.NaN()}},
		{Err: errors.New("permission denied")},
	}
	var out bytes.Buffer
	if err := printResults(&out, results, Config{Format: "json", Top: 1}); err != nil {
		t.Fatal(err)
	}

	var report struct {
		Tested      int           `json:"tested_targets"`
		Reachable   int           `json:"reachable_targets"`
		Unreachable int           `json:"unreachable_targets"`
		Results     []probe.Entry `json:"results"`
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
	reachable := probe.Result{Stats: &ping.Statistics{PacketsSent: 1, PacketsRecv: 1}}
	failed := probe.Result{Err: errors.New("socket permission denied")}
	tests := []struct {
		name, format string
		results      []probe.Result
		minReachable int
		wantError    string
		wantOutput   string
	}{
		{"json below minimum", "json", []probe.Result{failed}, 1, "仅 0 个目标可达", `"reachable_targets":0`},
		{"table below minimum", "table", []probe.Result{reachable, failed}, 2, "仅 1 个目标可达", "可达 1"},
		{"display limit does not affect minimum", "json", []probe.Result{reachable, reachable, failed}, 2, "", `"reachable_targets":2`},
		{"zero minimum preserves default", "table", []probe.Result{failed}, 0, "", "可达 0"},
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
