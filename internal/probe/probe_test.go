package probe

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-ping/ping"
)

func TestRunCanceledBeforeDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	progressCalls := 0
	results, err := Run(ctx, []Target{{Address: "192.0.2.1"}}, DefaultConfig(), func(completed, total int) {
		progressCalls++
		if completed != 0 || total != 1 {
			t.Errorf("progress = %d/%d, want 0/1", completed, total)
		}
		cancel()
	})
	if !errors.Is(err, context.Canceled) || results != nil || progressCalls != 1 {
		t.Fatalf("Run() = %v, %v; progress calls = %d", results, err, progressCalls)
	}
}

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

	targets, err := fetchTargets(context.Background(), server.Client(), server.URL, "ipv4")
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

			if _, err := fetchTargets(context.Background(), server.Client(), server.URL, "ipv4"); err == nil || !strings.Contains(err.Error(), tt.wantError) {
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

func TestParseRegions(t *testing.T) {
	regions := ParseRegions(" ap-northeast-1,us-east-1,ap-northeast-1 ,, ")
	if len(regions) != 2 {
		t.Fatalf("ParseRegions() len = %d, want 2", len(regions))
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
