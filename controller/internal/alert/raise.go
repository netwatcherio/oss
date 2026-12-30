package alert

import (
	"context"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// openStatuses are the states in which an alert still stands for a problem
// that has not ended. An acknowledged alert is open: someone has seen it, the
// condition has not cleared. Treating only "active" as open made every
// acknowledged alert fire again and never resolve on its own.
var openStatuses = []Status{StatusActive, StatusAcknowledged}

// Finding is one thing a timer-driven rule found wrong: a silent path, an
// offline agent, an analysis incident. Subject identifies it across runs.
type Finding struct {
	Subject string
	Value   float64
	Message string
	Context AlertContext
}

// SyncFindings makes a rule's open alerts match what is wrong now: it opens
// an alert for each finding that has none, and resolves open alerts whose
// subject is no longer found. Subjects in keep stay open without a finding,
// for cases where the evidence has aged out but nothing says the problem ended.
//
// Maintenance windows and the rule's cooldown hold back new alerts only;
// resolving always goes ahead.
func SyncFindings(ctx context.Context, db *gorm.DB, rule *AlertRule, findings []Finding, keep map[string]bool) (opened, resolved int) {
	var open []Alert
	if err := db.WithContext(ctx).
		Where("alert_rule_id = ? AND status IN ?", rule.ID, openStatuses).
		Find(&open).Error; err != nil {
		log.Warnf("alert.SyncFindings: rule %d: %v", rule.ID, err)
		return 0, 0
	}
	openBySubject := make(map[string]bool, len(open))
	for _, a := range open {
		openBySubject[a.SubjectKey] = true
	}

	found := make(map[string]bool, len(findings))
	muted := isInMaintenanceWindow(ctx, db, rule)
	for i := range findings {
		f := &findings[i]
		found[f.Subject] = true
		if openBySubject[f.Subject] || muted || subjectInCooldown(ctx, db, rule, f.Subject) {
			continue
		}
		actx := f.Context
		actx.SubjectKey = f.Subject
		created, err := CreateAlert(ctx, db, rule, f.Value, f.Message, &actx)
		if err != nil {
			log.Errorf("alert.SyncFindings: rule %d subject %s: %v", rule.ID, f.Subject, err)
			continue
		}
		openBySubject[f.Subject] = true
		opened++
		go DispatchNotifications(context.WithoutCancel(ctx), db, rule, created)
		log.Infof("Alert triggered: rule=%d subject=%s metric=%s: %s", rule.ID, f.Subject, rule.Metric, f.Message)
	}

	for i, a := range open {
		if found[a.SubjectKey] || keep[a.SubjectKey] {
			continue
		}
		if !resolveAndNotify(ctx, db, rule, &open[i]) {
			continue
		}
		resolved++
		log.Infof("Alert auto-resolved: id=%d rule=%d subject=%s", a.ID, rule.ID, a.SubjectKey)
	}
	return opened, resolved
}

// subjectInCooldown reports whether this rule already raised an alert for the
// subject inside its cooldown, so a condition that flaps does not notify on
// every flap.
func subjectInCooldown(ctx context.Context, db *gorm.DB, rule *AlertRule, subject string) bool {
	if rule.CooldownMinutes <= 0 {
		return false
	}
	cutoff := time.Now().Add(-time.Duration(rule.CooldownMinutes) * time.Minute)
	var n int64
	db.WithContext(ctx).Model(&Alert{}).
		Where("alert_rule_id = ? AND subject_key = ? AND triggered_at > ?", rule.ID, subject, cutoff).
		Count(&n)
	return n > 0
}

// resolveAndNotify closes an alert because its condition cleared, and tells
// the rule's channels. It reports whether the alert was closed by this call:
// a second caller racing on the same alert closes nothing and sends nothing.
func resolveAndNotify(ctx context.Context, db *gorm.DB, rule *AlertRule, a *Alert) bool {
	if err := ResolveAlert(ctx, db, a.ID); err != nil {
		if err != ErrNotFound {
			log.Warnf("alert: resolving alert %d: %v", a.ID, err)
		}
		return false
	}
	now := time.Now()
	a.Status = StatusResolved
	a.ResolvedAt = &now
	DispatchResolved(context.WithoutCancel(ctx), db, rule, a)
	return true
}
