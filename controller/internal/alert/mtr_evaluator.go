package alert

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// MtrHost represents a hop host in MTR data
type MtrHost struct {
	IP       string `json:"ip"`
	Hostname string `json:"hostname"`
}

// MtrHop represents a single hop in MTR data
type MtrHop struct {
	TTL     int       `json:"ttl"`
	Hosts   []MtrHost `json:"hosts"`
	LossPct string    `json:"loss_pct"`
	Avg     string    `json:"avg"`
	Worst   string    `json:"worst"`
	Best    string    `json:"best"`
	Sent    int       `json:"sent"`
	Recv    int       `json:"recv"`
}

// MtrReport represents the report structure in MTR data
type MtrReport struct {
	Hops []MtrHop `json:"hops"`
}

// MtrPayload represents the full MTR payload structure
type MtrPayload struct {
	StartTimestamp string `json:"start_timestamp"`
	StopTimestamp  string `json:"stop_timestamp"`
	Report         struct {
		Info struct {
			Target struct {
				IP       string `json:"ip"`
				Hostname string `json:"hostname"`
			} `json:"target"`
		} `json:"info"`
		Hops []MtrHop `json:"hops"`
	} `json:"report"`
}

// MtrMetrics holds extracted metrics from MTR data
type MtrMetrics struct {
	EndHopLoss    float64 // Packet loss at final destination
	EndHopLatency float64 // Avg latency at final destination
	WorstHopLoss  float64 // Worst packet loss on any hop (excluding destination)
	WorstHopIndex int     // Index of hop with worst loss
	HopCount      int     // Total number of hops

	// Enhanced worst hop metrics that consider both loss AND latency
	// This addresses the issue where latency spikes can occur even when loss is low
	WorstHopLossLatency float64 // Combined score: considers both loss and latency
	WorstHopCombinedIndex int    // Index of hop with worst combined score

	// Reached is false when the trace ran out of hops without an answer from
	// the destination (a dead end). EndHopLoss is then 100 and EndHopLatency
	// 0: nothing was measured at the destination.
	Reached      bool
	LastReplyHop int    // 1-based number of the last hop that answered, 0 if none
	LastReplyIP  string // its address
}

// mtrHopAnswered reports whether a hop produced any reply. A hop that never
// answers is listed with no host (or a placeholder) and 100% loss; that is a
// router ignoring the probes, not loss that was measured.
func mtrHopAnswered(h MtrHop) bool {
	if len(h.Hosts) == 0 {
		return false
	}
	switch h.Hosts[0].IP {
	case "", "*", "???":
		return false
	}
	return true
}

const (
	lossWeight    = 0.6  // Weight for loss in combined score (60%)
	latencyWeight = 0.4  // Weight for latency in combined score (40%)
	maxLatencyMs  = 5000 // Cap latency values to prevent skewing (5s max)
)

// ParseMtrPayload parses raw MTR JSON payload
func ParseMtrPayload(payloadJSON []byte) (*MtrPayload, error) {
	var mtr MtrPayload
	if err := json.Unmarshal(payloadJSON, &mtr); err != nil {
		return nil, err
	}
	return &mtr, nil
}

// ExtractMtrMetrics extracts alertable metrics from MTR data
func ExtractMtrMetrics(mtr *MtrPayload) *MtrMetrics {
	hops := mtr.Report.Hops
	if len(hops) == 0 {
		return &MtrMetrics{}
	}

	metrics := &MtrMetrics{
		HopCount: len(hops),
	}

	for i, hop := range hops {
		if mtrHopAnswered(hop) {
			metrics.LastReplyHop = i + 1
			metrics.LastReplyIP = hop.Hosts[0].IP
		}
	}

	// End hop (final destination) metrics. The last entry is the destination
	// only if it answered; a dead-end trace is padded with silent hops, and
	// its last entry is a hop nobody replied from.
	lastHop := hops[len(hops)-1]
	metrics.Reached = mtrHopAnswered(lastHop)
	if metrics.Reached {
		metrics.EndHopLoss, _ = strconv.ParseFloat(lastHop.LossPct, 64)
		metrics.EndHopLatency = parseHopLatency(lastHop.Avg)
	} else {
		metrics.EndHopLoss = 100
	}

	// Worst hop on the way there, by loss and by loss and latency together.
	// Hops that never answer are skipped: their 100% is not measured loss.
	for i, hop := range hops {
		if !mtrHopAnswered(hop) {
			continue
		}
		loss, _ := strconv.ParseFloat(hop.LossPct, 64)

		// Parse latency - handle formats like "10.5ms" or just numbers
		latency := parseHopLatency(hop.Avg)

		// Update worst hop loss
		if loss > metrics.WorstHopLoss {
			metrics.WorstHopLoss = loss
			metrics.WorstHopIndex = i
		}

		// Calculate combined score considering both loss and latency
		// Normalize latency to 0-100 scale (capped at maxLatencyMs)
		normalizedLatency := (latency / maxLatencyMs) * 100
		combinedScore := (loss * lossWeight) + (normalizedLatency * latencyWeight)

		if combinedScore > metrics.WorstHopLossLatency {
			metrics.WorstHopLossLatency = combinedScore
			metrics.WorstHopCombinedIndex = i
		}
	}

	return metrics
}

// parseHopLatency extracts latency value from hop.Avg string
func parseHopLatency(avg string) float64 {
	if avg == "" || avg == "*" {
		return 0
	}
	// Try parsing as "10.5ms" format
	var val float64
	_, err := fmt.Sscanf(avg, "%fms", &val)
	if err != nil {
		// Try parsing as plain number
		_, err = fmt.Sscanf(avg, "%f", &val)
	}
	return val
}

// GetRouteFingerprint generates a deterministic hash of the route path
// This is used to detect route changes between MTR runs
func GetRouteFingerprint(mtr *MtrPayload) string {
	var ips []string

	for _, hop := range mtr.Report.Hops {
		if len(hop.Hosts) > 0 {
			// Use primary host IP for fingerprint
			// Handle * (timeout) hops by using placeholder
			ip := hop.Hosts[0].IP
			if ip == "" || ip == "*" {
				ip = "*"
			}
			ips = append(ips, ip)
		} else {
			ips = append(ips, "*")
		}
	}

	// Sort is NOT applied - order matters for routes
	// Create deterministic hash
	routePath := strings.Join(ips, "->")
	hash := sha256.Sum256([]byte(routePath))
	return hex.EncodeToString(hash[:16]) // Use first 16 bytes for shorter fingerprint
}

// GetRoutePathString returns human-readable route path
func GetRoutePathString(mtr *MtrPayload) string {
	var ips []string
	for _, hop := range mtr.Report.Hops {
		if len(hop.Hosts) > 0 {
			ip := hop.Hosts[0].IP
			if ip == "" {
				ip = "*"
			}
			ips = append(ips, ip)
		} else {
			ips = append(ips, "*")
		}
	}
	return strings.Join(ips, " -> ")
}

// CompareRoutes checks if two route fingerprints are different
func CompareRoutes(baseline, current string) bool {
	return baseline != current
}

// GetMtrMetricValue extracts a specific metric value from MTR data
func GetMtrMetricValue(metrics *MtrMetrics, metric Metric) *float64 {
	switch metric {
	case MetricEndHopLoss:
		return &metrics.EndHopLoss
	case MetricEndHopLatency:
		// Nothing was measured at the destination: no value to compare,
		// rather than a 0 ms that would satisfy any "below" rule.
		if !metrics.Reached {
			return nil
		}
		return &metrics.EndHopLatency
	case MetricWorstHopLoss:
		return &metrics.WorstHopLoss
	default:
		return nil
	}
}

// MtrAlertMessage words a triggered traceroute alert. A trace that never
// reached the destination says so, and where it stopped, instead of reporting
// a bare 100%.
func MtrAlertMessage(metrics *MtrMetrics, metric Metric, value, threshold float64) string {
	if metric == MetricEndHopLoss && !metrics.Reached {
		stop := "no hop on the path replied"
		if metrics.LastReplyHop > 0 {
			stop = fmt.Sprintf("the last reply came from hop %d (%s)", metrics.LastReplyHop, metrics.LastReplyIP)
		}
		return fmt.Sprintf("Traceroute did not reach the destination: %s. Counted as %.0f%% loss (threshold: %.2f). If ping to this target still works, it is only ignoring traceroute probes.", stop, value, threshold)
	}
	return fmt.Sprintf("MTR %s exceeded threshold: %.2f (threshold: %.2f)", metric, value, threshold)
}

// Helper to sort strings for consistent ordering (used in some contexts)
func sortedCopy(s []string) []string {
	c := make([]string, len(s))
	copy(c, s)
	sort.Strings(c)
	return c
}
