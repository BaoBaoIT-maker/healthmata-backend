package report

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"

	"healthmata/internal/health"
	"healthmata/pkg/locale"
)

type htmlReportData struct {
	Lang             string
	Title            string
	ReportID         string
	PeriodLabel      string
	DateRange        string
	Timezone         string
	GenerationSource string
	ModelVersion     string
	PromptVersion    string
	SchemaVersion    string
	CoverageText     string
	AvgSleepText     string
	TrackingScore    string
	ScoreNote        string
	Overview         OverviewSection
	Signals          []SignalFactorItem
	TrackingPlan     TrackingPlanSection
	SpecialistAdvice SpecialistNextStepsSection
	Medication       *MedicationSnapshotData
	SleepChartSVG    template.HTML
	DailyRows        []htmlDailyRow
	Labels           map[string]string
}

type htmlDailyRow struct {
	Date     string
	Sleep    string
	Feeling  string
	Stress   string
	Symptom  string
}

var reportHTMLTemplate = template.Must(template.New("healmata_report").Parse(`<!doctype html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title>
<style>
  @page { size: A4; margin: 16mm; }
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Arial, sans-serif; color: #1f3d35; max-width: 780px; margin: 0 auto; padding: 20px; line-height: 1.55; background: #fff; }
  h1, h2, h3 { color: #0b5d4e; margin-top: 0; }
  .header { border-bottom: 2px solid #128775; padding-bottom: 12px; margin-bottom: 16px; }
  .meta { font-size: 13px; color: #4d6b62; }
  .card { border: 1px solid #d5e6df; border-radius: 12px; padding: 16px; margin: 14px 0; page-break-inside: avoid; }
  .kpis { display: grid; grid-template-columns: repeat(3, 1fr); gap: 10px; }
  .kpi { background: #f4faf7; border-radius: 8px; padding: 10px; }
  .kpi small { display: block; color: #527369; font-size: 12px; }
  .kpi strong { font-size: 18px; color: #086c5d; }
  .note { background: #f8fbf9; border-left: 3px solid #128775; padding: 8px 12px; font-size: 13px; color: #45635a; margin-top: 8px; }
  .disclaimer { background: #fff8eb; border-left: 3px solid #b57c00; padding: 10px 12px; font-size: 13px; color: #5c4300; }
  table { width: 100%; border-collapse: collapse; font-size: 13px; margin-top: 8px; }
  th, td { border-bottom: 1px solid #e4efe9; padding: 6px 8px; text-align: left; }
  th { background: #f4faf7; color: #0b5d4e; }
  svg { width: 100%; max-height: 200px; }
</style>
</head>
<body>
  <div class="header">
    <h1>{{.Title}}</h1>
    <div class="meta">ID: {{.ReportID}} &middot; {{.PeriodLabel}} ({{.DateRange}}) &middot; {{.Timezone}}</div>
  </div>

  <div class="card">
    <h2>{{index .Labels "overview"}}</h2>
    <p>{{.Overview.Summary}}</p>
    <div class="note"><strong>{{index .Labels "focus"}}:</strong> {{.Overview.KeyFocus}}</div>
  </div>

  <div class="card">
    <h2>{{index .Labels "metrics"}}</h2>
    <div class="kpis">
      <div class="kpi"><small>{{index .Labels "coverage"}}</small><strong>{{.CoverageText}}</strong></div>
      <div class="kpi"><small>{{index .Labels "avg_sleep"}}</small><strong>{{.AvgSleepText}}</strong></div>
      <div class="kpi"><small>{{index .Labels "score"}}</small><strong>{{.TrackingScore}}</strong></div>
    </div>
    <div class="note">{{.ScoreNote}}</div>
    {{if .SleepChartSVG}}<h3>{{index .Labels "sleep_chart"}}</h3>{{.SleepChartSVG}}{{end}}
  </div>

  {{if .Medication}}
  <div class="card">
    <h2>{{index .Labels "medication"}}</h2>
    <p>{{index .Labels "med_summary"}}: {{.Medication.SchedulesCount}} &middot; {{index .Labels "taken"}}: {{.Medication.TakenCount}} / {{.Medication.TotalOccurrences}} &middot; {{index .Labels "skipped"}}: {{.Medication.SkippedCount}}</p>
  </div>
  {{end}}

  <div class="card">
    <h2>{{index .Labels "signals"}}</h2>
    {{range .Signals}}
      <p><strong>{{.Title}}</strong><br>{{.Detail}}<br><span class="meta">Sources: {{range $i, $id := .SourceIDs}}{{if $i}}, {{end}}{{$id}}{{end}}</span></p>
    {{end}}
  </div>

  <div class="card">
    <h2>{{index .Labels "plan"}}</h2>
    <ul>{{range .TrackingPlan.Next7Days}}<li>{{.}}</li>{{end}}</ul>
    <ul>{{range .TrackingPlan.LongerTerm}}<li>{{.}}</li>{{end}}</ul>
  </div>

  <div class="card">
    <h2>{{index .Labels "specialist"}}</h2>
    <ul>{{range .SpecialistAdvice.DiscussionQuestions}}<li>{{.}}</li>{{end}}</ul>
    <div class="disclaimer">{{.SpecialistAdvice.Disclaimer}}</div>
  </div>

  <div class="card">
    <h2>{{index .Labels "sources"}}</h2>
    <div class="meta">Source: {{.GenerationSource}} | Model: {{.ModelVersion}} | Prompt: {{.PromptVersion}} | Schema: {{.SchemaVersion}}</div>
    <table>
      <thead><tr><th>{{index .Labels "date"}}</th><th>{{index .Labels "sleep"}}</th><th>{{index .Labels "feeling"}}</th><th>{{index .Labels "stress"}}</th><th>{{index .Labels "symptom"}}</th></tr></thead>
      <tbody>
      {{range .DailyRows}}
        <tr><td>{{.Date}}</td><td>{{.Sleep}}</td><td>{{.Feeling}}</td><td>{{.Stress}}</td><td>{{.Symptom}}</td></tr>
      {{end}}
      </tbody>
    </table>
  </div>
</body>
</html>`))

func buildSleepSVG(points []health.AnalysisDailyPoint) template.HTML {
	type pt struct {
		idx int
		val float64
	}
	var valid []pt
	for i, p := range points {
		if p.SleepHours != nil {
			valid = append(valid, pt{idx: i, val: *p.SleepHours})
		}
	}
	if len(valid) == 0 {
		return ""
	}
	totalDays := len(points)
	if totalDays < 2 {
		totalDays = 2
	}
	xFor := func(i int) float64 { return 40 + 520*float64(i)/float64(totalDays-1) }
	yFor := func(v float64) float64 { return 140 - (v/10.0)*110 }

	var path strings.Builder
	var dots strings.Builder
	for i, p := range valid {
		x, y := xFor(p.idx), yFor(p.val)
		if i > 0 && p.idx == valid[i-1].idx+1 {
			fmt.Fprintf(&path, " L%.1f %.1f", x, y)
		} else {
			fmt.Fprintf(&path, " M%.1f %.1f", x, y)
		}
		fmt.Fprintf(&dots, `<circle cx="%.1f" cy="%.1f" r="3.5" fill="#128775"/>`, x, y)
	}
	svg := fmt.Sprintf(
		`<svg viewBox="0 0 600 170" role="img" aria-label="Sleep hours trend"><path d="M40 30H560M40 85H560M40 140H560" stroke="#dce8e2"/><text x="8" y="34" font-size="11">10h</text><text x="8" y="89" font-size="11">5h</text><text x="8" y="144" font-size="11">0h</text><path d="%s" fill="none" stroke="#128775" stroke-width="2.2"/>%s</svg>`,
		strings.TrimSpace(path.String()), dots.String(),
	)
	return template.HTML(svg) // #nosec G203 -- SVG generated strictly from numeric coordinates
}

// RenderReportHTML renders a self-contained printable A4 HTML report using Go html/template (XSS safe).
func RenderReportHTML(job ReportJob, gen AIReportGeneration) (string, error) {
	normLoc := locale.Normalize(gen.Locale)
	labels := map[string]string{
		"overview":    "Tổng quan & điểm đáng chú ý",
		"focus":       "Trọng tâm theo dõi",
		"metrics":     "Chỉ số & biểu đồ trong kỳ",
		"coverage":    "Độ phủ dữ liệu",
		"avg_sleep":   "Ngủ trung bình",
		"score":       "Điểm theo dõi mẫu",
		"sleep_chart": "Xu hướng giờ ngủ tự báo",
		"medication":  "Tóm tắt lịch thuốc",
		"med_summary": "Số lịch thuốc hoạt động",
		"taken":       "Đã uống",
		"skipped":     "Bỏ qua",
		"signals":     "Tín hiệu & yếu tố liên quan",
		"plan":        "Kế hoạch theo dõi",
		"specialist":  "Trao đổi cùng chuyên gia",
		"sources":     "Nguồn & cách tổng hợp",
		"date":        "Ngày",
		"sleep":       "Giờ ngủ",
		"feeling":     "Cảm nhận",
		"stress":      "Căng thẳng",
		"symptom":     "Biểu hiện",
	}
	title := fmt.Sprintf("Báo cáo Sức khỏe HealMata (%d ngày)", job.PeriodDays)
	periodLabel := fmt.Sprintf("%d ngày", job.PeriodDays)
	scoreNote := "Điểm theo dõi mẫu phục vụ quan sát thói quen, không phải chẩn đoán y khoa."
	if normLoc == locale.LocaleEN {
		title = fmt.Sprintf("HealMata Health Report (%d days)", job.PeriodDays)
		periodLabel = fmt.Sprintf("%d days", job.PeriodDays)
		scoreNote = "Demo tracking score for self-monitoring only, not a clinical diagnosis."
		labels = map[string]string{
			"overview": "Overview & Highlights", "focus": "Key Focus", "metrics": "Metrics & Trends",
			"coverage": "Data Coverage", "avg_sleep": "Avg Sleep", "score": "Tracking Score (Demo)",
			"sleep_chart": "Self-Reported Sleep Trend", "medication": "Medication Summary",
			"med_summary": "Active Schedules", "taken": "Taken", "skipped": "Skipped",
			"signals": "Signals & Co-occurring Factors", "plan": "Tracking Plan",
			"specialist": "Specialist Discussion", "sources": "Sources & Provenance",
			"date": "Date", "sleep": "Sleep (h)", "feeling": "Feeling", "stress": "Stress", "symptom": "Symptom",
		}
	}

	coverageText, avgSleepText, scoreText := "—", "—", "—"
	var dailyRows []htmlDailyRow
	var sleepSVG template.HTML
	if job.Snapshot.Health != nil {
		a := job.Snapshot.Health.Analysis
		coverageText = fmt.Sprintf("%d / %d", a.Coverage.AnsweredDays, a.Coverage.TotalDays)
		if a.SummaryStats.AvgSleepHours != nil {
			avgSleepText = fmt.Sprintf("%.1f h", *a.SummaryStats.AvgSleepHours)
		}
		if a.TrackingScore.Score != nil {
			scoreText = fmt.Sprintf("%d / 100", *a.TrackingScore.Score)
		}
		sleepSVG = buildSleepSVG(a.DailySeries)
		for _, d := range a.DailySeries {
			sVal, fVal, stVal, symVal := "—", "—", "—", "—"
			if d.SleepHours != nil {
				sVal = fmt.Sprintf("%.0f", *d.SleepHours)
			}
			if d.Feeling != nil {
				fVal = fmt.Sprintf("%.0f", *d.Feeling)
			}
			if d.Stress != nil {
				stVal = fmt.Sprintf("%.0f", *d.Stress)
			}
			if d.Symptom != nil {
				symVal = *d.Symptom
			}
			dailyRows = append(dailyRows, htmlDailyRow{Date: d.Date, Sleep: sVal, Feeling: fVal, Stress: stVal, Symptom: symVal})
		}
	}

	var buf bytes.Buffer
	err := reportHTMLTemplate.Execute(&buf, htmlReportData{
		Lang:             normLoc,
		Title:            title,
		ReportID:         job.ID,
		PeriodLabel:      periodLabel,
		DateRange:        fmt.Sprintf("%s -> %s", job.FromDate, job.ToDate),
		Timezone:         job.Timezone,
		GenerationSource: gen.GenerationSource,
		ModelVersion:     gen.ModelVersion,
		PromptVersion:    gen.PromptVersion,
		SchemaVersion:    gen.SchemaVersion,
		CoverageText:     coverageText,
		AvgSleepText:     avgSleepText,
		TrackingScore:    scoreText,
		ScoreNote:        scoreNote,
		Overview:         gen.Sections.Overview,
		Signals:          gen.Sections.Signals,
		TrackingPlan:     gen.Sections.TrackingPlan,
		SpecialistAdvice: gen.Sections.SpecialistAdvice,
		Medication:       job.Snapshot.Medication,
		SleepChartSVG:    sleepSVG,
		DailyRows:        dailyRows,
		Labels:           labels,
	})
	if err != nil {
		return "", err
	}
	return buf.String(), nil
}
