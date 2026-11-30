package http

import (
	"backend-cashier/service"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

// TestSyncAllEndpointsSuperAdminOnly memverifikasi bahwa endpoint POST /api/accounting/sync-all
// dan POST /api/accounting/sync-all/stream menerapkan proteksi RBAC ketat HANYA untuk superadmin.
func TestSyncAllEndpointsSuperAdminOnly(t *testing.T) {
	handler := NewAccountingHandler(&service.AccountingService{})

	newTestApp := func(role string) *fiber.App {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			if role != "" {
				c.Locals("user_role", role)
				c.Locals("user_id", "u-test")
				c.Locals("user_name", "Tester "+role)
			}
			return c.Next()
		})
		handler.RegisterRoutes(app)
		return app
	}

	forbiddenRoles := []string{"", "kasir", "superkasir", "admin", "akuntan"}
	endpoints := []string{"/api/accounting/sync-all", "/api/accounting/sync-all/stream"}

	for _, role := range forbiddenRoles {
		app := newTestApp(role)
		for _, ep := range endpoints {
			req := httptest.NewRequest(http.MethodPost, ep, nil)
			resp, err := app.Test(req, 5000)
			if err != nil {
				t.Fatalf("request %s (role=%q) error: %v", ep, role, err)
			}
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("endpoint %s dengan role=%q wajib ditolak 403 Forbidden, got %d", ep, role, resp.StatusCode)
			}
		}
	}
}
