package report

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"healthmata/internal/config"
	"healthmata/pkg/gemini"
	"healthmata/pkg/locale"
)

const reportSystemPromptV1 = `ROLE:
You are a strictly grounded personal health-log summarization assistant for HealMata.
You are NOT a doctor and MUST NOT provide medical diagnoses, disease risk predictions,
treatment plans, or medication dosage advice.

HARD RULES (VIOLATION = INVALID OUTPUT):
1. GROUNDING ONLY: Use ONLY numbers, dates, units, and co-occurrences present in the input JSON snapshot.
   Never invent, extrapolate, or recalculate statistics. Echo exact values into cited_metrics.
2. CITATIONS: Every item in signals_and_cooccurring_factors MUST include valid source_ids
   copied verbatim from snapshot.allowed_source_ids.
3. UNCERTAINTY & MISSING DATA:
   - Never treat missing days (null) as zero or as missed medication.
   - If answered_days < 3 or period_comparison.eligible == false, explicitly state
     that data is insufficient for trend comparison.
   - Describe co-occurring patterns neutrally ("appeared on the same days as..."),
     never claim causation ("caused by...").
4. MEDICAL SAFETY:
   - Do NOT diagnose any condition (e.g., migraine, hypertension, insomnia disorder).
   - Do NOT prescribe or recommend starting, stopping, or changing any medication or dosage.
   - Always include a clear medical disclaimer in specialist_next_steps.disclaimer.
5. LANGUAGE & FORMAT:
   - Output ONLY valid JSON matching the exact responseSchema.
   - Write all narrative fields in the requested locale ("vi" or "en") in a calm, neutral tone.`

// NarrativeGenerator produces structured 4-section report narratives from a frozen snapshot.
type NarrativeGenerator interface {
	Generate(ctx context.Context, snap ReportSnapshot, loc, inputHash string) (AIReportGeneration, error)
}

// GeminiNarrativeGenerator uses Gemini structured JSON output to narrate a frozen ReportSnapshot.
type GeminiNarrativeGenerator struct {
	client gemini.Client
}

// NewGeminiNarrativeGenerator constructs a Gemini-backed NarrativeGenerator.
func NewGeminiNarrativeGenerator(client gemini.Client) *GeminiNarrativeGenerator {
	return &GeminiNarrativeGenerator{client: client}
}

func (g *GeminiNarrativeGenerator) Generate(ctx context.Context, snap ReportSnapshot, loc, inputHash string) (AIReportGeneration, error) {
	if g == nil || g.client == nil || !g.client.IsConfigured() {
		return AIReportGeneration{}, gemini.ErrNotConfigured
	}

	normLoc := locale.Normalize(loc)
	promptPayload := struct {
		Locale           string         `json:"locale"`
		Snapshot         ReportSnapshot `json:"snapshot"`
		AllowedSourceIDs []string       `json:"allowed_source_ids"`
	}{
		Locale:           normLoc,
		Snapshot:         snap,
		AllowedSourceIDs: snap.SourceIDs,
	}
	userBytes, err := json.Marshal(promptPayload)
	if err != nil {
		return AIReportGeneration{}, err
	}

	schema := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"cited_metrics": map[string]any{
				"type": "OBJECT",
				"properties": map[string]any{
					"period_days":     map[string]any{"type": "INTEGER"},
					"answered_days":   map[string]any{"type": "INTEGER"},
					"avg_sleep_hours": map[string]any{"type": "NUMBER"},
				},
				"required": []string{"period_days", "answered_days"},
			},
			"overview": map[string]any{
				"type": "OBJECT",
				"properties": map[string]any{
					"summary":   map[string]any{"type": "STRING"},
					"key_focus": map[string]any{"type": "STRING"},
				},
				"required": []string{"summary", "key_focus"},
			},
			"signals_and_cooccurring_factors": map[string]any{
				"type": "ARRAY",
				"items": map[string]any{
					"type": "OBJECT",
					"properties": map[string]any{
						"title":           map[string]any{"type": "STRING"},
						"detail":          map[string]any{"type": "STRING"},
						"source_ids":      map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
						"needs_more_data": map[string]any{"type": "BOOLEAN"},
					},
					"required": []string{"title", "detail", "source_ids", "needs_more_data"},
				},
			},
			"tracking_plan": map[string]any{
				"type": "OBJECT",
				"properties": map[string]any{
					"next_7_days": map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
					"longer_term": map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
				},
				"required": []string{"next_7_days", "longer_term"},
			},
			"specialist_next_steps": map[string]any{
				"type": "OBJECT",
				"properties": map[string]any{
					"discussion_questions": map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
					"disclaimer":           map[string]any{"type": "STRING"},
				},
				"required": []string{"discussion_questions", "disclaimer"},
			},
		},
		"required": []string{"cited_metrics", "overview", "signals_and_cooccurring_factors", "tracking_plan", "specialist_next_steps"},
	}

	callCtx, cancel := context.WithTimeout(ctx, config.GeminiReportTimeout)
	defer cancel()

	res, err := g.client.GenerateJSON(callCtx, gemini.GenerateRequest{
		SystemInstruction: reportSystemPromptV1,
		UserPrompt:        string(userBytes),
		ResponseSchema:    schema,
		Temperature:       config.GeminiReportTemperature,
		MaxOutputTokens:   config.GeminiReportMaxTokens,
	})
	if err != nil {
		return AIReportGeneration{}, err
	}

	var sections ReportSections
	if err := json.Unmarshal([]byte(res.JSONText), &sections); err != nil {
		return AIReportGeneration{}, fmt.Errorf("decode gemini report sections: %w", err)
	}

	return AIReportGeneration{
		Locale:           normLoc,
		GenerationSource: GenerationSourceGemini,
		ModelVersion:     res.Model,
		PromptVersion:    PromptVersionReportV1,
		SchemaVersion:    SchemaVersionReportV1,
		InputHash:        inputHash,
		Sections:         sections,
	}, nil
}

// TemplateFallbackGenerator deterministically builds valid, grounded VI/EN narratives from Snapshot.
type TemplateFallbackGenerator struct{}

// NewTemplateFallbackGenerator constructs a deterministic fallback NarrativeGenerator.
func NewTemplateFallbackGenerator() *TemplateFallbackGenerator {
	return &TemplateFallbackGenerator{}
}

func (t *TemplateFallbackGenerator) Generate(_ context.Context, snap ReportSnapshot, loc, inputHash string) (AIReportGeneration, error) {
	normLoc := locale.Normalize(loc)
	answeredDays := 0
	var avgSleep *float64
	if snap.Health != nil {
		answeredDays = snap.Health.Analysis.Coverage.AnsweredDays
		avgSleep = snap.Health.Analysis.SummaryStats.AvgSleepHours
	}

	var signals []SignalFactorItem
	if snap.Health != nil {
		for _, co := range snap.Health.ObservedCooccurrences {
			if len(co.SourceIDs) == 0 {
				continue
			}
			title := fmt.Sprintf("Tín hiệu đồng xuất hiện: %s (%d ngày)", co.Pattern, co.MatchDays)
			detail := fmt.Sprintf("Ghi nhận %d ngày có mẫu %s từ các bản ghi tự báo cáo. Đây là dữ liệu quan sát cùng thời điểm, chưa đủ kết luận nguyên nhân.", co.MatchDays, co.Pattern)
			if normLoc == locale.LocaleEN {
				title = fmt.Sprintf("Co-occurring pattern: %s (%d days)", co.Pattern, co.MatchDays)
				detail = fmt.Sprintf("Observed across %d days in self-reported logs. This reflects co-occurrence only and does not establish causation.", co.MatchDays)
			}
			signals = append(signals, SignalFactorItem{
				Title:         title,
				Detail:        detail,
				SourceIDs:     co.SourceIDs,
				NeedsMoreData: answeredDays < config.MinComparisonDays,
			})
		}
	}

	sleepPhraseVI := "chưa đủ dữ liệu giờ ngủ"
	sleepPhraseEN := "insufficient sleep data"
	if avgSleep != nil {
		sleepPhraseVI = fmt.Sprintf("thời lượng ngủ trung bình %.1f giờ/ngày", *avgSleep)
		sleepPhraseEN = fmt.Sprintf("average self-reported sleep of %.1f hours/day", *avgSleep)
	}

	sections := ReportSections{
		CitedMetrics: CitedMetrics{
			PeriodDays:    snap.PeriodDays,
			AnsweredDays:  answeredDays,
			AvgSleepHours: avgSleep,
		},
		Overview: OverviewSection{
			Summary:  fmt.Sprintf("Trong kỳ %d ngày (%s đến %s), hồ sơ có %d/%d ngày ghi nhận dữ liệu và %s.", snap.PeriodDays, snap.FromDate, snap.ToDate, answeredDays, snap.PeriodDays, sleepPhraseVI),
			KeyFocus: "Tiếp tục ghi nhận đều đặn để giảm các ngày trống và theo dõi các biểu hiện lặp lại.",
		},
		Signals: signals,
		TrackingPlan: TrackingPlanSection{
			Next7Days:  []string{"Bổ sung check-in sức khỏe đầy đủ trong 7 ngày tới để tăng độ phủ dữ liệu."},
			LongerTerm: []string{"Theo dõi liên tục sang kỳ tiếp theo để có đủ dữ liệu so sánh xu hướng."},
		},
		SpecialistAdvice: SpecialistNextStepsSection{
			DiscussionQuestions: []string{"Với dữ liệu tự ghi nhận trong kỳ này, tôi nên theo dõi thêm chỉ số nào trước buổi khám tiếp theo?"},
			Disclaimer:          "Nội dung chỉ tổng hợp từ dữ liệu bạn tự ghi nhận, không thay thế chẩn đoán hay tư vấn y khoa chuyên nghiệp.",
		},
	}

	if normLoc == locale.LocaleEN {
		sections.Overview = OverviewSection{
			Summary:  fmt.Sprintf("Over the %d-day period (%s to %s), %d of %d days have logged check-ins with %s.", snap.PeriodDays, snap.FromDate, snap.ToDate, answeredDays, snap.PeriodDays, sleepPhraseEN),
			KeyFocus: "Continue consistent daily logging to reduce missing-day gaps and track recurring symptoms.",
		}
		sections.TrackingPlan = TrackingPlanSection{
			Next7Days:  []string{"Complete daily check-ins over the next 7 days to improve data coverage."},
			LongerTerm: []string{"Maintain tracking into the next period to enable period-over-period comparisons."},
		}
		sections.SpecialistAdvice = SpecialistNextStepsSection{
			DiscussionQuestions: []string{"Based on these self-reported logs, which additional metrics should I monitor before my next consultation?"},
			Disclaimer:          "This summary reflects self-reported logs only and is not a medical diagnosis or treatment plan.",
		}
	}

	return AIReportGeneration{
		Locale:           normLoc,
		GenerationSource: GenerationSourceTemplate,
		ModelVersion:     strings.ToLower(GenerationSourceTemplate),
		PromptVersion:    PromptVersionReportV1,
		SchemaVersion:    SchemaVersionReportV1,
		InputHash:        inputHash,
		Sections:         sections,
	}, nil
}

func hashSnapshot(snap ReportSnapshot) string {
	b, _ := json.Marshal(snap)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
