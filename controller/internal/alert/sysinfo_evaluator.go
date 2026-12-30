package alert

import (
	"encoding/json"
	"fmt"
	"sync"

	log "github.com/sirupsen/logrus"
)

// SysInfoPayload represents the SYSINFO probe data structure
type SysInfoPayload struct {
	HostInfo   HostInfo       `json:"hostInfo"`
	MemoryInfo HostMemoryInfo `json:"memoryInfo"`
	CPUTimes   CPUTimes       `json:"CPUTimes"`
}

// HostInfo contains basic host information
type HostInfo struct {
	Architecture string `json:"architecture"`
	Name         string `json:"name"`
	OS           OSInfo `json:"os"`
}

// OSInfo contains OS details
type OSInfo struct {
	Type     string `json:"type"`
	Family   string `json:"family"`
	Platform string `json:"platform"`
	Name     string `json:"name"`
	Version  string `json:"version"`
}

// HostMemoryInfo contains memory usage information
type HostMemoryInfo struct {
	TotalBytes     uint64 `json:"total_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
	FreeBytes      uint64 `json:"free_bytes"`
}

// CPUTimes contains CPU usage information
type CPUTimes struct {
	User    float64 `json:"user"`
	System  float64 `json:"system"`
	Idle    float64 `json:"idle"`
	IOWait  float64 `json:"iowait"`
	IRQ     float64 `json:"irq"`
	Nice    float64 `json:"nice"`
	SoftIRQ float64 `json:"soft_irq"`
	Steal   float64 `json:"steal"`
}

// SysInfoMetrics holds extracted metrics from SYSINFO data
type SysInfoMetrics struct {
	CpuUsage    float64 // CPU usage percentage (0-100)
	MemoryUsage float64 // Memory usage percentage (0-100)
}

// ParseSysInfoPayload parses raw SYSINFO JSON payload
func ParseSysInfoPayload(payloadJSON []byte) (*SysInfoPayload, error) {
	var sysinfo SysInfoPayload
	if err := json.Unmarshal(payloadJSON, &sysinfo); err != nil {
		return nil, err
	}
	return &sysinfo, nil
}

// ExtractSysInfoMetrics extracts alertable metrics from SYSINFO data
func ExtractSysInfoMetrics(sysinfo *SysInfoPayload) *SysInfoMetrics {
	metrics := &SysInfoMetrics{}

	// Memory in use is what applications cannot get back. "Used" as agents
	// report it includes the page cache, which the kernel gives up on demand
	// and which fills most of the memory on any long-running Linux host; a
	// rule on it would sit at 80-95% forever. Available memory is the honest
	// figure when the agent sends it.
	if m := sysinfo.MemoryInfo; m.TotalBytes > 0 {
		if m.AvailableBytes > 0 && m.AvailableBytes <= m.TotalBytes {
			metrics.MemoryUsage = float64(m.TotalBytes-m.AvailableBytes) / float64(m.TotalBytes) * 100
		} else {
			metrics.MemoryUsage = float64(m.UsedBytes) / float64(m.TotalBytes) * 100
		}
	}

	// The CPU times are counters since boot, so this ratio is the average
	// load since boot. evaluateSysInfoRule replaces it with the usage between
	// two consecutive results, which is what a rule means by "CPU usage".
	// CPU usage = (user + system + nice + irq + softirq + steal) / (user + system + idle + iowait + nice + irq + softirq + steal) * 100
	totalTime := sysinfo.CPUTimes.User + sysinfo.CPUTimes.System + sysinfo.CPUTimes.Idle +
		sysinfo.CPUTimes.IOWait + sysinfo.CPUTimes.Nice + sysinfo.CPUTimes.IRQ +
		sysinfo.CPUTimes.SoftIRQ + sysinfo.CPUTimes.Steal

	activeTime := sysinfo.CPUTimes.User + sysinfo.CPUTimes.System + sysinfo.CPUTimes.Nice +
		sysinfo.CPUTimes.IRQ + sysinfo.CPUTimes.SoftIRQ + sysinfo.CPUTimes.Steal

	if totalTime > 0 {
		metrics.CpuUsage = activeTime / totalTime * 100
	}

	return metrics
}

// GetSysInfoMetricValue extracts a specific metric value from SYSINFO data
func GetSysInfoMetricValue(metrics *SysInfoMetrics, metric Metric) *float64 {
	switch metric {
	case MetricCpuUsage:
		return &metrics.CpuUsage
	case MetricMemoryUsage:
		return &metrics.MemoryUsage
	default:
		return nil
	}
}

// evaluateSysInfoRule evaluates SYSINFO-specific alert rules
func evaluateSysInfoRule(rule *AlertRule, pctx ProbeContext, payloadJSON []byte) *EvaluationResult {
	// Check if this rule uses SYSINFO metrics
	if !isSysInfoMetric(rule.Metric) {
		return nil
	}

	sysinfo, err := ParseSysInfoPayload(payloadJSON)
	if err != nil {
		log.Warnf("alert.evaluateSysInfoRule: failed to parse SYSINFO payload: %v", err)
		return nil
	}

	metrics := ExtractSysInfoMetrics(sysinfo)
	if rule.Metric == MetricCpuUsage {
		usage, ok := cpuUsageSinceLast(pctx.ProbeID, sysinfo.CPUTimes)
		if !ok {
			return nil // first result since start-up: nothing to compare with yet
		}
		metrics.CpuUsage = usage
	}
	value := GetSysInfoMetricValue(metrics, rule.Metric)
	if value == nil {
		return nil
	}

	triggered := ShouldTrigger(rule.Operator, *value, rule.Threshold)

	if triggered {
		return &EvaluationResult{
			Triggered: true,
			Value:     *value,
			Metric:    string(rule.Metric),
			Message:   formatSysInfoMessage(rule.Metric, *value, rule.Threshold),
		}
	}

	return &EvaluationResult{Triggered: false}
}

// isSysInfoMetric checks if a metric is SYSINFO-specific
func isSysInfoMetric(m Metric) bool {
	switch m {
	case MetricCpuUsage, MetricMemoryUsage:
		return true
	default:
		return false
	}
}

// formatSysInfoMessage creates a human-readable alert message for SYSINFO metrics
func formatSysInfoMessage(metric Metric, value, threshold float64) string {
	switch metric {
	case MetricCpuUsage:
		return fmt.Sprintf("CPU usage at %.1f%% (threshold: %.1f%%)", value, threshold)
	case MetricMemoryUsage:
		return fmt.Sprintf("Memory usage at %.1f%% (threshold: %.1f%%)", value, threshold)
	default:
		return fmt.Sprintf("%s exceeded threshold: %.2f (threshold: %.2f)", metric, value, threshold)
	}
}

// cpuSample is the last CPU counters seen for a probe and the usage computed
// from them, so several rules evaluating the same result get the same answer.
type cpuSample struct {
	active, total float64
	usage         float64
	hasUsage      bool
}

var (
	cpuSamplesMu sync.Mutex
	cpuSamples   = map[uint]cpuSample{}
)

func cpuTotals(t CPUTimes) (active, total float64) {
	active = t.User + t.System + t.Nice + t.IRQ + t.SoftIRQ + t.Steal
	return active, active + t.Idle + t.IOWait
}

// cpuUsageSinceLast returns the CPU usage percentage between the previous
// result for this probe and this one. ok is false for the first result, and
// after a reboot resets the counters.
func cpuUsageSinceLast(probeID uint, t CPUTimes) (usage float64, ok bool) {
	active, total := cpuTotals(t)
	cpuSamplesMu.Lock()
	defer cpuSamplesMu.Unlock()

	prev, seen := cpuSamples[probeID]
	if seen && prev.total == total && prev.active == active {
		return prev.usage, prev.hasUsage // same result, another rule
	}
	next := cpuSample{active: active, total: total}
	if seen && total > prev.total && active >= prev.active {
		next.usage = (active - prev.active) / (total - prev.total) * 100
		next.hasUsage = true
	}
	cpuSamples[probeID] = next
	return next.usage, next.hasUsage
}
