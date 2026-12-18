package catalog

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"healthmata/internal/config"
	"healthmata/pkg/gemini"
)

const (
	SelectorSourceRule         = "RULE"
	SelectorSourceGemini       = "GEMINI"
	SelectorSourceRuleFallback = "RULE_FALLBACK"

	PromptVersionCheckinSelectorV2 = "checkin-selector-v2"
	StopSelectionToken             = "NONE"
)

const checkinSelectorSystemPrompt = `ROLE:
You are an adaptive health check-in question router for HealMata.
Your ONLY task is to select 0 or more clinically informative follow-up question IDs
from candidate_questions in a single pass based on answered_so_far and recent_7_days.

HARD RULES:
1. ALLOWLIST ONLY: Every ID in selected_question_ids MUST be an exact question_id
   present in candidate_questions. Never invent question IDs, diagnoses, or medical advice.
2. CLINICAL PARSIMONY (CASE-DEPENDENT):
   - Healthy / mild single signal: return [] (0) or 1 high-value question to avoid unnecessary burden.
   - Moderate co-occurring signals: select 1-3 directly relevant questions.
   - Multiple severe signals (e.g., severity >= 4, persistent short sleep <= 5h, high stress >= 4, repeated 7-day symptoms):
     select ALL relevant follow-up IDs from candidate_questions with no artificial cap.
3. OUTPUT FORMAT: Return ONLY valid JSON matching the enforced responseSchema:
   { "selected_question_ids": ["<allowed_id>"], "reason_code": "<SHORT_UPPER_SNAKE_CODE>" }`

// RecentMeasurementSummary holds anonymized recent measurement stats for adaptive triage.
type RecentMeasurementSummary struct {
	MetricType     string   `json:"metric_type"`
	LatestPrimary  float64  `json:"latest_primary"`
	LatestSecondary *float64 `json:"latest_secondary,omitempty"`
	Unit           string   `json:"unit"`
}

// RecentProfileContext supplies zero-PII 7-day context so Gemini prioritizes high-value follow-ups.
type RecentProfileContext struct {
	WindowDays         int                        `json:"window_days"`
	RecentCheckinCount int                        `json:"recent_checkin_count"`
	AvgSleepHours7d    *float64                   `json:"avg_sleep_hours_7d,omitempty"`
	SymptomDays7d      map[string]int             `json:"symptom_days_7d,omitempty"`
	LatestMeasurements []RecentMeasurementSummary `json:"latest_measurements,omitempty"`
}

// SelectionDecision captures the selected follow-ups (single-shot) and audit metadata for session persistence.
type SelectionDecision struct {
	NextQuestion        *QuestionDef
	ReadyForReview      bool
	SelectedAdaptiveIDs []string
	AICompleted         bool
	SelectorSource      string
	ModelVersion        string
	PromptVersion       string
	ReasonCode          string
}

// QuestionSelector determines active questions and selects the next question in a check-in session.
type QuestionSelector interface {
	ActiveQuestions(bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string) []QuestionDef
	PruneInvalidFollowups(bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string) []string
	SelectNext(ctx context.Context, bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string, aiCompleted bool, recent *RecentProfileContext) SelectionDecision
}

// RuleBasedQuestionSelector deterministically routes Core + mandatory follow-ups + priority-ordered adaptive follow-ups.
type RuleBasedQuestionSelector struct{}

// NewRuleBasedQuestionSelector constructs a deterministic QuestionSelector.
func NewRuleBasedQuestionSelector() QuestionSelector {
	return &RuleBasedQuestionSelector{}
}

func activeQuestionsCommon(bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string) []QuestionDef {
	if bank == nil {
		return nil
	}
	selectedSet := make(map[string]bool, len(aiSelectedIDs))
	for _, id := range aiSelectedIDs {
		selectedSet[id] = true
	}

	out := make([]QuestionDef, 0, len(bank.Questions))
	for _, q := range bank.Questions {
		switch q.Tier {
		case TierCore:
			out = append(out, q)
		case TierMandatoryFollowup:
			if EvaluateTriggerRule(q.TriggerRule, answered) {
				out = append(out, q)
			}
		case TierAdaptiveFollowup:
			if selectedSet[q.ID] && EvaluateTriggerRule(q.TriggerRule, answered) {
				out = append(out, q)
			}
		}
	}
	return out
}

func pruneInvalidFollowupsCommon(bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string) []string {
	if bank == nil || len(aiSelectedIDs) == 0 {
		return nil
	}
	valid := make([]string, 0, len(aiSelectedIDs))
	for _, id := range aiSelectedIDs {
		q, ok := bank.FindQuestion(id)
		if !ok {
			continue
		}
		if q.Tier == TierAdaptiveFollowup && EvaluateTriggerRule(q.TriggerRule, answered) {
			valid = append(valid, id)
		}
	}
	return valid
}

func firstUnansweredAnchor(active []QuestionDef, answered map[string]AnsweredState) *QuestionDef {
	for i := range active {
		if _, exists := answered[active[i].ID]; !exists {
			q := active[i]
			return &q
		}
	}
	return nil
}

func eligibleAdaptiveCandidates(bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string) []QuestionDef {
	if bank == nil {
		return nil
	}

	selectedSet := make(map[string]bool, len(aiSelectedIDs))
	for _, id := range aiSelectedIDs {
		selectedSet[id] = true
	}
	var candidates []QuestionDef
	for _, q := range bank.Questions {
		if q.Tier != TierAdaptiveFollowup {
			continue
		}
		if selectedSet[q.ID] {
			continue
		}
		if _, alreadyAnswered := answered[q.ID]; alreadyAnswered {
			continue
		}
		if EvaluateTriggerRule(q.TriggerRule, answered) {
			candidates = append(candidates, q)
		}
	}
	return candidates
}

// selectClinicalFallback picks high-priority adaptive follow-ups deterministically when AI is unavailable or fails.
func selectClinicalFallback(answered map[string]AnsweredState, candidates []QuestionDef) []QuestionDef {
	if len(candidates) == 0 {
		return nil
	}
	byID := make(map[string]QuestionDef, len(candidates))
	for _, c := range candidates {
		byID[c.ID] = c
	}

	var picked []QuestionDef
	seen := make(map[string]bool, len(candidates))
	addIfEligible := func(qID string) {
		if seen[qID] {
			return
		}
		if q, ok := byID[qID]; ok {
			picked = append(picked, q)
			seen[qID] = true
		}
	}

	if sym, ok := answered[QuestionSymptom]; ok && !sym.Skipped && sym.AnswerCode != nil && *sym.AnswerCode != SymptomNone {
		addIfEligible(QuestionSymptomOnset)
		if sev, ok := answered[QuestionSeverity]; ok && !sev.Skipped && sev.NumericValue != nil && *sev.NumericValue >= config.HighSeverityThreshold {
			addIfEligible(QuestionSymptomContext)
		}
	}
	shortSleep := false
	if sl, ok := answered[QuestionSleepHours]; ok && !sl.Skipped && sl.NumericValue != nil && *sl.NumericValue <= config.ShortSleepThresholdHours {
		shortSleep = true
	}
	poorSleep := false
	if sq, ok := answered[QuestionSleepQuality]; ok && !sq.Skipped && sq.NumericValue != nil && *sq.NumericValue <= config.LowSleepQualityThreshold {
		poorSleep = true
	}
	if shortSleep || poorSleep {
		addIfEligible(QuestionSleepDisruption)
	}
	if st, ok := answered[QuestionStress]; ok && !st.Skipped && st.NumericValue != nil && *st.NumericValue >= config.HighStressThreshold {
		addIfEligible(QuestionStressSource)
	}

	if len(picked) == 0 {
		picked = append(picked, candidates[0])
	}
	return picked
}

func decisionFromSelectedQuestions(selected []QuestionDef, source, modelVer, promptVer, reasonCode string) SelectionDecision {
	if len(selected) == 0 {
		return SelectionDecision{
			ReadyForReview: true,
			AICompleted:    true,
			SelectorSource: source,
			ModelVersion:   modelVer,
			PromptVersion:  promptVer,
			ReasonCode:     reasonCode,
		}
	}
	first := selected[0]
	ids := make([]string, len(selected))
	for i, q := range selected {
		ids[i] = q.ID
	}
	return SelectionDecision{
		NextQuestion:        &first,
		SelectedAdaptiveIDs: ids,
		AICompleted:         true,
		SelectorSource:      source,
		ModelVersion:        modelVer,
		PromptVersion:       promptVer,
		ReasonCode:          reasonCode,
	}
}

func (r *RuleBasedQuestionSelector) ActiveQuestions(bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string) []QuestionDef {
	return activeQuestionsCommon(bank, answered, aiSelectedIDs)
}

func (r *RuleBasedQuestionSelector) PruneInvalidFollowups(bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string) []string {
	return pruneInvalidFollowupsCommon(bank, answered, aiSelectedIDs)
}

func (r *RuleBasedQuestionSelector) SelectNext(_ context.Context, bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string, aiCompleted bool, _ *RecentProfileContext) SelectionDecision {
	active := activeQuestionsCommon(bank, answered, aiSelectedIDs)
	if next := firstUnansweredAnchor(active, answered); next != nil {
		return SelectionDecision{
			NextQuestion:   next,
			AICompleted:    aiCompleted,
			SelectorSource: SelectorSourceRule,
		}
	}
	if !aiCompleted {
		candidates := eligibleAdaptiveCandidates(bank, answered, aiSelectedIDs)
		picked := selectClinicalFallback(answered, candidates)
		return decisionFromSelectedQuestions(picked, SelectorSourceRule, "", "", "CLINICAL_RULE_SELECTION")
	}
	return SelectionDecision{
		ReadyForReview: true,
		AICompleted:    true,
		SelectorSource: SelectorSourceRule,
	}
}

// HybridAdaptiveQuestionSelector routes deterministic Core/Mandatory questions at 0ms,
// then calls Gemini structured generation to pick high-value adaptive follow-ups with safe deterministic fallback.
type HybridAdaptiveQuestionSelector struct {
	geminiClient gemini.Client
}

// NewHybridAdaptiveQuestionSelector constructs an AI-backed adaptive QuestionSelector with rule fallback.
func NewHybridAdaptiveQuestionSelector(client gemini.Client) QuestionSelector {
	return &HybridAdaptiveQuestionSelector{
		geminiClient: client,
	}
}

func (h *HybridAdaptiveQuestionSelector) ActiveQuestions(bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string) []QuestionDef {
	return activeQuestionsCommon(bank, answered, aiSelectedIDs)
}

func (h *HybridAdaptiveQuestionSelector) PruneInvalidFollowups(bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string) []string {
	return pruneInvalidFollowupsCommon(bank, answered, aiSelectedIDs)
}

func (h *HybridAdaptiveQuestionSelector) SelectNext(ctx context.Context, bank *QuestionBank, answered map[string]AnsweredState, aiSelectedIDs []string, aiCompleted bool, recent *RecentProfileContext) SelectionDecision {
	active := activeQuestionsCommon(bank, answered, aiSelectedIDs)
	if next := firstUnansweredAnchor(active, answered); next != nil {
		return SelectionDecision{
			NextQuestion:   next,
			AICompleted:    aiCompleted,
			SelectorSource: SelectorSourceRule,
		}
	}
	if aiCompleted {
		return SelectionDecision{
			ReadyForReview: true,
			AICompleted:    true,
			SelectorSource: SelectorSourceRule,
		}
	}

	candidates := eligibleAdaptiveCandidates(bank, answered, aiSelectedIDs)
	if len(candidates) == 0 {
		return SelectionDecision{
			ReadyForReview: true,
			AICompleted:    true,
			SelectorSource: SelectorSourceRule,
		}
	}

	if h.geminiClient == nil || !h.geminiClient.IsConfigured() {
		picked := selectClinicalFallback(answered, candidates)
		return decisionFromSelectedQuestions(picked, SelectorSourceRuleFallback, "", "", "GEMINI_NOT_CONFIGURED")
	}

	decision, ok := h.askGemini(ctx, answered, candidates, recent)
	if !ok {
		picked := selectClinicalFallback(answered, candidates)
		return decisionFromSelectedQuestions(picked, SelectorSourceRuleFallback, h.geminiClient.Model(), PromptVersionCheckinSelectorV2, "GEMINI_FALLBACK")
	}
	return decision
}

func (h *HybridAdaptiveQuestionSelector) askGemini(ctx context.Context, answered map[string]AnsweredState, candidates []QuestionDef, recent *RecentProfileContext) (SelectionDecision, bool) {
	type candidateDTO struct {
		QuestionID string `json:"question_id"`
		Hint       string `json:"hint"`
	}
	type answeredDTO struct {
		QuestionID   string   `json:"question_id"`
		AnswerCode   *string  `json:"answer_code,omitempty"`
		NumericValue *float64 `json:"numeric_value,omitempty"`
		Skipped      bool     `json:"skipped"`
	}
	type promptInput struct {
		AnsweredSoFar []answeredDTO         `json:"answered_so_far"`
		Recent7Days   *RecentProfileContext `json:"recent_7_days,omitempty"`
		Candidates    []candidateDTO        `json:"candidate_questions"`
	}

	ansList := make([]answeredDTO, 0, len(answered))
	for _, st := range answered {
		ansList = append(ansList, answeredDTO{
			QuestionID:   st.QuestionID,
			AnswerCode:   st.AnswerCode,
			NumericValue: st.NumericValue,
			Skipped:      st.Skipped,
		})
	}
	sort.Slice(ansList, func(i, j int) bool {
		return ansList[i].QuestionID < ansList[j].QuestionID
	})

	candList := make([]candidateDTO, 0, len(candidates))
	allowedEnum := make([]string, 0, len(candidates))
	byID := make(map[string]QuestionDef, len(candidates))
	for _, c := range candidates {
		candList = append(candList, candidateDTO{QuestionID: c.ID, Hint: c.AIHintEN})
		allowedEnum = append(allowedEnum, c.ID)
		byID[c.ID] = c
	}

	inputBytes, err := json.Marshal(promptInput{
		AnsweredSoFar: ansList,
		Recent7Days:   recent,
		Candidates:    candList,
	})
	if err != nil {
		return SelectionDecision{}, false
	}

	schema := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"selected_question_ids": map[string]any{
				"type": "ARRAY",
				"items": map[string]any{
					"type": "STRING",
					"enum": allowedEnum,
				},
			},
			"reason_code": map[string]any{
				"type": "STRING",
			},
		},
		"required": []string{"selected_question_ids", "reason_code"},
	}

	callCtx, cancel := context.WithTimeout(ctx, config.GeminiSelectorTimeout)
	defer cancel()

	res, err := h.geminiClient.GenerateJSON(callCtx, gemini.GenerateRequest{
		SystemInstruction: checkinSelectorSystemPrompt,
		UserPrompt:        string(inputBytes),
		ResponseSchema:    schema,
		Temperature:       config.GeminiSelectorTemperature,
		MaxOutputTokens:   config.GeminiSelectorMaxTokens,
	})
	if err != nil {
		return SelectionDecision{}, false
	}

	var parsed struct {
		SelectedQuestionIDs []string `json:"selected_question_ids"`
		ReasonCode          string   `json:"reason_code"`
	}
	if err := json.Unmarshal([]byte(res.JSONText), &parsed); err != nil {
		return SelectionDecision{}, false
	}

	selected := make([]QuestionDef, 0, len(parsed.SelectedQuestionIDs))
	seen := make(map[string]bool, len(parsed.SelectedQuestionIDs))
	for _, rawID := range parsed.SelectedQuestionIDs {
		choice := strings.TrimSpace(rawID)
		if choice == "" || choice == StopSelectionToken {
			continue
		}
		q, ok := byID[choice]
		if !ok {
			// Strict allowlist check: reject hallucinated payloads and use safe clinical fallback.
			return SelectionDecision{}, false
		}
		if seen[choice] {
			continue
		}
		seen[choice] = true
		selected = append(selected, q)
	}

	return decisionFromSelectedQuestions(selected, SelectorSourceGemini, res.Model, PromptVersionCheckinSelectorV2, strings.TrimSpace(parsed.ReasonCode)), true
}
