package consultation

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestConsultationHTTP_RoutesAndEnvelopes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ownerID := "11111111-1111-4111-8111-111111111111"
	profileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	docID := "d0000000-0000-4000-8000-000000000001"
	repo := newMemConsultationRepo()
	svc := NewService(repo, stubConsultAuthz{ownerID: ownerID}, NewSandboxGateway())

	r := gin.New()
	authMW := func(c *gin.Context) {
		c.Set(ContextKeyUserID, ownerID)
		c.Next()
	}
	RegisterRoutes(r, NewHandler(svc), authMW, true)

	// 1. List doctors -> 200 OK
	reqDocs := httptest.NewRequest(http.MethodGet, RouteDoctors+"?locale=vi", nil)
	wDocs := httptest.NewRecorder()
	r.ServeHTTP(wDocs, reqDocs)
	if wDocs.Code != http.StatusOK {
		t.Fatalf("expected 200 doctors, got %d: %s", wDocs.Code, wDocs.Body.String())
	}

	// 2. Doctor slots -> 200 OK
	tomorrow := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	reqSlots := httptest.NewRequest(http.MethodGet, "/doctors/"+docID+"/slots?date="+tomorrow, nil)
	wSlots := httptest.NewRecorder()
	r.ServeHTTP(wSlots, reqSlots)
	if wSlots.Code != http.StatusOK {
		t.Fatalf("expected 200 slots, got %d: %s", wSlots.Code, wSlots.Body.String())
	}

	// 3. Create hold -> 201 Created (pick valid slot on doctor's schedule)
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	localDay := time.Now().UTC().In(loc).AddDate(0, 0, 1).Format("2006-01-02")
	tSlot, _ := time.ParseInLocation("2006-01-02 15:04", localDay+" 09:00", loc)
	slotStart := tSlot.UTC()
	holdBody, _ := json.Marshal(CreateHoldRequest{
		DoctorID: docID, PatientProfileID: profileID, SlotStartAt: slotStart, Reason: "Consult", ConfirmPatient: true,
	})
	reqHold := httptest.NewRequest(http.MethodPost, RouteBookingHolds, bytes.NewReader(holdBody))
	reqHold.Header.Set("Content-Type", "application/json")
	reqHold.Header.Set(HeaderIdempotencyKey, "http-hold-1")
	wHold := httptest.NewRecorder()
	r.ServeHTTP(wHold, reqHold)
	if wHold.Code != http.StatusCreated {
		t.Fatalf("expected 201 hold, got %d: %s", wHold.Code, wHold.Body.String())
	}
	var holdResp struct {
		Data BookingActionResponse `json:"data"`
	}
	_ = json.Unmarshal(wHold.Body.Bytes(), &holdResp)

	// 4. Checkout + Sandbox pay -> 200 OK
	reqCO := httptest.NewRequest(http.MethodPost, "/bookings/"+holdResp.Data.Booking.BookingID+"/checkout", nil)
	wCO := httptest.NewRecorder()
	r.ServeHTTP(wCO, reqCO)
	if wCO.Code != http.StatusOK {
		t.Fatalf("expected 200 checkout, got %d: %s", wCO.Code, wCO.Body.String())
	}
	reqPay := httptest.NewRequest(http.MethodPost, "/bookings/"+holdResp.Data.Booking.BookingID+"/sandbox/pay", bytes.NewBufferString(`{"outcome":"CONFIRMED"}`))
	reqPay.Header.Set("Content-Type", "application/json")
	wPay := httptest.NewRecorder()
	r.ServeHTTP(wPay, reqPay)
	if wPay.Code != http.StatusOK {
		t.Fatalf("expected 200 sandbox pay, got %d: %s", wPay.Code, wPay.Body.String())
	}

	// 5. Change preview -> 200 OK
	reqPrev := httptest.NewRequest(http.MethodGet, "/bookings/"+holdResp.Data.Booking.BookingID+"/change-preview", nil)
	wPrev := httptest.NewRecorder()
	r.ServeHTTP(wPrev, reqPrev)
	if wPrev.Code != http.StatusOK {
		t.Fatalf("expected 200 change preview, got %d: %s", wPrev.Code, wPrev.Body.String())
	}
}
