package catalog

import (
	"fmt"
	"strconv"
	"strings"

	"healthmata/pkg/locale"
)

const (
	QuestionnaireVersionV1 = "v1"
	BankStatusPublished    = "PUBLISHED"

	DefaultSkippedLabelVI = "Đã bỏ qua"
	DefaultSkippedLabelEN = "Skipped"

	TierCore              = "CORE"
	TierMandatoryFollowup = "MANDATORY_FOLLOWUP"
	TierAdaptiveFollowup  = "ADAPTIVE_FOLLOWUP"

	TierPriorityCore              = 1
	TierPriorityMandatoryFollowup = 2
	TierPriorityAdaptiveFollowup  = 3

	QuestionFeeling            = "feeling"
	QuestionSleepHours         = "sleepHours"
	QuestionSleepQuality       = "sleepQuality"
	QuestionActivityMinutes    = "activityMinutes"
	QuestionStress             = "stress"
	QuestionSymptom            = "symptom"
	QuestionSeverity           = "severity"
	QuestionSymptomOnset       = "symptomOnset"
	QuestionSymptomContext     = "symptomContext"
	QuestionSleepDisruption    = "sleepDisruption"
	QuestionStressSource       = "stressSource"
	QuestionHydrationNutrition = "hydrationNutrition"
	QuestionActivityBarrier    = "activityBarrier"

	SymptomNone     = "none"
	SymptomHeadache = "headache"
	SymptomFatigue  = "fatigue"
	SymptomOther    = "other"

	InputTypeSingleChoice = "SINGLE_CHOICE"
	UnitHours             = "hours"
	UnitMinutes           = "minutes"
)

// TierPriority returns the deterministic evaluation precedence for a question tier
// so batch submissions always process CORE anchors before conditional follow-ups.
func TierPriority(tier string) int {
	switch tier {
	case TierCore:
		return TierPriorityCore
	case TierMandatoryFollowup:
		return TierPriorityMandatoryFollowup
	default:
		return TierPriorityAdaptiveFollowup
	}
}

// RuleClause defines one condition against an answered question.
type RuleClause struct {
	QuestionID string   `json:"question_id"`
	In         []string `json:"in,omitempty"`
	NotIn      []string `json:"not_in,omitempty"`
	MinNumeric *float64 `json:"min_numeric,omitempty"`
	MaxNumeric *float64 `json:"max_numeric,omitempty"`
	EqNumeric  *float64 `json:"eq_numeric,omitempty"`
}

// TriggerRule defines when a follow-up question becomes eligible.
type TriggerRule struct {
	AllOf []RuleClause `json:"all_of,omitempty"`
	AnyOf []RuleClause `json:"any_of,omitempty"`
}

// OptionDef represents an allowed option inside a versioned question.
type OptionDef struct {
	Code         string         `json:"code"`
	NumericValue *float64       `json:"numeric_value,omitempty"`
	Label        locale.I18nMap `json:"label_i18n"`
}

// QuestionDef defines a single allowlisted check-in question.
type QuestionDef struct {
	ID           string         `json:"question_id"`
	Tier         string         `json:"tier"`
	DisplayOrder int            `json:"display_order"`
	TextKey      string         `json:"text_key"`
	InputType    string         `json:"input_type"`
	Unit         string         `json:"unit,omitempty"`
	Prompt       locale.I18nMap `json:"prompt_i18n"`
	Note         locale.I18nMap `json:"note_i18n,omitempty"`
	Options      []OptionDef    `json:"options"`
	TriggerRule  *TriggerRule   `json:"trigger_rule,omitempty"`
	AIHintEN     string         `json:"ai_hint_en,omitempty"`
}

// QuestionBank holds a versioned set of approved check-in questions.
type QuestionBank struct {
	Version                string
	Status                 string
	MaxQuestionsPerSession int
	MaxAIFollowups         int
	SkippedLabel           locale.I18nMap
	Questions              []QuestionDef
	byID                   map[string]QuestionDef
}

// AnsweredState reflects the persisted state of one question within a session.
type AnsweredState struct {
	QuestionID   string
	AnswerCode   *string
	NumericValue *float64
	Unit         string
	Skipped      bool
}

// LocalizedOption is the API projection of an option for a given locale.
type LocalizedOption struct {
	Code         string   `json:"code"`
	NumericValue *float64 `json:"numeric_value,omitempty"`
	Label        string   `json:"label"`
}

// LocalizedQuestion is the API projection of a question for a given locale.
type LocalizedQuestion struct {
	QuestionID string            `json:"question_id"`
	Tier       string            `json:"tier"`
	TextKey    string            `json:"text_key"`
	InputType  string            `json:"input_type"`
	Unit       string            `json:"unit,omitempty"`
	Prompt     string            `json:"prompt"`
	Note       string            `json:"note,omitempty"`
	Options    []LocalizedOption `json:"options"`
	ShowWhen   *TriggerRule      `json:"show_when,omitempty"`
}

func floatPtr(v float64) *float64 { return &v }

// IndexQuestions builds the internal lookup map on a QuestionBank.
func (b *QuestionBank) IndexQuestions() {
	b.byID = make(map[string]QuestionDef, len(b.Questions))
	for _, q := range b.Questions {
		b.byID[q.ID] = q
	}
}

// FindQuestion returns the QuestionDef for questionID if present in this bank version.
func (b *QuestionBank) FindQuestion(questionID string) (QuestionDef, bool) {
	if b == nil {
		return QuestionDef{}, false
	}
	if b.byID == nil {
		b.IndexQuestions()
	}
	q, ok := b.byID[questionID]
	return q, ok
}

// OptionLabel returns the localized label for a question's answer_code, or a localized skipped text.
func (b *QuestionBank) OptionLabel(questionID string, answerCode *string, skipped bool, loc string) string {
	normLoc := locale.Normalize(loc)
	if skipped || answerCode == nil {
		if label := b.SkippedLabel.Get(normLoc); label != "" {
			return label
		}
		if normLoc == locale.LocaleEN {
			return DefaultSkippedLabelEN
		}
		return DefaultSkippedLabelVI
	}
	q, ok := b.FindQuestion(questionID)
	if !ok {
		return *answerCode
	}
	for _, opt := range q.Options {
		if opt.Code == *answerCode {
			return opt.Label.Get(normLoc)
		}
	}
	return *answerCode
}

// Localize converts a QuestionDef into a locale-specific API payload.
func (q QuestionDef) Localize(loc string) LocalizedQuestion {
	normLoc := locale.Normalize(loc)
	opts := make([]LocalizedOption, 0, len(q.Options))
	for _, opt := range q.Options {
		var numCopy *float64
		if opt.NumericValue != nil {
			v := *opt.NumericValue
			numCopy = &v
		}
		opts = append(opts, LocalizedOption{
			Code:         opt.Code,
			NumericValue: numCopy,
			Label:        opt.Label.Get(normLoc),
		})
	}
	var showWhen *TriggerRule
	if q.Tier == TierMandatoryFollowup && q.TriggerRule != nil {
		ruleCopy := *q.TriggerRule
		showWhen = &ruleCopy
	}
	return LocalizedQuestion{
		QuestionID: q.ID,
		Tier:       q.Tier,
		TextKey:    q.TextKey,
		InputType:  q.InputType,
		Unit:       q.Unit,
		Prompt:     q.Prompt.Get(normLoc),
		Note:       q.Note.Get(normLoc),
		Options:    opts,
		ShowWhen:   showWhen,
	}
}

func evalClause(c RuleClause, answered map[string]AnsweredState) bool {
	st, ok := answered[c.QuestionID]
	if !ok || st.Skipped {
		return false
	}
	if len(c.In) > 0 {
		if st.AnswerCode == nil {
			return false
		}
		matched := false
		for _, allowed := range c.In {
			if *st.AnswerCode == allowed {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(c.NotIn) > 0 {
		if st.AnswerCode == nil {
			return false
		}
		for _, excluded := range c.NotIn {
			if *st.AnswerCode == excluded {
				return false
			}
		}
	}
	if c.MinNumeric != nil && (st.NumericValue == nil || *st.NumericValue < *c.MinNumeric) {
		return false
	}
	if c.MaxNumeric != nil && (st.NumericValue == nil || *st.NumericValue > *c.MaxNumeric) {
		return false
	}
	if c.EqNumeric != nil && (st.NumericValue == nil || *st.NumericValue != *c.EqNumeric) {
		return false
	}
	return true
}

// EvaluateTriggerRule returns true when a follow-up question's declarative rule matches answered state.
func EvaluateTriggerRule(rule *TriggerRule, answered map[string]AnsweredState) bool {
	if rule == nil {
		return true
	}
	for _, c := range rule.AllOf {
		if !evalClause(c, answered) {
			return false
		}
	}
	if len(rule.AnyOf) > 0 {
		anyMatched := false
		for _, c := range rule.AnyOf {
			if evalClause(c, answered) {
				anyMatched = true
				break
			}
		}
		if !anyMatched {
			return false
		}
	}
	return true
}

// ValidateAndNormalizeAnswer validates an answer against the allowlist and returns normalized code/numeric/unit.
func ValidateAndNormalizeAnswer(question QuestionDef, answerCode *string, numericValue *float64, skipped bool) (*string, *float64, string, error) {
	if skipped {
		return nil, nil, question.Unit, nil
	}

	var lookupCode string
	if answerCode != nil && strings.TrimSpace(*answerCode) != "" {
		lookupCode = strings.TrimSpace(*answerCode)
	} else if numericValue != nil {
		lookupCode = strconv.FormatFloat(*numericValue, 'f', -1, 64)
	} else {
		return nil, nil, "", fmt.Errorf("answer_code or numeric_value is required when skipped is false")
	}

	for _, opt := range question.Options {
		if opt.Code == lookupCode {
			if numericValue != nil && opt.NumericValue != nil && *numericValue != *opt.NumericValue {
				return nil, nil, "", fmt.Errorf("numeric_value %.2f does not match answer_code %q", *numericValue, lookupCode)
			}
			codeCopy := opt.Code
			var numCopy *float64
			if opt.NumericValue != nil {
				v := *opt.NumericValue
				numCopy = &v
			}
			return &codeCopy, numCopy, question.Unit, nil
		}
	}
	return nil, nil, "", fmt.Errorf("option %q is not allowed for question %q", lookupCode, question.ID)
}

// DefaultQuestionBankV1 returns an in-memory copy of the seeded v1 13-question catalog
// for unit tests or fallback when DB bank loading is unavailable.
func DefaultQuestionBankV1() *QuestionBank {
	b := &QuestionBank{
		Version:                QuestionnaireVersionV1,
		Status:                 BankStatusPublished,
		MaxQuestionsPerSession: 9,
		MaxAIFollowups:         2,
		SkippedLabel:           locale.I18nMap{locale.LocaleVI: DefaultSkippedLabelVI, locale.LocaleEN: DefaultSkippedLabelEN},
		Questions: []QuestionDef{
			{
				ID: QuestionFeeling, Tier: TierCore, DisplayOrder: 1, TextKey: "ai_health.question_feeling", InputType: InputTypeSingleChoice,
				Prompt:   locale.I18nMap{locale.LocaleVI: "Hôm nay bạn cảm thấy như thế nào?", locale.LocaleEN: "How are you feeling today?"},
				AIHintEN: "Overall daily physical and mental feeling on a 1-5 scale.",
				Options: []OptionDef{
					{Code: "5", NumericValue: floatPtr(5), Label: locale.I18nMap{locale.LocaleVI: "Tràn đầy năng lượng (5/5)", locale.LocaleEN: "Energetic (5/5)"}},
					{Code: "4", NumericValue: floatPtr(4), Label: locale.I18nMap{locale.LocaleVI: "Tốt (4/5)", locale.LocaleEN: "Good (4/5)"}},
					{Code: "3", NumericValue: floatPtr(3), Label: locale.I18nMap{locale.LocaleVI: "Bình thường (3/5)", locale.LocaleEN: "Okay (3/5)"}},
					{Code: "2", NumericValue: floatPtr(2), Label: locale.I18nMap{locale.LocaleVI: "Mệt mỏi (2/5)", locale.LocaleEN: "Tired (2/5)"}},
					{Code: "1", NumericValue: floatPtr(1), Label: locale.I18nMap{locale.LocaleVI: "Kiệt sức (1/5)", locale.LocaleEN: "Exhausted (1/5)"}},
				},
			},
			{
				ID: QuestionSleepHours, Tier: TierCore, DisplayOrder: 2, TextKey: "ai_health.question_sleep", InputType: InputTypeSingleChoice, Unit: UnitHours,
				Prompt:   locale.I18nMap{locale.LocaleVI: "Đêm qua bạn ngủ được khoảng bao nhiêu giờ?", locale.LocaleEN: "Roughly how many hours did you sleep last night?"},
				AIHintEN: "Self-reported sleep duration in hours.",
				Options: []OptionDef{
					{Code: "4", NumericValue: floatPtr(4), Label: locale.I18nMap{locale.LocaleVI: "4 giờ", locale.LocaleEN: "4 hours"}},
					{Code: "5", NumericValue: floatPtr(5), Label: locale.I18nMap{locale.LocaleVI: "5 giờ", locale.LocaleEN: "5 hours"}},
					{Code: "6", NumericValue: floatPtr(6), Label: locale.I18nMap{locale.LocaleVI: "6 giờ", locale.LocaleEN: "6 hours"}},
					{Code: "7", NumericValue: floatPtr(7), Label: locale.I18nMap{locale.LocaleVI: "7 giờ", locale.LocaleEN: "7 hours"}},
					{Code: "8", NumericValue: floatPtr(8), Label: locale.I18nMap{locale.LocaleVI: "8 giờ", locale.LocaleEN: "8 hours"}},
					{Code: "9", NumericValue: floatPtr(9), Label: locale.I18nMap{locale.LocaleVI: "9 giờ trở lên", locale.LocaleEN: "9+ hours"}},
				},
			},
			{
				ID: QuestionSleepQuality, Tier: TierCore, DisplayOrder: 3, TextKey: "ai_health.question_quality", InputType: InputTypeSingleChoice,
				Prompt:   locale.I18nMap{locale.LocaleVI: "Bạn đánh giá chất lượng giấc ngủ thế nào?", locale.LocaleEN: "How would you rate your sleep quality?"},
				AIHintEN: "Self-reported sleep quality on a 1-5 scale.",
				Options: []OptionDef{
					{Code: "5", NumericValue: floatPtr(5), Label: locale.I18nMap{locale.LocaleVI: "Rất ngon giấc (5/5)", locale.LocaleEN: "Very restful (5/5)"}},
					{Code: "4", NumericValue: floatPtr(4), Label: locale.I18nMap{locale.LocaleVI: "Khá tốt (4/5)", locale.LocaleEN: "Good (4/5)"}},
					{Code: "3", NumericValue: floatPtr(3), Label: locale.I18nMap{locale.LocaleVI: "Tạm ổn (3/5)", locale.LocaleEN: "Fair (3/5)"}},
					{Code: "2", NumericValue: floatPtr(2), Label: locale.I18nMap{locale.LocaleVI: "Chập chờn (2/5)", locale.LocaleEN: "Restless (2/5)"}},
					{Code: "1", NumericValue: floatPtr(1), Label: locale.I18nMap{locale.LocaleVI: "Rất kém (1/5)", locale.LocaleEN: "Very poor (1/5)"}},
				},
			},
			{
				ID: QuestionActivityMinutes, Tier: TierCore, DisplayOrder: 4, TextKey: "ai_health.question_activity", InputType: InputTypeSingleChoice, Unit: UnitMinutes,
				Prompt:   locale.I18nMap{locale.LocaleVI: "Hôm nay bạn vận động thể chất khoảng bao nhiêu phút?", locale.LocaleEN: "About how many minutes of physical activity did you have today?"},
				AIHintEN: "Self-reported physical activity minutes today.",
				Options: []OptionDef{
					{Code: "0", NumericValue: floatPtr(0), Label: locale.I18nMap{locale.LocaleVI: "0 phút", locale.LocaleEN: "0 minutes"}},
					{Code: "15", NumericValue: floatPtr(15), Label: locale.I18nMap{locale.LocaleVI: "15 phút", locale.LocaleEN: "15 minutes"}},
					{Code: "30", NumericValue: floatPtr(30), Label: locale.I18nMap{locale.LocaleVI: "30 phút", locale.LocaleEN: "30 minutes"}},
					{Code: "45", NumericValue: floatPtr(45), Label: locale.I18nMap{locale.LocaleVI: "45 phút", locale.LocaleEN: "45 minutes"}},
					{Code: "60", NumericValue: floatPtr(60), Label: locale.I18nMap{locale.LocaleVI: "60 phút trở lên", locale.LocaleEN: "60+ minutes"}},
				},
			},
			{
				ID: QuestionStress, Tier: TierCore, DisplayOrder: 5, TextKey: "ai_health.question_stress", InputType: InputTypeSingleChoice,
				Prompt:   locale.I18nMap{locale.LocaleVI: "Mức độ căng thẳng hôm nay của bạn ra sao?", locale.LocaleEN: "What is your stress level today?"},
				AIHintEN: "Self-reported stress level on a 1-5 scale.",
				Options: []OptionDef{
					{Code: "1", NumericValue: floatPtr(1), Label: locale.I18nMap{locale.LocaleVI: "Rất thư giãn (1/5)", locale.LocaleEN: "Very relaxed (1/5)"}},
					{Code: "2", NumericValue: floatPtr(2), Label: locale.I18nMap{locale.LocaleVI: "Thoải mái (2/5)", locale.LocaleEN: "Calm (2/5)"}},
					{Code: "3", NumericValue: floatPtr(3), Label: locale.I18nMap{locale.LocaleVI: "Hơi căng thẳng (3/5)", locale.LocaleEN: "Moderate (3/5)"}},
					{Code: "4", NumericValue: floatPtr(4), Label: locale.I18nMap{locale.LocaleVI: "Căng thẳng (4/5)", locale.LocaleEN: "Stressed (4/5)"}},
					{Code: "5", NumericValue: floatPtr(5), Label: locale.I18nMap{locale.LocaleVI: "Rất căng thẳng (5/5)", locale.LocaleEN: "Very stressed (5/5)"}},
				},
			},
			{
				ID: QuestionSymptom, Tier: TierCore, DisplayOrder: 6, TextKey: "ai_health.question_symptom", InputType: InputTypeSingleChoice,
				Prompt:   locale.I18nMap{locale.LocaleVI: "Bạn có ghi nhận biểu hiện khó chịu nào không?", locale.LocaleEN: "Are you experiencing any symptoms or discomfort?"},
				AIHintEN: "Primary symptom category reported today.",
				Options: []OptionDef{
					{Code: SymptomNone, Label: locale.I18nMap{locale.LocaleVI: "Không có biểu hiện", locale.LocaleEN: "No symptoms"}},
					{Code: SymptomHeadache, Label: locale.I18nMap{locale.LocaleVI: "Đau đầu", locale.LocaleEN: "Headache"}},
					{Code: SymptomFatigue, Label: locale.I18nMap{locale.LocaleVI: "Mệt mỏi", locale.LocaleEN: "Fatigue"}},
					{Code: SymptomOther, Label: locale.I18nMap{locale.LocaleVI: "Khó chịu khác", locale.LocaleEN: "Other discomfort"}},
				},
			},
			{
				ID: QuestionSeverity, Tier: TierMandatoryFollowup, DisplayOrder: 7, TextKey: "ai_health.question_severity", InputType: InputTypeSingleChoice,
				Prompt:      locale.I18nMap{locale.LocaleVI: "Mức độ khó chịu của biểu hiện hiện tại là bao nhiêu?", locale.LocaleEN: "How severe is the discomfort right now?"},
				Note:        locale.I18nMap{locale.LocaleVI: "Câu hỏi bổ sung vì bạn đã ghi nhận có biểu hiện khó chịu.", locale.LocaleEN: "Follow-up question based on the symptom you reported."},
				TriggerRule: &TriggerRule{AllOf: []RuleClause{{QuestionID: QuestionSymptom, NotIn: []string{SymptomNone}}}},
				AIHintEN:    "Mandatory severity rating when any symptom is reported.",
				Options: []OptionDef{
					{Code: "1", NumericValue: floatPtr(1), Label: locale.I18nMap{locale.LocaleVI: "Rất nhẹ (1/5)", locale.LocaleEN: "Very mild (1/5)"}},
					{Code: "2", NumericValue: floatPtr(2), Label: locale.I18nMap{locale.LocaleVI: "Nhẹ (2/5)", locale.LocaleEN: "Mild (2/5)"}},
					{Code: "3", NumericValue: floatPtr(3), Label: locale.I18nMap{locale.LocaleVI: "Trung bình (3/5)", locale.LocaleEN: "Moderate (3/5)"}},
					{Code: "4", NumericValue: floatPtr(4), Label: locale.I18nMap{locale.LocaleVI: "Nặng (4/5)", locale.LocaleEN: "Severe (4/5)"}},
					{Code: "5", NumericValue: floatPtr(5), Label: locale.I18nMap{locale.LocaleVI: "Rất nặng (5/5)", locale.LocaleEN: "Very severe (5/5)"}},
				},
			},
			{
				ID: QuestionSymptomOnset, Tier: TierAdaptiveFollowup, DisplayOrder: 8, TextKey: "ai_health.question_symptom_onset", InputType: InputTypeSingleChoice,
				Prompt:      locale.I18nMap{locale.LocaleVI: "Biểu hiện khó chịu bắt đầu rõ rệt nhất vào lúc nào?", locale.LocaleEN: "When did the discomfort become most noticeable today?"},
				Note:        locale.I18nMap{locale.LocaleVI: "Câu hỏi AI gợi ý thêm để làm rõ diễn biến theo thời điểm.", locale.LocaleEN: "AI-selected follow-up to clarify symptom timing."},
				TriggerRule: &TriggerRule{AllOf: []RuleClause{{QuestionID: QuestionSymptom, NotIn: []string{SymptomNone}}}},
				AIHintEN:    "Clarifies time of day when reported symptom started or peaked.",
				Options: []OptionDef{
					{Code: "morning", Label: locale.I18nMap{locale.LocaleVI: "Buổi sáng", locale.LocaleEN: "Morning"}},
					{Code: "afternoon", Label: locale.I18nMap{locale.LocaleVI: "Buổi chiều", locale.LocaleEN: "Afternoon"}},
					{Code: "evening", Label: locale.I18nMap{locale.LocaleVI: "Buổi tối", locale.LocaleEN: "Evening"}},
					{Code: "all_day", Label: locale.I18nMap{locale.LocaleVI: "Kéo dài cả ngày", locale.LocaleEN: "Throughout the day"}},
				},
			},
			{
				ID: QuestionSymptomContext, Tier: TierAdaptiveFollowup, DisplayOrder: 9, TextKey: "ai_health.question_symptom_context", InputType: InputTypeSingleChoice,
				Prompt:      locale.I18nMap{locale.LocaleVI: "Biểu hiện này thường xuất hiện cùng bối cảnh nào?", locale.LocaleEN: "In what context did this discomfort occur?"},
				Note:        locale.I18nMap{locale.LocaleVI: "Câu hỏi AI gợi ý thêm để ghi nhận yếu tố đi kèm.", locale.LocaleEN: "AI-selected follow-up to capture co-occurring context."},
				TriggerRule: &TriggerRule{AllOf: []RuleClause{{QuestionID: QuestionSymptom, NotIn: []string{SymptomNone}}}},
				AIHintEN:    "Identifies self-reported situational context accompanying the symptom.",
				Options: []OptionDef{
					{Code: "after_poor_sleep", Label: locale.I18nMap{locale.LocaleVI: "Sau khi ngủ ít hoặc ngủ chập chờn", locale.LocaleEN: "After short or restless sleep"}},
					{Code: "during_stress", Label: locale.I18nMap{locale.LocaleVI: "Khi căng thẳng / làm việc nhiều", locale.LocaleEN: "During high stress or heavy work"}},
					{Code: "skipped_meal_or_water", Label: locale.I18nMap{locale.LocaleVI: "Khi ăn trễ hoặc uống ít nước", locale.LocaleEN: "After delayed meals or low water intake"}},
					{Code: "unclear", Label: locale.I18nMap{locale.LocaleVI: "Không rõ bối cảnh cụ thể", locale.LocaleEN: "No clear context"}},
				},
			},
			{
				ID: QuestionSleepDisruption, Tier: TierAdaptiveFollowup, DisplayOrder: 10, TextKey: "ai_health.question_sleep_disruption", InputType: InputTypeSingleChoice,
				Prompt:      locale.I18nMap{locale.LocaleVI: "Điều gì ảnh hưởng nhiều nhất đến giấc ngủ đêm qua của bạn?", locale.LocaleEN: "What affected your sleep most last night?"},
				Note:        locale.I18nMap{locale.LocaleVI: "Câu hỏi AI gợi ý thêm vì giấc ngủ của bạn ngắn hoặc chưa sâu.", locale.LocaleEN: "AI-selected follow-up due to short or low-quality sleep."},
				TriggerRule: &TriggerRule{AnyOf: []RuleClause{{QuestionID: QuestionSleepHours, MaxNumeric: floatPtr(5)}, {QuestionID: QuestionSleepQuality, MaxNumeric: floatPtr(2)}}},
				AIHintEN:    "Explores the main self-reported factor behind short (<=5h) or poor-quality (<=2/5) sleep.",
				Options: []OptionDef{
					{Code: "hard_to_fall_asleep", Label: locale.I18nMap{locale.LocaleVI: "Khó đi vào giấc ngủ", locale.LocaleEN: "Trouble falling asleep"}},
					{Code: "woke_up_mid_night", Label: locale.I18nMap{locale.LocaleVI: "Thức giấc giữa đêm", locale.LocaleEN: "Woke up during the night"}},
					{Code: "late_screen_or_caffeine", Label: locale.I18nMap{locale.LocaleVI: "Ngủ muộn / dùng thiết bị điện tử hoặc caffeine", locale.LocaleEN: "Late bedtime, screens, or caffeine"}},
					{Code: "physical_discomfort", Label: locale.I18nMap{locale.LocaleVI: "Khó chịu cơ thể", locale.LocaleEN: "Physical discomfort"}},
				},
			},
			{
				ID: QuestionStressSource, Tier: TierAdaptiveFollowup, DisplayOrder: 11, TextKey: "ai_health.question_stress_source", InputType: InputTypeSingleChoice,
				Prompt:      locale.I18nMap{locale.LocaleVI: "Nguồn gây căng thẳng chính hôm nay đến từ đâu?", locale.LocaleEN: "What was the primary source of your stress today?"},
				Note:        locale.I18nMap{locale.LocaleVI: "Câu hỏi AI gợi ý thêm vì mức căng thẳng hôm nay đang cao.", locale.LocaleEN: "AI-selected follow-up because stress level is elevated today."},
				TriggerRule: &TriggerRule{AllOf: []RuleClause{{QuestionID: QuestionStress, MinNumeric: floatPtr(4)}}},
				AIHintEN:    "Clarifies main stressor when stress score is 4 or 5.",
				Options: []OptionDef{
					{Code: "work_study", Label: locale.I18nMap{locale.LocaleVI: "Công việc / học tập", locale.LocaleEN: "Work or study"}},
					{Code: "family_care", Label: locale.I18nMap{locale.LocaleVI: "Gia đình / chăm sóc người thân", locale.LocaleEN: "Family or caregiving"}},
					{Code: "health_worry", Label: locale.I18nMap{locale.LocaleVI: "Lo lắng về sức khỏe", locale.LocaleEN: "Health concerns"}},
					{Code: "other", Label: locale.I18nMap{locale.LocaleVI: "Lý do khác", locale.LocaleEN: "Other reasons"}},
				},
			},
			{
				ID: QuestionHydrationNutrition, Tier: TierAdaptiveFollowup, DisplayOrder: 12, TextKey: "ai_health.question_hydration_nutrition", InputType: InputTypeSingleChoice,
				Prompt:      locale.I18nMap{locale.LocaleVI: "Tình trạng ăn uống và uống nước hôm nay của bạn thế nào?", locale.LocaleEN: "How were your meals and water intake today?"},
				Note:        locale.I18nMap{locale.LocaleVI: "Câu hỏi AI gợi ý thêm khi bạn có biểu hiện mệt mỏi, đau đầu hoặc xuống sức.", locale.LocaleEN: "AI-selected follow-up when fatigue, headache, or low energy is reported."},
				TriggerRule: &TriggerRule{AnyOf: []RuleClause{{QuestionID: QuestionSymptom, In: []string{SymptomHeadache, SymptomFatigue}}, {QuestionID: QuestionFeeling, MaxNumeric: floatPtr(2)}}},
				AIHintEN:    "Checks hydration/meal regularity when headache, fatigue, or low feeling score is reported.",
				Options: []OptionDef{
					{Code: "normal", Label: locale.I18nMap{locale.LocaleVI: "Ăn uống và uống nước bình thường", locale.LocaleEN: "Normal meals and hydration"}},
					{Code: "low_water", Label: locale.I18nMap{locale.LocaleVI: "Uống ít nước hơn thường ngày", locale.LocaleEN: "Less water than usual"}},
					{Code: "irregular_meals", Label: locale.I18nMap{locale.LocaleVI: "Bỏ bữa hoặc ăn uống thất thường", locale.LocaleEN: "Skipped or irregular meals"}},
				},
			},
			{
				ID: QuestionActivityBarrier, Tier: TierAdaptiveFollowup, DisplayOrder: 13, TextKey: "ai_health.question_activity_barrier", InputType: InputTypeSingleChoice,
				Prompt:      locale.I18nMap{locale.LocaleVI: "Lý do chính khiến hôm nay bạn chưa vận động là gì?", locale.LocaleEN: "What was the main reason for zero physical activity today?"},
				Note:        locale.I18nMap{locale.LocaleVI: "Câu hỏi AI gợi ý thêm khi chưa có vận động kèm cảm nhận mệt.", locale.LocaleEN: "AI-selected follow-up for zero activity paired with low energy."},
				TriggerRule: &TriggerRule{AllOf: []RuleClause{{QuestionID: QuestionActivityMinutes, EqNumeric: floatPtr(0)}, {QuestionID: QuestionFeeling, MaxNumeric: floatPtr(2)}}},
				AIHintEN:    "Distinguishes intentional rest vs fatigue barrier when activity is 0 minutes and feeling <= 2.",
				Options: []OptionDef{
					{Code: "tired_or_unwell", Label: locale.I18nMap{locale.LocaleVI: "Cơ thể mệt hoặc không khỏe", locale.LocaleEN: "Feeling tired or unwell"}},
					{Code: "busy_schedule", Label: locale.I18nMap{locale.LocaleVI: "Bận rộn, không sắp xếp được thời gian", locale.LocaleEN: "Busy schedule"}},
					{Code: "resting_intentionally", Label: locale.I18nMap{locale.LocaleVI: "Chủ động nghỉ ngơi phục hồi", locale.LocaleEN: "Intentional rest day"}},
				},
			},
		},
	}
	b.IndexQuestions()
	return b
}
