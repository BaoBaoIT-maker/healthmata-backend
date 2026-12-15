package catalog

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"healthmata/internal/config"
	"healthmata/pkg/gemini"
)

const (
	SelectorSourceRule         = "RULE"
	SelectorSourceGemini       = "GEMINI"
	SelectorSourceRuleFallback = "RULE_FALLBACK"

	PromptVersionCheckinSelectorV1 = "checkin-selector-v1"
	StopSelectionToken             = "NONE"
)

const checkinSelectorSystemPrompt = `ROLE:
You are an adaptive health check-in question router for HealMata.
Your ONLY task is to select the single most informative next follow-up question ID
from candidate_questions, or "NONE" if current answers already capture sufficient context.

HARD RULES:
1. ALLOWLIST ONLY: next_question_id MUST be either "NONE" or one exact question_id
   present in candidate_questions. Never invent question IDs or medical advice.
2. CLINICAL RELEVANCE PRIORITY:
   - Prioritize questions that clarify recurring 7-day patterns (e.g., repeated symptoms,
     persistent short sleep, elevated recent blood pressure or heart rate) or acute co-occurring signals.
   - Avoid redundant burden: if signals are mild or already well-explained, return "NONE".
3. OUTPUT FORMAT: Return ONLY valid JSON matching the enforced responseSchema:
   { "next_question_id": "<allowed_id_or_NONE>", "reason_code": "<SHORT_UPPER_SNAKE_CODE>" }`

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

// SelectionDecision captures the next question and audit metadata for session persistence.
type SelectionDecision struct {
	NextQuestion       *QuestionDef
	ReadyForReview     bool
	SelectedAdaptiveID string
	AICompleted        bool
	SelectorSource     string
	ModelVersion       string
	PromptVersion      string
	ReasonCode         string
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
	maxTotal := bank.MaxQuestionsPerSession
	if maxTotal <= 0 {
		maxTotal = config.DefaultMaxQuestionsPerSession
	}
	maxAI := bank.MaxAIFollowups
	if maxAI <= 0 {
		maxAI = config.DefaultMaxAIFollowups
	}
	active := activeQuestionsCommon(bank, answered, aiSelectedIDs)
	if len(active) >= maxTotal || len(aiSelectedIDs) >= maxAI {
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
			SelectorSource: SelectorSourceRule,
		}
	}
	if !aiCompleted {
		if candidates := eligibleAdaptiveCandidates(bank, answered, aiSelectedIDs); len(candidates) > 0 {
			q := candidates[0]
			return SelectionDecision{
				NextQuestion:       &q,
				SelectedAdaptiveID: q.ID,
				SelectorSource:     SelectorSourceRule,
			}
		}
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
		q := candidates[0]
		return SelectionDecision{
			NextQuestion:       &q,
			SelectedAdaptiveID: q.ID,
			SelectorSource:     SelectorSourceRuleFallback,
			ReasonCode:         "GEMINI_NOT_CONFIGURED",
		}
	}

	decision, ok := h.askGemini(ctx, answered, candidates, recent)
	if !ok {
		q := candidates[0]
		return SelectionDecision{
			NextQuestion:       &q,
			SelectedAdaptiveID: q.ID,
			SelectorSource:     SelectorSourceRuleFallback,
			ModelVersion:       h.geminiClient.Model(),
			PromptVersion:      PromptVersionCheckinSelectorV1,
			ReasonCode:         "GEMINI_FALLBACK",
		}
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
	allowedEnum := make([]string, 0, len(candidates)+1)
	byID := make(map[string]QuestionDef, len(candidates))
	for _, c := range candidates {
		candList = append(candList, candidateDTO{QuestionID: c.ID, Hint: c.AIHintEN})
		allowedEnum = append(allowedEnum, c.ID)
		byID[c.ID] = c
	}
	allowedEnum = append(allowedEnum, StopSelectionToken)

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
			"next_question_id": map[string]any{
				"type": "STRING",
				"enum": allowedEnum,
			},
			"reason_code": map[string]any{
				"type": "STRING",
			},
		},
		"required": []string{"next_question_id", "reason_code"},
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
		NextQuestionID string `json:"next_question_id"`
		ReasonCode     string `json:"reason_code"`
	}
	if err := json.Unmarshal([]byte(res.JSONText), &parsed); err != nil {
		return SelectionDecision{}, false
	}
	choice := strings.TrimSpace(parsed.NextQuestionID)
	if !slices.Contains(allowedEnum, choice) {
		return SelectionDecision{}, false
	}
	if choice == StopSelectionToken {
		return SelectionDecision{
			ReadyForReview: true,
			AICompleted:    true,
			SelectorSource: SelectorSourceGemini,
			ModelVersion:   res.Model,
			PromptVersion:  PromptVersionCheckinSelectorV1,
			ReasonCode:     strings.TrimSpace(parsed.ReasonCode),
		}, true
	}

	q := byID[choice]
	return SelectionDecision{
		NextQuestion:       &q,
		SelectedAdaptiveID: q.ID,
		SelectorSource:     SelectorSourceGemini,
		ModelVersion:       res.Model,
		PromptVersion:      PromptVersionCheckinSelectorV1,
		ReasonCode:         strings.TrimSpace(parsed.ReasonCode),
	}, true
}
