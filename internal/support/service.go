package support

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	authmodel "healthmata/internal/auth/model"
	"healthmata/internal/config"
	"healthmata/pkg/id"
)

// Service defines business operations for Flow 17 (s64, s65, s65-appeal, DOC09, OPS10).
type Service interface {
	SubmitCase(ctx context.Context, actorID, systemRole, idempotencyKey string, req SubmitCaseRequest) (*CaseDetailResponse, error)
	ListMyCases(ctx context.Context, actorID, query string, limit int) (*CaseListResponse, error)
	GetMyCaseDetail(ctx context.Context, actorID, caseID string) (*CaseDetailResponse, error)
	AddSupplement(ctx context.Context, actorID, caseID string, req AddSupplementRequest) (*CaseDetailResponse, error)
	AppealCase(ctx context.Context, actorID, caseID, idempotencyKey string, req AppealCaseRequest) (*CaseDetailResponse, error)

	ListOpsCases(ctx context.Context, systemRole, team, status, query string, limit int) (*CaseListResponse, error)
	GetOpsCaseDetail(ctx context.Context, systemRole, caseID string) (*CaseDetailResponse, error)
	RouteCase(ctx context.Context, staffID, systemRole, caseID string, req RouteCaseRequest) (*CaseDetailResponse, error)
	DecideCase(ctx context.Context, staffID, systemRole, caseID string, req DecideCaseRequest) (*CaseDetailResponse, error)
}

type serviceImpl struct {
	repo          Repository
	payableHolder PayableHolder
	nowFn         func() time.Time
}

// NewService constructs a Flow 17 support Service. payableHolder may be nil until Phase 8 wires internal/payout.
func NewService(repo Repository, payableHolder PayableHolder) Service {
	return &serviceImpl{
		repo:          repo,
		payableHolder: payableHolder,
		nowFn:         func() time.Time { return time.Now().UTC() },
	}
}

func isOpsStaffRole(role string) bool {
	return role == authmodel.RoleSupport || role == authmodel.RoleFinance || role == authmodel.RolePrivacy || role == authmodel.RoleClinical
}

func hashPayload(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func validateIdempotencyKey(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > config.MaxIdempotencyKeyLength {
		return "", fmt.Errorf("%w: Idempotency-Key exceeds %d characters", ErrValidationFailed, config.MaxIdempotencyKeyLength)
	}
	return trimmed, nil
}

func (s *serviceImpl) SubmitCase(ctx context.Context, actorID, systemRole, idempotencyKey string, req SubmitCaseRequest) (*CaseDetailResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	key, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	if !req.ConfirmSubmit {
		return nil, fmt.Errorf("%w: confirm_submit must be true", ErrValidationFailed)
	}
	cat := strings.ToUpper(strings.TrimSpace(req.Category))
	if !isValidCategory(cat) {
		return nil, fmt.Errorf("%w: category must be TECHNICAL, PAYMENT, CLINICAL, or PRIVACY", ErrValidationFailed)
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" || utf8.RuneCountInString(desc) > config.SupportMaxDescriptionRunes {
		return nil, fmt.Errorf("%w: description is required and must be <= %d characters", ErrValidationFailed, config.SupportMaxDescriptionRunes)
	}
	attach := strings.TrimSpace(req.AttachmentName)
	if utf8.RuneCountInString(attach) > config.SupportMaxAttachmentRunes {
		return nil, fmt.Errorf("%w: attachment_name exceeds %d characters", ErrValidationFailed, config.SupportMaxAttachmentRunes)
	}
	var bookingPtr *string
	if bid := strings.TrimSpace(req.BookingID); bid != "" {
		if !id.IsValidUUID(bid) {
			return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
		}
		bookingPtr = &bid
	}

	repRole := ReporterOwner
	if systemRole == authmodel.RoleDoctor {
		repRole = ReporterDoctor
	}
	nowUTC := s.nowFn()
	code := config.SupportCaseCodePrefix + strings.ToUpper(strings.ReplaceAll(id.NewUUID(), "-", "")[:8])
	c := SupportCase{
		ID:                id.NewUUID(),
		CaseCode:          code,
		ReporterAccountID: &actorID,
		ReporterRole:      repRole,
		Category:          cat,
		ReferenceCode:     strings.TrimSpace(req.ReferenceCode),
		BookingID:         bookingPtr,
		Description:       desc,
		AttachmentName:    attach,
	}
	pHash := hashPayload(struct {
		Cmd         string `json:"cmd"`
		Category    string `json:"category"`
		Reference   string `json:"reference_code"`
		Description string `json:"description"`
	}{CommandSubmitCase, cat, c.ReferenceCode, desc})
	return s.repo.CreateCaseTx(ctx, c, key, pHash, nowUTC)
}

func (s *serviceImpl) ListMyCases(ctx context.Context, actorID, query string, limit int) (*CaseListResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	items, err := s.repo.ListCasesByReporter(ctx, actorID, query, limit)
	if err != nil {
		return nil, err
	}
	return &CaseListResponse{Items: items}, nil
}

func (s *serviceImpl) GetMyCaseDetail(ctx context.Context, actorID, caseID string) (*CaseDetailResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	cid := strings.TrimSpace(caseID)
	if !id.IsValidUUID(cid) {
		return nil, fmt.Errorf("%w: case_id must be a valid UUID", ErrValidationFailed)
	}
	resp, err := s.repo.GetCaseDetail(ctx, cid, false)
	if err != nil {
		return nil, err
	}
	if resp.Case.ReporterAccountID == nil || *resp.Case.ReporterAccountID != actorID {
		return nil, ErrAccessDenied
	}
	return resp, nil
}

func (s *serviceImpl) AddSupplement(ctx context.Context, actorID, caseID string, req AddSupplementRequest) (*CaseDetailResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	cid := strings.TrimSpace(caseID)
	if !id.IsValidUUID(cid) {
		return nil, fmt.Errorf("%w: case_id must be a valid UUID", ErrValidationFailed)
	}
	content := strings.TrimSpace(req.Content)
	if content == "" || utf8.RuneCountInString(content) > config.SupportMaxSupplementRunes {
		return nil, fmt.Errorf("%w: content is required and must be <= %d characters", ErrValidationFailed, config.SupportMaxSupplementRunes)
	}
	return s.repo.AddSupplementTx(ctx, cid, actorID, content, s.nowFn())
}

func (s *serviceImpl) AppealCase(ctx context.Context, actorID, caseID, idempotencyKey string, req AppealCaseRequest) (*CaseDetailResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	cid := strings.TrimSpace(caseID)
	if !id.IsValidUUID(cid) {
		return nil, fmt.Errorf("%w: case_id must be a valid UUID", ErrValidationFailed)
	}
	key, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > config.SupportMaxSupplementRunes {
		return nil, fmt.Errorf("%w: reason is required and must be <= %d characters", ErrValidationFailed, config.SupportMaxSupplementRunes)
	}
	if req.ExpectedDecisionVersion < 1 {
		return nil, fmt.Errorf("%w: expected_decision_version must be >= 1", ErrValidationFailed)
	}
	pHash := hashPayload(struct {
		Cmd             string `json:"cmd"`
		CaseID          string `json:"case_id"`
		Reason          string `json:"reason"`
		DecisionVersion int    `json:"expected_decision_version"`
	}{CommandAppealCase, cid, reason, req.ExpectedDecisionVersion})
	return s.repo.AppealCaseTx(ctx, cid, actorID, reason, req.ExpectedDecisionVersion, key, pHash, s.nowFn())
}

func (s *serviceImpl) ListOpsCases(ctx context.Context, systemRole, team, status, query string, limit int) (*CaseListResponse, error) {
	if !isOpsStaffRole(systemRole) {
		return nil, ErrAccessDenied
	}
	items, err := s.repo.ListCasesForOps(ctx, team, status, query, limit)
	if err != nil {
		return nil, err
	}
	return &CaseListResponse{Items: items}, nil
}

func (s *serviceImpl) GetOpsCaseDetail(ctx context.Context, systemRole, caseID string) (*CaseDetailResponse, error) {
	if !isOpsStaffRole(systemRole) {
		return nil, ErrAccessDenied
	}
	cid := strings.TrimSpace(caseID)
	if !id.IsValidUUID(cid) {
		return nil, fmt.Errorf("%w: case_id must be a valid UUID", ErrValidationFailed)
	}
	return s.repo.GetCaseDetail(ctx, cid, true)
}

func (s *serviceImpl) RouteCase(ctx context.Context, staffID, systemRole, caseID string, req RouteCaseRequest) (*CaseDetailResponse, error) {
	if systemRole != authmodel.RoleSupport {
		return nil, fmt.Errorf("%w: SUPPORT role required to route cases", ErrAccessDenied)
	}
	cid := strings.TrimSpace(caseID)
	if !id.IsValidUUID(cid) {
		return nil, fmt.Errorf("%w: case_id must be a valid UUID", ErrValidationFailed)
	}
	team := strings.ToUpper(strings.TrimSpace(req.Team))
	if !isValidCategory(team) {
		return nil, fmt.Errorf("%w: team must be TECHNICAL, PAYMENT, CLINICAL, or PRIVACY", ErrValidationFailed)
	}
	if req.ExpectedVersion < 1 {
		return nil, fmt.Errorf("%w: expected_version must be >= 1", ErrValidationFailed)
	}
	return s.repo.RouteCaseTx(ctx, cid, staffID, team, strings.TrimSpace(req.Note), req.ExpectedVersion, s.nowFn())
}

func (s *serviceImpl) DecideCase(ctx context.Context, staffID, systemRole, caseID string, req DecideCaseRequest) (*CaseDetailResponse, error) {
	if !isOpsStaffRole(systemRole) {
		return nil, ErrAccessDenied
	}
	cid := strings.TrimSpace(caseID)
	if !id.IsValidUUID(cid) {
		return nil, fmt.Errorf("%w: case_id must be a valid UUID", ErrValidationFailed)
	}
	text := strings.TrimSpace(req.DecisionText)
	if text == "" || utf8.RuneCountInString(text) > config.SupportMaxDecisionRunes {
		return nil, fmt.Errorf("%w: decision_text is required and must be <= %d characters", ErrValidationFailed, config.SupportMaxDecisionRunes)
	}
	action := strings.ToUpper(strings.TrimSpace(req.Action))
	if !isValidAction(action) {
		return nil, fmt.Errorf("%w: action must be EXPLAIN, REFUND, AMEND, or HOLD", ErrValidationFailed)
	}
	if req.ExpectedVersion < 1 {
		return nil, fmt.Errorf("%w: expected_version must be >= 1", ErrValidationFailed)
	}

	cur, err := s.repo.GetCaseDetail(ctx, cid, true)
	if err != nil {
		return nil, err
	}
	team := cur.Case.AssignedTeam
	if team == "" {
		team = cur.Case.Category
	}
	if reqRole := requiredRoleForTeam(team); systemRole != reqRole {
		return nil, fmt.Errorf("%w: %s role required to decide %s cases", ErrAccessDenied, reqRole, team)
	}

	resp, err := s.repo.DecideCaseTx(ctx, cid, staffID, text, action, req.ExpectedVersion, s.nowFn())
	if err != nil {
		return nil, err
	}
	// SOLID DIP hook: triggers payout HOLD in Flow 18 once internal/payout is wired in Phase 8.
	if action == ActionHold && s.payableHolder != nil && resp.Case.BookingID != nil {
		if holdErr := s.payableHolder.PlaceHoldForBooking(ctx, *resp.Case.BookingID, text, staffID); holdErr != nil {
			log.Printf("support: PlaceHoldForBooking failed for booking=%s: %v", *resp.Case.BookingID, holdErr)
		}
	}
	return resp, nil
}
