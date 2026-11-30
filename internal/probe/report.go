package probe

import "time"

type RTT struct {
	Avg time.Duration `json:"avg"`
	Min time.Duration `json:"min"`
	Max time.Duration `json:"max"`
}

type Stats struct {
	Sent       int      `json:"packets_sent"`
	Received   int      `json:"packets_received"`
	PacketLoss *float64 `json:"packet_loss_pct,omitempty"`
	RTT        *RTT     `json:"rtt_ns,omitempty"`
}

type Entry struct {
	Region    string `json:"region"`
	Prefix    string `json:"prefix"`
	Address   string `json:"address"`
	Reachable bool   `json:"reachable"`
	Stats     *Stats `json:"stats,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type Report struct {
	Tested      int     `json:"tested_targets"`
	Reachable   int     `json:"reachable_targets"`
	Unreachable int     `json:"unreachable_targets"`
	Results     []Entry `json:"results"`
}

func NewReport(display, failed []Result, reachableCount int) Report {
	report := Report{
		Tested:      reachableCount + len(failed),
		Reachable:   reachableCount,
		Unreachable: len(failed),
		Results:     make([]Entry, 0, len(display)+len(failed)),
	}
	for _, group := range [][]Result{display, failed} {
		for _, result := range group {
			entry := Entry{
				Region:    result.Target.Region,
				Prefix:    result.Target.Prefix,
				Address:   result.Target.Address,
				Reachable: result.Reachable(),
				Reason:    result.Reason(),
			}
			if stats := result.Stats; stats != nil {
				entry.Stats = &Stats{Sent: stats.PacketsSent, Received: stats.PacketsRecv}
				if stats.PacketsSent > 0 {
					entry.Stats.PacketLoss = &stats.PacketLoss
				}
				if stats.PacketsRecv > 0 {
					entry.Stats.RTT = &RTT{Avg: stats.AvgRtt, Min: stats.MinRtt, Max: stats.MaxRtt}
				}
			}
			report.Results = append(report.Results, entry)
		}
	}
	return report
}

func SplitResults(results []Result) ([]Result, []Result) {
	reachable := make([]Result, 0, len(results))
	failed := make([]Result, 0, len(results))

	for _, result := range results {
		if result.Reachable() {
			reachable = append(reachable, result)
			continue
		}
		failed = append(failed, result)
	}

	return reachable, failed
}
