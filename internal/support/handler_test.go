package support

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	authmodel "healthmata/internal/auth/model"
)

func TestSupportHTTP_RoutesAndEnvelopes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	userID := "11111111-1111-4111-8111-111111111111"
	r := gin.New()
	authMW := func(c *gin.Context) {
		role := c.GetHeader("X-Test-Role")
		if role == "" {
			role = authmodel.RoleUser
		}
		c.Set(ContextKeyUserID, userID)
		c.Set(ContextKeyUser, &authmodel.User{ID: userID, SystemRole: role})
		c.Next()
	}
	RegisterRoutes(r, NewHandler(NewService(newMemSupportRepo(), nil)), authMW)

	body, _ := json.Marshal(SubmitCaseRequest{
		Category: CategoryTechnical, Description: "Audio cut out", ConfirmSubmit: true,
	})
	req := httptest.NewRequest(http.MethodPost, RouteCases, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", w.Code, w.Body.String())
	}

	// Regular user blocked from OPS10
	reqOps := httptest.NewRequest(http.MethodGet, RouteOpsCases, nil)
	wOps := httptest.NewRecorder()
	r.ServeHTTP(wOps, reqOps)
	if wOps.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for regular user on OPS10, got %d", wOps.Code)
	}

	// SUPPORT allowed on OPS10
	reqSup := httptest.NewRequest(http.MethodGet, RouteOpsCases, nil)
	reqSup.Header.Set("X-Test-Role", authmodel.RoleSupport)
	wSup := httptest.NewRecorder()
	r.ServeHTTP(wSup, reqSup)
	if wSup.Code != http.StatusOK {
		t.Fatalf("expected 200 for SUPPORT on OPS10, got %d: %s", wSup.Code, wSup.Body.String())
	}
}
