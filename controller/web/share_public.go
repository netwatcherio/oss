// web/share_public.go
package web

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"

	"netwatcher-controller/internal/probe"

	"gorm.io/datatypes"
)

// Views of probes and probe data for share links. Anyone holding a link can read
// them, so they list what is public: a new field or metadata key stays private
// until it is added here.

const redactedURL = "[redacted]"

// publicProbe is the part of probe.Probe that shared pages get. Labels are free
// text, so they are always empty.
type publicProbe struct {
	ID            uint           `json:"id"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	WorkspaceID   uint           `json:"workspace_id"`
	AgentID       uint           `json:"agent_id"`
	Type          probe.Type     `json:"type"`
	Enabled       bool           `json:"enabled"`
	IntervalSec   int            `json:"interval_sec"`
	TimeoutSec    int            `json:"timeout_sec"`
	Count         int            `json:"count"`
	DurationSec   int            `json:"duration_sec"`
	Server        bool           `json:"server"`
	BindInterface string         `json:"bind_interface,omitempty"`
	Labels        map[string]any `json:"labels"`
	Metadata      map[string]any `json:"metadata"`
	Targets       []probe.Target `json:"targets"`
}

// publicReverseProbe mirrors probe.ReverseProbeView.
type publicReverseProbe struct {
	Probe            publicProbe `json:"probe"`
	OwnerAgentID     uint        `json:"owner_agent_id"`
	OwnerAgentName   string      `json:"owner_agent_name"`
	OwnerWorkspaceID uint        `json:"owner_workspace_id"`
	Bidirectional    bool        `json:"bidirectional"`
}

func toPublicProbe(p probe.Probe) publicProbe {
	targets := make([]probe.Target, len(p.Targets))
	for i, t := range p.Targets {
		t.Target = publicURL(t.Target)
		targets[i] = t
	}
	return publicProbe{
		ID:            p.ID,
		CreatedAt:     p.CreatedAt,
		UpdatedAt:     p.UpdatedAt,
		WorkspaceID:   p.WorkspaceID,
		AgentID:       p.AgentID,
		Type:          p.Type,
		Enabled:       p.Enabled,
		IntervalSec:   p.IntervalSec,
		TimeoutSec:    p.TimeoutSec,
		Count:         p.Count,
		DurationSec:   p.DurationSec,
		Server:        p.Server,
		BindInterface: p.BindInterface,
		Labels:        map[string]any{},
		Metadata:      publicMetadata(p.Type, p.Metadata),
		Targets:       targets,
	}
}

// publicMetadata returns the metadata shared pages may see for a probe type.
// Values of an unexpected shape are left out.
func publicMetadata(t probe.Type, raw datatypes.JSON) map[string]any {
	out := map[string]any{}
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return out
	}
	text := func(keys ...string) {
		for _, k := range keys {
			if s, ok := in[k].(string); ok && s != "" {
				out[k] = publicURL(s)
			}
		}
	}

	switch t {
	case probe.TypeDNS:
		text("dns_server", "record_type", "protocol")
	case probe.TypeHTTP:
		text("method", "url")
		if list, ok := in["expected_status"].([]any); ok {
			codes := []float64{}
			for _, v := range list {
				if n, ok := v.(float64); ok {
					codes = append(codes, n)
				}
			}
			out["expected_status"] = codes
		}
		// Only that a text check exists, not the text: without it a page would
		// show a failed text check as passed.
		if s, ok := in["expected_content"].(string); ok && s != "" {
			out["expected_content"] = true
		}
	case probe.TypeAgent, probe.TypeTrafficSim:
		if b, ok := in["bidirectional"].(bool); ok {
			out["bidirectional"] = b
		}
		if ts, ok := in["trafficsim"].(map[string]any); ok {
			if b, ok := ts["bidirectional"].(bool); ok {
				out["trafficsim"] = map[string]any{"bidirectional": b}
			}
		}
	}
	return out
}

// isPublicResultType reports whether results of a type may leave through a share
// link. NETINFO and SYSINFO describe the agent's host and network (hostname,
// addresses, interfaces, routes), and SNMP results describe a device (name,
// contact, location, any custom OID). No shared page shows them.
func isPublicResultType(t probe.Type) bool {
	switch t {
	case probe.TypeNetInfo, probe.TypeSysInfo, probe.TypeSNMP:
		return false
	}
	return true
}

// toPublicProbeData returns a copy of a result row for shared pages.
func toPublicProbeData(d probe.ProbeData) probe.ProbeData {
	d.Payload = publicPayload(d.Type, d.Target, d.Payload)
	d.TriggeredReason = publicText(d.TriggeredReason, d.Target)
	d.Target = publicURL(d.Target)
	return d
}

// toPublicProbeDataList leaves out rows whose type is not public.
func toPublicProbeDataList(rows []probe.ProbeData) []probe.ProbeData {
	out := make([]probe.ProbeData, 0, len(rows))
	for _, r := range rows {
		if isPublicResultType(r.Type) {
			out = append(out, toPublicProbeData(r))
		}
	}
	return out
}

// publicPayload removes private values from a result payload. rawTarget is the
// row's unmodified target, which error messages may repeat.
func publicPayload(t probe.Type, rawTarget string, raw json.RawMessage) json.RawMessage {
	switch t {
	case probe.TypePing, probe.TypeMTR, probe.TypeTrafficSim:
		// Numbers and hosts only, and by far the most rows.
		return raw
	case probe.TypeHTTP:
		return publicHTTPPayload(rawTarget, raw)
	}

	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw
	}
	changed := false
	edit := func(key string, clean func(string) string) {
		var s string
		if json.Unmarshal(fields[key], &s) != nil {
			return
		}
		if c := clean(s); c != s {
			fields[key], _ = json.Marshal(c)
			changed = true
		}
	}
	edit("error", func(s string) string { return publicText(s, rawTarget) })
	edit("target", publicURL)
	edit("url", publicURL)
	if !changed {
		return raw
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return json.RawMessage("null")
	}
	return out
}

func publicHTTPPayload(rawTarget string, raw json.RawMessage) json.RawMessage {
	var p probe.HTTPPayload
	if json.Unmarshal(raw, &p) != nil {
		return json.RawMessage("null")
	}
	p.Error = publicText(p.Error, p.URL, rawTarget)
	p.URL = publicURL(p.URL)
	p.ContentMatchFound = ""
	out, err := json.Marshal(struct {
		probe.HTTPPayload
		// Shadows the embedded field, so response headers are never written.
		Headers *struct{} `json:"headers,omitempty"`
	}{HTTPPayload: p})
	if err != nil {
		return json.RawMessage("null")
	}
	return out
}

// publicURL strips user info, query and fragment from a URL, or from a target
// without a scheme (host, host:port, host/path).
func publicURL(s string) string {
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	// More than one "://" happens when https:// was put before another scheme.
	parts := strings.Split(s, "://")
	for i, part := range parts {
		if i == 0 && len(parts) > 1 {
			continue // the scheme
		}
		end := strings.IndexByte(part, '/')
		if end < 0 {
			end = len(part)
		}
		if at := strings.LastIndexByte(part[:end], '@'); at >= 0 {
			parts[i] = part[at+1:]
		}
	}
	s = strings.Join(parts, "://")
	if len(parts) > 1 {
		// A password with an unescaped "/", "?" or "#" splits in the wrong place
		// and leaves something that is not a valid host.
		if _, err := url.Parse(s); err != nil {
			return redactedURL
		}
	}
	return s
}

var (
	quotedText  = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	urlInText   = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"]+`)
	credsInText = regexp.MustCompile(`[^\s/@":]+:[^\s/@"]+@`)
)

// publicText cleans URLs inside a message, such as a request error. known holds
// raw targets the message may repeat without a scheme.
func publicText(s string, known ...string) string {
	if s == "" {
		return s
	}
	for _, k := range known {
		if c := publicURL(k); c != k {
			s = strings.ReplaceAll(s, k, c)
		}
	}
	// Quoted URLs first: they may contain spaces.
	s = quotedText.ReplaceAllStringFunc(s, func(q string) string {
		if !strings.Contains(q, "://") {
			return q
		}
		return `"` + publicURL(q[1:len(q)-1]) + `"`
	})
	s = urlInText.ReplaceAllStringFunc(s, publicURL)
	return credsInText.ReplaceAllString(s, "")
}
