package privacy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
	"healthmata/pkg/locale"
)

// StatusInvalidator evicts an account from auth UserStatusCache immediately upon lockout/deletion (0ms revocation).
type StatusInvalidator func(userID string)

// Service defines business operations for Flow 10 (Raw Data Export & Account Deletion).
type Service interface {
	CreateExport(ctx context.Context, actorID, idempotencyKey string, req CreateExportRequest) (*ExportItem, error)
	ListExports(ctx context.Context, actorID string) (*ExportListResponse, error)
	GetExportDetail(ctx context.Context, actorID, exportID string) (*ExportItem, error)
	DownloadExport(ctx context.Context, actorID, exportID string) (*ExportItem, []byte, error)

	GetDeletionImpact(ctx context.Context, actorID string) (*DeletionImpact, error)
	CreateDeletionRequest(ctx context.Context, actorID, idempotencyKey string, req CreateDeletionRequest) (*DeletionReceiptResponse, error)
	LookupDeletionStatus(ctx context.Context, req DeletionStatusLookupRequest) (*DeletionStatusResponse, error)
}

type serviceImpl struct {
	repo        Repository
	author      authz.ProfileAuthorizer
	dispatcher  JobDispatcher
	invalidator StatusInvalidator
	nowFn       func() time.Time
}

// NewService constructs a privacy Service backed by Repository, ProfileAuthorizer, JobDispatcher, and cache invalidator.
func NewService(repo Repository, author authz.ProfileAuthorizer, dispatcher JobDispatcher, invalidator StatusInvalidator) Service {
	return &serviceImpl{
		repo:        repo,
		author:      author,
		dispatcher:  dispatcher,
		invalidator: invalidator,
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
}

func mapAuthzError(err error) error {
	switch {
	case errors.Is(err, authz.ErrAuthRequired):
		return ErrAuthRequired
	case errors.Is(err, authz.ErrInvalidProfileID), errors.Is(err, authz.ErrProfileNotFound):
		return ErrNotFound
	case errors.Is(err, authz.ErrProfileForbidden):
		return ErrAccessDenied
	default:
		return err
	}
}

func validateKey(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > config.MaxIdempotencyKeyLength {
		return "", fmt.Errorf("%w: Idempotency-Key exceeds %d characters", ErrValidationFailed, config.MaxIdempotencyKeyLength)
	}
	return trimmed, nil
}

func hashPayload(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func generateTrackingCode() (string, error) {
	alphabet := config.FamilyInviteCodeAlphabet
	maxIdx := big.NewInt(int64(len(alphabet)))
	var sb strings.Builder
	sb.WriteString(config.PrivacyDeletionTrackingCodePrefix)
	for i := 0; i < config.PrivacyDeletionTrackingCodeLength; i++ {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", err
		}
		sb.WriteByte(alphabet[n.Int64()])
	}
	return sb.String(), nil
}

func generateTrackingToken() (plaintext string, hashHex string, err error) {
	buf := make([]byte, config.PrivacyDeletionTrackingTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	plaintext = base64.RawURLEncoding.EncodeToString(buf)
	hashHex = sha256Hex([]byte(plaintext))
	return plaintext, hashHex, nil
}

func (s *serviceImpl) CreateExport(ctx context.Context, actorID, idempotencyKey string, req CreateExportRequest) (*ExportItem, error) {
	// Owner-only gate: caregivers with any grant scopes MUST NEVER export owner's raw data bundle.
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, req.ProfileID, authz.ScopeOwnerOnly)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return nil, err
	}

	scope := strings.ToUpper(strings.TrimSpace(req.Scope))
	if scope != ExportScopeAll && scope != ExportScopeMedication && scope != ExportScopeHealth {
		return nil, fmt.Errorf("%w: scope must be ALL, MEDICATION, or HEALTH", ErrValidationFailed)
	}
	format := strings.ToUpper(strings.TrimSpace(req.Format))
	if format == "" {
		format = ExportFormatJSON
	}
	if format != ExportFormatJSON {
		return nil, fmt.Errorf("%w: format only supports JSON", ErrValidationFailed)
	}

	loc, err := time.LoadLocation(access.Timezone)
	if err != nil {
		loc = time.UTC
	}
	nowUTC := s.nowFn()
	todayStr := nowUTC.In(loc).Format("2006-01-02")

	fromStr := strings.TrimSpace(req.FromDate)
	toStr := strings.TrimSpace(req.ToDate)
	fromTime, err := time.Parse("2006-01-02", fromStr)
	if err != nil {
		return nil, fmt.Errorf("%w: from_date must use YYYY-MM-DD format", ErrValidationFailed)
	}
	toTime, err := time.Parse("2006-01-02", toStr)
	if err != nil {
		return nil, fmt.Errorf("%w: to_date must use YYYY-MM-DD format", ErrValidationFailed)
	}
	if fromTime.After(toTime) {
		return nil, fmt.Errorf("%w: from_date must be on or before to_date", ErrValidationFailed)
	}
	if toStr > todayStr {
		return nil, fmt.Errorf("%w: to_date cannot be in the future", ErrValidationFailed)
	}
	if int(toTime.Sub(fromTime).Hours()/24) > config.PrivacyExportMaxRangeDays {
		return nil, fmt.Errorf("%w: date range exceeds %d days", ErrValidationFailed, config.PrivacyExportMaxRangeDays)
	}

	locCode := locale.Normalize(req.Locale)
	payloadHash := hashPayload(struct {
		Action    string `json:"action"`
		ProfileID string `json:"profile_id"`
		Scope     string `json:"scope"`
		Format    string `json:"format"`
		Locale    string `json:"locale"`
		FromDate  string `json:"from_date"`
		ToDate    string `json:"to_date"`
	}{CommandCreateExport, access.ProfileID, scope, format, locCode, fromStr, toStr})

	job := ExportJob{
		ID:        id.NewUUID(),
		AccountID: actorID,
		ProfileID: access.ProfileID,
		Scope:     scope,
		Format:    format,
		Locale:    locCode,
		FromDate:  fromStr,
		ToDate:    toStr,
		Timezone:  access.Timezone,
		CutoffAt:  nowUTC,
		CreatedAt: nowUTC,
		UpdatedAt: nowUTC,
	}

	item, err := s.repo.CreateExportJobTx(ctx, job, key, payloadHash)
	if err != nil {
		return nil, err
	}
	if item.Status == ExportStatusQueued && s.dispatcher != nil {
		s.dispatcher.EnqueueExport(item.ExportID)
	}
	return item, nil
}

func (s *serviceImpl) ListExports(ctx context.Context, actorID string) (*ExportListResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	jobs, err := s.repo.ListExports(ctx, actorID)
	if err != nil {
		return nil, err
	}
	nowUTC := s.nowFn()
	items := make([]ExportItem, 0, len(jobs))
	for _, j := range jobs {
		if j.Status == ExportStatusReady && j.ExpiresAt != nil && !nowUTC.Before(*j.ExpiresAt) {
			j.Status = ExportStatusExpired
		}
		items = append(items, toExportItem(j, ""))
	}
	return &ExportListResponse{Items: items}, nil
}

func (s *serviceImpl) GetExportDetail(ctx context.Context, actorID, exportID string) (*ExportItem, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(exportID)) {
		return nil, fmt.Errorf("%w: exportId must be a valid UUID", ErrValidationFailed)
	}
	j, err := s.repo.GetExportByID(ctx, strings.TrimSpace(exportID))
	if err != nil {
		return nil, err
	}
	if j.AccountID != actorID {
		return nil, ErrAccessDenied
	}
	if j.Status == ExportStatusReady && j.ExpiresAt != nil && !s.nowFn().Before(*j.ExpiresAt) {
		j.Status = ExportStatusExpired
	}
	item := toExportItem(*j, "")
	return &item, nil
}

func (s *serviceImpl) DownloadExport(ctx context.Context, actorID, exportID string) (*ExportItem, []byte, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(exportID)) {
		return nil, nil, fmt.Errorf("%w: exportId must be a valid UUID", ErrValidationFailed)
	}
	j, payload, err := s.repo.GetExportArtifact(ctx, strings.TrimSpace(exportID))
	if err != nil {
		return nil, nil, err
	}
	if j.AccountID != actorID {
		return nil, nil, ErrAccessDenied
	}
	if j.Status == ExportStatusExpired || j.Status == ExportStatusRevoked {
		return nil, nil, ErrExportExpired
	}
	if j.Status != ExportStatusReady {
		return nil, nil, ErrExportNotReady
	}
	if j.ExpiresAt != nil && !s.nowFn().Before(*j.ExpiresAt) {
		return nil, nil, ErrExportExpired
	}
	item := toExportItem(*j, "")
	return &item, payload, nil
}

func (s *serviceImpl) GetDeletionImpact(ctx context.Context, actorID string) (*DeletionImpact, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	return s.repo.GetDeletionImpact(ctx, actorID)
}

func (s *serviceImpl) CreateDeletionRequest(ctx context.Context, actorID, idempotencyKey string, req CreateDeletionRequest) (*DeletionReceiptResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	info, err := s.repo.GetUserAuthInfo(ctx, actorID)
	if err != nil {
		return nil, err
	}

	// Re-auth gate (POP13): password users must supply current password; social-only users supply confirm_phrase.
	if info.PasswordHash != "" {
		if strings.TrimSpace(req.Password) == "" {
			return nil, fmt.Errorf("%w: password is required to confirm account deletion", ErrValidationFailed)
		}
		if err := bcrypt.CompareHashAndPassword([]byte(info.PasswordHash), []byte(req.Password)); err != nil {
			return nil, ErrReauthFailed
		}
	} else {
		if strings.ToUpper(strings.TrimSpace(req.ConfirmPhrase)) != config.PrivacyDeletionConfirmPhrase {
			return nil, fmt.Errorf("%w: confirm_phrase must equal %s", ErrValidationFailed, config.PrivacyDeletionConfirmPhrase)
		}
	}

	trackingCode, err := generateTrackingCode()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInternalError, err)
	}
	plainToken, tokenHash, err := generateTrackingToken()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInternalError, err)
	}
	payloadHash := hashPayload(struct {
		Action  string `json:"action"`
		Account string `json:"account"`
	}{CommandCreateDeletionRequest, actorID})

	nowUTC := s.nowFn()
	delReq := DeletionRequest{
		ID:                id.NewUUID(),
		AccountID:         &actorID,
		TrackingCode:      trackingCode,
		TrackingTokenHash: tokenHash,
		RequestedAt:       nowUTC,
	}

	receipt, replayed, err := s.repo.CreateDeletionRequestTx(ctx, delReq, key, payloadHash, nowUTC)
	if err != nil {
		return nil, err
	}
	if !replayed {
		receipt.TrackingToken = plainToken
		// Immediately evict cached active status so old JWTs fail at 0ms.
		if s.invalidator != nil {
			s.invalidator(actorID)
		}
		if s.dispatcher != nil {
			s.dispatcher.EnqueueDeletion(receipt.RequestID, actorID)
		}
	}
	return receipt, nil
}

func (s *serviceImpl) LookupDeletionStatus(ctx context.Context, req DeletionStatusLookupRequest) (*DeletionStatusResponse, error) {
	code := strings.ToUpper(strings.TrimSpace(req.TrackingCode))
	token := strings.TrimSpace(req.TrackingToken)
	if code == "" || token == "" {
		return nil, fmt.Errorf("%w: tracking_code and tracking_token are required", ErrValidationFailed)
	}
	d, err := s.repo.LookupDeletionByTrackingCode(ctx, code)
	if err != nil {
		return nil, ErrNotFound
	}
	actualHash := sha256Hex([]byte(token))
	if subtle.ConstantTimeCompare([]byte(actualHash), []byte(d.TrackingTokenHash)) != 1 {
		// Return 404 (not 403) to prevent tracking_code enumeration.
		return nil, ErrNotFound
	}
	resp := toDeletionStatusResp(*d)
	return &resp, nil
}
