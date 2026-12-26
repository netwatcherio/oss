package probe

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
	"unicode"

	log "github.com/sirupsen/logrus"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// SNMPPayload matches the agent's probes.SNMPPayload struct
type SNMPPayload struct {
	StartTimestamp time.Time    `json:"start_timestamp"`
	StopTimestamp  time.Time    `json:"stop_timestamp"`
	QueryTimeMs    float64      `json:"query_time_ms"`
	Version        string       `json:"version"`
	Target         string       `json:"target"`
	Profile        string       `json:"profile"`
	Results        []SNMPResult `json:"results"`
	Error          string       `json:"error,omitempty"`
}

// SNMPResult is one OID and its value.
type SNMPResult struct {
	OID string `json:"oid"`
	// Number, string or null, kept as sent: a float64 can't hold every counter64.
	Value json.RawMessage `json:"value"`
	Type  string          `json:"type"`
	Name  string          `json:"name"`
}

// snmpAgentMetadata returns SNMP probe settings in the form agents read. The panel
// saves custom OIDs as comma-separated text, but agents expect a list and fall
// back to default settings, login included, when they get anything else.
func snmpAgentMetadata(raw datatypes.JSON) datatypes.JSON {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw
	}
	var text *string
	if json.Unmarshal(fields["oids"], &text) != nil || text == nil {
		return raw // missing, or already a list
	}
	oids := strings.FieldsFunc(*text, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	})
	if len(oids) == 0 {
		delete(fields, "oids")
	} else {
		fields["oids"], _ = json.Marshal(oids)
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return out
}

func initSNMP(ch *sql.DB, pg *gorm.DB) {
	Register(NewHandler[SNMPPayload](
		TypeSNMP,
		func(p SNMPPayload) error {
			return nil
		},
		func(ctx context.Context, data ProbeData, p SNMPPayload) error {
			if err := SaveRecordWithAlertEval(ctx, ch, pg, data, string(TypeSNMP), p); err != nil {
				log.WithError(err).Error("save SNMP record (CH)")
				return err
			}

			log.Printf("[snmp] pid=%d target=%s version=%s profile=%s time=%.2fms results=%d error=%q",
				data.ProbeID, p.Target, p.Version, p.Profile, p.QueryTimeMs, len(p.Results), p.Error)
			return nil
		},
	))
}
