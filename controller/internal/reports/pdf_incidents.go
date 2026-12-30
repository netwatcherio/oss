package reports

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"netwatcher-controller/internal/probe"

	"github.com/jung-kurt/gofpdf"
)

// reportIncidents is what the PDF incidents section draws: the incident
// findings of a report window and the alerts raised in it.
type reportIncidents struct {
	From, To  time.Time
	Incidents []VoiceQualityIssueJSON
	Alerts    []VoiceReportAlertJSON
}

// incidentsOf keeps the findings that are incidents (backed by episodes)
// and worth printing.
func incidentsOf(issues []VoiceQualityIssueJSON) []VoiceQualityIssueJSON {
	var out []VoiceQualityIssueJSON
	for _, i := range issues {
		if len(i.Episodes) > 0 && i.Severity != "info" {
			out = append(out, i)
		}
	}
	return out
}

// pdfSafe makes text printable in the PDF's built-in fonts, which cover
// Western European characters only.
func pdfSafe(pdf *gofpdf.Fpdf) func(string) string {
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	swap := strings.NewReplacer("→", "to", "←", "from", "≥", ">=", "≤", "<=", "\u2011", "-")
	return func(s string) string { return tr(swap.Replace(s)) }
}

type incidentLane struct {
	kind, label string
	rgb         [3]int
}

var incidentLanes = []incidentLane{
	{probe.EpisodeOutage, "No data", [3]int{71, 85, 105}},
	{probe.EpisodeLoss, "Loss", [3]int{220, 53, 69}},
	{probe.EpisodeJitter, "Jitter", [3]int{217, 119, 6}},
	{probe.EpisodeLatency, "Delay", [3]int{37, 99, 235}},
}

func incidentSeverityRGB(sev string) [3]int {
	if sev == "critical" {
		return [3]int{220, 53, 69}
	}
	return [3]int{217, 119, 6}
}

// incidentWhen says when an incident happened and for how long in total.
func incidentWhen(i VoiceQualityIssueJSON, now time.Time) string {
	if len(i.Episodes) == 0 {
		return ""
	}
	const layout = "Jan 2, 15:04"
	var total time.Duration
	for _, e := range i.Episodes {
		end := parseReportTime(e.End)
		if e.Ongoing {
			end = now
		}
		total += end.Sub(parseReportTime(e.Start))
	}
	first := parseReportTime(i.Episodes[0].Start)
	last := i.Episodes[len(i.Episodes)-1]
	lastEnd := parseReportTime(last.End).Format(layout)
	if last.Ongoing {
		lastEnd = "now"
	}
	when := fmt.Sprintf("%s to %s UTC", first.Format(layout), lastEnd)
	if n := len(i.Episodes); n > 1 {
		return fmt.Sprintf("%d times between %s, %s in total", n, when, reportDuration(total))
	}
	return fmt.Sprintf("%s (%s)", when, reportDuration(total))
}

func reportDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under a minute"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()+0.5))
	case d < 48*time.Hour:
		h, m := int(d.Hours()), int(d.Minutes())%60
		if m == 0 {
			return fmt.Sprintf("%d h", h)
		}
		return fmt.Sprintf("%d h %d min", h, m)
	}
	return fmt.Sprintf("%.1f days", d.Hours()/24)
}

// incidentAlertLine says whether anyone was told.
func incidentAlertLine(i VoiceQualityIssueJSON) string {
	switch n := len(i.AlertIDs); {
	case n == 1:
		return "An alert was raised for this."
	case n > 1:
		return fmt.Sprintf("%d alerts were raised for this.", n)
	}
	return i.AlertHint
}

// incidentHeadline is the sentence under the section title.
func incidentHeadline(incidents []VoiceQualityIssueJSON) string {
	var ongoing, unalerted int
	for _, i := range incidents {
		if i.Ongoing {
			ongoing++
		}
		if len(i.AlertIDs) == 0 {
			unalerted++
		}
	}
	n := len(incidents)
	s := fmt.Sprintf("%d incidents", n)
	if n == 1 {
		s = "1 incident"
	}
	switch {
	case ongoing == n && n == 1:
		s += ", still happening"
	case ongoing > 0:
		s += fmt.Sprintf(", %d still happening", ongoing)
	}
	switch {
	case unalerted == 0:
		s += ". Each one raised an alert."
	case unalerted == n:
		s += ". None of them raised an alert."
	default:
		s += fmt.Sprintf(". %d raised no alert.", unalerted)
	}
	return s
}

// maxPrintedIncidents bounds the section; the rest are counted in a line.
const maxPrintedIncidents = 12

// renderIncidents draws the incidents section: what went wrong inside the
// window, when, what was behind it and whether anyone was alerted. The
// window averages in the rest of the report hide all of this.
func renderIncidents(pdf *gofpdf.Fpdf, r reportIncidents) {
	safe := pdfSafe(pdf)
	incidents := incidentsOf(r.Incidents)
	sectionHeader(pdf, "Incidents in This Period")

	if len(incidents) == 0 {
		pdf.SetFont("Arial", "", 10)
		pdf.SetTextColor(22, 120, 60)
		pdf.MultiCell(0, 5, safe("No outages and no stretches of loss, jitter or delay were found in this period."), "", "L", false)
		pdf.SetTextColor(50, 50, 50)
		pdf.Ln(4)
		return
	}

	pdf.SetFont("Arial", "", 10)
	pdf.SetTextColor(50, 50, 50)
	pdf.MultiCell(0, 5, safe(incidentHeadline(incidents)), "", "L", false)
	pdf.Ln(2)

	renderIncidentTimeline(pdf, r, incidents)

	now := r.To
	if now.IsZero() {
		now = time.Now().UTC()
	}
	const indent, bodyW = 3.0, pdfPageW - 2*pdfMargin - 3.0
	// Several incidents often share one cause. Its explanation and advice
	// are printed with the first; the rest name it and point back.
	explained := make(map[string]bool)
	for n, i := range incidents {
		if n == maxPrintedIncidents {
			pdf.SetFont("Arial", "I", 9)
			pdf.SetTextColor(100, 100, 100)
			pdf.Cell(0, 5, fmt.Sprintf("and %d more incidents, listed in the panel's report for this period.", len(incidents)-n))
			pdf.Ln(6)
			break
		}
		ensureRoom(pdf, 30)
		y := pdf.GetY()
		rgb := incidentSeverityRGB(i.Severity)

		// Title, with the severity as a word so it survives a black and
		// white print.
		pdf.SetX(pdfMargin + indent)
		pdf.SetFont("Arial", "B", 10)
		pdf.SetTextColor(30, 41, 59)
		sev := strings.ToUpper(i.Severity)
		if i.Ongoing {
			sev += ", ONGOING"
		}
		pdf.MultiCell(bodyW, 5, safe(fmt.Sprintf("%s  [%s]", i.Title, sev)), "", "L", false)

		line := func(label, text string) {
			if text == "" {
				return
			}
			pdf.SetX(pdfMargin + indent)
			pdf.SetFont("Arial", "B", 9)
			pdf.SetTextColor(71, 85, 105)
			pdf.Cell(14, 4.5, label)
			pdf.SetFont("Arial", "", 9)
			pdf.SetTextColor(50, 50, 50)
			pdf.MultiCell(bodyW-14, 4.5, safe(text), "", "L", false)
		}
		line("When", incidentWhen(i, now))
		cause, repeat := i.SuspectedCause, false
		if i.CauseLabel != "" {
			if repeat = explained[i.Cause]; repeat {
				cause = i.CauseLabel + ", as above."
			} else {
				cause = i.CauseLabel + ". " + cause
			}
			explained[i.Cause] = true
		}
		line("Cause", cause)
		line("Alert", incidentAlertLine(i))
		if len(i.Recommendations) > 0 && !repeat {
			line("Next", i.Recommendations[0])
		}

		// Severity bar down the left edge of the block.
		if pdf.GetY() > y {
			pdf.SetFillColor(rgb[0], rgb[1], rgb[2])
			pdf.Rect(pdfMargin, y+0.6, 1.2, pdf.GetY()-y-1.2, "F")
		}
		pdf.Ln(3)
	}
	pdf.SetTextColor(50, 50, 50)
}

// renderIncidentTimeline draws one lane per kind of incident across the
// report window, so clusters and repeats show at a glance.
func renderIncidentTimeline(pdf *gofpdf.Fpdf, r reportIncidents, incidents []VoiceQualityIssueJSON) {
	span := r.To.Sub(r.From)
	if span <= 0 {
		return
	}
	// Only lanes that have something in them.
	byKind := make(map[string][]VoiceEpisodeJSON)
	for _, i := range incidents {
		byKind[i.Category] = append(byKind[i.Category], i.Episodes...)
	}
	var lanes []incidentLane
	for _, l := range incidentLanes {
		if len(byKind[l.kind]) > 0 {
			lanes = append(lanes, l)
		}
	}
	if len(lanes) == 0 {
		return
	}
	const labelW, laneH, gap = 16.0, 4.0, 1.2
	trackW := pdfPageW - 2*pdfMargin - labelW
	ensureRoom(pdf, float64(len(lanes))*(laneH+gap)+10)
	x0, y := pdfMargin+labelW, pdf.GetY()

	for _, l := range lanes {
		pdf.SetFont("Arial", "", 8)
		pdf.SetTextColor(71, 85, 105)
		pdf.SetXY(pdfMargin, y)
		pdf.Cell(labelW, laneH, l.label)
		pdf.SetFillColor(238, 241, 245)
		pdf.Rect(x0, y, trackW, laneH, "F")
		pdf.SetFillColor(l.rgb[0], l.rgb[1], l.rgb[2])
		eps := byKind[l.kind]
		sort.Slice(eps, func(a, b int) bool { return eps[a].Start < eps[b].Start })
		for _, e := range eps {
			s, en := parseReportTime(e.Start), parseReportTime(e.End)
			if e.Ongoing || en.After(r.To) {
				en = r.To
			}
			if s.Before(r.From) {
				s = r.From
			}
			if !en.After(s) {
				continue
			}
			x := x0 + trackW*float64(s.Sub(r.From))/float64(span)
			w := trackW * float64(en.Sub(s)) / float64(span)
			if w < 0.5 {
				w = 0.5 // a short event must still be visible
			}
			if x+w > x0+trackW {
				w = x0 + trackW - x
			}
			pdf.Rect(x, y, w, laneH, "F")
		}
		y += laneH + gap
	}

	// Axis: the ends of the window and its middle.
	layout := "Jan 2"
	if span <= 48*time.Hour {
		layout = "Jan 2 15:04"
	}
	pdf.SetFont("Arial", "", 7)
	pdf.SetTextColor(120, 120, 120)
	pdf.SetXY(x0, y)
	pdf.CellFormat(trackW/3, 4, r.From.UTC().Format(layout), "", 0, "L", false, 0, "")
	pdf.CellFormat(trackW/3, 4, r.From.Add(span/2).UTC().Format(layout), "", 0, "C", false, 0, "")
	pdf.CellFormat(trackW/3, 4, r.To.UTC().Format(layout)+" UTC", "", 0, "R", false, 0, "")
	pdf.SetY(y + 7)
	pdf.SetTextColor(50, 50, 50)
}
