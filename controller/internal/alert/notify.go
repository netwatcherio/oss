package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// NotificationPayload is the webhook payload structure
type NotificationPayload struct {
	AlertID     uint      `json:"alert_id"`
	WorkspaceID uint      `json:"workspace_id"`
	ProbeID     *uint     `json:"probe_id,omitempty"`
	AgentID     *uint     `json:"agent_id,omitempty"`
	ProbeType   string    `json:"probe_type,omitempty"`
	ProbeName   string    `json:"probe_name,omitempty"`
	ProbeTarget string    `json:"probe_target,omitempty"`
	AgentName   string    `json:"agent_name,omitempty"`
	PanelURL    string    `json:"panel_url,omitempty"`
	Metric      string    `json:"metric"`
	Value       float64   `json:"value"`
	Threshold   float64   `json:"threshold"`
	Severity    string    `json:"severity"`
	Message     string    `json:"message"`
	TriggeredAt time.Time `json:"triggered_at"`
	// Event is "triggered" when the alert opens and "resolved" when it
	// clears on its own. Receivers that predate it saw only triggered ones.
	Event      string     `json:"event"`
	Status     string     `json:"status"`
	RuleName   string     `json:"rule_name,omitempty"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	// DurationSeconds is how long the alert was open, on resolved events.
	DurationSeconds int64 `json:"duration_seconds,omitempty"`
}

const (
	EventTriggered = "triggered"
	EventResolved  = "resolved"
)

// panelBaseURL is where the panel is served, for links in messages that are
// read outside it. Set by the email package at start-up; empty leaves links
// relative, which only works inside the panel.
var panelBaseURL = func() string { return "" }

// SetPanelBaseURL tells the alert package how to find the panel's address.
func SetPanelBaseURL(f func() string) {
	if f != nil {
		panelBaseURL = f
	}
}

// buildPanelURL constructs a deep link to the relevant agent/probe page
func buildPanelURL(a *Alert) string {
	base := strings.TrimRight(panelBaseURL(), "/")
	if a.ProbeID != nil && a.AgentID != nil {
		return fmt.Sprintf("%s/workspaces/%d/agents/%d/probes/%d", base, a.WorkspaceID, *a.AgentID, *a.ProbeID)
	}
	if a.AgentID != nil {
		return fmt.Sprintf("%s/workspaces/%d/agents/%d", base, a.WorkspaceID, *a.AgentID)
	}
	return fmt.Sprintf("%s/workspaces/%d", base, a.WorkspaceID)
}

func buildPayload(rule *AlertRule, a *Alert, event string) NotificationPayload {
	p := NotificationPayload{
		AlertID:     a.ID,
		WorkspaceID: a.WorkspaceID,
		ProbeID:     a.ProbeID,
		AgentID:     a.AgentID,
		ProbeType:   a.ProbeType,
		ProbeName:   a.ProbeName,
		ProbeTarget: a.ProbeTarget,
		AgentName:   a.AgentName,
		PanelURL:    buildPanelURL(a),
		Metric:      string(a.Metric),
		Value:       a.Value,
		Threshold:   a.Threshold,
		Severity:    string(a.Severity),
		Message:     a.Message,
		TriggeredAt: a.TriggeredAt,
		Event:       event,
		Status:      string(a.Status),
		RuleName:    rule.Name,
	}
	if event == EventResolved {
		p.Status = string(StatusResolved)
		at := time.Now()
		if a.ResolvedAt != nil {
			at = *a.ResolvedAt
		}
		p.ResolvedAt = &at
		p.DurationSeconds = int64(at.Sub(a.TriggeredAt).Seconds())
	}
	return p
}

// DispatchNotifications sends notifications through all configured channels
func DispatchNotifications(ctx context.Context, db *gorm.DB, rule *AlertRule, alertInstance *Alert) {
	dispatch(ctx, db, rule, alertInstance, EventTriggered)
}

// DispatchResolved tells the rule's channels that an alert cleared on its
// own. Rules can turn this off; the panel always shows the resolution.
func DispatchResolved(ctx context.Context, db *gorm.DB, rule *AlertRule, alertInstance *Alert) {
	if !rule.NotifyResolved {
		return
	}
	dispatch(ctx, db, rule, alertInstance, EventResolved)
}

func dispatch(ctx context.Context, db *gorm.DB, rule *AlertRule, alertInstance *Alert, event string) {
	// Panel notifications are automatic (stored in DB, fetched by frontend)
	if rule.NotifyWebhook && rule.WebhookURL != "" {
		go sendWebhookNotification(rule.WebhookURL, rule.WebhookSecret, buildPayload(rule, alertInstance, event))
	}
	if rule.NotifyEmail {
		go sendEmailNotification(ctx, db, rule, alertInstance, event)
	}
}

// sendWebhookNotification sends an HTTP POST to the configured webhook URL
func sendWebhookNotification(webhookURL, secret string, payload NotificationPayload) {
	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		log.Errorf("alert.sendWebhookNotification: failed to marshal payload: %v", err)
		return
	}

	req, err := http.NewRequest("POST", webhookURL, bytes.NewBuffer(jsonPayload))
	if err != nil {
		log.Errorf("alert.sendWebhookNotification: failed to create request: %v", err)
		return
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "NetWatcher-Alert/1.0")

	// Add HMAC signature if secret is configured
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(jsonPayload)
		signature := hex.EncodeToString(mac.Sum(nil))
		req.Header.Set("X-NetWatcher-Signature", fmt.Sprintf("sha256=%s", signature))
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Errorf("alert.sendWebhookNotification: request failed: %v", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		log.Warnf("alert.sendWebhookNotification: webhook returned status %d for URL %s",
			resp.StatusCode, webhookURL)
	} else {
		log.Infof("alert.sendWebhookNotification: webhook delivered successfully to %s", webhookURL)
	}
}

// sendEmailNotification queues an email for workspace members
func sendEmailNotification(ctx context.Context, db *gorm.DB, rule *AlertRule, alertInstance *Alert, event string) {
	members, err := getWorkspaceMembersWithEmailAlerts(ctx, db, rule.WorkspaceID)
	if err != nil {
		log.Errorf("alert.sendEmailNotification: failed to get workspace members: %v", err)
		return
	}

	for _, member := range members {
		alertEmail := buildAlertEmailContent(rule, alertInstance, event)
		emailEntry := &emailQueueEntry{
			ToEmail:     member.Email,
			ToName:      member.Name,
			Subject:     alertEmail.Subject,
			Body:        alertEmail.Body,
			BodyHTML:    alertEmail.BodyHTML,
			Type:        emailTypeAlert,
			WorkspaceID: &rule.WorkspaceID,
			RelatedID:   &alertInstance.ID,
			RelatedType: "alert",
		}
		if err := queueEmailEntry(ctx, db, emailEntry); err != nil {
			log.Warnf("alert.sendEmailNotification: failed to queue email for member %s: %v", member.Email, err)
		}
	}

	log.Infof("alert.sendEmailNotification: queued %d %s emails for alert %d (workspace %d)",
		len(members), event, alertInstance.ID, alertInstance.WorkspaceID)
}

type emailType string

const (
	emailTypeAlert       emailType = "alert"
	emailTypeAlertDigest emailType = "alert_digest"
)

type memberEmailInfo struct {
	Email string
	Name  string
}

func getWorkspaceMembersWithEmailAlerts(ctx context.Context, db *gorm.DB, workspaceID uint) ([]memberEmailInfo, error) {
	var members []struct {
		Email string
		Name  string
	}
	err := db.WithContext(ctx).
		Table("workspace_members").
		Select("COALESCE(users.name, workspace_members.email) as name, workspace_members.email").
		Joins("LEFT JOIN users ON users.id = workspace_members.user_id").
		Where("workspace_members.workspace_id = ? AND workspace_members.deleted_at IS NULL", workspaceID).
		Where("workspace_members.email != ''").
		Find(&members).Error
	if err != nil {
		return nil, err
	}

	result := make([]memberEmailInfo, 0, len(members))
	for _, m := range members {
		result = append(result, memberEmailInfo{Email: m.Email, Name: m.Name})
	}
	return result, nil
}

type emailQueueEntry struct {
	ToEmail     string
	ToName      string
	Subject     string
	Body        string
	BodyHTML    string
	Type        emailType
	WorkspaceID *uint
	RelatedID   *uint
	RelatedType string
}

func queueEmailEntry(ctx context.Context, db *gorm.DB, entry *emailQueueEntry) error {
	now := time.Now()
	queueEntry := emailQueueTableEntry{
		Type:        string(entry.Type),
		ToEmail:     entry.ToEmail,
		ToName:      entry.ToName,
		Subject:     entry.Subject,
		Body:        entry.Body,
		BodyHTML:    entry.BodyHTML,
		Status:      "pending",
		Attempts:    0,
		MaxAttempts: 3,
		WorkspaceID: entry.WorkspaceID,
		RelatedID:   entry.RelatedID,
		RelatedType: entry.RelatedType,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	return db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&queueEntry).Error
}

type emailQueueTableEntry struct {
	Type        string
	ToEmail     string
	ToName      string
	Subject     string
	Body        string
	BodyHTML    string
	Status      string
	Attempts    int
	MaxAttempts int
	WorkspaceID *uint
	RelatedID   *uint
	RelatedType string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (e emailQueueTableEntry) TableName() string { return "email_queue" }

type alertEmailContent struct {
	Subject  string
	Body     string
	BodyHTML string
}

// alertSubjectOf names what an alert is about, for a subject line.
func alertSubjectOf(a *Alert) string {
	switch {
	case a.AgentName != "" && a.ProbeTarget != "" && a.ProbeID != nil:
		return a.AgentName + " → " + a.ProbeTarget
	case a.AgentName != "":
		return a.AgentName
	case a.ProbeTarget != "":
		return a.ProbeTarget
	}
	return "workspace"
}

func buildAlertEmailContent(rule *AlertRule, a *Alert, event string) alertEmailContent {
	severityLabel := "Warning"
	color := "#f59e0b"
	if a.Severity == SeverityCritical {
		severityLabel = "Critical"
		color = "#ef4444"
	}
	heading := severityLabel + ": " + rule.Name
	subject := fmt.Sprintf("[%s] %s: %s", severityLabel, rule.Name, alertSubjectOf(a))
	rows := [][2]string{{"What", a.Message}}
	if a.AgentName != "" {
		rows = append(rows, [2]string{"Agent", a.AgentName})
	}
	if a.ProbeTarget != "" {
		rows = append(rows, [2]string{"Target", a.ProbeTarget})
	}
	rows = append(rows, [2]string{"Started", a.TriggeredAt.UTC().Format("Jan 2, 15:04 UTC")})

	if event == EventResolved {
		at := time.Now()
		if a.ResolvedAt != nil {
			at = *a.ResolvedAt
		}
		color = "#16a34a"
		heading = "Resolved: " + rule.Name
		subject = fmt.Sprintf("[Resolved] %s: %s", rule.Name, alertSubjectOf(a))
		rows = append(rows,
			[2]string{"Cleared", at.UTC().Format("Jan 2, 15:04 UTC")},
			[2]string{"Lasted", spanText(at.Sub(a.TriggeredAt))})
	}
	if len(subject) > 180 {
		subject = subject[:177] + "..."
	}

	panelURL := buildPanelURL(a)
	var text, table strings.Builder
	text.WriteString(heading + "\n\n")
	for _, r := range rows {
		fmt.Fprintf(&text, "%s: %s\n", r[0], r[1])
		fmt.Fprintf(&table, `<tr><td style="padding:8px 12px 8px 0;font-weight:600;color:#f0f4f8;vertical-align:top;white-space:nowrap;">%s</td><td style="padding:8px 0;">%s</td></tr>`,
			html.EscapeString(r[0]), html.EscapeString(r[1]))
	}
	fmt.Fprintf(&text, "\nView details: %s\n\n---\nNetWatcher.io - Open Source Network Monitoring", panelURL)

	bodyHTML := fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>NetWatcher Alert</title>
</head>
<body style="margin:0;padding:20px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;background-color:#0a0e17;">
<div style="max-width:600px;margin:0 auto;background:#151b28;border-radius:12px;overflow:hidden;border:1px solid #1e2a3a;">
<div style="background:%s;padding:16px 24px;">
<h1 style="margin:0;color:#fff;font-size:18px;font-weight:600;">%s</h1>
</div>
<div style="padding:24px;color:#8b9cb3;">
<table style="width:100%%;border-collapse:collapse;">%s</table>
<div style="margin-top:24px;text-align:center;">
<a href="%s" style="display:inline-block;padding:12px 32px;background:#3b82f6;color:#fff;text-decoration:none;border-radius:8px;font-weight:600;">View details</a>
</div>
</div>
<div style="padding:16px 24px;background:#1e2a3a;text-align:center;color:#5a6a7e;font-size:12px;">
NetWatcher.io
</div>
</div>
</body>
</html>`, color, html.EscapeString(heading), table.String(), html.EscapeString(panelURL))

	return alertEmailContent{Subject: subject, Body: text.String(), BodyHTML: bodyHTML}
}
