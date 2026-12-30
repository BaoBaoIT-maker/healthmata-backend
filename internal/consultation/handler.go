package consultation

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/response"
)

// Handler exposes HTTP endpoints for Flows 14 & 15.
type Handler struct {
	svc Service
}

// NewHandler constructs a consultation HTTP Handler.
func NewHandler(svc Service) *Handler {
	return &Handler{svc: svc}
}

func writeConsultationError(c *gin.Context, err error) {
	code, status := FromError(err)
	msg := err.Error()
	if code == INTERNAL_ERROR {
		msg = MsgInternalError
	}
	if code == VALIDATION_FAILED {
		response.ValidationError(c, string(code), msg, response.ExtractValidationFields(string(code), msg))
		return
	}
	response.Error(c, status, string(code), msg)
}

func resolveLocale(c *gin.Context) string {
	if loc := strings.TrimSpace(c.Query("locale")); loc != "" {
		return loc
	}
	return c.GetHeader("Accept-Language")
}

func (h *Handler) ListDoctors(c *gin.Context) {
	out, err := h.svc.ListDoctors(c.Request.Context(), c.Query("q"), resolveLocale(c))
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) GetDoctorDetail(c *gin.Context) {
	out, err := h.svc.GetDoctorDetail(c.Request.Context(), c.Param("doctorId"), resolveLocale(c))
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) GetDoctorSlots(c *gin.Context) {
	out, err := h.svc.GetDoctorSlots(c.Request.Context(), c.Param("doctorId"), c.Query("date"))
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) CreateHold(c *gin.Context) {
	var req CreateHoldRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.CreateHold(c.Request.Context(), c.GetString(ContextKeyUserID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusCreated, response.DefaultMessageSuccess, out)
}

func (h *Handler) ListBookings(c *gin.Context) {
	limit := 0
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	out, err := h.svc.ListBookings(c.Request.Context(), c.GetString(ContextKeyUserID), limit)
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) GetBookingDetail(c *gin.Context) {
	out, err := h.svc.GetBookingDetail(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("bookingId"))
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) CreateCheckout(c *gin.Context) {
	out, err := h.svc.CreateCheckout(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("bookingId"))
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) SandboxPay(c *gin.Context) {
	var req SandboxPayRequest
	_ = c.ShouldBindJSON(&req)
	out, err := h.svc.SandboxPay(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("bookingId"), req)
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) HandleStripeWebhook(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		response.Error(c, http.StatusBadRequest, string(VALIDATION_FAILED), "unable to read webhook body")
		return
	}
	out, err := h.svc.HandleStripeWebhook(c.Request.Context(), c.Request.Header, body)
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) GetChangePreview(c *gin.Context) {
	out, err := h.svc.GetChangePreview(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("bookingId"))
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) RescheduleBooking(c *gin.Context) {
	var req RescheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.RescheduleBooking(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("bookingId"), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) CancelBooking(c *gin.Context) {
	var req CancelBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.CancelBooking(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("bookingId"), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) RequestRefund(c *gin.Context) {
	var req RequestRefundRequest
	_ = c.ShouldBindJSON(&req)
	out, err := h.svc.RequestRefund(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("bookingId"), req)
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusAccepted, response.DefaultMessageSuccess, out)
}

func (h *Handler) GetRefund(c *gin.Context) {
	advance := strings.EqualFold(c.Query("poll"), "true")
	out, err := h.svc.GetRefund(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("bookingId"), advance)
	if err != nil {
		writeConsultationError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}
